package wasm_test

import (
	"context"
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
}

// A udone built without the compiler says so once a file needs it.
func TestHelper_Compile_None(t *testing.T) {
	h := wasm.New(t.Context(), nil, "", slog.New(slog.DiscardHandler))

	_, err := h.Compile(t.Context(), "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorContains(t, err, "set UDONE_WASM")
	assert.NoError(t, h.Close(t.Context()))
}

func TestHelper_Compile_NotWasm(t *testing.T) {
	h := wasm.New(t.Context(), []byte("not wasm"), "", slog.New(slog.DiscardHandler))

	_, err := h.Compile(t.Context(), "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorContains(t, err, "compile wasm", "the module is compiled on first use")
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

// A request already cancelled does not compile the module, which it would
// wait seconds for.
func TestHelper_CanceledContext(t *testing.T) {
	h := wasm.New(t.Context(), []byte("not wasm"), "", slog.New(slog.DiscardHandler)) // compiling it would fail
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorIs(t, err, context.Canceled)
}
