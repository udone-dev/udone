package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// twoPages is the React counter of examples/react with a second page, which
// a link of the first leads to, as a router would show it, below the path the
// app is built for.
const twoPages = `import { StrictMode, useState } from "react";
import { createRoot } from "react-dom/client";

function Home() {
  const [count, setCount] = useState(0);
  return (
    <main>
      <h1>The home page</h1>
      <button type="button" onClick={() => setCount((c) => c + 1)}>count: {count}</button>
      <a href={import.meta.env.BASE_URL + "about"}>About</a>
    </main>
  );
}

function About() {
  document.title = "About us";
  return <main><h1>The about page</h1><a href={import.meta.env.BASE_URL}>Home</a></main>;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>{location.pathname.startsWith(import.meta.env.BASE_URL + "about") ? <About /> : <Home />}</StrictMode>,
);
`

// watchFrames notes, at each frame, whether #root is empty, and the errors,
// console errors and Content Security Policy violations of the page.
const watchFrames = `(() => {
  const w = { frames: 0, empty: 0, errors: [] };
  window.__watch = w;
  addEventListener("error", (e) => w.errors.push(String(e.message)));
  addEventListener("securitypolicyviolation", (e) => w.errors.push("policy: " + e.violatedDirective + " " + e.blockedURI));
  const error = console.error;
  console.error = (...args) => { w.errors.push(args.join(" ")); error(...args); };
  const frame = () => {
    const root = document.getElementById("root");
    if (root) { w.frames++; if (root.childNodes.length === 0) w.empty++; }
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(frame);
})()`

// TestBuild_Prerender builds a React app of two pages, the second reached by
// a link of the first, with prerendering on, and loads what it
// wrote as a static host serves it. It needs chrome-headless-shell and the
// packages, from udone's cache or fetched, and is skipped without them.
func TestBuild_Prerender(t *testing.T) {
	out := buildPrerendered(t, "react", twoPages)

	home, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(home), `<div id="root"><main><h1>The home page</h1><button type="button">count: 0</button><a href="/about">About</a></main></div>`)
	assert.Contains(t, string(home), `<script type="importmap">{"imports":{"react":"/udone/npm/`, "the import map is the build's")
	assert.NotContains(t, string(home), `<div id="root" data-udone-prerendered`, "React draws in place of what an element holds")
	about, err := os.ReadFile(filepath.Join(out, "about", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(about), `<h1>The about page</h1>`)
	assert.Contains(t, string(about), `<title>About us</title>`)
	assert.Contains(t, string(about), `"react":"/udone/npm/`, "its URLs are the build's, from the root")
	assert.NotContains(t, string(about), `"./udone/`)
	host := staticHost(t, out, "")
	assertTakesOver(t, host, "/", "#root > main")
	assertTakesOver(t, host, "/about/", "#root > main")
}

// TestBuild_Prerender_Base builds the app of TestBuild_Prerender for the
// path /app/ and for URLs relative to the page, and loads its pages there.
func TestBuild_Prerender_Base(t *testing.T) {
	t.Run("a path", func(t *testing.T) {
		out := buildPrerendered(t, "react", twoPages, "-base", "/app/")

		about, err := os.ReadFile(filepath.Join(out, "about", "index.html"))
		require.NoError(t, err, "the link to /app/about is followed, and written to about/")
		assert.Contains(t, string(about), `<h1>The about page</h1>`)
		assert.Contains(t, string(about), `"react":"/app/udone/npm/`)
		host := staticHost(t, out, "/app")
		assertTakesOver(t, host, "/app/", "#root > main")
		assertTakesOver(t, host, "/app/about/", "#root > main")
	})
	t.Run("relative", func(t *testing.T) {
		out := buildPrerendered(t, "solid", "", "-base", "./")

		home, err := os.ReadFile(filepath.Join(out, "index.html"))
		require.NoError(t, err)
		assert.Regexp(t, `"@solidjs/web":"\./udone/npm/`, string(home))
		assert.Regexp(t, `<script type="module" src="\./udone/prerender\.[0-9a-f]{8}\.js">`, string(home))
		assertTakesOver(t, staticHost(t, out, ""), "/", "#root > section")
	})
}

// TestBuild_Prerender_NotFound builds an app that links to /404, and loads
// the 404.html it wrote at a missing URL two segments deep, as a host answers
// one: its URLs must name the files from there too.
func TestBuild_Prerender_NotFound(t *testing.T) {
	const main = `import { createRoot } from "react-dom/client";

createRoot(document.getElementById("root")!).render(
  location.pathname === "/" ? <a href="/404">Lost</a> : <main><h1>No such page</h1></main>,
);
`
	t.Run("written", func(t *testing.T) {
		app := exampleApp(t, "react", main)
		require.NoError(t, buildApp(t, app))
		out := filepath.Join(app, "dist")

		page, err := os.ReadFile(filepath.Join(out, "404.html"))
		require.NoError(t, err)
		assert.Contains(t, string(page), `<h1>No such page</h1>`)
		assert.Contains(t, string(page), `"react":"/udone/npm/`)
		assert.NoDirExists(t, filepath.Join(out, "404"))
		files := http.FileServer(http.Dir(out))
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/no/such" {
				// Not its status, which the browser logs as an error.
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, err := w.Write(page)
				assert.NoError(t, err)
				return
			}
			if path.Ext(r.URL.Path) == ".js" {
				w.Header().Set("Content-Type", "text/javascript")
			}
			files.ServeHTTP(w, r)
		}))
		t.Cleanup(host.Close)
		assertTakesOver(t, host.URL, "/no/such", "#root > main")
	})
	t.Run("written again outside the app", func(t *testing.T) {
		app := exampleApp(t, "react", main)
		out := t.TempDir()
		require.NoError(t, buildApp(t, app, "-out", out))
		changed := strings.ReplaceAll(main, "No such page", "Nothing here")
		require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.tsx"), []byte(changed), 0o644))
		require.NoError(t, buildApp(t, app, "-out", out))

		page, err := os.ReadFile(filepath.Join(out, "404.html"))
		require.NoError(t, err)
		assert.Contains(t, string(page), `<h1>Nothing here</h1>`, "the page of the build before is not the app's own file")
	})
	t.Run("the app's own", func(t *testing.T) {
		app := exampleApp(t, "react", main)
		const own = "<!doctype html><title>Mine</title>"
		require.NoError(t, os.WriteFile(filepath.Join(app, "404.html"), []byte(own), 0o644))
		require.NoError(t, buildApp(t, app))

		page, err := os.ReadFile(filepath.Join(app, "dist", "404.html"))
		require.NoError(t, err)
		assert.Equal(t, own, string(page))
		assert.NoDirExists(t, filepath.Join(app, "dist", "404"))
	})
}

// watchText notes the texts #root shows, frame by frame, as a visitor sees
// them.
const watchText = `(() => {
  const seen = [];
  window.__seen = seen;
  const frame = () => {
    const root = document.getElementById("root");
    const text = root && getComputedStyle(root).visibility === "visible" ? root.textContent : "";
    if (text !== seen.at(-1)) seen.push(text);
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(frame);
})()`

// TestBuild_Prerender_Shell loads a page that build did not write from a host
// that answers it with the shell, 200.html: it must not show the page at /
// first.
func TestBuild_Prerender_Shell(t *testing.T) {
	out := buildPrerendered(t, "react", lateRoute)

	assert.Equal(t, []string{"", "User 123"}, seenAt(t, out, "200.html", "/users/123"))
}

// TestBuild_Prerender_Elsewhere loads such a page from a host that answers it
// with index.html, which has the page at / written into it: that must not show
// either.
func TestBuild_Prerender_Elsewhere(t *testing.T) {
	for _, example := range []string{"react", "solid"} {
		t.Run(example, func(t *testing.T) {
			main := lateRoute
			if example == "solid" {
				main = strings.NewReplacer(`{ createRoot } from "react-dom/client"`, `{ render } from "@solidjs/web"`,
					`createRoot(document.getElementById("root")!).render(`, `render(() =>`, `</h1>,`, `</h1>, document.getElementById("root")!`).Replace(lateRoute)
			}
			out := buildPrerendered(t, example, main)
			home, err := os.ReadFile(filepath.Join(out, "index.html"))
			require.NoError(t, err)
			require.Contains(t, string(home), "<h1>The home page</h1>")

			assert.Equal(t, []string{"", "User 123"}, seenAt(t, out, "index.html", "/users/123"))
			assertTakesOver(t, staticHost(t, out, ""), "/", "#root > h1")
		})
	}
}

// lateRoute is an app that shows its page late, as on a slow network.
const lateRoute = `import { createRoot } from "react-dom/client";

await new Promise((resolve) => setTimeout(resolve, 100));
createRoot(document.getElementById("root")!).render(
  <h1>{location.pathname === "/" ? "The home page" : "User 123"}</h1>,
);
`

// seenAt is what a visitor sees in turn at the path page, which has no file,
// of a host that answers it with the file fallback of the output out.
func seenAt(t *testing.T, out, fallback, page string) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(out, fallback))
	require.NoError(t, err)
	files := http.FileServer(http.Dir(out))
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == page {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, err := w.Write(content)
			assert.NoError(t, err)
			return
		}
		if path.Ext(r.URL.Path) == ".js" {
			w.Header().Set("Content-Type", "text/javascript")
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(host.Close)
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	p, err := b.Open(t.Context(), host.URL+page, watchText, nil)
	require.NoError(t, err)
	defer func() { assert.NoError(t, p.Close()) }()
	waitFor(t, p, `window.__seen.at(-1) === "User 123"`)
	var seen []string
	require.NoError(t, p.Eval(t.Context(), "window.__seen", &seen))
	return seen
}

// TestBuild_Prerender_Setting builds an app whose / links to no page, with
// the setting udone.prerender was in package.json and the old experiment:
// each is only warned of, and changes nothing.
func TestBuild_Prerender_Setting(t *testing.T) {
	const main = `import { createRoot } from "react-dom/client";

createRoot(document.getElementById("root")!).render(<h1>{location.pathname}</h1>);
`
	const experimentWarning = `udone.experiments: "prerender" is no experiment since udone 0.8.0`
	tests := map[string]struct {
		settings map[string]any
		want     string // warned of
	}{
		"absent":             {},
		"null, as absent":    {settings: map[string]any{"prerender": json.RawMessage("null")}},
		"a list":             {settings: map[string]any{"prerender": []string{"/alone"}}, want: prerenderWarning},
		"the old experiment": {settings: map[string]any{"experiments": []string{"prerender"}}, want: experimentWarning},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := exampleApp(t, "react", main)
			setUdone(t, app, tt.settings)

			var err error
			stderr := captureStderr(t, func() { err = buildApp(t, app) })

			require.NoError(t, err)
			if tt.want != "" {
				assert.Contains(t, stderr, "warning: "+tt.want)
			} else {
				assert.NotContains(t, stderr, "prerender")
			}
			home, err := os.ReadFile(filepath.Join(app, "dist", "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(home), `<div id="root"><h1>/</h1></div>`)
			assert.NoFileExists(t, filepath.Join(app, "dist", "alone", "index.html"), "no link reaches it")
		})
	}
}

// TestBuild_Prerender_BadBrowser builds an app with a UDONE_BROWSER that is
// no browser: the build fails, and leaves the last one as it was, in dist and
// in a directory outside the app, which a build only writes over.
func TestBuild_Prerender_BadBrowser(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "chromium")
	exits, err := os.Executable() // this test, which has none of a browser's flags
	require.NoError(t, err)
	const nowhere = "ws://127.0.0.1:1/devtools/browser/1"
	tests := map[string]struct{ browser, want string }{
		"neither a path nor an endpoint": {browser: "nowhere", want: "UDONE_BROWSER=nowhere is neither the full path of a browser nor a DevTools endpoint"},
		"a path with no program":         {browser: missing, want: "UDONE_BROWSER=" + missing + ": start " + missing + ": "},
		"a program that exits":           {browser: exits, want: "UDONE_BROWSER=" + exits + ": " + exits + ": the browser exited (exit status 2) before it listened"},
		"an endpoint with no browser":    {browser: nowhere, want: "UDONE_BROWSER=" + nowhere + ": "},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app, outside := exampleApp(t, "react", ""), t.TempDir()
			t.Setenv("UDONE_BROWSER", tt.browser)
			last := fstest.MapFS{
				"index.html":       {Data: []byte("the last home page")},
				"about/index.html": {Data: []byte("the last about page")},
				"200.html":         {Data: []byte("the last empty page")},
			}
			for out, flags := range map[string][]string{filepath.Join(app, "dist"): nil, outside: {"-out", outside}} {
				require.NoError(t, os.CopyFS(out, last))

				err := buildApp(t, app, flags...)

				assert.ErrorContains(t, err, tt.want)
				assert.ErrorContains(t, err, "\nSet UDONE_BROWSER to ")
				for file, want := range last {
					got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(file)))
					require.NoError(t, err)
					assert.Equal(t, string(want.Data), string(got), file)
				}
				assert.NoDirExists(t, filepath.Join(out, "udone"), "nothing is added")
			}
		})
	}
}

// TestBuild_Prerender_NoPage builds an app with no element to render into: a
// UDONE_BROWSER that is no browser does not matter.
func TestBuild_Prerender_NoPage(t *testing.T) {
	app := exampleApp(t, "react", "")
	file := filepath.Join(app, "index.html")
	page, err := os.ReadFile(file)
	require.NoError(t, err)
	page = []byte(strings.Replace(string(page), `<div id="root"></div>`, `<div id="root">Loading</div>`, 1))
	require.NoError(t, os.WriteFile(file, page, 0o644))
	t.Setenv("UDONE_BROWSER", "nowhere")

	require.NoError(t, buildApp(t, app))

	built, err := os.ReadFile(filepath.Join(app, "dist", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(built), `<div id="root">Loading</div>`)
}

// TestBuild_Prerender_StopsBrowser builds an app that does not compile: the
// browser, started before, is let go.
func TestBuild_Prerender_StopsBrowser(t *testing.T) {
	stopped := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer close(stopped)
		_, _, err = conn.Read(r.Context())
		assert.Error(t, err, "closed, with nothing asked of it")
	}))
	t.Cleanup(endpoint.Close)
	app := exampleApp(t, "react", "const = 1;")
	t.Setenv("UDONE_BROWSER", "ws"+strings.TrimPrefix(endpoint.URL, "http"))

	err := buildApp(t, app)

	assert.ErrorContains(t, err, "main.tsx")
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Error("the browser was not let go")
	}
}

// TestPrerenderBrowser_None warns when UDONE_BROWSER is not set and udone has
// no browser, as here with no cache to keep one in.
func TestPrerenderBrowser_None(t *testing.T) {
	t.Setenv("UDONE_BROWSER", "")
	app := exampleApp(t, "react", "")

	var b *browser.Browser
	var err error
	stderr := captureStderr(t, func() { b, err = prerenderBrowser(t.Context(), app, []string{""}, "") })

	require.NoError(t, err)
	assert.Nil(t, b)
	assert.Contains(t, stderr, "warning: prerender: no browser to render the pages in, so they are written as they were built: ")
}

func TestPrerenderBrowser_Canceled(t *testing.T) {
	t.Setenv("UDONE_BROWSER", "ws://127.0.0.1:1/devtools/browser/1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := prerenderBrowser(ctx, exampleApp(t, "react", ""), []string{""}, "")

	assert.EqualError(t, err, context.Canceled.Error(), "not that there is no browser")
}

// TestBuild_Prerender_TrailingSlash builds an app that shows the address of
// its page, which it knows by one path alone, as a router may: the page is
// rendered at the path the app's links have, without the slash if some lack it.
func TestBuild_Prerender_TrailingSlash(t *testing.T) {
	tests := map[string]struct {
		links []string
		knows string
		other string // what the app shows at another path
		want  string
	}{
		"without":                {links: []string{"/en"}, knows: "/en", want: "/en"},
		"with":                   {links: []string{"/en/"}, knows: "/en/", want: "/en/"},
		"both":                   {links: []string{"/en/", "/en"}, knows: "/en", want: "/en"},
		"both, with a catch-all": {links: []string{"/en/", "/en"}, knows: "/en", other: "Not found", want: "/en"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			links, err := json.Marshal(tt.links)
			require.NoError(t, err)
			main := `import { createRoot } from "react-dom/client";

createRoot(document.getElementById("root")!).render(
  location.pathname === "/" ? ` + string(links) + `.map((to) => <a key={to} href={to}>English</a>)
    : location.pathname === ` + strconvQuote(t, tt.knows) + ` ? <h1>{location.pathname}</h1> : ` + strconvQuote(t, tt.other) + `,
);
`

			out := buildPrerendered(t, "react", main)

			page, err := os.ReadFile(filepath.Join(out, "en", "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(page), "<h1>"+tt.want+"</h1>")
		})
	}
}

// setUdone sets fields of "udone" in app's package.json, and takes out those
// that are nil.
func setUdone(t *testing.T, app string, fields map[string]any) {
	t.Helper()
	file := filepath.Join(app, "package.json")
	manifest, err := os.ReadFile(file)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(manifest, &m))
	settings := m["udone"].(map[string]any)
	maps.Copy(settings, fields)
	maps.DeleteFunc(settings, func(_ string, value any) bool { return value == nil })
	manifest, err = json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, manifest, 0o644))
}

// TestBuild_DeepRoute builds an app that shows the path it is at, and loads
// it at a route two segments deep from a host that answers a route with
// index.html, as udone's deploy guide sets Cloudflare up: the page's URLs
// must name the files from there too (#498).
func TestBuild_DeepRoute(t *testing.T) {
	const showsPath = `import { createRoot } from "react-dom/client";

createRoot(document.getElementById("root")!).render(<h1>{location.pathname}</h1>);
`
	tests := map[string]struct {
		flags      []string
		root, page string
	}{
		"at the root":  {page: "/blog/a-post"},
		"below a path": {flags: []string{"-base", "/app/"}, root: "/app", page: "/app/blog/a-post"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out := buildPrerendered(t, "react", showsPath, tt.flags...)
			b := browsertest.Launch(t)
			defer func() { assert.NoError(t, b.Stop()) }()

			p, err := b.Open(t.Context(), staticHost(t, out, tt.root)+tt.page, watchFrames, nil)

			require.NoError(t, err)
			defer func() { assert.NoError(t, p.Close()) }()
			waitFor(t, p, `document.querySelector("#root h1")?.textContent === `+strconvQuote(t, tt.page))
			var errors []string
			require.NoError(t, p.Eval(t.Context(), "window.__watch.errors", &errors))
			assert.Empty(t, errors)
		})
	}
}

// TestBuild_Prerender_Runtimes builds the examples of Solid, which adds to
// what an element holds, and of Preact with prerendering on, and
// checks that each draws in place of what was written.
func TestBuild_Prerender_Runtimes(t *testing.T) {
	for _, example := range []string{"solid", "preact"} {
		t.Run(example, func(t *testing.T) {
			out := buildPrerendered(t, example, "")

			home, err := os.ReadFile(filepath.Join(out, "index.html"))
			require.NoError(t, err)
			assert.Regexp(t, `<div id="root"[^>]*><section class="counter"[^>]*><h1>`, string(home))
			assertTakesOver(t, staticHost(t, out, ""), "/", "#root > section")
		})
	}
}

// TestBuild_Prerender_OnlyWhenEmpty builds apps that draw only if their
// element is empty, as TanStack Router's templates do: they must start on a
// prerendered page too.
func TestBuild_Prerender_OnlyWhenEmpty(t *testing.T) {
	tests := map[string]string{
		"react": `import { useState } from "react";
import { createRoot } from "react-dom/client";

function App() {
  const [n, setN] = useState(0);
  return <section><button onClick={() => setN(n + 1)}>{n}</button></section>;
}

const root = document.getElementById("root")!;
if (!root.innerHTML) createRoot(root).render(<App />);
`,
		"solid": `import { createSignal } from "solid-js";
import { render } from "@solidjs/web";

function App() {
  const [n, setN] = createSignal(0);
  return <section><button onClick={() => setN(n() + 1)}>{n()}</button></section>;
}

const root = document.getElementById("root")!;
if (!root.innerHTML) render(() => <App />, root);
`,
	}
	for example, main := range tests {
		t.Run(example, func(t *testing.T) {
			out := buildPrerendered(t, example, main)

			assertTakesOver(t, staticHost(t, out, ""), "/", "#root > section")
		})
	}
}

// The heads of two pages, written in components as each framework has it:
// React moves <title>, <meta> and <link> to the head, and Solid has useHead.
// React leaves structured data where it is, so an effect adds that to the head.
// The last Product has another text at each load, and React's is filled in late.
const (
	reactHead = `import { useEffect } from "react";
import { createRoot } from "react-dom/client";

const en = location.pathname.startsWith("/en");
document.documentElement.lang = en ? "en" : "ja";

function addData(data: object) {
  const script = document.createElement("script");
  script.type = "application/ld+json";
  script.textContent = JSON.stringify(data);
  document.head.append(script);
  return script;
}

function Page() {
  useEffect(() => {
    addData({ "@type": "Organization", name: '</script><!--<script> & "店"' });
    const product = addData({ "@type": "Product" });
    setTimeout(() => { product.textContent = JSON.stringify({ "@type": "Product", sku: String(performance.timeOrigin) }); });
  }, []);
  return (
    <main>
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: '{"@type":"BreadcrumbList","name":"</script>"}' }} />
      <title>{en ? "Shop" : "店"}</title>
      <meta name="description" content={en ? "A shop" : "お店"} />
      <link rel="canonical" href={"https://example.com" + (en ? "/en/" : "/")} />
      <meta property="og:url" content={location.href} />
      <a href="/en">English</a>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(<Page />);
`
	solidHead = `import { render, useHead } from "@solidjs/web";

const en = location.pathname.startsWith("/en");
document.documentElement.lang = en ? "en" : "ja";

function Page() {
  useHead([
    { tag: "title", props: { children: en ? "Shop" : "店" } },
    { tag: "meta", props: { name: "description", content: en ? "A shop" : "お店" } },
    { tag: "link", props: { rel: "canonical", href: "https://example.com" + (en ? "/en/" : "/") } },
    { tag: "meta", props: { property: "og:url", content: location.href } },
    { tag: "script", props: { type: "application/ld+json", children: JSON.stringify({ "@type": "Organization", name: '</script><!--<script> & "店"' }) } },
    { tag: "script", props: { type: "application/ld+json", children: JSON.stringify({ "@type": "Product", sku: "a" }) } },
    { tag: "script", props: { type: "application/ld+json", children: JSON.stringify({ "@type": "Product", sku: String(performance.timeOrigin) }) } },
  ]);
  return <main><a href="/en">English</a></main>;
}

render(() => <Page />, document.getElementById("root")!);
`
)

// TestBuild_Prerender_Head writes the head each page's components give it,
// and its language, but for an element with the address it was rendered at,
// and checks that the page has each element once when the app has drawn it,
// under the Content Security Policy the build gives.
func TestBuild_Prerender_Head(t *testing.T) {
	tests := map[string]struct {
		main string
		data []string // the @type of each of the page's structured data
	}{
		"react": {main: reactHead, data: []string{"WebSite", "BreadcrumbList", "Organization", "Product"}},
		"solid": {main: solidHead, data: []string{"WebSite", "Organization", "Product", "Product"}},
	}
	const built = `<script type="application/ld+json">{"@type":"WebSite","name":"<meta>"}</script>`
	for example, tt := range tests {
		t.Run(example, func(t *testing.T) {
			app := exampleApp(t, example, tt.main)
			index, err := os.ReadFile(filepath.Join(app, "index.html"))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(app, "index.html"), []byte(strings.Replace(string(index), "</head>", built+"</head>", 1)), 0o644))
			require.NoError(t, buildApp(t, app))
			out := filepath.Join(app, "dist")

			page, err := os.ReadFile(filepath.Join(out, "en", "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(page), `<html lang="en"`)
			assert.Contains(t, string(page), `<title>Shop</title>`)
			assert.Regexp(t, `<meta[^>]* name="description"[^>]* content="A shop"`, string(page))
			assert.Regexp(t, `<link[^>]* rel="canonical"[^>]* href="https://example.com/en/"`, string(page))
			assert.NotContains(t, string(page), "127.0.0.1")
			assert.Contains(t, string(page), built, "index.html's own is as it was")
			var written []string
			for _, script := range importmap.InlineScripts(page) {
				if script.Type != "application/ld+json" {
					continue
				}
				var data struct {
					Type string `json:"@type"`
					Name string `json:"name"`
				}
				require.NoError(t, json.Unmarshal([]byte(script.Code), &data), script.Code)
				written = append(written, data.Type)
				if data.Type == "Organization" {
					assert.Equal(t, `</script><!--<script> & "店"`, data.Name)
				}
			}
			assert.ElementsMatch(t, tt.data, written)
			b := browsertest.Launch(t)
			defer func() { assert.NoError(t, b.Stop()) }()
			p, err := b.Open(t.Context(), staticHost(t, out, "")+"/en/", watchFrames, nil)
			require.NoError(t, err)
			defer func() { assert.NoError(t, p.Close()) }()
			waitFor(t, p, `document.readyState === "complete" && window.__watch.frames > 10`)
			var title string
			require.NoError(t, p.Eval(t.Context(), "document.title", &title))
			assert.Equal(t, "Shop", title)
			var counts []int
			require.NoError(t, p.Eval(t.Context(), `['meta[name="description"]', 'link[rel="canonical"]', '[data-udone-prerendered]'].map((s) => document.head.querySelectorAll(s).length)`, &counts))
			assert.Equal(t, []int{1, 1, 0}, counts, "each element once: the app's, or what was written if the app took it for its own")
			var data, errors []string
			require.NoError(t, p.Eval(t.Context(), `[...document.querySelectorAll('script[type="application/ld+json"]')].map((el) => JSON.parse(el.textContent)["@type"])`, &data))
			assert.ElementsMatch(t, tt.data, data, "and structured data")
			require.NoError(t, p.Eval(t.Context(), "window.__watch.errors", &errors))
			assert.Empty(t, errors)
		})
	}
}

// An app that shows what it sells, the same for everyone, and greets the
// visitor by a name it fetches once somebody visits, in Solid and in React,
// each with its framework's placeholder until then.
const (
	awaitVisitor = `
const activated = document.prerendering
  ? new Promise<void>((resolve) => document.addEventListener("prerenderingchange", () => resolve(), { once: true }))
  : Promise.resolve();

async function fetchMe(): Promise<string> {
  await activated;
  const res = await fetch('data:application/json,{"name":"Ada"}');
  return (await res.json()).name;
}

async function fetchGoods(): Promise<string> {
  const res = await fetch('data:application/json,{"goods":"Tea"}');
  return (await res.json()).goods;
}
`
	solidVisitor = `import { createMemo, Loading } from "solid-js";
import { render } from "@solidjs/web";
` + awaitVisitor + `
function Greeting() {
  const me = createMemo(() => fetchMe());
  return <p>Hello, {me()}</p>;
}

function Goods() {
  const goods = createMemo(() => fetchGoods());
  return <h1>{goods()}</h1>;
}

render(() => (
  <main>
    <Loading fallback={<h1>Opening</h1>}><Goods /></Loading>
    <Loading fallback={<p>Signing in</p>}><Greeting /></Loading>
  </main>
), document.getElementById("root")!);
`
	reactVisitor = `import { Suspense, use } from "react";
import { createRoot } from "react-dom/client";
` + awaitVisitor + `
const me = fetchMe();
const goods = fetchGoods();

function Greeting() {
  return <p>Hello, {use(me)}</p>;
}

function Goods() {
  return <h1>{use(goods)}</h1>;
}

createRoot(document.getElementById("root")!).render(
  <main>
    <Suspense fallback={<h1>Opening</h1>}><Goods /></Suspense>
    <Suspense fallback={<p>Signing in</p>}><Greeting /></Suspense>
  </main>,
);
`
)

// TestBuild_Prerender_Visitor builds an app that waits for a visitor by
// document.prerendering: the HTML has the placeholder, though the build could
// have fetched the name, and a visitor sees the name. What does not wait is in
// the HTML, though React shows it only a while after its placeholder.
func TestBuild_Prerender_Visitor(t *testing.T) {
	for example, main := range map[string]string{"solid": solidVisitor, "react": reactVisitor} {
		t.Run(example, func(t *testing.T) {
			out := buildPrerendered(t, example, main)

			home, err := os.ReadFile(filepath.Join(out, "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(home), `<h1>Tea</h1>`)
			assert.NotContains(t, string(home), "Opening")
			assert.Contains(t, string(home), `<p>Signing in</p>`)
			assert.NotContains(t, string(home), "Hello")
			b := browsertest.Launch(t)
			defer func() { assert.NoError(t, b.Stop()) }()
			p, err := b.Open(t.Context(), staticHost(t, out, "")+"/", watchFrames, nil)
			require.NoError(t, err)
			defer func() { assert.NoError(t, p.Close()) }()
			waitFor(t, p, `document.querySelector("#root p")?.textContent === "Hello, Ada" && document.querySelector("#root h1")?.textContent === "Tea"`)
			var text string
			require.NoError(t, p.Eval(t.Context(), `document.getElementById("root").textContent`, &text))
			assert.Equal(t, "TeaHello, Ada", text, "the placeholder is gone")
			var errors []string
			require.NoError(t, p.Eval(t.Context(), "window.__watch.errors", &errors))
			assert.Empty(t, errors)
		})
	}
}

// TestBuild_Prerender_Throws builds an app whose second page throws as React
// renders it, so that it shows nothing, and whose third draws and then throws:
// the build succeeds, with a warning of each, the second is written as it was
// built and the third as far as it got.
func TestBuild_Prerender_Throws(t *testing.T) {
	const throws = `import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";

function Broken(): never {
  throw new Error("broken on purpose");
}

function Half() {
  const [drawn, setDrawn] = useState(false);
  useEffect(() => {
    if (!drawn) {
      setDrawn(true);
      return;
    }
    setTimeout(() => { throw new Error("half on purpose"); });
  }, [drawn]);
  return <p>{drawn ? "Drawn" : "Drawing"}</p>;
}

const pages: Record<string, () => unknown> = { "/broken": Broken, "/half": Half };
const Page = pages[location.pathname.replace(/\/$/, "")];
createRoot(document.getElementById("root")!).render(
  Page ? <Page /> : <nav><a href="/broken">Broken</a><a href="/half">Half</a></nav>,
);
`
	app := exampleApp(t, "react", throws)

	var err error
	stderr := captureStderr(t, func() { err = buildApp(t, app) })

	require.NoError(t, err)
	assert.Contains(t, stderr, "warning: prerender: /broken threw, so it is written as far as it got: Error: broken on purpose")
	assert.Contains(t, stderr, "warning: prerender: /half threw, so it is written as far as it got: Error: half on purpose")
	home, err := os.ReadFile(filepath.Join(app, "dist", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(home), `<div id="root"><nav><a href="/broken">Broken</a><a href="/half">Half</a></nav></div>`)
	broken, err := os.ReadFile(filepath.Join(app, "dist", "broken", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(broken), `<div id="root"></div>`, "as it was built")
	half, err := os.ReadFile(filepath.Join(app, "dist", "half", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(half), `<div id="root"><p>Drawn</p></div>`)
}

// TestBuild_Prerender_Empty builds an app that draws nothing: the build
// succeeds with no warning, and the page is as it was built.
func TestBuild_Prerender_Empty(t *testing.T) {
	app := exampleApp(t, "react", `export {};
`)

	var err error
	stderr := captureStderr(t, func() { err = buildApp(t, app) })

	require.NoError(t, err)
	assert.NotContains(t, stderr, "prerender")
	built, err := os.ReadFile(filepath.Join(app, "dist", "200.html"))
	require.NoError(t, err)
	home, err := os.ReadFile(filepath.Join(app, "dist", "index.html"))
	require.NoError(t, err)
	assert.Equal(t, string(built), string(home))
}

// heldApp fetches what the app's server would answer, which the build has no
// file for, and a file of the build's, and shows each when it comes.
const heldApp = `import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";

function App() {
  const [me, setMe] = useState<string>();
  const [post, setPost] = useState<string>();
  useEffect(() => {
    fetch("/api/me").then((r) => r.json()).then((m) => setMe(m.name));
    fetch(new URL("./post.json", import.meta.url)).then((r) => r.json()).then((p) => setPost(p.title));
  }, []);
  return <main><h1>{post ?? "Opening"}</h1><p>{me ?? "Loading…"}</p></main>;
}

createRoot(document.getElementById("root")!).render(<App />);
`

// TestBuild_Prerender_Held builds an app that fetches from its own server
// what the build has no file for: the request is held, so the HTML has the
// placeholder, and the page is not waited for until its time is up. The file
// of the build it fetches is answered, and its data is in the HTML.
func TestBuild_Prerender_Held(t *testing.T) {
	app := exampleApp(t, "react", heldApp)
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "post.json"), []byte(`{"title":"Tea"}`), 0o644))

	var err error
	stderr := captureStderr(t, func() { err = buildApp(t, app) })

	require.NoError(t, err)
	assert.NotContains(t, stderr, "prerender", "no warning: not waited for until its time was up")
	home, err := os.ReadFile(filepath.Join(app, "dist", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(home), `<div id="root"><main><h1>Tea</h1><p>Loading…</p></main></div>`)
}

// buildPrerendered builds a copy of the example app, with main as its
// src/main.tsx unless it is "", with flags, and returns the output, which
// build prerenders. It skips the test without a browser.
func buildPrerendered(t *testing.T, example, main string, flags ...string) string {
	t.Helper()
	app := exampleApp(t, example, main)
	require.NoError(t, buildApp(t, app, flags...))
	return filepath.Join(app, "dist")
}

// exampleApp is a copy of the example app, with main as its src/main.tsx
// unless it is "".
func exampleApp(t *testing.T, example, main string) string {
	t.Helper()
	app := t.TempDir()
	require.NoError(t, os.CopyFS(app, os.DirFS(filepath.Join("..", "..", "examples", example))))
	if main != "" {
		require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.tsx"), []byte(main), 0o644))
	}
	return app
}

// buildApp runs udone build on app with flags. It skips the test without a
// browser, or the packages.
func buildApp(t *testing.T, app string, flags ...string) error {
	t.Helper()
	// Only to skip the test without a browser: one at a time.
	require.NoError(t, browsertest.Launch(t).Stop())
	wasm, _ := wasmtest.Paths(t)
	t.Setenv("UDONE_WASM", wasm)
	cfg, err := parse(slices.Concat([]string{"build", "-cache", browsertest.Cache(t)}, flags, []string{app}), os.Stderr)
	require.NoError(t, err)

	err = run(t.Context(), cfg, slog.New(slog.DiscardHandler))

	// Not for a browser the test names, which is unreachable on purpose.
	if browsertest.Unreachable(err) && !strings.Contains(err.Error(), "UDONE_BROWSER") {
		t.Skip(err)
	}
	return err
}

// staticHost serves the output out at the path root, as "/app", or at the
// root of the host for "", as a static host does with a single-page
// application fallback: a file as it is, a directory's index.html, and
// index.html for any other page, under the script-src the build wrote and
// sources. It returns the host's URL.
func staticHost(t *testing.T, out, root string, sources ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(out, "udone", "csp.json"))
	require.NoError(t, err)
	var policy map[string][]string
	require.NoError(t, json.Unmarshal(content, &policy))
	files := http.FileServer(http.Dir(out))
	host := httptest.NewServer(http.StripPrefix(root, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info, err := os.Stat(filepath.Join(out, filepath.FromSlash(path.Clean("/"+r.URL.Path)))); err != nil && path.Ext(r.URL.Path) == "" {
			r.URL.Path = "/"
		} else if err == nil && info.IsDir() && !strings.HasSuffix(r.URL.Path, "/") {
			r.URL.Path += "/"
		}
		w.Header().Set("Content-Security-Policy", "script-src "+strings.Join(slices.Concat(policy["script-src"], sources), " "))
		// Whatever Windows' table says: it has .mjs, as Preact's files are,
		// as text/plain, which a browser will not run as a module.
		if ext := path.Ext(r.URL.Path); ext == ".js" || ext == ".mjs" {
			w.Header().Set("Content-Type", "text/javascript")
		}
		files.ServeHTTP(w, r)
	})))
	t.Cleanup(host.Close)
	return host.URL
}

// assertTakesOver loads the page of the app at host and checks that the app
// draws in place of what was written: no frame
// shows the element empty, what was written is not left beside what the
// app drew, nothing logs an error, and the first button, if there is one,
// answers a click.
func assertTakesOver(t *testing.T, host, page, drawn string) {
	t.Helper()
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	p, err := b.Open(t.Context(), host+page, watchFrames, nil)
	require.NoError(t, err)
	defer func() { assert.NoError(t, p.Close()) }()
	waitFor(t, p, `document.readyState === "complete" && window.__watch.frames > 10`)
	var w struct {
		Frames int      `json:"frames"`
		Empty  int      `json:"empty"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, p.Eval(t.Context(), "window.__watch", &w))
	assert.Zero(t, w.Empty, "%s: no frame shows #root empty", page)
	assert.Empty(t, w.Errors, page)
	var count int
	require.NoError(t, p.Eval(t.Context(), `document.querySelectorAll(`+strconvQuote(t, drawn)+`).length`, &count))
	assert.Equal(t, 1, count, "%s: what was written is gone, not doubled", page)
	var button bool
	require.NoError(t, p.Eval(t.Context(), `(() => {
  const b = document.querySelector("#root button");
  if (!b) return false;
  window.__before = b.textContent;
  b.click();
  return true;
})()`, &button))
	if button {
		waitFor(t, p, `document.querySelector("#root button").textContent !== window.__before`)
	}
}

func strconvQuote(t *testing.T, s string) string {
	t.Helper()
	q, err := json.Marshal(s)
	require.NoError(t, err)
	return string(q)
}

// waitFor waits until the JavaScript expression cond holds in p.
func waitFor(t *testing.T, p *browser.Page, cond string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var ok bool
		if err := p.Eval(t.Context(), "Boolean("+cond+")", &ok); err == nil && ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never held", strings.TrimSpace(cond))
		}
		time.Sleep(20 * time.Millisecond)
	}
}
