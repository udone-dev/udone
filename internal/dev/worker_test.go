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
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A worker gets no import map, so dev serves the modules a worker loads with
// what the map would resolve their specifiers to, and the page's as they are.
func TestServe_Worker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export { hello } from "./hello.js"; export { word } from "word";`,
		"hello.js":     `export const hello = () => "hi";`,
	})
	word, _ := npmtest.Package(t, "word", "1.0.0", map[string]string{
		"package.json": `{"name":"word","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const word = process.env.NODE_ENV === "production" ? "p" : "w";`,
	})
	app := apptest.App(t, map[string]string{
		"index.html": `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts": `import { hello } from "greet";
new Worker(new URL("./w.ts", import.meta.url), { type: "module" });
console.log(hello());`,
		"src/w.ts":    `import { hello } from "greet"; import { n } from "./util.ts"; import("./lazy.ts"); self.postMessage(hello() + n);`,
		"src/util.ts": `export const n = 1;`,
		"src/lazy.ts": `import { word } from "greet"; console.log(word);`,
	})
	cacheDir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	serveCtx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- dev.Serve(serveCtx, ln, dev.Options{
			Compiler: wasmtest.Helper(t), Production: wasmtest.Helper(t).Production(), Fetcher: npmtest.Client(t, ""), AppDir: app, LockID: "lock-1",
			CacheDir: cacheDir, PkgDir: filepath.Join(cacheDir, "tree"),
			Packages: []npm.Package{greet, word}, Declared: npm.Manifest{Dependencies: map[string]string{"greet": "^1.0.0", "word": "^1.0.0"}},
			CDN: "https://cdn.test/npm/", Log: slog.New(slog.DiscardHandler),
		})
	}()
	defer func() {
		stop()
		assert.NoError(t, <-served)
	}()
	base := "http://" + ln.Addr().String()
	get := func(path, dest string) (int, string, http.Header) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		require.NoError(t, err)
		if dest != "" {
			req.Header.Set("Sec-Fetch-Dest", dest)
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { assert.NoError(t, res.Body.Close()) }()
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, string(body), res.Header
	}
	require.Eventually(t, func() bool {
		status, _, _ := get("/", "")
		return status == http.StatusOK
	}, time.Minute, 50*time.Millisecond)

	tests := map[string]struct {
		path, dest string
		want       []string
		wantNot    []string
	}{
		"a worker's script": {
			path: "/src/w.ts", dest: "worker",
			want: []string{
				`"/@udone/npm/greet@1.0.0/index.js?__udone_worker"`,
				`"/src/util.ts?__udone_worker"`,
				`import("/src/lazy.ts?__udone_worker")`,
				`globalThis.process = { env: { NODE_ENV: "development" } };`, // a package reads process.env
			},
			wantNot: []string{`"greet"`},
		},
		"what a worker import()s, asked for as a script": {
			path: "/src/lazy.ts?__udone_worker", dest: "script",
			want:    []string{`"/@udone/npm/greet@1.0.0/index.js?__udone_worker"`},
			wantNot: []string{"globalThis.process"}, // only the worker's script sets it
		},
		"a package's module in a worker": {
			path: "/@udone/npm/greet@1.0.0/index.js?__udone_worker", dest: "worker",
			want: []string{`"/@udone/npm/greet@1.0.0/hello.js?__udone_worker"`, `"/@udone/npm/word@1.0.0/index.js?__udone_worker"`},
		},
		"the same script for the page": {
			path: "/src/w.ts", dest: "script",
			want:    []string{`from "greet"`, `"./util.ts"`},
			wantNot: []string{"__udone_worker"},
		},
		"a package's module for the page": {
			path: "/@udone/npm/greet@1.0.0/index.js", dest: "script",
			want:    []string{`from "word"`},
			wantNot: []string{"__udone_worker"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			status, body, header := get(tt.path, tt.dest)

			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, header.Values("Vary"), "Sec-Fetch-Dest", "the page's and the worker's differ")
			for _, w := range tt.want {
				assert.Contains(t, body, w)
			}
			for _, w := range tt.wantNot {
				assert.NotContains(t, body, w)
			}
		})
	}
}
