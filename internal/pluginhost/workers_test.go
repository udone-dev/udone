package pluginhost

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The loader that napi-rs generated for Solid's compiler, unchanged, compiles
// as the plugin with its own Node-API shim does: with no workers, which it
// starts but never uses, and with real ones, bundled by the host.
func TestHost_Transform_NapiLoader(t *testing.T) {
	source, err := os.ReadFile("../scaffold/templates/solid/src/Counter.tsx")
	require.NoError(t, err)
	shim := startHost(t, Options{Plugins: []string{"testdata/plugins/solid"}, Pages: 1})
	tests := map[string]struct{ workers bool }{
		"no workers":   {workers: false},
		"real workers": {workers: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, Options{Plugins: []string{"testdata/plugins/solid-napi"}, Pages: 1, Workers: tt.workers})
			for _, command := range []string{"dev", "build"} {
				expected, err := shim.Transform(t.Context(), command, "Counter.tsx", string(source))
				require.NoError(t, err)
				got, err := h.Transform(t.Context(), command, "Counter.tsx", string(source))
				require.NoError(t, err)
				assert.Equal(t, expected.Code, got.Code, command)
			}
		})
	}
}

// A package that gives its worker work fails the transform at once, and says
// why, rather than wait for the timeout.
func TestHost_Transform_NoWorker(t *testing.T) {
	h := startHost(t, Options{Plugins: []string{"testdata/threads"}, Pages: 1, Timeout: 20 * time.Second})
	started := time.Now()
	_, err := h.Transform(t.Context(), "dev", "a.thread", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `this package needs workers: it gave its worker /plugin/0/thread.js "start" to do`)
	assert.Less(t, time.Since(started), 5*time.Second)
}

// A worker's script that a package names is served bundled, with the
// packages it imports by name, which a worker could not import.
func TestWorkers_ServeHTTP(t *testing.T) {
	h := startHost(t, Options{Plugins: []string{"testdata/plugins/solid-napi"}, Pages: 1, Workers: true})
	const script = "/npm/0/@solidjs/compiler-wasm32-wasi@2.0.4/@solidjs/compiler-wasm32-wasi/wasi-worker-browser.mjs"
	tests := map[string]struct {
		dest    string
		bundled bool
	}{
		"as a worker": {dest: "worker", bundled: true},
		"as a script": {dest: "script"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.origin+script, nil)
			require.NoError(t, err)
			req.Header.Set("Sec-Fetch-Dest", tt.dest)
			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			body := new(strings.Builder)
			_, err = io.Copy(body, res.Body)
			require.NoError(t, err)
			if !tt.bundled {
				assert.Equal(t, http.StatusNotFound, res.StatusCode, "napi-rs names it for a bundler to rewrite")
				return
			}
			assert.Equal(t, http.StatusOK, res.StatusCode)
			assert.NotContains(t, body.String(), `"@napi-rs/wasm-runtime"`)
			assert.Contains(t, body.String(), "onmessage")
		})
	}
}

// oxc's binding, through its napi-rs loader with no workers, strips the
// types, compiles JSX for React and, in dev, registers the component for
// Fast Refresh with udone's runtime.
func TestHost_Transform_Oxc(t *testing.T) {
	source, err := os.ReadFile("../scaffold/templates/react/src/Counter.tsx")
	require.NoError(t, err)
	h := startHost(t, Options{Plugins: []string{"testdata/plugins/oxc"}, Pages: 1})
	tests := map[string]struct {
		command  string
		expected []string
	}{
		"dev":   {command: "dev", expected: []string{`from "react/jsx-dev-runtime"`, `globalThis.__udoneRefresh?.(`, `$RefreshReg$(_c, "Counter")`}},
		"build": {command: "build", expected: []string{`from "react/jsx-runtime"`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := h.Transform(t.Context(), tt.command, "Counter.tsx", string(source))
			require.NoError(t, err)
			for _, s := range tt.expected {
				assert.Contains(t, got.Code, s)
			}
			assert.NotContains(t, got.Code, "type Props")
		})
	}
	_, err = h.Transform(t.Context(), "dev", "Bad.tsx", "const a = <div>;")
	assert.ErrorContains(t, err, "Bad.tsx: Unexpected token")
}
