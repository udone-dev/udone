package dev

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testServe runs Serve on a free port for an app that imports "greet", with
// no cache. It returns the base URL, a way to stop it, and Serve's result.
func testServe(tb testing.TB, ctx context.Context) (string, context.CancelFunc, <-chan error) {
	tb.Helper()
	greet, _ := npmtest.Package(tb, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = () => "hi";`,
		"style.css":    `p { color: blue }`,
	})
	app := apptest.App(tb, map[string]string{
		"index.html": `<html><link rel="stylesheet" href="/src/a.css"><link rel="stylesheet" href="/src/card.module.css"><!-- importmap -->` +
			`<script type="module" src="/src/main.tsx"></script><script type="module" src="/src/styled.ts"></script></html>`,
		"src/styled.ts":            `import "greet/style.css";`,
		"src/main.tsx":             importsGreet,
		"src/a.css":                `p { color: red }`,
		"src/card.module.css":      `.title { color: green }`,
		"src/util.ts":              `export const double = (n: number): number => n * 2;`,
		"src/plain.js":             `export const plain = 1;`,
		"src/unused.css":           `p { color: blue }`,
		"README.md":                "# app",
		"robots.txt":               "User-agent: *\nSitemap: https://example.test/sitemap.xml\n",
		"sitemap.xml":              "<urlset/>",
		"404.html":                 `<link rel="stylesheet" href="/404.css">`,
		"404.css":                  "p { background: url(404.png) }",
		"404.png":                  "png",
		"src/icons/a.svg":          "<svg/>",
		".well-known/security.txt": "Contact: mailto:a@example.test",
		"src/util_test.ts":         `import { assertEquals } from "@std/assert";`,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(tb, err)
	ctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, Options{
			Compiler: wasmtest.Helper(tb), Production: wasmtest.Helper(tb).Production(), Fetcher: npmtest.Client(tb, ""), AppDir: app, LockID: "lock-1",
			Packages: []npm.Package{greet}, Declared: npm.Manifest{Dependencies: map[string]string{"greet": "^1.0.0"}},
			CDN: "https://cdn.test/npm/", Log: slog.New(slog.DiscardHandler),
		})
	}()
	return "http://" + ln.Addr().String(), stop, done
}

func testGet(tb testing.TB, ctx context.Context, url string) (int, string, string) {
	tb.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	require.NoError(tb, err)
	res, err := http.DefaultClient.Do(req)
	require.NoError(tb, err)
	defer func() { assert.NoError(tb, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(tb, err)
	return res.StatusCode, res.Header.Get("Content-Type"), string(body)
}

func TestLocalHost(t *testing.T) {
	tests := map[string]struct {
		host string
		want bool
	}{
		"localhost with a port":    {host: "localhost:5199", want: true},
		"localhost upper case":     {host: "LOCALHOST", want: true},
		"name under .localhost":    {host: "app.localhost:5199", want: true},
		"IPv4 loopback":            {host: "127.0.0.1:5199", want: true},
		"IPv4 on the LAN":          {host: "192.168.1.20:5199", want: true},
		"IPv6 loopback":            {host: "[::1]:5199", want: true},
		"DNS name":                 {host: "attacker.example:5199", want: false},
		"name ending in localhost": {host: "evillocalhost:5199", want: false},
		"empty":                    {host: "", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, localHost(tt.host))
		})
	}
}

func TestServe_RefusesOtherHosts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	base, stop, _ := testServe(t, ctx)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/src/main.tsx", nil)
	require.NoError(t, err)
	req.Host = "attacker.example" // as after DNS rebinding

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { assert.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusForbidden, res.StatusCode)
	assert.NotContains(t, string(body), "greet")
}

func TestServe(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	base, stop, done := testServe(t, ctx)
	defer stop()

	tests := map[string]struct {
		path       string
		wantStatus int
		wantType   string
		wantBody   string
	}{
		"page has the import map and the client": {
			path: "/", wantStatus: http.StatusOK, wantType: "text/html",
			wantBody: `"greet":"https://cdn.test/npm/greet@1.0.0/index.js"`,
		},
		"module is compiled with its hot context": {
			path: "/src/main.tsx", wantStatus: http.StatusOK, wantType: "text/javascript", wantBody: `from "greet"`,
		},
		"ts module": {
			path: "/src/util.ts", wantStatus: http.StatusOK, wantType: "text/javascript", wantBody: `double = (n) => n * 2`,
		},
		"import without its extension": {path: "/src/util", wantStatus: http.StatusNotFound, wantType: "text/plain", wantBody: "extension included"},
		"plain js as it is": {
			path: "/src/plain.js", wantStatus: http.StatusOK, wantType: "text/javascript", wantBody: `export const plain = 1;`,
		},
		"style sheet as it is": {
			path: "/src/a.css", wantStatus: http.StatusOK, wantType: "text/css", wantBody: `color: red`,
		},
		"module of a CSS module gives its classes": {
			path: "/src/card.module.css.js", wantStatus: http.StatusOK, wantType: "text/javascript", wantBody: `title: "card_`,
		},
		"module of a CSS module links its sheet": {
			path: "/src/card.module.css.js", wantStatus: http.StatusOK, wantType: "text/javascript", wantBody: `new URL("./card.module.css", import.meta.url)`,
		},
		"CSS module's sheet has its own class names": {
			path: "/src/card.module.css", wantStatus: http.StatusOK, wantType: "text/css", wantBody: `.card_`,
		},
		"missing CSS module": {path: "/src/nope.module.css", wantStatus: http.StatusNotFound},
		"missing module":     {path: "/src/nope.tsx", wantStatus: http.StatusNotFound},
		"test":               {path: "/src/util_test.ts", wantStatus: http.StatusNotFound, wantBody: "is a test: tests are not part of the app"},
		"client":             {path: "/@udone/client", wantStatus: http.StatusOK, wantType: "text/javascript"},
		"page sends a package's style sheet to its module": {
			path: "/", wantStatus: http.StatusOK, wantType: "text/html", wantBody: `"greet/style.css":"/@udone/css/greet/style.css.js"`,
		},
		"module of a package's style sheet links it": {
			path: "/@udone/css/greet/style.css.js", wantStatus: http.StatusOK, wantType: "text/javascript",
			wantBody: `new URL("https://cdn.test/npm/greet@1.0.0/style.css", import.meta.url)`,
		},
		"module of a style sheet the app does not import": {path: "/@udone/css/greet/other.css.js", wantStatus: http.StatusNotFound},
		"outside src": {path: "/package.json", wantStatus: http.StatusNotFound},
		"what the page does not refer to": {
			path: "/README.md", wantStatus: http.StatusNotFound, wantType: "text/plain", wantBody: "nothing the page loaded refers to it, so build leaves it out",
		},
		"a style sheet the page does not refer to": {
			path: "/src/unused.css", wantStatus: http.StatusNotFound, wantType: "text/plain", wantBody: "build leaves it out",
		},
		"a well-known file":               {path: "/robots.txt", wantStatus: http.StatusOK, wantBody: "User-agent"},
		"a file below .well-known":        {path: "/.well-known/security.txt", wantStatus: http.StatusOK, wantBody: "Contact:"},
		"a sitemap robots.txt names":      {path: "/sitemap.xml", wantStatus: http.StatusOK, wantBody: "<urlset/>"},
		"a style sheet 404.html links":    {path: "/404.css", wantStatus: http.StatusOK, wantBody: "404.png"},
		"an image that style sheet names": {path: "/404.png", wantStatus: http.StatusOK, wantBody: "png"},
		"route of the app is the page": {
			path: "/docs/commands", wantStatus: http.StatusOK, wantType: "text/html", wantBody: `"greet":`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			status, contentType, body := testGet(t, ctx, base+tt.path)

			assert.Equal(t, tt.wantStatus, status)
			assert.True(t, strings.HasPrefix(contentType, tt.wantType), contentType)
			assert.Contains(t, body, tt.wantBody)
		})
	}

	stop()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("Serve did not return")
	}
}

func TestServer_Page_Refresh(t *testing.T) {
	tests := map[string]struct {
		refresh bool
		want    bool
	}{
		"with the react-refresh plugin": {refresh: true, want: true},
		"without it":                    {refresh: false, want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := &server{
				app:     fstest.MapFS{"index.html": {Data: []byte(`<head><!-- importmap --></head>`)}},
				imports: &mapping{}, refresh: tt.refresh,
			}
			w := httptest.NewRecorder()

			s.page("/@udone/npm/")(w, httptest.NewRequest(http.MethodGet, "/", nil))

			body := w.Body.String()
			hook := strings.Index(body, "__REACT_DEVTOOLS_GLOBAL_HOOK__")
			if !tt.want {
				assert.Equal(t, -1, hook)
				return
			}
			// The hook must be in place before any module runs.
			assert.Less(t, hook, strings.Index(body, `<script type="module"`))
			assert.NotEqual(t, -1, hook)
		})
	}
}

func TestServe_StopsWithOpenHMRConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	base, stop, done := testServe(t, ctx)
	defer stop()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/@udone/ws", nil)
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }() // not actionable: the server has closed it

	stop()

	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("Serve waited for the HMR connection")
	}
}

// The type errors are printed when they change, as a block of the errors
// now, and so are the browsers that run the app, as a line; a failure to
// check is reported once until it changes. The steps run in order, each one
// check; synctest has no subtests.
func TestServer_Check(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out, logged strings.Builder
		s := &server{checks: make(chan struct{}, 1), log: slog.New(slog.NewTextHandler(&logged, nil))}
		steps := []struct {
			name     string
			found    Checked
			err      error
			printed  string // what this check adds to out
			warnings int    // of the failures so far
		}{
			{name: "none at the start: nothing to say"},
			{name: "one comes", found: Checked{Errors: []string{"a.ts:1:1: x"}}, printed: "type errors now: 1\n  a.ts:1:1: x\n"},
			{name: "the same again", found: Checked{Errors: []string{"a.ts:1:1: x"}}},
			{
				name: "another joins", found: Checked{Errors: []string{"a.ts:1:1: x", "b.ts:2:1: y"}},
				printed: "type errors now: 2\n  a.ts:1:1: x\n  b.ts:2:1: y\n",
			},
			{name: "a failure is a warning, and leaves the block", err: errors.New("boom"), warnings: 1},
			{name: "the same failure again", err: errors.New("boom"), warnings: 1},
			{name: "another failure", err: errors.New("bang"), warnings: 2},
			{name: "after a failure, the same errors are not printed again", found: Checked{Errors: []string{"a.ts:1:1: x", "b.ts:2:1: y"}}, warnings: 2},
			{name: "they go", printed: "type errors now: none\n", warnings: 2},
			{name: "the first failure, once more, is new again", err: errors.New("boom"), warnings: 3},
			{name: "the browsers come", found: Checked{Browsers: "Runs in Chrome 111"}, printed: "Runs in Chrome 111\n", warnings: 3},
			{name: "the same browsers again", found: Checked{Browsers: "Runs in Chrome 111"}, warnings: 3},
			{name: "the browsers unknown: what was printed stands", warnings: 3},
			{
				name: "an error and other browsers", found: Checked{Errors: []string{"a.ts:1:1: x"}, Browsers: "Runs in Chrome 123"},
				printed: "type errors now: 1\n  a.ts:1:1: x\nRuns in Chrome 123\n", warnings: 3,
			},
		}
		next := make(chan int, 1) // the step the next check answers
		check := func(context.Context) (Checked, error) {
			step := steps[<-next]
			return step.found, step.err
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			s.check(ctx, check, &out)
			close(done)
		}()

		want := ""
		for i, step := range steps {
			next <- i
			ask(s.checks)
			synctest.Wait()

			want += step.printed
			assert.Equal(t, want, out.String(), step.name)
			assert.Equal(t, step.warnings, strings.Count(logged.String(), "level=WARN"), step.name)
		}
		cancel()
		<-done
	})
}

// A check that ends because dev stops is no failure.
func TestServer_Check_Stopping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out, logged strings.Builder
		s := &server{checks: make(chan struct{}, 1), log: slog.New(slog.NewTextHandler(&logged, nil))}
		ctx, cancel := context.WithCancel(t.Context())
		check := func(ctx context.Context) (Checked, error) {
			<-ctx.Done()
			return Checked{}, ctx.Err()
		}
		done := make(chan struct{})
		go func() {
			s.check(ctx, check, &out)
			close(done)
		}()
		ask(s.checks)
		synctest.Wait() // the check is under way

		cancel()
		<-done

		assert.Empty(t, out.String())
		assert.Empty(t, logged.String())
	})
}

func TestTypeErrors(t *testing.T) {
	many := make([]string, maxTypeErrors+2)
	for i := range many {
		many[i] = fmt.Sprintf("a.ts:%d:1: x", i+1)
	}
	tests := map[string]struct {
		lines []string
		want  string
	}{
		"none": {want: "type errors now: none\n"},
		"as many as are printed": {
			lines: many[:maxTypeErrors],
			want:  "type errors now: 10\n  " + strings.Join(many[:maxTypeErrors], "\n  ") + "\n",
		},
		"some": {lines: []string{"a.ts:1:1: x", "b.ts:2:3: y"}, want: "type errors now: 2\n  a.ts:1:1: x\n  b.ts:2:3: y\n"},
		"more than are printed": {
			lines: many,
			want:  "type errors now: 12\n  " + strings.Join(many[:maxTypeErrors], "\n  ") + "\n  and 2 more; udone check lists them all\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, typeErrors(tt.lines))
		})
	}
}

// A link of index.html to a file the page will not have is a warning, once
// for as long as dev runs, however often the page loads.
func TestServer_WarnLinks(t *testing.T) {
	var logged strings.Builder
	s := &server{
		app: fstest.MapFS{"public/manifest.webmanifest": {Data: []byte(`{}`)}, "favicon.svg": {Data: []byte(`<svg/>`)}},
		log: slog.New(slog.NewTextHandler(&logged, nil)),
	}
	page := []byte(`<link rel="manifest" href="/manifest.webmanifest"><link rel="icon" href="/favicon.svg"><link rel="stylesheet" href="/styles.css">`)

	s.warnLinks(s.app, page)
	s.warnLinks(s.app, page)

	assert.Equal(t, 2, strings.Count(logged.String(), "level=WARN"), logged.String())
	assert.Equal(t, 1, strings.Count(logged.String(), "index.html links /manifest.webmanifest, which is at public/manifest.webmanifest"), logged.String())
	assert.Equal(t, 1, strings.Count(logged.String(), "index.html links /styles.css, which the app does not have"), logged.String())
	assert.Equal(t, 1, strings.Count(logged.String(), "move it to manifest.webmanifest, beside index.html; build stops for this"), logged.String())
	assert.Equal(t, 1, strings.Count(logged.String(), "build stops for this"), "only for what build stops for: "+logged.String())
}

// With the packages on disk, a strict CommonJS file is an ES module the
// browser may keep for good, at a URL of this run of dev; the process shim
// the plugin's packages read is development's.
func TestServe_CommonJSModule(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	old, _ := npmtest.Package(t, "old", "1.0.0", map[string]string{
		"package.json": `{"name":"old","version":"1.0.0","main":"index.js"}`,
		"index.js":     `"use strict"; exports.hello = () => "hi";`,
	})
	app := apptest.App(t, map[string]string{
		"index.html":   `<html><!-- importmap --><script type="module" src="/src/main.tsx"></script></html>`,
		"src/main.tsx": `import { hello } from "old"; document.title = hello();`,
	})
	declared := npm.Manifest{Dependencies: map[string]string{"old": "^1.0.0"}}
	declared.Udone.Plugins = []string{importmap.CommonJSPlugin}
	cacheDir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		_ = Serve(ctx, ln, Options{ // not actionable: the test ends it
			Compiler: wasmtest.Helper(t), Production: wasmtest.Helper(t).Production(), Fetcher: npmtest.Client(t, ""), AppDir: app, LockID: "lock-1",
			CacheDir: cacheDir, PkgDir: filepath.Join(cacheDir, "tree"),
			Packages: []npm.Package{old}, Declared: declared, CDN: "https://cdn.test/npm/", Log: slog.New(slog.DiscardHandler),
		})
	}()
	base := "http://" + ln.Addr().String()
	require.Eventually(t, func() bool {
		res, err := http.Get(base + "/")
		if err != nil {
			return false
		}
		_ = res.Body.Close() // not actionable: only the status counts
		return res.StatusCode == http.StatusOK
	}, time.Minute, 50*time.Millisecond)

	status, _, wrapper := testGet(t, ctx, base+"/@udone/cjs/old.js")
	require.Equal(t, http.StatusOK, status)
	url := regexp.MustCompile(`/@udone/esm/[^"]+`).FindString(wrapper)
	require.NotEmpty(t, url, wrapper)
	res, err := http.Get(base + url)
	require.NoError(t, err)
	defer func() { assert.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "public, max-age=31536000, immutable", res.Header.Get("Cache-Control"))
	assert.Contains(t, string(body), `exports.hello = () => "hi";`)
	assert.Contains(t, string(body), "export function r() {")

	status, _, shim := testGet(t, ctx, base+"/@udone/"+importmap.ProcessPath)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, importmap.ProcessShim("development"), shim, "dev's packages see a development NODE_ENV")
}

// aliasFS is an app on a file system that also takes other names for a file,
// as Windows takes ENV~1 for .env and any case for a name: it opens a name of
// aliases as the file it stands for, while listing only the real names.
type aliasFS struct {
	fstest.MapFS
	aliases map[string]string
}

func (a aliasFS) Open(name string) (fs.File, error) { return a.MapFS.Open(a.real(name)) }

func (a aliasFS) Stat(name string) (fs.FileInfo, error) { return a.MapFS.Stat(a.real(name)) }

func (a aliasFS) real(name string) string {
	if real, ok := a.aliases[name]; ok {
		return real
	}
	return name
}

func TestStaticFile(t *testing.T) {
	app := aliasFS{
		MapFS: fstest.MapFS{
			".env":                            {Data: []byte("SECRET=1")},
			".git/config":                     {Data: []byte("[core]")},
			"package.json":                    {Data: []byte("{}")},
			"favicon.svg":                     {Data: []byte("<svg/>")},
			"public/logo.png":                 {Data: []byte("png")},
			"dist/index.html":                 {Data: []byte("<html>")},
			"node_modules/greet/package.json": {Data: []byte("{}")},
		},
		aliases: map[string]string{"ENV~1": ".env", "GIT~1/config": ".git/config", "GIT~1": ".git", "Package.json": "package.json"},
	}
	tests := map[string]struct {
		rel  string
		want bool
	}{
		"file at the root":                    {rel: "favicon.svg", want: true},
		"file in a folder":                    {rel: "public/logo.png", want: true},
		"hidden file":                         {rel: ".env", want: false},
		"hidden file by its short name":       {rel: "ENV~1", want: false},
		"file in a hidden folder, short name": {rel: "GIT~1/config", want: false},
		"udone's own file":                    {rel: "package.json", want: false},
		"udone's own file in another case":    {rel: "Package.json", want: false},
		"file in dist":                        {rel: "dist/index.html", want: false},
		"file in node_modules":                {rel: "node_modules/greet/package.json", want: false},
		"folder":                              {rel: "public", want: false},
		"missing":                             {rel: "nope.svg", want: false},
		"root":                                {rel: ".", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, staticFile(app, tt.rel))
		})
	}
}
