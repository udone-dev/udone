package wasm_test

import (
	"context"
	"flag"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// solidSources are the TSX files of this repository's apps with Solid.
func solidSources(tb testing.TB) map[string][]byte {
	tb.Helper()
	sources := map[string][]byte{}
	for _, dir := range []string{"web", "examples/solid", "demos/solid"} {
		root := filepath.Join("..", "..", dir, "src")
		require.NoError(tb, filepath.WalkDir(root, func(name string, _ fs.DirEntry, err error) error {
			if err != nil || filepath.Ext(name) != ".tsx" {
				return err
			}
			source, err := os.ReadFile(name)
			sources[filepath.ToSlash(name)] = []byte(strings.ReplaceAll(string(source), "\r\n", "\n"))
			return err
		}))
	}
	require.NotEmpty(tb, sources)
	return sources
}

// Every file of the repository compiles, several at once, as in a build, and
// to the same as one by one.
func TestHelper_Compile_Sources(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := wasmtest.Helper(t)
	sources := solidSources(t)
	var together sync.Map
	var wg sync.WaitGroup
	for name, source := range sources {
		wg.Go(func() {
			code, err := h.Compile(ctx, name, source)
			assert.NoError(t, err, name)
			together.Store(name, code)
		})
	}
	wg.Wait()
	for name, source := range sources {
		alone, err := h.Compile(ctx, name, source)
		require.NoError(t, err, name)
		code, _ := together.Load(name)
		assert.Equal(t, alone, code, name)
	}
}

// What the example's component compiles to, which a new version of the
// compiler may change: look at the difference, then run with -update.
func TestHelper_Compile_Golden(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	h := wasmtest.Helper(t)
	source, err := os.ReadFile(filepath.Join("..", "..", "examples", "solid", "src", "Counter.tsx"))
	require.NoError(t, err)
	source = []byte(strings.ReplaceAll(string(source), "\r\n", "\n"))
	development, err := h.Compile(ctx, "src/Counter.tsx", source)
	require.NoError(t, err)
	production, err := h.Production().Compile(ctx, "src/Counter.tsx", source)
	require.NoError(t, err)

	for name, got := range map[string]string{"development.js": development, "production.js": production} {
		file := filepath.Join("testdata", name)
		if *update {
			require.NoError(t, os.WriteFile(file, []byte(got), 0o644))
		}
		want, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.Equal(t, strings.ReplaceAll(string(want), "\r\n", "\n"), got, name)
	}
}

var update = flag.Bool("update", false, "write testdata from what the compiler gives")

func TestHelper_Compile_SyntaxError(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	h := wasmtest.Helper(t)

	_, err := h.Compile(ctx, "bad.tsx", []byte(`const a = <div>`))
	assert.EqualError(t, err, "Unexpected token")

	code, err := h.Compile(ctx, "good.tsx", []byte("export const a: string = 'é\u00a0日本';"))
	require.NoError(t, err, "the instance is still good")
	assert.Equal(t, `export const a = "\xE9\xA0\u65E5\u672C";`+"\n", code)
}

// The machine code of what the compiler needs beside it is cached too, and an
// entry that cannot be used does not fail the load, as for the compiler's own.
func TestHelper_Compile_CacheEntriesUnusable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	path, _ := wasmtest.Paths(t)
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	filled := t.TempDir()
	first := wasm.New(ctx, binary, filled, slog.New(slog.DiscardHandler))
	_, err = first.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	require.NoError(t, err)
	require.NoError(t, first.Close(ctx))
	entries, err := filepath.Glob(filepath.Join(filled, "wazero-*", "*"))
	require.NoError(t, err)
	require.Len(t, entries, 2, "the compiler, and the module with its memory")

	for _, entry := range entries { // each in turn a directory, which can be neither read nor replaced
		kept, err := os.ReadFile(entry)
		require.NoError(t, err)
		require.NoError(t, os.Remove(entry))
		require.NoError(t, os.MkdirAll(filepath.Join(entry, "x"), 0o755))
		h := wasm.New(ctx, binary, filled, slog.New(slog.DiscardHandler))

		_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))

		assert.NoError(t, err)
		assert.NoError(t, h.Close(ctx))
		require.NoError(t, os.RemoveAll(entry))
		require.NoError(t, os.WriteFile(entry, kept, 0o644))
	}
}

// A module that is not what udone takes it for is an error, not a crash, and
// leaves nothing that Close would wait for.
func TestHelper_Compile_AnotherModule(t *testing.T) {
	// (module (import "env" "f" (func)) (import "env" "memory" (memory 1)))
	module := []byte("\x00asm\x01\x00\x00\x00" + "\x01\x04\x01\x60\x00\x00" + "\x02\x17\x02" + "\x03env\x01f\x00\x00" + "\x03env\x06memory\x02\x00\x01")
	h := wasm.New(t.Context(), module, "", slog.New(slog.DiscardHandler))

	_, err := h.Compile(t.Context(), "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorContains(t, err, "it has no napi_register_wasm_v1")
	assert.NoError(t, h.Close(t.Context()))
}
