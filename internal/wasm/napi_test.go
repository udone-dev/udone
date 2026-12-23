package wasm_test

import (
	"context"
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

// published is a helper with the compiler that Solid publishes, of the
// version that the one built here is of.
func published(tb testing.TB) *wasm.Helper {
	tb.Helper()
	path, cache := wasmtest.Published(tb)
	binary, err := os.ReadFile(path)
	require.NoError(tb, err)
	h := wasm.New(tb.Context(), binary, cache, slog.New(slog.DiscardHandler))
	tb.Cleanup(func() { assert.NoError(tb, h.Close(context.Background())) })
	return h
}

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

// The compiler that Solid publishes gives what the one built here does, on
// every file of the repository, several at once, as a build compiles.
func TestPublished_AsBuilt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	official, built := published(t), wasmtest.Helper(t)
	var wg sync.WaitGroup
	for name, source := range solidSources(t) {
		wg.Go(func() {
			for mode, compilers := range map[string][2]interface {
				Compile(ctx context.Context, name string, source []byte) (string, error)
			}{"development": {official, built}, "production": {official.Production(), built.Production()}} {
				got, err := compilers[0].Compile(ctx, name, source)
				assert.NoError(t, err, "%s, %s", name, mode)
				want, err := compilers[1].Compile(ctx, name, source)
				assert.NoError(t, err, "%s, %s", name, mode)
				assert.Equal(t, want, got, "%s, %s", name, mode)
			}
		})
	}
	wg.Wait()
}

func TestPublished_SyntaxError(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	h := published(t)

	_, err := h.Compile(ctx, "bad.tsx", []byte(`const a = <div>`))
	require.Error(t, err)
	_, want := wasmtest.Helper(t).Compile(ctx, "bad.tsx", []byte(`const a = <div>`))
	assert.EqualError(t, err, want.Error())

	source := []byte("export const a: string = 'é\u00a0日本';")
	code, err := h.Compile(ctx, "good.tsx", source)
	require.NoError(t, err, "the instance is still good")
	same, err := wasmtest.Helper(t).Compile(ctx, "good.tsx", source)
	require.NoError(t, err)
	assert.Equal(t, same, code)
}

// The machine code of what the compiler needs beside it is cached too, and an
// entry that cannot be used does not fail the load, as for the compiler's own.
func TestPublished_CacheEntriesUnusable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	path, _ := wasmtest.Published(t)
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
func TestPublished_AnotherModule(t *testing.T) {
	// (module (import "env" "f" (func)) (import "env" "memory" (memory 1)))
	module := []byte("\x00asm\x01\x00\x00\x00" + "\x01\x04\x01\x60\x00\x00" + "\x02\x17\x02" + "\x03env\x01f\x00\x00" + "\x03env\x06memory\x02\x00\x01")
	h := wasm.New(t.Context(), module, "", slog.New(slog.DiscardHandler))

	_, err := h.Compile(t.Context(), "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorContains(t, err, "it has no napi_register_wasm_v1")
	assert.NoError(t, h.Close(t.Context()))
}
