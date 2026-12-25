package prerender

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSite is an app's pages by path, each with its links, as a renderer
// would find them; a page it lacks fails to render. It records the pages
// rendered, which may be several at once.
type fakeSite struct {
	links map[string][]string

	mu       sync.Mutex
	rendered []string
}

func (f *fakeSite) render(_ context.Context, p string) (pageResult, error) {
	f.mu.Lock()
	f.rendered = append(f.rendered, p)
	f.mu.Unlock()
	links, ok := f.links[p]
	if !ok {
		return pageResult{}, errors.New("no such page")
	}
	return pageResult{rendered: rendered{Mounts: map[string]string{"root": p}}, links: links}, nil
}

func paths(results []crawled) []string {
	var out []string
	for _, c := range results {
		out = append(out, c.path)
	}
	slices.Sort(out)
	return out
}

func TestCrawl(t *testing.T) {
	dir := apptest.App(t, map[string]string{"logo.svg": "<svg/>", "notes.html": "<p>"})
	f := &fakeSite{links: map[string][]string{
		"/":          {testOrigin + "/about", testOrigin + "/about#team", "https://example.com/", testOrigin + "/logo.svg", testOrigin + "/notes.html", "mailto:a@example.com"},
		"/about":     {testOrigin + "/", testOrigin + "/team/", testOrigin + "/broken"},
		"/team/":     {testOrigin + "/team/ann"},
		"/team/ann":  nil,
		"/404":       nil,
		"/unlinked":  nil,
		"/elsewhere": nil,
	}}

	results, warnings := crawl(t.Context(), []string{"/", "/404"}, 10, f.render, testOrigin, os.DirFS(dir), dir)

	assert.Equal(t, []string{"/", "/404", "/about", "/broken", "/team/", "/team/ann"}, paths(results), "the links, followed: not other origins, files, nor what no link reaches")
	assert.Empty(t, warnings)
	assert.Len(t, f.rendered, 6, "each page once")
	for _, c := range results {
		if c.path == "/broken" {
			assert.EqualError(t, c.err, "no such page")
		} else {
			assert.NoError(t, c.err, c.path)
		}
	}
}

// TestCrawl_OneFile links to a page by several paths of one file: the result
// is that of the path that overrides the others, whatever was found first, with
// only the pages its links lead to.
func TestCrawl_OneFile(t *testing.T) {
	tests := map[string]struct {
		seeds  []string
		links  map[string][]string
		want   []string
		failed []string
	}{
		"without the slash first": {
			links: map[string][]string{"/": {"/en", "/a"}, "/a": {"/en/"}, "/en": {"/b"}, "/en/": {"/en/b"}, "/b": nil, "/en/b": nil},
			want:  []string{"/", "/a", "/b", "/en"},
		},
		"with the slash first": {
			links: map[string][]string{"/": {"/en/", "/a"}, "/a": {"/en"}, "/en": {"/b"}, "/en/": {"/en/b"}, "/b": nil, "/en/b": nil},
			want:  []string{"/", "/a", "/b", "/en"},
		},
		"linked only from the other": {
			links: map[string][]string{"/": {"/en/"}, "/en/": {"/en"}, "/en": nil},
			want:  []string{"/", "/en"},
		},
		"the slash alone": {
			links: map[string][]string{"/": {"/en/"}, "/en/": nil},
			want:  []string{"/", "/en/"},
		},
		"fails with the slash": {
			links: map[string][]string{"/": {"/en", "/en/"}, "/en": nil},
			want:  []string{"/", "/en"},
		},
		"fails without the slash": {
			links:  map[string][]string{"/": {"/en", "/en/"}, "/en/": {"/b"}, "/b": nil},
			want:   []string{"/", "/en"},
			failed: []string{"/en"},
		},
		"listed unescaped": {
			seeds: []string{"/会社"},
			links: map[string][]string{"/": {"/%E4%BC%9A%E7%A4%BE/", "/%E4%BC%9A%E7%A4%BE"}, "/会社": nil, "/%E4%BC%9A%E7%A4%BE": nil, "/%E4%BC%9A%E7%A4%BE/": nil},
			want:  []string{"/", "/会社"},
		},
		"cannot be a file": {
			links: map[string][]string{"/": {"/a:b", "/a:b/"}, "/a:b": nil, "/a:b/": nil},
			want:  []string{"/", "/a:b"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := &fakeSite{links: map[string][]string{}}
			for p, links := range tt.links {
				f.links[p] = nil
				for _, link := range links {
					f.links[p] = append(f.links[p], testOrigin+link)
				}
			}

			results, warnings := crawl(t.Context(), append([]string{"/"}, tt.seeds...), 10, f.render, testOrigin, fstest.MapFS{}, t.TempDir())

			assert.Equal(t, tt.want, paths(results))
			assert.Empty(t, warnings)
			var failed []string
			for _, c := range results {
				if c.err != nil {
					failed = append(failed, c.path)
				}
			}
			assert.Equal(t, tt.failed, failed)
		})
	}
}

// TestCrawl_MaxOneFile counts a page once, however many paths lead to it.
func TestCrawl_MaxOneFile(t *testing.T) {
	f := &fakeSite{links: map[string][]string{
		"/":  {testOrigin + "/a", testOrigin + "/a/", testOrigin + "/b", testOrigin + "/b/"},
		"/a": nil, "/a/": nil, "/b": nil, "/b/": nil,
	}}

	results, warnings := crawl(t.Context(), []string{"/"}, 3, f.render, testOrigin, fstest.MapFS{}, t.TempDir())

	assert.Equal(t, []string{"/", "/a", "/b"}, paths(results))
	assert.Empty(t, warnings)
}

func TestCrawl_Max(t *testing.T) {
	f := &fakeSite{links: map[string][]string{
		"/":  {testOrigin + "/a", testOrigin + "/b", testOrigin + "/c"},
		"/a": nil, "/b": nil, "/c": nil,
	}}

	results, warnings := crawl(t.Context(), []string{"/"}, 3, f.render, testOrigin, fstest.MapFS{}, t.TempDir())

	assert.Len(t, results, 3)
	assert.Equal(t, []string{"prerender: the app has more than 3 pages; the first 3 found were rendered. If yours has no page /a, a relative link, as about/, leads there: write it from the root, as /about/"}, warnings)
}

// TestCrawl_MaxCanceled renders nothing once the build is canceled, with
// more pages asked for than the limit, and names no page past it.
func TestCrawl_MaxCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &fakeSite{links: map[string][]string{"/": nil, "/a": nil, "/b": nil}}

	results, warnings := crawl(ctx, []string{"/", "/a", "/b"}, 2, f.render, testOrigin, fstest.MapFS{}, t.TempDir())

	assert.Empty(t, results)
	assert.Empty(t, warnings)
}

// TestCrawl_MaxRelativeLink stops at the limit where a relative link of every
// page leads from /about/ to /about/about/ and on, and names such a page.
func TestCrawl_MaxRelativeLink(t *testing.T) {
	links := map[string][]string{}
	for p := "/"; len(p) < 200; p += "about/" {
		links[p] = []string{testOrigin + p + "about/"}
	}
	f := &fakeSite{links: links}

	results, warnings := crawl(t.Context(), []string{"/"}, 20, f.render, testOrigin, fstest.MapFS{}, t.TempDir())

	assert.Len(t, results, 20)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "If yours has no page /"+strings.Repeat("about/", 9)+"about…, a relative link")
}

func TestCrawl_SlowPage(t *testing.T) {
	if runtime.NumCPU() < 2 {
		t.Skip("one page at a time: nothing can pass a slow one")
	}
	synctest.Test(t, func(t *testing.T) {
		links := map[string][]string{
			"/":  {testOrigin + "/slow", testOrigin + "/a"},
			"/a": {testOrigin + "/b"},
		}
		var mu sync.Mutex
		var events []string
		note := func(e string) {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, e)
		}
		render := func(_ context.Context, p string) (pageResult, error) {
			note("start " + p)
			if p == "/slow" {
				time.Sleep(10 * time.Second)
				note("end /slow")
			}
			return pageResult{rendered: rendered{Mounts: map[string]string{"root": p}}, links: links[p]}, nil
		}

		results, warnings := crawl(t.Context(), []string{"/"}, 10, render, testOrigin, fstest.MapFS{}, t.TempDir())

		assert.Equal(t, []string{"/", "/a", "/b", "/slow"}, paths(results))
		assert.Empty(t, warnings)
		assert.Less(t, slices.Index(events, "start /b"), slices.Index(events, "end /slow"), "a link found while a slow page renders is followed at once: %v", events)
	})
}

func TestCrawl_Canceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &fakeSite{links: map[string][]string{"/": nil}}

	results, _ := crawl(ctx, []string{"/"}, 10, f.render, testOrigin, fstest.MapFS{}, t.TempDir())

	assert.Empty(t, results)
}

func TestSite(t *testing.T) {
	dir := apptest.App(t, map[string]string{
		"index.html":           "built",
		"src/main.1a2b3c4d.js": "console.log(1)",
		"src/style.css":        "a{}",
	})
	shell := `<script type="module" src="./src/main.1a2b3c4d.js"></script>`
	srv := httptest.NewServer(site{dir: dir, shell: shell})
	defer srv.Close()
	tests := map[string]struct {
		path        string
		document    bool
		status      int
		body        string
		contentType string
	}{
		"the root":              {path: "/", document: true, status: 200, body: shell, contentType: "text/html; charset=utf-8"},
		"index.html":            {path: "/index.html", document: true, status: 200, body: shell},
		"a page":                {path: "/about", document: true, status: 200, body: `<script type="module" src="../src/main.1a2b3c4d.js"></script>`},
		"a page, with a slash":  {path: "/about/", document: true, status: 200, body: `<script type="module" src="../src/main.1a2b3c4d.js"></script>`},
		"a nested page":         {path: "/docs/start", document: true, status: 200, body: `<script type="module" src="../../src/main.1a2b3c4d.js"></script>`},
		"a script":              {path: "/src/main.1a2b3c4d.js", status: 200, body: "console.log(1)", contentType: "text/javascript; charset=utf-8"},
		"a style sheet":         {path: "/src/style.css", status: 200, body: "a{}", contentType: "text/css; charset=utf-8"},
		"a missing file":        {path: "/data.json", status: 404},
		"a page, not as a page": {path: "/about", status: 404},
		"a directory":           {path: "/src", status: 404},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+tt.path, nil)
			require.NoError(t, err)
			if tt.document {
				req.Header.Set("Sec-Fetch-Dest", "document")
			}

			res, err := http.DefaultClient.Do(req)

			require.NoError(t, err)
			defer func() { assert.NoError(t, res.Body.Close()) }()
			assert.Equal(t, tt.status, res.StatusCode)
			if tt.body != "" {
				body, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				assert.Equal(t, tt.body, string(body))
			}
			if tt.contentType != "" {
				assert.Equal(t, tt.contentType, res.Header.Get("Content-Type"))
			}
		})
	}
}

// TestSite_Holds holds what an app fetches from its own server that the build
// has no file for, and nothing else.
func TestSite_Holds(t *testing.T) {
	dir := apptest.App(t, map[string]string{
		"index.html":   "built",
		"posts.json":   "[]",
		"src/main.js":  "",
		"src/logo.svg": "",
	})
	s := site{dir: dir}
	tests := map[string]struct {
		kind, url, root string
		want            bool
	}{
		"a fetch, no file":            {kind: "Fetch", url: "http://127.0.0.1:1/api/me", want: true},
		"an XHR, no file":             {kind: "XHR", url: "http://127.0.0.1:1/api/me?x=1", want: true},
		"an event stream, no file":    {kind: "EventSource", url: "http://127.0.0.1:1/events", want: true},
		"a fetch of a page's path":    {kind: "Fetch", url: "http://127.0.0.1:1/about", want: true},
		"a fetch of a directory":      {kind: "Fetch", url: "http://127.0.0.1:1/src", want: true},
		"a fetch of a file":           {kind: "Fetch", url: "http://127.0.0.1:1/posts.json"},
		"a fetch of the page at /":    {kind: "Fetch", url: "http://127.0.0.1:1/"},
		"a fetch of index.html":       {kind: "Fetch", url: "http://127.0.0.1:1/index.html"},
		"a script, no file":           {kind: "Script", url: "http://127.0.0.1:1/src/gone.js"},
		"an image, no file":           {kind: "Image", url: "http://127.0.0.1:1/gone.png"},
		"a document, no file":         {kind: "Document", url: "http://127.0.0.1:1/about"},
		"below the root, a file":      {kind: "Fetch", url: "http://127.0.0.1:1/app/posts.json", root: "/app"},
		"below the root, no file":     {kind: "Fetch", url: "http://127.0.0.1:1/app/api/me", root: "/app", want: true},
		"outside the root":            {kind: "Fetch", url: "http://127.0.0.1:1/posts.json", root: "/app", want: true},
		"a backslash out of the root": {kind: "Fetch", url: `http://127.0.0.1:1/..\\index.html`, want: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, s.holds(tt.kind, tt.url, tt.root))
		})
	}
}

func TestBelow(t *testing.T) {
	srv := httptest.NewServer(below("/app", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.Path) // not actionable: the test reads it
	})))
	defer srv.Close()
	tests := map[string]struct {
		path   string
		status int
		body   string
	}{
		"the app's root":        {path: "/app/", status: 200, body: "/"},
		"the app's root, no /":  {path: "/app", status: 200, body: "/"},
		"a file":                {path: "/app/src/main.js", status: 200, body: "/src/main.js"},
		"out of the path":       {path: "/src/main.js", status: 404},
		"a path that starts so": {path: "/application", status: 404},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+tt.path, nil)
			require.NoError(t, err)

			res, err := http.DefaultClient.Do(req)

			require.NoError(t, err)
			defer func() { assert.NoError(t, res.Body.Close()) }()
			assert.Equal(t, tt.status, res.StatusCode)
			if tt.body != "" {
				body, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				assert.Equal(t, tt.body, string(body))
			}
		})
	}
}

// TestRun_NoBrowser warns when there is no browser to render in, and leaves
// the pages as they were built.
func TestRun_NoBrowser(t *testing.T) {
	nowhere, err := url.Parse("ws://127.0.0.1:1/devtools/browser/1")
	require.NoError(t, err)
	dir := apptest.App(t, map[string]string{"index.html": testPage})

	rep, err := Run(t.Context(), Options{OutDir: dir, Browser: browser.Options{Endpoint: nowhere}})

	require.NoError(t, err)
	require.Len(t, rep.Warnings, 1)
	assert.Contains(t, rep.Warnings[0], "prerender: no browser to render the pages in, so they are written as they were built: ")
	assert.Zero(t, rep.Rendered)
	page, err := os.ReadFile(filepath.Join(dir, "index.html"))
	require.NoError(t, err)
	assert.Equal(t, testPage, string(page))
	shell, err := os.ReadFile(filepath.Join(dir, "200.html"))
	require.NoError(t, err)
	assert.Equal(t, testPage, string(shell), "the host may be set to answer with it")
}

func TestRun_Canceled(t *testing.T) {
	dir := apptest.App(t, map[string]string{"index.html": testPage})
	nowhere, err := url.Parse("ws://127.0.0.1:1/devtools/browser/1")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	rep, err := Run(ctx, Options{OutDir: dir, Browser: browser.Options{Endpoint: nowhere}})

	assert.EqualError(t, err, context.Canceled.Error(), "not that there is no browser")
	assert.Empty(t, rep.Warnings)
}

// TestRun_NoMount leaves an index.html with nowhere to render alone, as of a
// site with no app, and starts no browser.
func TestRun_NoMount(t *testing.T) {
	page := `<html><body><div id="root">Loading</div></body></html>`
	dir := apptest.App(t, map[string]string{"index.html": page})

	rep, err := Run(t.Context(), Options{OutDir: dir})

	require.NoError(t, err)
	assert.Empty(t, rep.Warnings)
	assert.NoFileExists(t, filepath.Join(dir, "200.html"))
}

// TestRun_OwnFile keeps a file of the app's where the shell would be written.
func TestRun_OwnFile(t *testing.T) {
	dir := apptest.App(t, map[string]string{"index.html": testPage, "200.html": "its own"})
	nowhere, err := url.Parse("ws://127.0.0.1:1/devtools/browser/1")
	require.NoError(t, err)

	_, err = Run(t.Context(), Options{App: os.DirFS(dir), OutDir: dir, Browser: browser.Options{Endpoint: nowhere}})

	require.NoError(t, err)
	shell, err := os.ReadFile(filepath.Join(dir, "200.html"))
	require.NoError(t, err)
	assert.Equal(t, "its own", string(shell))
}

// TestRun_Logged warns once of what several pages give console.error, and
// writes them.
func TestRun_Logged(t *testing.T) {
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	const main = `console.error("%s is read\nat length", "a value");
if (location.pathname === "/about") console.error(new Error("handled"));
console.warn("old");
document.getElementById("root").innerHTML = '<a href="/about">About</a>';
`
	dir := apptest.App(t, map[string]string{"index.html": testPage, "src/main.1a2b3c4d.js": main})

	rep, err := Run(t.Context(), Options{App: fstest.MapFS{}, OutDir: dir, Base: "/", Browser: browser.Options{CacheDir: browsertest.Cache(t)}})

	require.NoError(t, err)
	assert.Equal(t, 2, rep.Rendered)
	assert.Equal(t, []string{
		"prerender: / (and 1 more): the page logged an error: a value is read",
		"prerender: /about: the page logged an error: Error: handled",
	}, rep.Warnings)
}

// TestRun_Address renders two pages in a browser with a share link of each and
// a mention of another local address, and warns once.
func TestRun_Address(t *testing.T) {
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	const main = `const share = document.createElement("a");
share.href = "https://x.com/intent/post?" + new URLSearchParams({ text: document.title, url: location.href });
share.textContent = "Share";
const note = document.createElement("p");
note.textContent = "udone dev serves http://127.0.0.1:5199/";
document.getElementById("root").append(share, note);
`
	dir := apptest.App(t, map[string]string{"index.html": testPage, "src/main.1a2b3c4d.js": main})

	rep, err := Run(t.Context(), Options{App: fstest.MapFS{}, OutDir: dir, Base: "/", Browser: browser.Options{CacheDir: browsertest.Cache(t)}})

	require.NoError(t, err)
	assert.Equal(t, 2, rep.Rendered)
	require.Len(t, rep.Warnings, 1)
	assert.Regexp(t, `^prerender: / \(and 1 more\): has the address the page was rendered at, in .*url=http%3A%2F%2F127\.0\.0\.1%3A\d+%2F">Share</a>.*: write your site's there`, rep.Warnings[0])
	about, err := os.ReadFile(filepath.Join(dir, "about", "index.html"))
	require.NoError(t, err)
	assert.Regexp(t, `url=http%3A%2F%2F127\.0\.0\.1%3A\d+%2Fabout">Share</a>`, string(about), "the content is still written")
}

// TestRun_AssetURL renders two pages in a browser that put an imported file's
// URL, which is absolute, in an icon link and an image, and writes the site's
// URL in their place, as the build writes it for the base.
func TestRun_AssetURL(t *testing.T) {
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	const main = `const logo = new URL("./logo.svg", import.meta.url).href;
const link = document.createElement("link");
link.rel = "icon";
link.href = logo;
document.head.append(link);
const img = document.createElement("img");
img.src = logo;
document.getElementById("root").append(img);
`
	tests := map[string]struct {
		base  string
		home  string
		about string
	}{
		"from the root":        {base: "/", home: "/src/logo.svg", about: "/src/logo.svg"},
		"relative to the page": {base: "./", home: "./src/logo.svg", about: "../src/logo.svg"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := apptest.App(t, map[string]string{"index.html": testPage, "src/main.1a2b3c4d.js": main, "src/logo.svg": "<svg></svg>"})

			rep, err := Run(t.Context(), Options{App: fstest.MapFS{}, OutDir: dir, Base: tt.base, Browser: browser.Options{CacheDir: browsertest.Cache(t)}})

			require.NoError(t, err)
			assert.Equal(t, 2, rep.Rendered)
			assert.Empty(t, rep.Warnings)
			for file, want := range map[string]string{"index.html": tt.home, "about/index.html": tt.about} {
				page, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
				require.NoError(t, err)
				assert.Contains(t, string(page), `<link data-udone-prerendered rel="icon" href="`+want+`">`, file)
				assert.Contains(t, string(page), `<img src="`+want+`">`, file)
				assert.NotContains(t, string(page), "127.0.0.1", file)
			}
		})
	}
}

// testAt is the URL the app is served at to render, in the tests of write.
const testAt = "http://127.0.0.1:5199"

// TestRun_Preloads renders a page whose content a chunk the page's file
// imports draws, with a package of its own, and preloads both from the page.
func TestRun_Preloads(t *testing.T) {
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	const page = `<!doctype html>
<html>
  <head>
    <script type="importmap">{"imports":{"@udone/chunk/src/main.js":"/src/main.1a2b3c4d.js","@udone/chunk/src/about.js":"/src/about.5e6f7a8b.js","greet":"/udone/npm/1a2b3c4d/greet.js"},"integrity":{}}</script>
  </head>
  <body>
    <div id="root"></div>
    <script type="module" src="/src/main.1a2b3c4d.js"></script>
  </body>
</html>`
	dir := apptest.App(t, map[string]string{
		"index.html":                  page,
		"src/main.1a2b3c4d.js":        `const { about } = await import("@udone/chunk/src/about.js"); about();`,
		"src/about.5e6f7a8b.js":       `import { greet } from "greet"; export function about() { document.getElementById("root").textContent = greet(); }`,
		"udone/npm/1a2b3c4d/greet.js": `export const greet = () => "hello";`,
	})

	rep, err := Run(t.Context(), Options{App: fstest.MapFS{}, OutDir: dir, Base: "/", Browser: browser.Options{CacheDir: browsertest.Cache(t)}})

	require.NoError(t, err)
	assert.Equal(t, 1, rep.Rendered)
	home, err := os.ReadFile(filepath.Join(dir, "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(home), `<div id="root" data-udone-prerendered>hello</div>`)
	assert.Contains(t, string(home), `<link rel="modulepreload" href="/src/about.5e6f7a8b.js"><link rel="modulepreload" href="/udone/npm/1a2b3c4d/greet.js"></head>`)
	assert.NotContains(t, string(home), `<link rel="modulepreload" href="/src/main.1a2b3c4d.js">`, "the page's own script")
}

func TestWrite(t *testing.T) {
	tests := map[string]struct {
		inPlace  bool
		takeOver bool
	}{
		"in place, as React": {inPlace: true},
		"adding, as Solid":   {takeOver: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := apptest.App(t, map[string]string{"index.html": testPage})
			s, err := newShell(testPage)
			require.NoError(t, err)
			results := []crawled{
				{path: "/", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>home</p>"}}}},
				{path: "/docs/start", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>start</p>"}}}},
				{path: "/broken", err: errors.New("the browser crashed")},
			}
			var rep Report

			require.NoError(t, write(Options{OutDir: dir, RendersInPlace: tt.inPlace}, s, results, testAt, &rep))

			assert.Equal(t, 2, rep.Rendered)
			assert.Equal(t, []string{"prerender: /broken was not rendered, so it is written as it was built: the browser crashed"}, rep.Warnings)
			home, err := os.ReadFile(filepath.Join(dir, "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(home), "<p>home</p>")
			start, err := os.ReadFile(filepath.Join(dir, "docs", "start", "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(start), "<p>start</p>")
			broken, err := os.ReadFile(filepath.Join(dir, "broken", "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(broken), `<div id="root"></div>`)
			assert.Contains(t, string(broken), `src="../src/main.1a2b3c4d.js"`)
			scripts, err := filepath.Glob(filepath.Join(dir, "udone", "prerender.*.js"))
			require.NoError(t, err)
			if tt.takeOver {
				assert.Len(t, scripts, 1)
				assert.Contains(t, string(home), `data-udone-prerendered`)
			} else {
				assert.Empty(t, scripts)
				assert.NotContains(t, string(home), `data-udone-prerendered`)
			}
		})
	}
}

// The script that takes over is named from the root of the host, as the
// build's URLs are, unless they are relative: a host may answer a page that
// was not prerendered with the one at the root.
func TestWrite_TakeOverBase(t *testing.T) {
	tests := map[string]struct{ base, home, nested string }{
		"the root": {base: "/", home: `src="/udone/prerender.`, nested: `src="/udone/prerender.`},
		"a path":   {base: "/app/", home: `src="/app/udone/prerender.`, nested: `src="/app/udone/prerender.`},
		"relative": {base: "./", home: `src="./udone/prerender.`, nested: `src="../../udone/prerender.`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := apptest.App(t, map[string]string{"index.html": testPage})
			s, err := newShell(testPage)
			require.NoError(t, err)
			results := []crawled{
				{path: "/", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>home</p>"}}}},
				{path: "/docs/start", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>start</p>"}}}},
			}
			var rep Report

			require.NoError(t, write(Options{OutDir: dir, Base: tt.base}, s, results, testAt, &rep))

			home, err := os.ReadFile(filepath.Join(dir, "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(home), tt.home)
			start, err := os.ReadFile(filepath.Join(dir, "docs", "start", "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(start), tt.nested)
		})
	}
}

// TestWrite_AsFarAsItGot writes each page as far as it rendered: one that
// threw or was still busy as it was then, with a warning, and one that shows
// nothing as it was built, without one.
func TestWrite_AsFarAsItGot(t *testing.T) {
	dir := apptest.App(t, map[string]string{"index.html": testPage})
	s, err := newShell(testPage)
	require.NoError(t, err)
	results := []crawled{
		{path: "/", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>home</p>"}}}},
		{path: "/broken", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>half</p>"}}, threw: "Error: x\n    at main.js:1"}},
		{path: "/empty", result: pageResult{}},
		{path: "/empty-broken", result: pageResult{threw: "Error: y"}},
		{path: "/slow", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>so far</p>"}}, late: "its DOM to stop changing"}},
	}
	var rep Report

	require.NoError(t, write(Options{OutDir: dir}, s, results, testAt, &rep))

	assert.Equal(t, 3, rep.Rendered)
	assert.Equal(t, []string{
		"prerender: /broken threw, so it is written as far as it got: Error: x",
		"prerender: /empty-broken threw, so it is written as far as it got: Error: y",
		"prerender: /slow was still busy after 15s, so it is written as it was then; it waited for its DOM to stop changing",
	}, rep.Warnings)
	for file, want := range map[string]string{
		"broken/index.html":       "<p>half</p>",
		"empty/index.html":        `<div id="root"></div>`,
		"empty-broken/index.html": `<div id="root"></div>`,
		"slow/index.html":         "<p>so far</p>",
	} {
		page, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
		require.NoError(t, err)
		assert.Contains(t, string(page), want, file)
	}
}

// TestWrite_RootNotRendered keeps index.html as it was built when the page at
// / shows nothing.
func TestWrite_RootNotRendered(t *testing.T) {
	dir := apptest.App(t, map[string]string{"index.html": testPage})
	s, err := newShell(testPage)
	require.NoError(t, err)
	var rep Report

	require.NoError(t, write(Options{OutDir: dir}, s, []crawled{{path: "/", result: pageResult{late: "requests to end"}}}, testAt, &rep))

	page, err := os.ReadFile(filepath.Join(dir, "index.html"))
	require.NoError(t, err)
	assert.Equal(t, testPage, string(page), "as it was built")
	assert.NoDirExists(t, filepath.Join(dir, "udone"))
}

// TestRun_SVGLink renders a page in a browser whose link is an SVG <a>, whose
// href is not a string, and follows it.
func TestRun_SVGLink(t *testing.T) {
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	const main = `document.getElementById("root").innerHTML = '<svg><a href="/drawing"><text>x</text></a></svg>';`
	dir := apptest.App(t, map[string]string{"index.html": testPage, "src/main.1a2b3c4d.js": main})

	rep, err := Run(t.Context(), Options{App: fstest.MapFS{}, OutDir: dir, Base: "/", Browser: browser.Options{CacheDir: browsertest.Cache(t)}})

	require.NoError(t, err)
	assert.Equal(t, 3, rep.Rendered, "/, /about of index.html and /drawing")
	assert.Empty(t, rep.Warnings)
	assert.FileExists(t, filepath.Join(dir, "drawing", "index.html"))
}

// TestSite_Backslash answers no path with a backslash, which Windows takes for
// a separator, so that ..\ cannot reach out of the output.
func TestSite_Backslash(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0o644))
	dir := filepath.Join(root, "app", "dist")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	srv := httptest.NewServer(site{dir: dir, shell: testPage})
	defer srv.Close()
	for name, document := range map[string]bool{"a file": false, "a page": true} {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+`/..%5c..%5csecret.txt`, nil)
			require.NoError(t, err)
			if document {
				req.Header.Set("Sec-Fetch-Dest", "document")
			}

			res, err := http.DefaultClient.Do(req)

			require.NoError(t, err)
			defer func() { assert.NoError(t, res.Body.Close()) }()
			assert.Equal(t, http.StatusNotFound, res.StatusCode)
		})
	}
}

// TestWrite_FailsMidway writes the script that takes over before the pages, so
// that a page written before one that fails does not load a missing file.
func TestWrite_FailsMidway(t *testing.T) {
	dir := apptest.App(t, map[string]string{"index.html": testPage})
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "docs", "start", "index.html"), 0o755)) // no file can be written there
	s, err := newShell(testPage)
	require.NoError(t, err)
	results := []crawled{
		{path: "/", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>home</p>"}}}},
		{path: "/docs/start", result: pageResult{rendered: rendered{Mounts: map[string]string{"root": "<p>start</p>"}}}},
	}
	var rep Report

	err = write(Options{OutDir: dir}, s, results, testAt, &rep)

	require.Error(t, err)
	home, err := os.ReadFile(filepath.Join(dir, "index.html"))
	require.NoError(t, err)
	require.Contains(t, string(home), "<p>home</p>")
	scripts, err := filepath.Glob(filepath.Join(dir, "udone", "prerender.*.js"))
	require.NoError(t, err)
	assert.Len(t, scripts, 1, "the page at / loads it")
}

// TestWrite_HeadAddedTo writes index.html's head elements as they were built
// where a script had added to them before the app ran, so that the indexes of
// those the app changed name others, and says so.
func TestWrite_HeadAddedTo(t *testing.T) {
	const page = `<html><head><meta name="description" content="built"></head><body><div id="root"></div></body></html>`
	dir := apptest.App(t, map[string]string{"index.html": page})
	s, err := newShell(page)
	require.NoError(t, err)
	results := []crawled{{path: "/about", result: pageResult{rendered: rendered{
		Mounts: map[string]string{"root": "<p>about</p>"}, Tags: 2, Changed: map[int]string{0: `<meta name="description" content="new">`},
	}}}}
	var rep Report

	require.NoError(t, write(Options{OutDir: dir, Base: "/"}, s, results, testAt, &rep))

	assert.Equal(t, []string{"prerender: /about: a script added to the head before the app ran, so the elements of index.html that the app changed are written as they were"}, rep.Warnings)
	about, err := os.ReadFile(filepath.Join(dir, "about", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(about), `content="built"`)
	assert.NotContains(t, string(about), `content="new"`)
}

// TestLeftOutWarnings warns once of a head element with the address the pages
// were rendered at, as a canonical link made from location.href, with the
// first page that had it, and leaves it out of each.
func TestLeftOutWarnings(t *testing.T) {
	page := func(p string, added ...string) crawled {
		return crawled{path: p, result: pageResult{rendered: rendered{Added: added}}}
	}
	canonical := func(p string) string { return `<link rel="canonical" href="` + testOrigin + p + `">` }
	results := []crawled{
		page("/", canonical("/")),
		page("/a", canonical("/a"), `<meta property="og:url" content="`+testOrigin+`/a">`),
		page("/b", canonical("/b"), `<link rel="icon" href="https://example.com/i.svg">`),
	}

	got := leftOutWarnings(results, localAddress("127.0.0.1:5000"))

	assert.Equal(t, []string{
		`prerender: / (and 2 more): left out <link rel="canonical" href="http://127.0.0.1:5000/">, which has the address the page was rendered at: write your site's there`,
		`prerender: /a: left out <meta property="og:url" content="http://127.0.0.1:5000/a">, which has the address the page was rendered at: write your site's there`,
	}, got)
	assert.Empty(t, results[0].result.rendered.Added)
	assert.Equal(t, []string{`<link rel="icon" href="https://example.com/i.svg">`}, results[2].result.rendered.Added)
}

// TestShell_UndoneElsewhere_Head loads the page at /, as write has it, at
// another path, as a host that answers any path with index.html does, and
// finds index.html's head as it was built: the elements the app changed and
// removed at / are put back, and those it added are gone.
func TestShell_UndoneElsewhere_Head(t *testing.T) {
	const shellPage = `<!doctype html><html lang="ja"><head><meta charset="utf-8"><title>Shop</title><meta name="description" content="built"><link rel="canonical" href="https://example.com/"><meta name="robots" content="noindex"></head><body><div id="root"></div></body></html>`
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	s, err := newShell(shellPage)
	require.NoError(t, err)
	r := rendered{
		Title: "Home", Mounts: map[string]string{"root": "<p>home</p>"}, Tags: 4,
		Changed: map[int]string{1: `<meta name="description" content="home">`, 3: ""},
		Added:   []string{`<meta property="og:title" content="Home">`},
	}
	page, err := s.undoneElsewhere(s.write(0, r, "/udone/prerender.js", nil), r.Changed, []string{"/"})
	require.NoError(t, err)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, err := io.WriteString(w, page)
		assert.NoError(t, err)
	}))
	defer host.Close()
	tests := map[string]struct {
		path string
		head []string
	}{
		"at /": {path: "/", head: []string{
			`<meta charset="utf-8">`, `<meta name="description" content="home">`, `<link rel="canonical" href="https://example.com/">`, `<meta data-udone-prerendered="" property="og:title" content="Home">`,
		}},
		"elsewhere": {path: "/users/42", head: []string{
			`<meta charset="utf-8">`, `<meta name="description" content="built">`, `<link rel="canonical" href="https://example.com/">`, `<meta name="robots" content="noindex">`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, err := b.Open(t.Context(), host.URL+tt.path, "", nil)
			require.NoError(t, err)
			defer func() { assert.NoError(t, p.Close()) }()
			var head []string
			require.Eventually(t, func() bool {
				return p.Eval(t.Context(), `document.readyState === "complete" ? [...document.head.querySelectorAll("meta, link")].map((el) => el.outerHTML) : null`, &head) == nil && head != nil
			}, 5*time.Second, 20*time.Millisecond)

			assert.Equal(t, tt.head, head)
		})
	}
}
