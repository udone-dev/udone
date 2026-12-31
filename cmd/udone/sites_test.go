package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// udone build writes the site of each page of an app, or of the one it is
// given, and says what no site refers to.
func TestBuild_Sites(t *testing.T) {
	wasm, _ := wasmtest.Paths(t)
	t.Setenv("UDONE_WASM", wasm)
	cache := t.TempDir() // for all, as the WASM is compiled into it
	tests := map[string]struct {
		args     func(app string) []string
		want     map[string]string // each output, and the title of its page
		wantNot  []string
		leftOut  string // what the command says of it; "" for nothing
		wantCode int
		wantErr  string
	}{
		"every page": {
			args:    func(app string) []string { return []string{app} },
			want:    map[string]string{"dist": "apex", "docs.dist": "docs"},
			leftOut: "left out, as the page does not refer to them: notes.txt\n",
		},
		"one page": {
			args:    func(app string) []string { return []string{filepath.Join(app, "docs.index.html")} },
			want:    map[string]string{"docs.dist": "docs"},
			wantNot: []string{"dist"},
		},
		"one page into a directory": {
			args: func(app string) []string {
				return []string{"-out", filepath.Join(app, "x"), filepath.Join(app, "index.html")}
			},
			want:    map[string]string{"x": "apex"},
			wantNot: []string{"dist", "docs.dist"},
		},
		"every page into one directory": {
			args:     func(app string) []string { return []string{"-out", filepath.Join(app, "x"), app} },
			wantNot:  []string{"x", "dist", "docs.dist"},
			wantCode: 1, wantErr: "-out takes the output of one page, and the app has 2",
		},
		"the metafile of every page": {
			args:     func(app string) []string { return []string{"-metafile", filepath.Join(app, "meta.json"), app} },
			wantNot:  []string{"meta.json", "dist", "docs.dist"},
			wantCode: 1, wantErr: "-metafile takes the scripts of one page, and the app has 2",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{
				"package.json":    `{"private": true}`,
				"index.html":      `<html><head><title>apex</title><!-- importmap --></head><script type="module" src="/src/www.ts"></script></html>`,
				"docs.index.html": `<html><head><title>docs</title><link rel="icon" href="/docs.svg"><!-- importmap --></head><script type="module" src="/src/docs.ts"></script></html>`,
				"docs.svg":        `<svg/>`,
				"notes.txt":       ``,
				"src/www.ts":      `console.log("www");`,
				"src/docs.ts":     `console.log("docs");`,
			})
			require.Equal(t, 0, cli([]string{"tidy", "-cache", cache, app}), "tidy")
			var code int
			var stdout string

			stderr := captureStderr(t, func() {
				stdout = captureOutput(t, &os.Stdout, func() { code = cli(append([]string{"build", "-cache", cache}, tt.args(app)...)) })
			})

			assert.Equal(t, tt.wantCode, code, stderr)
			assert.Contains(t, stderr, tt.wantErr)
			for out, title := range tt.want {
				page, err := os.ReadFile(filepath.Join(app, out, "index.html"))
				require.NoError(t, err)
				assert.Contains(t, string(page), "<title>"+title+"</title>")
				assert.Contains(t, stdout, "built "+filepath.Join(app, out)+"\n")
				assert.FileExists(t, filepath.Join(app, out, "udone", "csp.json"))
			}
			for _, out := range tt.wantNot {
				assert.NoDirExists(t, filepath.Join(app, out))
			}
			if tt.leftOut == "" {
				assert.NotContains(t, stdout, "left out")
			} else {
				assert.Contains(t, stdout, tt.leftOut, "not docs.svg, which docs has")
			}
		})
	}
}

// TestBuild_BrowserGone builds an app whose browser, one that UDONE_BROWSER
// names, goes. While the site compiles, it is reached again, or the build
// fails. While the first of two sites renders, the build fails.
func TestBuild_BrowserGone(t *testing.T) {
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	p, err := b.Open(t.Context(), "about:blank", "", nil)
	require.NoError(t, err)
	_, address, _ := strings.Cut(p.DevToolsURL(), "?ws=")
	require.NoError(t, p.Close())
	host, _, _ := strings.Cut(address, "/")
	res, err := http.Get("http://" + host + "/json/version")
	require.NoError(t, err)
	var version struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&version))
	require.NoError(t, res.Body.Close())
	endpoint, err := url.Parse(version.WebSocketDebuggerURL)
	require.NoError(t, err)
	wasm, _ := wasmtest.Paths(t)
	t.Setenv("UDONE_WASM", wasm)
	cache := t.TempDir()

	tests := map[string]struct {
		compiling bool // it goes while the only site compiles
		comesBack bool
		wantCode  int
		wantErr   string
		want      map[string]string // in the page of each output
	}{
		"rendering":                 {comesBack: true, wantCode: 1, wantErr: "udone: prerender: the browser that UDONE_BROWSER names was lost while the pages rendered", want: map[string]string{"docs.dist": "the last docs"}},
		"compiling, and comes back": {compiling: true, comesBack: true, want: map[string]string{"dist": ">www</div>"}},
		"compiling, and stays away": {compiling: true, wantCode: 1, wantErr: "udone: prerender: UDONE_BROWSER=ws://"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{
				"package.json":         `{"private": true}`,
				"index.html":           `<html><head><link rel="icon" href="/icon.png"><!-- importmap --></head><body><div id="root"></div><script type="module" src="/src/www.ts"></script></body></html>`,
				"src/www.ts":           `document.getElementById("root")!.textContent = "www";`,
				"icon.png":             "",
				"dist/last.txt":        "",
				"docs.dist/index.html": "the last docs",
			})
			if tt.compiling {
				// Takes a while to write, once the last build is cleared.
				require.NoError(t, os.Truncate(filepath.Join(app, "icon.png"), 64<<20))
			} else {
				require.NoError(t, os.WriteFile(filepath.Join(app, "docs.index.html"), []byte(`<html><head><!-- importmap --></head><body><div id="root"></div><script type="module" src="/src/docs.ts"></script></body></html>`), 0o644))
				require.NoError(t, os.WriteFile(filepath.Join(app, "src", "docs.ts"), []byte(`document.getElementById("root")!.textContent = "docs";`), 0o644))
			}
			// The first connection ends once the build clears dist, or at its
			// first command, and the next is to the browser.
			proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: endpoint.Host})
			var connections atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case connections.Add(1) == 1:
					conn, err := websocket.Accept(w, r, nil)
					if !assert.NoError(t, err) {
						return
					}
					if tt.compiling {
						assert.Eventually(t, func() bool {
							_, err := os.Stat(filepath.Join(app, "dist", "last.txt"))
							return errors.Is(err, fs.ErrNotExist)
						}, 30*time.Second, time.Millisecond)
					} else {
						_, _, err = conn.Read(r.Context())
						assert.NoError(t, err)
					}
					assert.NoError(t, conn.CloseNow())
				case tt.comesBack:
					proxy.ServeHTTP(w, r)
				default:
					http.Error(w, "gone", http.StatusServiceUnavailable)
				}
			}))
			defer server.Close()
			t.Setenv("UDONE_BROWSER", "ws"+strings.TrimPrefix(server.URL, "http")+endpoint.Path)
			require.Equal(t, 0, cli([]string{"tidy", "-cache", cache, app}), "tidy")
			var code int

			stderr := captureStderr(t, func() { code = cli([]string{"build", "-cache", cache, app}) })

			assert.Equal(t, tt.wantCode, code, stderr)
			assert.Contains(t, stderr, tt.wantErr)
			assert.NotContains(t, stderr, "did not stop cleanly")
			for out, want := range tt.want {
				page, err := os.ReadFile(filepath.Join(app, out, "index.html"))
				require.NoError(t, err)
				assert.Contains(t, string(page), want)
			}
		})
	}
}

// TestLivePrerenderBrowser_Default starts the default browser again once it
// has gone, as for the site after the one it crashed on.
func TestLivePrerenderBrowser_Default(t *testing.T) {
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	closes := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if assert.NoError(t, err) {
			assert.NoError(t, conn.CloseNow())
		}
	}))
	defer closes.Close()
	u, err := url.Parse("ws" + strings.TrimPrefix(closes.URL, "http"))
	require.NoError(t, err)
	gone, err := browser.Launch(t.Context(), browser.Options{Endpoint: u})
	require.NoError(t, err)
	require.Eventually(t, gone.Gone, 10*time.Second, time.Millisecond)
	t.Setenv("UDONE_BROWSER", "")

	b, err := livePrerenderBrowser(t.Context(), gone, exampleApp(t, "react", ""), []string{""}, browsertest.Cache(t))

	require.NoError(t, err)
	require.NotNil(t, b)
	assert.False(t, b.Gone())
	assert.NoError(t, b.Stop())
}
