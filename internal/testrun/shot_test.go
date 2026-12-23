package testrun

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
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
		"a bad route":      {routes: []string{"a"}, out: "a.png", wantErr: "not a route of the app"},
		"no route":         {out: "shots", wantErr: "no route"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := shotFiles(tt.routes, tt.out)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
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
<script>throw new Error("the app broke")</script></head><body><img src="/missing.png"></body></html>`})
	var log bytes.Buffer

	err := Shot(ctx, ShotOptions{
		Built: filepath.Join(app, "dist"), Routes: []string{"/"}, Out: filepath.Join(t.TempDir(), "index.png"),
		Width: 200, Height: 100, Scale: 1, Browser: b, Log: &log,
	})

	require.NoError(t, err)
	assert.Contains(t, log.String(), "the page logged an error: ")
	assert.Contains(t, log.String(), "MIME type")
	assert.Contains(t, log.String(), "Error: the app broke")
	assert.Contains(t, log.String(), "/missing.png: Failed to load resource: the server responded with a status of 404")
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
