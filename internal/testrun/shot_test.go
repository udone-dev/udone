package testrun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShotName(t *testing.T) {
	tests := map[string]struct {
		route   string
		want    string
		wantErr string
	}{
		"the home page":      {route: "/", want: "index.png"},
		"a route":            {route: "/milestones", want: "milestones.png"},
		"a nested route":     {route: "/docs/testing", want: "docs/testing.png"},
		"a trailing slash":   {route: "/docs/", want: "docs.png"},
		"with a query":       {route: "/search?q=a", want: "search.png"},
		"with a fragment":    {route: "/docs#install", want: "docs.install.png"},
		"at the top":         {route: "/#", want: "index.top.png"},
		"an escaped id":      {route: "/a#b%2Fc", want: "a.b-c.png"},
		"a hash route":       {route: "/#/settings", want: "index.png"},
		"a hashbang route":   {route: "/#!/settings", want: "index.png"},
		"a colon in the id":  {route: "/docs#step:1", want: "docs.step-1.png"},
		"out of the app":     {route: "/../a", want: "a.png"},
		"no leading slash":   {route: "milestones", wantErr: "not a route of the app"},
		"another host":       {route: "//example.com/a", wantErr: "not a route of the app"},
		"a URL, not a route": {route: "http://example.com/", wantErr: "not a route of the app"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := shotName(tt.route)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestShotFiles(t *testing.T) {
	tests := map[string]struct {
		routes  []string
		out     string
		want    []string
		wantErr string
	}{
		"into a directory": {routes: []string{"/", "/a/b"}, out: "shots", want: []string{filepath.Join("shots", "index.png"), filepath.Join("shots", "a", "b.png")}},
		"into a file":      {routes: []string{"/a"}, out: "a-dark.PNG", want: []string{"a-dark.PNG"}},
		"two into a file":  {routes: []string{"/", "/a"}, out: "a.png", wantErr: "name a directory for 2 routes"},
		"into one file":    {routes: []string{"/a", "/a/"}, out: "shots", wantErr: "/a and /a/ would both be written to"},
		"two screens of a": {routes: []string{"/a", "/a#b"}, out: "shots", want: []string{filepath.Join("shots", "a.png"), filepath.Join("shots", "a.b.png")}},
		"a bad route":      {routes: []string{"a"}, out: "a.png", wantErr: "not a route of the app"},
		"no route":         {out: "shots", wantErr: "no route"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, names, err := shotFiles(tt.routes, tt.out)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, name := range names {
				got = append(got, filepath.Join(dir, name))
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestScreenFile(t *testing.T) {
	assert.Equal(t, filepath.Join("shots", "a.2.png"), screenFile(filepath.Join("shots", "a.png"), 2))
	assert.Equal(t, "a-dark.3.PNG", screenFile("a-dark.PNG", 3))
}

func TestBuiltHandler(t *testing.T) {
	app := fstest.MapFS{
		"index.html":      {Data: []byte("the page")},
		"docs/index.html": {Data: []byte("the docs")},
		"app.js":          {Data: []byte("code")},
	}
	tests := map[string]struct {
		path   string
		status int
		body   string
	}{
		"the home page":       {path: "/", status: http.StatusOK, body: "the page"},
		"a route of the app":  {path: "/milestones", status: http.StatusOK, body: "the page"},
		"a nested route":      {path: "/a/b", status: http.StatusOK, body: "the page"},
		"a file":              {path: "/app.js", status: http.StatusOK, body: "code"},
		"a directory's index": {path: "/docs/", status: http.StatusOK, body: "the docs"},
		"a file that is not":  {path: "/gone.js", status: http.StatusNotFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()

			builtHandler(app).ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))

			assert.Equal(t, tt.status, w.Code)
			if tt.body != "" {
				assert.Equal(t, tt.body, w.Body.String())
			}
		})
	}
}

// TestBuiltHandler_ScriptType serves a script as one whatever the system's
// table says: Windows' may say text/plain for .mjs, which a browser refuses
// as a module.
func TestBuiltHandler_ScriptType(t *testing.T) {
	app := fstest.MapFS{"comlink.mjs": {Data: []byte("export {}")}, "app.js": {Data: []byte("export {}")}}
	for _, name := range []string{"comlink.mjs", "app.js"} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()

			builtHandler(app).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+name, nil))

			assert.Equal(t, "text/javascript; charset=utf-8", w.Header().Get("Content-Type"))
		})
	}
}

func TestServeBuilt_NotBuilt(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	err = serveBuilt(t.Context(), ln, filepath.Join(t.TempDir(), "dist"), "")

	assert.ErrorContains(t, err, "run udone build first")
}

// tallPage is a page taller than the viewport, light or dark as the
// browser prefers.
const tallPage = `<!doctype html><html><head><!-- importmap -->
<style>
html, body { margin: 0; background: #fff; }
@media (prefers-color-scheme: dark) { html, body { background: #000; } }
.tall { height: 2000px; }
</style></head><body><div class="tall"></div></body></html>`

// decodePNG decodes the PNG in file.
func decodePNG(t *testing.T, file string) image.Image {
	t.Helper()
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(content))
	require.NoError(t, err)
	return img
}

// isDark reports whether the pixel at x, y of img is closer to black than
// to white.
func isDark(img image.Image, x, y int) bool {
	r, g, b, _ := img.At(x, y).RGBA()
	return r+g+b < 3*0x8000
}

// TestShot_Built takes shots of a built app in chrome-headless-shell.
func TestShot_Built(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": tallPage})
	out := filepath.Join(t.TempDir(), "shots")
	var log bytes.Buffer

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/", "/milestones"}, Out: out,
		Width: 400, Height: 300, Scale: 2, Dark: true, Browser: b, Log: &log,
	})

	require.NoError(t, err)
	home := decodePNG(t, filepath.Join(out, "index.png"))
	assert.Equal(t, image.Rect(0, 0, 800, 4000), home.Bounds(), "the full page, at the device's scale")
	assert.True(t, isDark(home, 10, 3990), "the dark color scheme, to the bottom")
	route := decodePNG(t, filepath.Join(out, "milestones.png"))
	assert.Equal(t, home.Bounds(), route.Bounds(), "a route gets index.html")
	assert.Contains(t, log.String(), "wrote "+filepath.Join(out, "milestones.png"))
}

// TestShot_Dev takes a shot of a route of an app served as dev serves it,
// once its module has run and what it fetched has come.
func TestShot_Dev(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html": `<!doctype html><html><head><!-- importmap --><style>html, body { margin: 0; background: #fff; }</style>
<script type="module" src="/src/main.ts"></script></head><body></body></html>`,
		// Black once the module has run and fetched the color.
		"src/main.ts": `await new Promise((r) => setTimeout(r, 100));
const data: string = await (await fetch(new URL("../data.txt", import.meta.url))).text();
document.documentElement.style.background = data.trim();`,
		"data.txt": "#000\n",
	})
	cache := t.TempDir()
	file := filepath.Join(t.TempDir(), "light.png")

	err := Shot(ctx, ShotOptions{
		Dev: &dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Routes: []string{"/a/b"}, Out: file, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	img := decodePNG(t, file)
	assert.Equal(t, image.Rect(0, 0, 200, 100), img.Bounds())
	assert.True(t, isDark(img, 100, 50), "the shot waits for the page's requests")
}

// TestShot_BuiltBelowBase takes a shot of an app built to be served below a
// path, whose page names its files there.
func TestShot_BuiltBelowBase(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"dist/index.html":           `<!doctype html><html><head><style>html, body { margin: 0; background: #fff; }</style><script type="module" src="/my/app/src/main.1a2b3c4d.js"></script></head><body></body></html>`,
		"dist/src/main.1a2b3c4d.js": `if (location.pathname === "/my/app/a") document.documentElement.style.background = "#000";`,
	})
	file := filepath.Join(t.TempDir(), "a.png")
	var log bytes.Buffer

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/a"}, Out: file, Width: 200, Height: 100, Scale: 1, Browser: b, Log: &log,
	})

	require.NoError(t, err)
	assert.True(t, isDark(decodePNG(t, file), 100, 50), "the script ran, at the app's path")
	assert.NotContains(t, log.String(), "logged an error")
}

// TestShot_PageErrors says what the page logged as an error, as a module
// the browser refused for its type, and an exception its scripts did not
// catch: either may leave the shot blank.
func TestShot_PageErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<script type="module" src="data:text/plain,export%20{}"></script>
<script>console.error("%s", "a diagnostic", { a: 1 }); console.error(new Error("handled")); console.warn("old\x1b[2J\r\nudone: done", 2);</script>
<script>throw new Error("the app broke")</script></head><body><img src="/missing.png"></body></html>`})
	var log bytes.Buffer

	file := filepath.Join(t.TempDir(), "index.png")

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: file,
		Width: 200, Height: 100, Scale: 1, Browser: b, Log: &log,
	})

	require.ErrorContains(t, err, "threw an error that nothing caught, so its shot may not show the app: /")
	assert.FileExists(t, file)
	assert.Contains(t, log.String(), "the page logged an error: ")
	assert.Contains(t, log.String(), "the page logged an error: a diagnostic Object")
	assert.Contains(t, log.String(), "the page logged an error: Error: handled")
	assert.Contains(t, log.String(), "the page logged a warning: old [2J \n  udone: done 2\n", "no escape sequence, nor a line that looks like udone's")
	assert.Contains(t, log.String(), "MIME type")
	assert.Contains(t, log.String(), "the page threw: Error: the app broke")
	assert.Contains(t, log.String(), "/missing.png: Failed to load resource: the server responded with a status of 404")
}

// What a page works in spite of does not fail its shot: the browser's notice
// of a ResizeObserver that resizes what it observes, and a rejection handled
// late.
func TestShot_NoFault(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><body><div id="a">a</div><script>
let height = 20;
new ResizeObserver(() => { if (height < 60) a.style.height = (height += 10) + "px"; }).observe(a);
const late = Promise.reject(new Error("late"));
setTimeout(() => late.catch(() => {}), 50);
</script></body></html>`})
	var log bytes.Buffer

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: filepath.Join(t.TempDir(), "index.png"),
		Width: 200, Height: 100, Scale: 1, Browser: b, Log: &log,
	})

	require.NoError(t, err, log.String())
	assert.NotContains(t, log.String(), "the page threw")
}

// An error that only scrolling brings is told too.
func TestShot_ThrowsAsScrolled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><body style="height: 300px"><script>
addEventListener("scroll", () => { throw new Error("scrolled"); });
</script></body></html>`})
	var log bytes.Buffer

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: filepath.Join(t.TempDir(), "index.png"), Screens: true,
		Width: 200, Height: 100, Scale: 1, Browser: b, Log: &log,
	})

	require.Error(t, err)
	assert.Contains(t, log.String(), "the page threw: Error: scrolled")
}

// A module that throws as it is updated is told of too: the page catches it,
// to show it.
func TestDev_TellsUpdateErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	b, err := browser.Launch(ctx, testBrowser(t))
	require.NoError(t, err)
	defer func() { assert.NoError(t, b.Stop()) }()
	app := apptest.App(t, map[string]string{
		"index.html":  `<!doctype html><html><head><!-- importmap --><script type="module" src="/src/main.ts"></script></head><body></body></html>`,
		"src/main.ts": "import.meta.hot.accept(); console.error(\"loaded\");",
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	told, tell := io.Pipe()
	cache := t.TempDir()
	serving, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- dev.Serve(serving, ln, dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Out: tell, Log: slog.New(slog.DiscardHandler),
		})
	}()
	defer func() {
		assert.NoError(t, told.Close())
		stop()
		assert.NoError(t, <-served)
	}()
	defer context.AfterFunc(ctx, func() { assert.NoError(t, told.CloseWithError(ctx.Err())) })()
	page, err := b.Open(ctx, "http://"+ln.Addr().String()+"/", "", func(string, json.RawMessage) {})
	require.NoError(t, err)
	defer func() { assert.NoError(t, page.Close()) }()
	lines := bufio.NewScanner(told)
	require.True(t, lines.Scan(), lines.Err())
	require.Equal(t, "/ logged an error: loaded", lines.Text())

	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.ts"), []byte("type T = 1;\n\nimport.meta.hot.accept();\n  throw new Error(\"broke\");"), 0o644))

	require.True(t, lines.Scan(), lines.Err())
	for strings.HasPrefix(lines.Text(), "  ") { // the stack of the first
		require.True(t, lines.Scan(), lines.Err())
	}
	assert.Equal(t, "/ threw: Error: broke", lines.Text())
	require.True(t, lines.Scan(), lines.Err())
	assert.Equal(t, "      at src/main.ts:4:9", lines.Text(), "the line in the file as edited")
}

// Under dev, the page's own errors reach the terminal it runs in, by the
// client that the page loads.
func TestShot_DevTellsErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html": `<!doctype html><html><head><!-- importmap --><script type="module" src="/src/main.ts"></script></head><body></body></html>`,
		"src/main.ts": `type T = {
	a: number;
};
for (const _ of [1, 2]) console.error("%s is%c odd\x1b[2J", "it", "color: red", { a: 1 });
Promise.reject(new Error("no answer"));
throw new Error("the app broke");`,
	})
	cache := t.TempDir()
	told, tell := io.Pipe()
	lines := make(chan string, 100)
	go func() {
		defer close(lines)
		for s := bufio.NewScanner(told); s.Scan(); {
			lines <- s.Text()
		}
	}()

	err := Shot(ctx, ShotOptions{
		Dev: &dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Out: tell, Log: slog.New(slog.DiscardHandler),
		},
		Routes: []string{"/login"}, Out: filepath.Join(t.TempDir(), "login.png"), Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.ErrorContains(t, err, "/login")
	require.NoError(t, tell.Close())
	var got []string
	for line := range lines {
		got = append(got, line)
	}
	assert.ElementsMatch(t, []string{
		`/login logged an error: it is odd [2J {"a":1}`,
		"/login left a promise rejected: Error: no answer",
		"/login threw: Error: the app broke",
	}, slices.DeleteFunc(slices.Clone(got), func(line string) bool { return strings.HasPrefix(line, "  ") }), "%q", got)
	assert.Condition(t, func() bool {
		return slices.ContainsFunc(got, func(line string) bool { return strings.HasSuffix(line, "at src/main.ts:6:7") })
	}, "the line of the source: %q", got)
}

func TestShot_NotFound(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": tallPage})
	out := t.TempDir()

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/gone.js"}, Out: out, Width: 400, Height: 300, Scale: 1, Browser: b,
	})

	assert.ErrorContains(t, err, "/gone.js: the server answered 404 Not Found")
	assert.NoFileExists(t, filepath.Join(out, "gone.js.png"))
}

func TestShot_ServerFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(t.TempDir(), "dist"), Routes: []string{"/"}, Out: t.TempDir(), Width: 400, Height: 300, Scale: 1, Browser: b,
	})

	assert.ErrorContains(t, err, "run udone build first", "the server's error, not the page's")
}

// bandsPage is 750 pixels tall: white to 300, black to 600, then white.
const bandsPage = `<!doctype html><html><head><!-- importmap -->
<style>
html, body { margin: 0; background: #fff; }
div { height: 300px; }
.black { background: #000; }
.end { height: 150px; }
</style></head><body><div></div><div class="black"></div><div class="end"></div></body></html>`

// TestShot_Screens takes each screen a reader scrolls through, the last
// one ending at the bottom of the page.
func TestShot_Screens(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": bandsPage})
	out := t.TempDir()
	var log bytes.Buffer

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: out, Width: 200, Height: 300, Scale: 1, Screens: true, Browser: b, Log: &log,
	})

	require.NoError(t, err)
	first, second, last := decodePNG(t, filepath.Join(out, "index.1.png")), decodePNG(t, filepath.Join(out, "index.2.png")), decodePNG(t, filepath.Join(out, "index.3.png"))
	assert.Equal(t, image.Rect(0, 0, 200, 300), first.Bounds(), "the viewport, not the full page")
	assert.False(t, isDark(first, 100, 290), "the top of the page")
	assert.True(t, isDark(second, 100, 10), "scrolled by a screen")
	assert.True(t, isDark(second, 100, 290))
	assert.True(t, isDark(last, 100, 140), "the last screen ends at the bottom")
	assert.False(t, isDark(last, 100, 160))
	assert.NoFileExists(t, filepath.Join(out, "index.4.png"))
	assert.NotContains(t, log.String(), "the first")
}

// TestShot_Fragment takes the screen a route's fragment scrolls to, with
// no scrollbar, and fails for an element the page does not have.
func TestShot_Fragment(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; background: #fff; } #here { height: 50px; margin: 0; background: #000; }</style></head>
<meta name="description" content="not a place on the page">
<body><div style="height: 1000px"></div><h2 id="here"></h2><div style="height: 1000px"></div><a name="named"></a></body></html>`})
	out := t.TempDir()

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/#here", "/#top", "/#/settings"}, Out: out, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	here := decodePNG(t, filepath.Join(out, "index.here.png"))
	assert.Equal(t, image.Rect(0, 0, 200, 100), here.Bounds())
	assert.True(t, isDark(here, 100, 1), "the element at the top")
	assert.False(t, isDark(here, 100, 60), "the page below it")
	assert.True(t, isDark(here, 198, 1), "no scrollbar over the page")
	assert.False(t, isDark(decodePNG(t, filepath.Join(out, "index.top.png")), 100, 50), "#top is the top of the page")
	assert.Equal(t, 2050, decodePNG(t, filepath.Join(out, "index.png")).Bounds().Dy(), "a hash route is the full page")

	err = Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/#description"}, Out: out, Width: 200, Height: 100, Scale: 1, Browser: b,
	})

	assert.ErrorContains(t, err, "/#description: the page has no element #description", "a name is a place only on an a element")

	err = Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/#named"}, Out: out, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(out, "index.named.png"))
}

// TestShot_ReducedMotion takes a page as it shows to a reader who prefers
// reduced motion: how it ends, not how far it got.
func TestShot_ReducedMotion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; background: #fff; }
@media (prefers-reduced-motion: reduce) { html, body { background: #000; } }</style></head><body></body></html>`})
	file := filepath.Join(t.TempDir(), "index.png")

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: file, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	assert.True(t, isDark(decodePNG(t, file), 100, 50))
}

// TestShot_ScreensLazyImage waits for a lazy image that has not loaded by
// the time it is scrolled to.
func TestShot_ScreensLazyImage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	var black bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 10, 10)) // all black
	require.NoError(t, png.Encode(&black, img))
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(black.Bytes())
	}))
	defer slow.Close()
	// Far below the first screen, and slower to come than the screens
	// before it take, though the browser starts loading it a few screens
	// early: screen 14 starts at 3900.
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; background: #fff; } img { display: block; width: 200px; height: 100px; }</style></head>
<body><div style="height: 4000px"></div><img loading="lazy" src="` + slow.URL + `/a.png"><div style="height: 1000px"></div></body></html>`})
	out := t.TempDir()

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: out, Width: 200, Height: 300, Scale: 1, Screens: true, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	assert.True(t, isDark(decodePNG(t, filepath.Join(out, "index.14.png")), 100, 150), "the image, loaded")
}

// TestShot_Still takes a page whose animations ignore reduced motion as
// it shows once they end, and as it shows without those that never do.
// TestShot_StillUnderCSP hides the caret in a page whose Content Security
// Policy refuses inline styles: the page's own script paints a square
// black once its input's caret is transparent.
func TestShot_StillUnderCSP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<meta http-equiv="Content-Security-Policy" content="style-src 'self'; script-src 'self'">
<link rel="stylesheet" href="/page.css"><script src="/caret.js" defer></script></head>
<body><input><div></div></body></html>`,
		"dist/page.css": `html, body { margin: 0; background: #fff; } div { position: absolute; top: 0; left: 0; width: 100px; height: 100px; }`,
		"dist/caret.js": `const input = document.querySelector("input"), div = document.querySelector("div");
(function check() {
	if (getComputedStyle(input).caretColor === "rgba(0, 0, 0, 0)") div.style.background = "#000";
	requestAnimationFrame(check);
})();`,
	})
	file := filepath.Join(t.TempDir(), "index.png")

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: file, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	assert.True(t, isDark(decodePNG(t, file), 50, 50), "the caret hidden despite the policy")
}

func TestShot_Still(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; background: #fff; } div { position: absolute; top: 0; width: 100px; height: 100px; }
@keyframes black { 0%, 100% { background: #000; } }
@keyframes dark { from { background: #fff; } to { background: #000; } }
.forever { left: 0; animation: black 1s infinite; }
.ends { left: 100px; animation: dark 100s forwards; }</style></head>
<body><div class="forever"></div><div class="ends"></div></body></html>`})
	file := filepath.Join(t.TempDir(), "index.png")

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: file, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard,
	})

	require.NoError(t, err)
	img := decodePNG(t, file)
	assert.False(t, isDark(img, 50, 50), "an animation that never ends, canceled")
	assert.True(t, isDark(img, 150, 50), "an animation that ends, finished")
}

// comparedPage is a page with some text, and a box of the color given.
func comparedPage(box string) string {
	return `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; background: #fff; font: 16px sans-serif; }
.box { position: absolute; left: 40px; top: 50px; width: 20px; height: 10px; background: ` + box + `; }</style></head>
<body><p>Some text, drawn the same each time.</p><div class="box"></div></body></html>`
}

// TestShot_Compare says which shots differ from earlier ones, and where.
func TestShot_Compare(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	shot := func(t *testing.T, page, out, compare string, routes ...string) (string, error) {
		t.Helper()
		app := apptest.App(t, map[string]string{"dist/index.html": page})
		var log bytes.Buffer
		err := Shot(ctx, ShotOptions{
			Built: filepath.Join(app, "dist"), Routes: routes, Out: out, Compare: compare,
			Width: 200, Height: 100, Scale: 1, Browser: b, Log: &log,
		})
		return log.String(), err
	}
	earlier := filepath.Join(t.TempDir(), "earlier")
	_, err := shot(t, comparedPage("#fff"), earlier, "", "/", "/b")
	require.NoError(t, err)

	t.Run("the same", func(t *testing.T) {
		out := t.TempDir()

		log, err := shot(t, comparedPage("#fff"), out, earlier, "/", "/b")

		require.NoError(t, err)
		assert.NotContains(t, log, "differ")
		was, err := os.ReadFile(filepath.Join(earlier, "index.png"))
		require.NoError(t, err)
		now, err := os.ReadFile(filepath.Join(out, "index.png"))
		require.NoError(t, err)
		assert.Equal(t, was, now, "the pinned browser encodes the same page to the same bytes")
	})
	t.Run("changed", func(t *testing.T) {
		out := t.TempDir()

		log, err := shot(t, comparedPage("#000"), out, earlier, "/", "/c")

		require.ErrorIs(t, err, ErrChanged)
		diff := filepath.Join(out, "index.diff.png")
		assert.Contains(t, log, "/: 200 pixels differ, in 20×10 at 40,50: "+diff+"\n")
		assert.Contains(t, log, "/c: new\n")
		assert.Equal(t, image.Rect(0, 0, 200, 100), decodePNG(t, diff).Bounds())
		assert.FileExists(t, filepath.Join(out, "index.png"), "the new shot, written too")
	})
	t.Run("another size", func(t *testing.T) {
		out := t.TempDir()
		stale := filepath.Join(out, "index.diff.png")
		require.NoError(t, os.WriteFile(stale, []byte("from an earlier run"), 0o644))

		log, err := shot(t, `<!doctype html><html><head><!-- importmap --><style>body { margin: 0; height: 300px; }</style></head></html>`, out, earlier, "/")

		require.ErrorIs(t, err, ErrChanged)
		assert.Contains(t, log, "/: 200×300, was 200×100\n")
		assert.NoFileExists(t, stale, "a diff an earlier run left, removed")
	})
}

// TestShot_CompareUnstable tells a route whose two shots in a row differ.
func TestShot_CompareUnstable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; }</style></head>
<body><script>document.body.style.background = "#" + Math.floor(Math.random() * 0xffffff).toString(16).padStart(6, "0");</script></body></html>`})
	o := ShotOptions{Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Width: 200, Height: 100, Scale: 1, Browser: b, Log: io.Discard}
	o.Out = t.TempDir()
	require.NoError(t, Shot(ctx, o))
	var log bytes.Buffer
	o.Compare, o.Out, o.Log = o.Out, t.TempDir(), &log

	err := Shot(ctx, o)

	require.ErrorIs(t, err, ErrChanged)
	assert.Contains(t, log.String(), "/: unstable: two shots in a row differ: 20000 pixels differ")
	assert.NoFileExists(t, filepath.Join(o.Out, "index.diff.png"))
}

// TestShot_CompareScreens compares each screen, and tells those added.
func TestShot_CompareScreens(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	page := func(height string) string {
		return `<!doctype html><html><head><!-- importmap --><style>html, body { margin: 0; background: #fff; }</style></head>
<body><div style="height: ` + height + `"></div></body></html>`
	}
	shot := func(page, out, compare string) (string, error) {
		app := apptest.App(t, map[string]string{"dist/index.html": page})
		var log bytes.Buffer
		err := Shot(ctx, ShotOptions{
			Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: out, Compare: compare,
			Width: 200, Height: 100, Scale: 1, Screens: true, Browser: b, Log: &log,
		})
		return log.String(), err
	}
	earlier := t.TempDir()
	_, err := shot(page("200px"), earlier, "")
	require.NoError(t, err)

	log, err := shot(page("300px"), t.TempDir(), earlier)

	require.ErrorIs(t, err, ErrChanged)
	assert.Contains(t, log, "/, screen 3: new\n")
	assert.NotContains(t, log, "screen 1")
}

// TestShot_CompareScreensShorter compares a page that got shorter with
// its shots in the same directory: the screen gone is told once, not on
// each run after.
func TestShot_CompareScreensShorter(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	out := t.TempDir()
	shot := func(height, compare string) (string, error) {
		app := apptest.App(t, map[string]string{"dist/index.html": `<!doctype html><html><head><!-- importmap -->
<style>html, body { margin: 0; background: #fff; }</style></head><body><div style="height: ` + height + `"></div></body></html>`})
		var log bytes.Buffer
		err := Shot(ctx, ShotOptions{
			Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: out, Compare: compare,
			Width: 200, Height: 100, Scale: 1, Screens: true, Browser: b, Log: &log,
		})
		return log.String(), err
	}
	_, err := shot("300px", "")
	require.NoError(t, err)
	log, err := shot("200px", out)
	require.ErrorIs(t, err, ErrChanged)
	require.Contains(t, log, "/, screen 3: gone\n")

	log, err = shot("200px", out)

	require.NoError(t, err)
	assert.NotContains(t, log, "gone")
	assert.NoFileExists(t, filepath.Join(out, "index.3.png"))
}

func TestShot_CompareNoDirectory(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "index.png")
	require.NoError(t, os.WriteFile(notDir, nil, 0o644))
	tests := map[string]struct {
		compare string
		wantErr string
	}{
		"not there":       {compare: filepath.Join(t.TempDir(), "shots"), wantErr: "-compare: "},
		"not a directory": {compare: notDir, wantErr: "is not a directory of earlier shots"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := Shot(t.Context(), ShotOptions{Built: t.TempDir(), Routes: []string{"/"}, Out: t.TempDir(), Compare: tt.compare})

			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}
