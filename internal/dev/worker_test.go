package dev_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/testapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The page loads its packages from the CDN when the cache has none, but a
// worker's bundle needs them on disk.
func TestServe_WorkerEmptyCache(t *testing.T) {
	t.Run("dev", func(t *testing.T) { testWorkerEmptyCache(t, nil) })
	t.Run("test", func(t *testing.T) {
		testWorkerEmptyCache(t, &dev.Tests{Files: []string{"src/w_test.ts"}, Report: func(string, testapi.Event) {}})
	})
}

func testWorkerEmptyCache(t *testing.T, tests *dev.Tests) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = "from greet";`,
	})
	app := apptest.App(t, map[string]string{
		"index.html":    `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/w_test.ts": `import "./main.ts";`,
		"src/main.ts":   `new Worker(new URL("./w.ts", import.meta.url), { type: "module" });`,
		"src/w.ts":      `import { hello } from "greet"; export function Mixer() { return hello; } self.postMessage(Mixer());`,
	})
	refresh, _ := npmtest.Package(t, "react-refresh", "0.18.0", map[string]string{ // which the page's modules import
		"package.json": `{"name":"react-refresh","version":"0.18.0","type":"module","exports":{"./runtime":"./runtime.js"}}`,
		"runtime.js":   `export default {};`,
	})
	packages := []npm.Package{greet, refresh}
	tidied := t.TempDir()
	tree := filepath.Join(tidied, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, tidied, tree, packages))
	record, err := importmap.Make(ctx, jsx.Compiler{Refresh: true}, jsx.Compiler{Production: true}, app, tree, packages, nil, nil)
	require.NoError(t, err)
	record.Lock = "lock-1"
	_, err = importmap.Write(filepath.Join(app, "js.importmap.json"), record)
	require.NoError(t, err)
	cache := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	serveCtx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- dev.Serve(serveCtx, ln, dev.Options{
			Compiler: jsx.Compiler{Refresh: true}, Production: jsx.Compiler{Production: true}, Fetcher: npmtest.Client(t, ""), AppDir: app, LockID: "lock-1",
			CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			Packages: packages, Declared: npm.Manifest{Dependencies: map[string]string{"greet": "^1.0.0", "react-refresh": "^0.18.0"}},
			CDN: "https://cdn.test/npm/", Tests: tests, Log: slog.New(slog.DiscardHandler),
		})
	}()
	defer func() {
		stop()
		assert.NoError(t, <-served)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/@udone/worker/src/w.ts", nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)

	require.NoError(t, err)
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	assert.Equal(t, http.StatusOK, res.StatusCode, string(body))
	assert.Contains(t, string(body), "from greet")
	assert.NotContains(t, string(body), "__udoneRefresh", "Fast Refresh, whose runtime only the page has")
}

// A browser gives a worker no import map, so dev points the modules that
// start one at its bundle, which holds the packages it imports.
func TestServe_Worker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = "from greet";`,
	})
	app := apptest.App(t, map[string]string{
		"index.html":        `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":       `import { hello } from "greet"; new Worker(new URL("./w.ts", import.meta.url), { type: "module" }); console.log(hello);`,
		"src/w.ts":          `import { hello } from "greet"; import logo from "./logo.svg"; new Worker(new URL("./deep/inner.ts", import.meta.url)); self.postMessage(hello + logo);`,
		"src/logo.svg":      `<svg/>`,
		"src/broken.ts":     `import "nowhere";`,
		"src/w_test.ts":     `export {};`,
		"src/deep/inner.ts": `self.postMessage(1);`,
	})
	cache := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	serveCtx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- dev.Serve(serveCtx, ln, dev.Options{
			Compiler: jsx.Compiler{}, Production: jsx.Compiler{Production: true}, Fetcher: npmtest.Client(t, ""), AppDir: app, LockID: "lock-1",
			CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			Packages: []npm.Package{greet}, Declared: npm.Manifest{Dependencies: map[string]string{"greet": "^1.0.0"}},
			CDN: "https://cdn.test/npm/", Log: slog.New(slog.DiscardHandler),
		})
	}()
	defer func() {
		stop()
		assert.NoError(t, <-served)
	}()
	get := func(path string) (int, string) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+path, nil)
		require.NoError(t, err)
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { assert.NoError(t, res.Body.Close()) }()
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, string(body)
	}

	tests := map[string]struct {
		path       string
		wantStatus int
		want       []string
	}{
		"the module that starts it": {
			path: "/src/main.ts", wantStatus: http.StatusOK,
			want: []string{`new Worker(new URL("/@udone/worker/src/w.ts", import.meta.url)`, `from "greet"`},
		},
		"its bundle, with its package, and URLs as its modules' own": {
			path: "/@udone/worker/src/w.ts", wantStatus: http.StatusOK,
			want: []string{`"from greet"`, `new URL("/src/w.ts", import.meta.url)`, `new URL("./logo.svg", __udoneModuleURL)`, `new URL("/@udone/worker/src/deep/inner.ts", __udoneModuleURL)`},
		},
		"what its bundle does not build": {path: "/@udone/worker/src/broken.ts", wantStatus: http.StatusInternalServerError, want: []string{`Could not resolve "nowhere"`}},
		"a script that is not there":     {path: "/@udone/worker/src/gone.ts", wantStatus: http.StatusNotFound},
		"a file outside src":             {path: "/@udone/worker/index.html", wantStatus: http.StatusNotFound},
		"a test":                         {path: "/@udone/worker/src/w_test.ts", wantStatus: http.StatusNotFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			status, body := get(tt.path)

			assert.Equal(t, tt.wantStatus, status, body)
			for _, w := range tt.want {
				assert.Contains(t, body, w)
			}
		})
	}
	t.Run("the image its bundle names", func(t *testing.T) {
		status, _ := get("/@udone/worker/src/w.ts")
		require.Equal(t, http.StatusOK, status)
		status, _ = get("/src/logo.svg")

		assert.Equal(t, http.StatusOK, status)
	})
}
