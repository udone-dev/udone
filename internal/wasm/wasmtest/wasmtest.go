// Package wasmtest gives tests the compiled helper.
package wasmtest

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/stretchr/testify/require"
)

var shared = sync.OnceValues(func() (*wasm.Helper, error) {
	root, err := moduleRoot()
	if err != nil {
		return nil, err
	}
	binary, err := os.ReadFile(wasmPath(root))
	if err != nil {
		return nil, err
	}
	return wasm.New(context.Background(), binary, cacheDir(root), slog.New(slog.DiscardHandler)), nil
})

// Helper is the compiled WASM, shared by the tests of one package. It is left
// running until the process exits.
func Helper(tb testing.TB) *wasm.Helper {
	tb.Helper()
	h, err := shared()
	require.NoError(tb, err, "build the WASM first (see README), or set UDONE_WASM")
	return h
}

// Paths are solid.wasm and the cache of its machine code, for a test
// that needs a Helper of its own.
func Paths(tb testing.TB) (wasm, cache string) {
	tb.Helper()
	root, err := moduleRoot()
	require.NoError(tb, err)
	return wasmPath(root), cacheDir(root)
}

func wasmPath(root string) string {
	if path := os.Getenv("UDONE_WASM"); path != "" {
		return path
	}
	return filepath.Join(root, "target", "wasm32-wasip1", "release", "solid.wasm")
}

// Every package's tests are a process of their own; the cache spares each of
// them compiling the module again.
func cacheDir(root string) string {
	return filepath.Join(root, "target", "wazero-test")
}

func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found")
		}
		dir = parent
	}
}
