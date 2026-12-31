package pluginhost

import (
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// started is how many real workers the page of h, which has one, has
// started for its LazyWorkers.
func started(t *testing.T, h *Host) int {
	t.Helper()
	pg := <-h.idle
	defer func() { h.idle <- pg }()
	var n int
	require.NoError(t, pg.p.Eval(t.Context(), "__udoneHost.started()", &n))
	return n
}

// The loader that napi-rs generated for Solid's compiler, unchanged, compiles
// as the plugin with its own Node-API shim does: with workers that start
// when given work, which they never are, and with workers started at once.
func TestHost_Transform_NapiLoader(t *testing.T) {
	source, err := os.ReadFile("../scaffold/templates/solid/src/Counter.tsx")
	require.NoError(t, err)
	shim := startHost(t, Options{Plugins: []string{"testdata/plugins/solid"}, Pages: 1})
	tests := map[string]struct{ eager bool }{
		"lazy workers":  {eager: false},
		"eager workers": {eager: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, Options{Plugins: []string{"testdata/plugins/solid-napi"}, Pages: 1, EagerWorkers: tt.eager})
			for _, command := range []string{"dev", "build"} {
				expected, err := shim.Transform(t.Context(), command, "Counter.tsx", string(source))
				require.NoError(t, err)
				got, err := h.Transform(t.Context(), command, "Counter.tsx", string(source))
				require.NoError(t, err)
				assert.Equal(t, expected.Code, got.Code, command)
			}
			if !tt.eager {
				assert.Zero(t, started(t, h), "a synchronous transform starts no worker")
			}
		})
	}
}

// oxc's async transform runs on emnapi's async work pool, whose workers
// start when it is first given work, and gives what its synchronous one
// gives, as it does with workers started at once.
func TestHost_Transform_AsyncWork(t *testing.T) {
	source, err := os.ReadFile("../scaffold/templates/react/src/Counter.tsx")
	require.NoError(t, err)
	tests := map[string]struct {
		eager   bool
		started int
	}{
		"lazy workers":  {eager: false, started: 4}, // the loader's asyncWorkPoolSize
		"eager workers": {eager: true},              // none lazily
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, Options{Plugins: []string{"testdata/plugins/oxc-async"}, Pages: 1, EagerWorkers: tt.eager, Timeout: 20 * time.Second})
			for _, command := range []string{"dev", "build"} {
				expected, err := h.Transform(t.Context(), command, "Counter.tsx?sync", string(source))
				require.NoError(t, err)
				got, err := h.Transform(t.Context(), command, "Counter.tsx", string(source))
				require.NoError(t, err)
				assert.Equal(t, expected.Code, got.Code, command)
			}
			assert.Equal(t, tt.started, started(t, h))
		})
	}
}

// A worker given work starts then, is sent what it was sent before, in
// order and with what was transferred, and answers as a worker started at
// once does; its own "loaded" is not heard twice.
func TestHost_Transform_LazyWorker(t *testing.T) {
	tests := []struct { // in order: the first starts one of the workers the second starts
		name     string
		id       string
		expected string
		started  int
	}{
		{
			name:     "one thread",
			id:       "a.thread",
			expected: `{"arg":"ABC","bytes":[1,2,3],"module":true,"detached":true,"shared":true,"loaded":4}`,
			started:  1,
		},
		{name: "threads at once", id: "many.thread", expected: `["ABC0","ABC1","ABC2","ABC3"]`, started: 3},
	}
	for name, eager := range map[string]bool{"lazy workers": false, "eager workers": true} {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, Options{Plugins: []string{"testdata/threads"}, Pages: 1, EagerWorkers: eager, Timeout: 20 * time.Second})
			for _, tt := range tests {
				before := started(t, h)
				got, err := h.Transform(t.Context(), "dev", tt.id, "abc")
				require.NoError(t, err, tt.name)
				assert.Equal(t, tt.expected, got.Code, tt.name)
				if !eager {
					assert.Equal(t, tt.started, started(t, h)-before, tt.name)
				}
			}
		})
	}
}

// A worker given work starts only once the page yields: a package that
// waits for its thread on the page's own thread, without yielding, does not
// see it start until it stops waiting, as it does with workers started at
// once. A page cannot Atomics.wait, so such a wait spins.
func TestHost_Transform_LazyWorkerWaitedFor(t *testing.T) {
	tests := map[string]struct {
		eager    bool
		expected string
	}{
		"lazy workers":  {eager: false, expected: `{"held":false,"yielded":true}`},
		"eager workers": {eager: true, expected: `{"held":true,"yielded":true}`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, Options{Plugins: []string{"testdata/threads"}, Pages: 1, EagerWorkers: tt.eager, Timeout: 20 * time.Second})
			got, err := h.Transform(t.Context(), "dev", "spin.thread", "abc")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got.Code)
		})
	}
}

// A worker ended before it is given work never starts, and what it is sent
// then is dropped, as a Worker's is.
func TestHost_Transform_LazyWorkerTerminated(t *testing.T) {
	h := startHost(t, Options{Plugins: []string{"testdata/threads"}, Pages: 1, Timeout: 20 * time.Second})
	got, err := h.Transform(t.Context(), "dev", "terminated.thread", "abc")
	require.NoError(t, err)
	assert.Equal(t, "ended", got.Code)
	assert.Zero(t, started(t, h))
}

// A worker that cannot start fails the transform at once, and every one
// after it in that page, and says which, rather than wait for the timeout.
// The host leaves no goroutine behind.
func TestHost_Transform_LazyWorkerFails(t *testing.T) {
	tests := map[string]struct{ id, expected string }{
		"throws":  {id: "broken.thread", expected: `the worker /plugin/0/broken.js did not start: Uncaught Error: broken on purpose`},
		"missing": {id: "missing.thread", expected: `the worker /plugin/0/missing.js did not start: its script did not load`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			goroutines := runtime.NumGoroutine()
			h := startHost(t, Options{Plugins: []string{"testdata/threads"}, Pages: 1, Timeout: 20 * time.Second})
			begun := time.Now()
			_, err := h.Transform(t.Context(), "dev", tt.id, "abc")
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.expected)
			assert.Less(t, time.Since(begun), 5*time.Second)
			_, err = h.Transform(t.Context(), "dev", "a.thread", "abc")
			assert.ErrorContains(t, err, tt.expected, "the page's workers failed")

			require.NoError(t, h.Close())
			for deadline := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > goroutines && time.Now().Before(deadline); {
				time.Sleep(50 * time.Millisecond) // not Eventually, whose own goroutines would count
			}
			assert.LessOrEqual(t, runtime.NumGoroutine(), goroutines, "goroutines left")
		})
	}
}

// A worker's script that a package names is served bundled, with the
// packages it imports by name, which a worker could not import.
func TestWorkers_ServeHTTP(t *testing.T) {
	h := startHost(t, Options{Plugins: []string{"testdata/plugins/solid-napi"}, Pages: 1})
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

// oxc's binding, through its napi-rs loader, strips the types, compiles JSX
// for React and, in dev, registers the component for Fast Refresh with
// udone's runtime, and starts no worker.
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
	assert.Zero(t, started(t, h))
}
