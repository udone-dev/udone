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
