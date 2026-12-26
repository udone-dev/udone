//go:build !(js && wasm)

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostPage runs the app of app.json, and shows it in a frame once it is ready.
const hostPage = `<!doctype html><iframe></iframe><script type="module">
import { startDev } from "./host.js";
const bytes = (text) => new TextEncoder().encode(text);
const app = await (await fetch("app.json")).json();
try {
	const dev = await startDev(Object.fromEntries(Object.entries(app).map(([name, text]) => [name, bytes(text)])), console.error);
	globalThis.edit = (name, from, to) => dev.write(name, bytes(app[name].replace(from, to)));
	document.querySelector("iframe").src = "/";
} catch (error) {
	document.body.append("failed: " + error.message);
}
</script>`

// TestBrowser opens the example apps with no server but for the files of the
// host, and edits a component of each: the page takes it in place, as from
// udone dev.
func TestBrowser(t *testing.T) {
	b := browsertest.Launch(t)
	t.Cleanup(func() { assert.NoError(t, b.Stop()) })
	dir := t.TempDir()
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", filepath.Join(dir, "dev.wasm"), ".")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	out, err := build.CombinedOutput()
	require.NoError(t, err, "%s", out)
	solid, err := wasm.DownloadForBrowser(t.Context())
	if browsertest.Unreachable(err) {
		t.Skip(err)
	}
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "solid.wasm"), solid, 0o600))
	files := map[string]string{
		"dev.wasm":     filepath.Join(dir, "dev.wasm"),
		"solid.wasm":   filepath.Join(dir, "solid.wasm"),
		"solid.js":     "../../web/src/play/wasm/solid.js",
		"wasm_exec.js": filepath.Join(runtime.GOROOT(), "lib", "wasm", "wasm_exec.js"),
		"files.js":     "files.js",
		"worker.js":    "worker.js",
		"host.js":      "host.js",
	}

	tests := map[string]struct{ file, from, to, before, after string }{
		"solid": {"src/Label.tsx", "clicked", "pressed", "clicked 1 times", "pressed 1 times"},
		"react": {"src/Counter.tsx", "count: ", "presses: ", "count: 1", "presses: 1"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			for name, file := range files {
				mux.HandleFunc("GET /@udone-host/"+name, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) })
			}
			mux.HandleFunc("GET /udone-sw.js", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "udone-sw.js") })
			mux.HandleFunc("GET /@udone-host/app.json", func(w http.ResponseWriter, _ *http.Request) {
				assert.NoError(t, json.NewEncoder(w).Encode(readApp(t, filepath.Join("../../examples", name))))
			})
			mux.HandleFunc("GET /@udone-host/{$}", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, err := fmt.Fprint(w, hostPage)
				assert.NoError(t, err)
			})
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)

			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			page, err := b.Open(ctx, server.URL+"/@udone-host/", "", nil)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, page.Close()) })
			shown := func(text string) {
				t.Helper()
				var body string
				require.Eventually(t, func() bool {
					err := page.Eval(ctx, `document.body.innerText + (document.querySelector("iframe").contentDocument.querySelector("button")?.innerText ?? "")`, &body)
					return err == nil && body == text
				}, 15*time.Second, 20*time.Millisecond, "want %q, have %q", text, &body)
			}
			const click = `document.querySelector("iframe").contentDocument.querySelector("button").click()`

			require.Eventually(t, func() bool { return page.Eval(ctx, click, nil) == nil }, 15*time.Second, 20*time.Millisecond, "the app does not show")
			shown(tt.before)
			require.NoError(t, page.Eval(ctx, fmt.Sprintf("edit(%q, %q, %q)", tt.file, tt.from, tt.to), nil))
			shown(tt.after)
		})
	}
}

// readApp is the files of the app in dir, by slash path.
func readApp(t *testing.T, dir string) map[string]string {
	app := map[string]string{}
	assert.NoError(t, fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		app[name] = string(content)
		return err
	}))
	return app
}
