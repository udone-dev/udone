package testrun

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runModule runs the module src/gen.ts of an app of files in
// chrome-headless-shell, and returns the app's directory, what it printed
// to Out and to Log, and the error.
func runModule(t *testing.T, files map[string]string, n Net) (app, out, log string, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	files["index.html"] = `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`
	files["src/main.ts"] = ``
	app = apptest.App(t, files)
	cache := t.TempDir()
	var stdout, stderr bytes.Buffer

	err = Module(ctx, ModuleOptions{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		File: "src/gen.ts", Browser: b, Net: n, Out: &stdout, Log: &stderr,
	})
	return app, stdout.String(), stderr.String(), err
}

func TestModule(t *testing.T) {
	app, out, log, err := runModule(t, map[string]string{
		"src/tokens.ts": `export const colors: Record<string, string> = { ink: "#111", paper: "#fff" };`,
		"src/gen.ts": `import { colors } from "./tokens.ts";
console.log("generating", Object.keys(colors).length);
console.error("a warning of the module's");
const css = Object.entries(colors).map(([k, v]) => "--" + k + ": " + v + ";").join("\n");
export const files = { "src/tokens.css": ":root {\n" + css + "\n}\n", "public/n.txt": "2" };
export default Promise.resolve({ written: 2 });
`,
	}, Net{})

	require.NoError(t, err)
	assert.Equal(t, "generating 2\n{\n  \"written\": 2\n}\n", out, "console.log as it comes, then the default export, awaited, as JSON")
	assert.Contains(t, log, "a warning of the module's\n")
	assert.Contains(t, log, "writing 2 files in "+app+":\n  src/tokens.css\n  public/n.txt\n", "listed before they are written")
	css, err := os.ReadFile(filepath.Join(app, "src", "tokens.css"))
	require.NoError(t, err)
	assert.Equal(t, ":root {\n--ink: #111;\n--paper: #fff;\n}\n", string(css))
	assert.FileExists(t, filepath.Join(app, "public", "n.txt"))
}

func TestModule_Throws(t *testing.T) {
	tests := map[string]string{
		"at the top":           `export const files = { "a.txt": "a" }; throw new Error("on purpose");`,
		"its default rejects":  `export const files = { "a.txt": "a" }; export default Promise.reject(new Error("on purpose"));`,
		"a timer throws first": `export const files = { "a.txt": "a" }; export default new Promise((r) => { setTimeout(() => { throw new Error("on purpose"); }); setTimeout(r, 50); });`,
		"files not a string":   `export const files = { "a.txt": 1 }; console.error("on purpose");`,
	}
	for name, gen := range tests {
		t.Run(name, func(t *testing.T) {
			app, out, log, err := runModule(t, map[string]string{"src/gen.ts": gen}, Net{})

			assert.ErrorIs(t, err, ErrThrew)
			assert.Contains(t, log, "on purpose")
			assert.Empty(t, out)
			assert.NoFileExists(t, filepath.Join(app, "a.txt"), "nothing written")
		})
	}
}

func TestModule_FileOutsideTheApp(t *testing.T) {
	app, _, _, err := runModule(t, map[string]string{
		"src/gen.ts": `export const files = { "in.txt": "in", "../out.txt": "out" };`,
	}, Net{})

	assert.ErrorContains(t, err, `"../out.txt" is not a path inside the app`)
	assert.NoFileExists(t, filepath.Join(app, "in.txt"), "nothing written")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(app), "out.txt"))
}

// otherHost serves, on another port than udone's, text over HTTP and a
// WebSocket at /ws, and returns its host.
func otherHost(t *testing.T) string {
	t.Helper()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err == nil {
				assert.NoError(t, conn.Close(websocket.StatusNormalClosure, ""))
			}
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, err := w.Write([]byte("from elsewhere"))
		assert.NoError(t, err)
	}))
	t.Cleanup(other.Close)
	return strings.TrimPrefix(other.URL, "http://")
}

// TestModule_Net reaches a server that is not udone's, by fetch and by a
// WebSocket: blocked unless -allow-net lets the module reach it.
func TestModule_Net(t *testing.T) {
	host := otherHost(t)
	fetched := `export default await fetch("http://` + host + `/a").then((r) => r.text(), (e) => "failed: " + e.message);`
	socket := `export default await new Promise((r) => {
	const s = new WebSocket("ws://` + host + `/ws");
	s.onopen = () => r("open");
	s.onerror = () => r("error");
});`
	tests := map[string]struct {
		gen     string
		net     Net
		want    string
		blocked bool
	}{
		"fetch, denied":                 {gen: fetched, net: Net{}, want: "failed: Failed to fetch\n", blocked: true},
		"fetch, another host allowed":   {gen: fetched, net: Net{Hosts: []string{"example.com"}}, want: "failed: Failed to fetch\n", blocked: true},
		"fetch, the host allowed":       {gen: fetched, net: Net{Hosts: []string{host}}, want: "from elsewhere\n"},
		"fetch, every host allowed":     {gen: fetched, net: Net{All: true}, want: "from elsewhere\n"},
		"a WebSocket, denied":           {gen: socket, net: Net{}, want: "error\n", blocked: true},
		"a WebSocket, the host allowed": {gen: socket, net: Net{Hosts: []string{host}}, want: "open\n"},
		"a WebSocket, every host":       {gen: socket, net: Net{All: true}, want: "open\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, out, log, err := runModule(t, map[string]string{"src/gen.ts": tt.gen}, tt.net)

			require.NoError(t, err)
			assert.Equal(t, tt.want, out)
			if tt.blocked {
				assert.Contains(t, log, "blocked a request to "+host+": the module reaches only the app; -allow-net="+host+" lets it reach that host")
			} else {
				assert.NotContains(t, log, "blocked")
			}
		})
	}
}

// TestModule_NetInAWorker reaches another host from a worker of the
// module, which is no less held.
func TestModule_NetInAWorker(t *testing.T) {
	host := otherHost(t)
	_, out, _, err := runModule(t, map[string]string{
		"src/gen.ts": `const w = new Worker(new URL("./w.ts", import.meta.url), { type: "module" });
export default await new Promise((r) => { w.onmessage = (e) => r(e.data); });`,
		"src/w.ts": `const reached = await fetch("http://` + host + `/a").then(() => "fetched", () => "no fetch");
const s = new WebSocket("ws://` + host + `/ws");
s.onopen = () => postMessage(reached + ", socket");
s.onerror = () => postMessage(reached + ", no socket");`,
	}, Net{})

	require.NoError(t, err)
	assert.Equal(t, "no fetch, no socket\n", out)
}
