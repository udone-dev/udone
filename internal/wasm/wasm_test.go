package wasm_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHelper_Compile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := wasmtest.Helper(t)

	tests := map[string]struct {
		source  string
		want    string
		wantErr bool
	}{
		"component":    {source: `export default function A(): JSX.Element { return <p>a</p>; }`, want: "import.meta.hot"},
		"types":        {source: `export const a: number = 1;`, want: "export const a = 1;"},
		"syntax error": {source: `export default function A() { return <p></q>; }`, wantErr: true},
		"empty":        {source: ``, want: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			code, err := h.Compile(ctx, "A.tsx", []byte(tt.source))

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, code, tt.want)
		})
	}
}

func TestProduction_Compile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := wasmtest.Helper(t)
	source := []byte(`export default function Counter(props: { label: string }): JSX.Element { return <p>{props.label}</p>; }`)

	development, err := h.Compile(ctx, "Counter.tsx", source)
	require.NoError(t, err)
	production, err := h.Production().Compile(ctx, "Counter.tsx", source)
	require.NoError(t, err)

	assert.Contains(t, development, "import.meta.hot")
	assert.NotContains(t, production, "import.meta.hot", "production code has no hot module code")
	assert.NotContains(t, production, "solid-js/refresh")
	assert.NotContains(t, production, "Counter", "the output must be minified")
}

func TestProduction_CacheKey(t *testing.T) {
	binary := []byte("module")
	key := wasm.New(t.Context(), binary, "", slog.New(slog.DiscardHandler)).Production().CacheKey()
	tests := map[string]struct {
		binary []byte
		same   bool
	}{
		"same module":    {binary: []byte("module"), same: true},
		"another module": {binary: []byte("module2")},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			other := wasm.New(t.Context(), tt.binary, "", slog.New(slog.DiscardHandler)).Production().CacheKey()

			assert.NotEmpty(t, other)
			if tt.same {
				assert.Equal(t, key, other)
			} else {
				assert.NotEqual(t, key, other)
			}
		})
	}
}

func TestHelper_Compile_Concurrent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := wasmtest.Helper(t)
	var paths []string
	for _, dir := range []string{"../../web/src/docs", "../../examples/solid/src"} {
		matches, err := filepath.Glob(filepath.Join(dir, "*.tsx"))
		require.NoError(t, err)
		paths = append(paths, matches...)
	}
	require.NotEmpty(t, paths)
	type compiled struct{ development, production string }
	serial := map[string]compiled{}
	for _, path := range paths {
		source, err := os.ReadFile(path)
		require.NoError(t, err)
		development, err := h.Compile(ctx, filepath.Base(path), source)
		require.NoError(t, err)
		production, err := h.Production().Compile(ctx, filepath.Base(path), source)
		require.NoError(t, err)
		serial[path] = compiled{development, production}
	}

	concurrent := make([]compiled, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() {
			source, err := os.ReadFile(path)
			assert.NoError(t, err)
			development, err := h.Compile(ctx, filepath.Base(path), source)
			assert.NoError(t, err)
			production, err := h.Production().Compile(ctx, filepath.Base(path), source)
			assert.NoError(t, err)
			concurrent[i] = compiled{development, production}
		})
	}
	wg.Wait()

	for i, path := range paths {
		assert.Equal(t, serial[path], concurrent[i], "%s compiles alike at once as one by one", path)
	}
}

func TestHelper_Compile_Cancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := wasmtest.Helper(t)
	cancelled, stop := context.WithCancel(ctx)
	stop()

	_, err := h.Compile(cancelled, "a.tsx", []byte(`export const a = 1;`))
	assert.ErrorIs(t, err, context.Canceled)

	_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	assert.NoError(t, err, "a cancelled call must leave the compiler usable")
}

func TestHelper_Close(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	path, cache := wasmtest.Paths(t)
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	h := wasm.New(ctx, binary, cache, slog.New(slog.DiscardHandler))
	_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	require.NoError(t, err)

	require.NoError(t, h.Close(ctx))

	_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	assert.Error(t, err, "a closed helper must refuse work")
}

func TestHelper_Compile_ColdCacheConcurrently(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows denies a read of a cache file another process is writing; CacheEntryUnusable covers the fallback everywhere")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // each helper compiles the WASM
	defer cancel()
	path, _ := wasmtest.Paths(t)
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	cacheDir := t.TempDir()

	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			h := wasm.New(ctx, binary, cacheDir, slog.New(slog.DiscardHandler))
			_, errs[i] = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
			errs[i] = errors.Join(errs[i], h.Close(ctx))
		})
	}
	wg.Wait()

	for i, err := range errs {
		assert.NoError(t, err, "helper %d: helpers that write the same cache entry at once must all load", i)
	}
}

func TestHelper_Compile_CacheEntryUnusable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the helpers compile the WASM
	defer cancel()
	path, _ := wasmtest.Paths(t)
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	warmDir := t.TempDir()
	warm := wasm.New(ctx, binary, warmDir, slog.New(slog.DiscardHandler))
	_, err = warm.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	require.NoError(t, err)
	require.NoError(t, warm.Close(ctx))
	entries, err := filepath.Glob(filepath.Join(warmDir, "wazero-*", strings.Repeat("?", 64)))
	require.NoError(t, err)
	require.Len(t, entries, 1, "wazero's cache entry for the module")
	// A directory where the entry goes can be neither read nor replaced.
	cacheDir := t.TempDir()
	entry := filepath.Join(cacheDir, filepath.Base(filepath.Dir(entries[0])), filepath.Base(entries[0]))
	require.NoError(t, os.MkdirAll(entry, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(entry, "x"), nil, 0o644))
	h := wasm.New(ctx, binary, cacheDir, slog.New(slog.DiscardHandler))
	defer func() { assert.NoError(t, h.Close(ctx)) }()

	code, err := h.Compile(ctx, "a.tsx", []byte(`export const a: number = 1;`))

	require.NoError(t, err, "a cache that cannot be used must not fail the load")
	assert.Contains(t, code, "export const a = 1;")
	assert.NoFileExists(t, filepath.Join(cacheDir, h.ID()+".cached"), "the machine code is not cached")
}

func TestHelper_Resolve(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := wasmtest.Helper(t)
	lock, err := os.ReadFile("../../examples/react/js.lock")
	require.NoError(t, err)
	request, err := json.Marshal(map[string]any{
		"reqs":       []string{"react@^19.3.1", "react-dom@^19.3.1", "react-refresh@^0.19.0", "@types/react@^19", "@types/react-dom@^19"},
		"frozen":     true,
		"lock":       string(lock),
		"packuments": map[string]any{},
	})
	require.NoError(t, err)

	path, _ := wasmtest.Paths(t)
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	uncached := wasm.New(ctx, binary, "", slog.New(slog.DiscardHandler)) // no machine code cached: the interpreter
	defer func() { assert.NoError(t, uncached.Close(ctx)) }()

	interpreted, err := uncached.Resolve(ctx, request, true)
	require.NoError(t, err)
	compiled, err := h.Resolve(ctx, request, false)
	require.NoError(t, err)

	assert.Contains(t, string(interpreted), `"react@19.`)
	assert.Equal(t, string(compiled), string(interpreted), "the interpreter answers as the machine code does")
}

func TestHelper_Resolve_MissingMarker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	path, _ := wasmtest.Paths(t)
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	lock, err := os.ReadFile("../../examples/react/js.lock")
	require.NoError(t, err)
	request, err := json.Marshal(map[string]any{
		"reqs":       []string{"react@^19.3.1", "react-dom@^19.3.1", "react-refresh@^0.19.0", "@types/react@^19", "@types/react-dom@^19"},
		"frozen":     true,
		"lock":       string(lock),
		"packuments": map[string]any{},
	})
	require.NoError(t, err)

	cacheDir := t.TempDir()
	h1 := wasm.New(ctx, binary, cacheDir, slog.New(slog.DiscardHandler))
	_, err = h1.Resolve(ctx, request, false)
	require.NoError(t, err)
	require.NoError(t, h1.Close(ctx))

	marker := filepath.Join(cacheDir, h1.ID()+".cached")
	require.FileExists(t, marker)
	require.NoError(t, os.Remove(marker))

	h2 := wasm.New(ctx, binary, cacheDir, slog.New(slog.DiscardHandler))
	defer func() { assert.NoError(t, h2.Close(ctx)) }()

	out, err := h2.Resolve(ctx, request, true)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"react@19.`)
	assert.FileExists(t, marker)
}

func TestHelper_Resolve_NotWasm(t *testing.T) {
	for _, quick := range []bool{false, true} {
		h := wasm.New(t.Context(), []byte("not wasm"), "", slog.New(slog.DiscardHandler))

		_, err := h.Resolve(t.Context(), []byte(`{}`), quick)

		assert.ErrorContains(t, err, "compile wasm", "the module is compiled on first use, quick %v", quick)
	}
}

func TestHelper_Close_Unused(t *testing.T) {
	h := wasm.New(t.Context(), []byte("not wasm"), "", slog.New(slog.DiscardHandler))

	require.NoError(t, h.Close(t.Context()), "a helper never used has nothing to release")

	_, err := h.Compile(t.Context(), "a.tsx", []byte(`export const a = 1;`))
	assert.Error(t, err, "a closed helper must refuse work")
}

func TestHelper_InvalidInputLeavesUsable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	h := wasmtest.Helper(t)

	_, err := h.Compile(ctx, "bad\tname.tsx", []byte(`export const a = 1;`))
	assert.Error(t, err)

	_, err = h.Compile(ctx, "bad.tsx", []byte{0xff, 0xfe})
	assert.Error(t, err)

	code, err := h.Compile(ctx, "ok.tsx", []byte(`export const a: number = 1;`))
	require.NoError(t, err)
	assert.Contains(t, code, "export const a = 1;")
}

// BenchmarkHelper_Resolve_Start is what a frozen resolve costs a new process:
// a new helper, the module made ready, one quick request.
func BenchmarkHelper_Resolve_Start(b *testing.B) {
	path, cache := wasmtest.Paths(b)
	binary, err := os.ReadFile(path)
	require.NoError(b, err)
	lock, err := os.ReadFile("../../examples/react/js.lock")
	require.NoError(b, err)
	request, err := json.Marshal(map[string]any{
		"reqs":   []string{"react@^19.3.1", "react-dom@^19.3.1", "react-refresh@^0.19.0", "@types/react@^19", "@types/react-dom@^19"},
		"frozen": true, "lock": string(lock), "packuments": map[string]any{},
	})
	require.NoError(b, err)
	warm := wasm.New(b.Context(), binary, cache, slog.New(slog.DiscardHandler))
	_, err = warm.Resolve(b.Context(), request, false) // caches the machine code, and marks it
	require.NoError(b, err)
	require.NoError(b, warm.Close(b.Context()))

	cases := map[string]func(b *testing.B) string{
		"interpreter":              func(*testing.B) string { return "" },
		"cached machine code":      func(*testing.B) string { return cache },
		"machine code, not cached": func(b *testing.B) string { return b.TempDir() },
	}
	for name, cacheDir := range cases {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				h := wasm.New(b.Context(), binary, cacheDir(b), slog.New(slog.DiscardHandler))
				quick := name != "machine code, not cached" // as before: the machine code for every request
				_, err := h.Resolve(b.Context(), request, quick)
				require.NoError(b, err)
				require.NoError(b, h.Close(b.Context()))
			}
		})
	}
}

// A request already cancelled does not compile the module, which it would
// wait seconds for.
func TestHelper_CanceledContext(t *testing.T) {
	tests := map[string]func(ctx context.Context, h *wasm.Helper) error{
		"resolve": func(ctx context.Context, h *wasm.Helper) error {
			_, err := h.Resolve(ctx, nil, false)
			return err
		},
		"resolve with the interpreter": func(ctx context.Context, h *wasm.Helper) error {
			_, err := h.Resolve(ctx, nil, true)
			return err
		},
		"compile": func(ctx context.Context, h *wasm.Helper) error {
			_, err := h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
			return err
		},
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			h := wasm.New(t.Context(), []byte("not wasm"), "", slog.New(slog.DiscardHandler)) // compiling it would fail
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			err := call(ctx, h)

			assert.ErrorIs(t, err, context.Canceled)
		})
	}
}
