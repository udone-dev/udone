package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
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

// watchFrames notes, at each frame, whether #root is empty, and the errors
// and console errors of the page.
const watchFrames = `(() => {
  const w = { frames: 0, empty: 0, errors: [] };
  window.__watch = w;
  addEventListener("error", (e) => w.errors.push(String(e.message)));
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
// a link of the first, with the prerender experiment, and loads what it
// wrote as a static host serves it. It needs chrome-headless-shell and the
// packages, from udone's cache or fetched, and is skipped without them.
func TestBuild_Prerender(t *testing.T) {
	out := buildPrerendered(t, "react", twoPages)

	home, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(home), `<div id="root"><main><h1>The home page</h1><button type="button">count: 0</button><a href="/about">About</a></main></div>`)
	assert.Contains(t, string(home), `<script type="importmap">{"imports":{"react":"/udone/npm/`, "the import map is the build's")
	assert.NotContains(t, string(home), "data-udone-prerendered", "React draws in place of what an element holds")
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
			out := buildExample(t, "react", showsPath, nil, tt.flags...)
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
// what an element holds, and of Preact with the prerender experiment, and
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

// headPages is a Solid app that sets its page's language and head, as an app
// with a page for each language does: it changes the description index.html
// has, or adds it, and adds a canonical link.
const headPages = `import { render } from "@solidjs/web";

function App() {
  return <main><h1>{document.title}</h1><a href="/en">English</a></main>;
}

const en = location.pathname.startsWith("/en");
document.documentElement.lang = en ? "en" : "ja";
document.title = en ? "Shop" : "店";
let description = document.querySelector('meta[name="description"]');
if (!description) {
  description = document.createElement("meta");
  description.setAttribute("name", "description");
  document.head.append(description);
}
description.setAttribute("content", en ? "A shop" : "お店");
const canonical = document.createElement("link");
canonical.rel = "canonical";
canonical.href = "https://example.com" + (en ? "/en/" : "/");
document.head.append(canonical);
const local = document.createElement("meta");
local.setAttribute("property", "og:url");
local.content = location.href;
document.head.append(local);
render(() => <App />, document.getElementById("root")!);
`

// TestBuild_Prerender_Head writes the language and head each page gives
// itself, but for an element with the address it was rendered at, and checks
// that the page has each element once when the app has added its own.
func TestBuild_Prerender_Head(t *testing.T) {
	out := buildPrerendered(t, "solid", headPages)

	page, err := os.ReadFile(filepath.Join(out, "en", "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(page), `<html lang="en"`)
	assert.Contains(t, string(page), `<title>Shop</title>`)
	assert.Contains(t, string(page), `name="description" content="A shop">`)
	assert.Contains(t, string(page), `rel="canonical" href="https://example.com/en/">`)
	assert.NotContains(t, string(page), "127.0.0.1")
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	p, err := b.Open(t.Context(), staticHost(t, out, "")+"/en/", watchFrames, nil)
	require.NoError(t, err)
	defer func() { assert.NoError(t, p.Close()) }()
	waitFor(t, p, `document.readyState === "complete" && window.__watch.frames > 10`)
	var counts []int
	require.NoError(t, p.Eval(t.Context(), `['meta[name="description"]', 'link[rel="canonical"]', '[data-udone-prerendered]'].map((s) => document.querySelectorAll(s).length)`, &counts))
	assert.Equal(t, []int{1, 1, 0}, counts, "each element once: what was written gives way to the app's")
}

// TestBuild_Prerender_Throws fails the build of an app with a page that
// throws, naming the page.
func TestBuild_Prerender_Throws(t *testing.T) {
	const throws = `import { createRoot } from "react-dom/client";

if (location.pathname === "/broken") throw new Error("no such post");
createRoot(document.getElementById("root")!).render(<a href="/broken">Broken</a>);
`
	_, err := tryBuildExample(t, "react", throws, []string{"prerender"})

	require.ErrorContains(t, err, "/broken was not rendered: the page threw: Error: no such post")
}

// buildPrerendered builds a copy of the example app, with main as its
// src/main.tsx unless it is "", with the prerender experiment and flags, and
// returns the output.
func buildPrerendered(t *testing.T, example, main string, flags ...string) string {
	t.Helper()
	return buildExample(t, example, main, []string{"prerender"}, flags...)
}

// buildExample is tryBuildExample of an app that builds.
func buildExample(t *testing.T, example, main string, experiments []string, flags ...string) string {
	t.Helper()
	out, err := tryBuildExample(t, example, main, experiments, flags...)
	require.NoError(t, err)
	return out
}

// tryBuildExample builds a copy of the example app, with main as its
// src/main.tsx unless it is "", with experiments and flags, and returns the
// output and the build's error. It skips the test without a browser.
func tryBuildExample(t *testing.T, example, main string, experiments []string, flags ...string) (string, error) {
	t.Helper()
	// Only to skip the test without a browser: one at a time.
	require.NoError(t, browsertest.Launch(t).Stop())
	wasm, _ := wasmtest.Paths(t)
	app := t.TempDir()
	require.NoError(t, os.CopyFS(app, os.DirFS(filepath.Join("..", "..", "examples", example))))
	if main != "" {
		require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.tsx"), []byte(main), 0o644))
	}
	manifest, err := os.ReadFile(filepath.Join(app, "package.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(manifest, &m))
	m["udone"].(map[string]any)["experiments"] = experiments
	manifest, err = json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), manifest, 0o644))
	t.Setenv("UDONE_WASM", wasm)
	cfg, err := parse(slices.Concat([]string{"build", "-cache", browsertest.Cache(t)}, flags, []string{app}), os.Stderr)
	require.NoError(t, err)

	err = run(t.Context(), cfg, slog.New(slog.DiscardHandler))

	if browsertest.Unreachable(err) {
		t.Skip(err)
	}
	return filepath.Join(app, "dist"), err
}

// staticHost serves the output out at the path root, as "/app", or at the
// root of the host for "", as a static host does with a single-page
// application fallback: a file as it is, a directory's index.html, and
// index.html for any other page. It returns the host's URL.
func staticHost(t *testing.T, out, root string) string {
	t.Helper()
	files := http.FileServer(http.Dir(out))
	host := httptest.NewServer(http.StripPrefix(root, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info, err := os.Stat(filepath.Join(out, filepath.FromSlash(path.Clean("/"+r.URL.Path)))); err != nil && path.Ext(r.URL.Path) == "" {
			r.URL.Path = "/"
		} else if err == nil && info.IsDir() && !strings.HasSuffix(r.URL.Path, "/") {
			r.URL.Path += "/"
		}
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
