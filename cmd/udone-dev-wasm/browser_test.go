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
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostPage shows the app that open names in its frame. It gives what startDev
// failed with, or nothing.
const hostPage = `<!doctype html><iframe></iframe><script type="module">
import { startDev } from "./host.js";
const bytes = (text) => new TextEncoder().encode(text);
let app, dev;
globalThis.open = async (name) => {
	dev?.stop();
	app = await (await fetch(name + ".json")).json();
	const files = Object.fromEntries(Object.entries(app).map(([name, text]) => [name, bytes(text)]));
	try {
		dev = await startDev(files, console.error);
	} catch (error) {
		return error.message;
	}
	document.querySelector("iframe").src = "/?" + name;
	return "";
};
globalThis.edit = (name, from, to) => dev.write(name, bytes(app[name].replace(from, to)));
globalThis.app = () => document.querySelector("iframe").contentWindow;
</script>`

// TestBrowser opens the example apps with no server but for the files of the
// host, and edits a component of each: the page takes it in place, as from
// udone dev, with the state it had.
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
	goRoot, err := exec.Command("go", "env", "GOROOT").Output()
	require.NoError(t, err)
	files := map[string]string{
		"dev.wasm":     filepath.Join(dir, "dev.wasm"),
		"solid.wasm":   filepath.Join(dir, "solid.wasm"),
		"solid.js":     "../../web/src/play/wasm/solid.js",
		"wasm_exec.js": filepath.Join(strings.TrimSpace(string(goRoot)), "lib", "wasm", "wasm_exec.js"),
		"files.js":     "files.js",
		"worker.js":    "worker.js",
		"host.js":      "host.js",
	}

	mux := http.NewServeMux()
	for name, file := range files {
		mux.HandleFunc("GET /@udone-host/"+name, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) })
	}
	mux.HandleFunc("GET /udone-sw.js", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "udone-sw.js") })
	solidApp, reactApp, stale := readApp(t, "../../examples/solid"), readApp(t, "../../examples/react"), readApp(t, "../../examples/solid")
	delete(stale, "js.importmap.json")
	reactApp["clip.mp4"] = "0123456789"
	reactApp["index.html"] = strings.Replace(reactApp["index.html"], "<body>", `<body><video src="/clip.mp4"></video>`, 1)
	for name, app := range map[string]map[string]string{"solid": solidApp, "react": reactApp, "stale": stale} {
		mux.HandleFunc("GET /@udone-host/"+name+".json", func(w http.ResponseWriter, _ *http.Request) {
			assert.NoError(t, json.NewEncoder(w).Encode(app))
		})
	}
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
	require.Eventually(t, func() bool { return page.Eval(ctx, "edit", nil) == nil }, 15*time.Second, 20*time.Millisecond, "the host does not load")
	const button = `app().document.querySelector("button")`

	// One after the other in one page, as a CMS goes from site to site.
	for _, tt := range []struct{ name, file, from, to, before, after string }{
		{"solid", "src/Label.tsx", "clicked", "pressed", "clicked 1 times", "pressed 1 times"},
		{"react", "src/Counter.tsx", "count: ", "presses: ", "count: 1", "presses: 1"},
	} {
		var failed, text string
		require.NoError(t, page.Eval(ctx, fmt.Sprintf("open(%q)", tt.name), &failed))
		require.Empty(t, failed)
		shows := func(want string) {
			t.Helper()
			require.Eventually(t, func() bool {
				return page.Eval(ctx, button+".innerText", &text) == nil && text == want
			}, 15*time.Second, 20*time.Millisecond, "%s: want %q", tt.name, want)
		}
		require.Eventually(t, func() bool {
			return page.Eval(ctx, fmt.Sprintf(`if (app().location.search !== "?%s") throw 0; %s.click()`, tt.name, button), nil) == nil
		}, 15*time.Second, 20*time.Millisecond, "%s does not show", tt.name)
		shows(tt.before)
		require.NoError(t, page.Eval(ctx, fmt.Sprintf("edit(%q, %q, %q)", tt.file, tt.from, tt.to), nil))
		shows(tt.after)
	}

	var part string
	require.NoError(t, page.Eval(ctx, `app().fetch("/clip.mp4", { headers: { Range: "bytes=2-4" } }).then(async (r) => r.status + " " + await r.text())`, &part))
	assert.Equal(t, "206 234", part, "a part of a file, as a video is asked for")

	var failed string
	require.NoError(t, page.Eval(ctx, `open("stale")`, &failed))
	assert.Contains(t, failed, "run udone tidy")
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
