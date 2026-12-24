// Package wasmtest gives tests the Solid compiler.
package wasmtest

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/stretchr/testify/require"
)

// shared has compiled a file, so that it is known to be there.
var shared = sync.OnceValues(func() (*wasm.Helper, error) {
	dir, err := cacheDir()
	if err != nil {
		return nil, err
	}
	h := wasm.NewPublished(context.Background(), dir, func(string) {}, slog.New(slog.DiscardHandler))
	_, err = h.Compile(context.Background(), "a.tsx", []byte("export {};"))
	return h, err
})

// Helper is the compiler, shared by the tests of one package. It is left
// running until the process exits. The first one ever downloads the compiler:
// the test is skipped if there is no network,
// but in CI, where that would hide what it is to find.
func Helper(tb testing.TB) *wasm.Helper {
	tb.Helper()
	h, err := shared()
	var netErr net.Error
	if errors.As(err, &netErr) && os.Getenv("CI") == "" {
		tb.Skip(err)
	}
	require.NoError(tb, err)
	return h
}

// Paths are the compiler's file and the cache of its machine code, for a test
// that needs a Helper of its own.
func Paths(tb testing.TB) (file, cache string) {
	tb.Helper()
	Helper(tb) // which has it there
	dir, err := cacheDir()
	require.NoError(tb, err)
	return wasm.PublishedFile(dir), filepath.Join(dir, "wazero")
}

// cacheDir takes the place of udone's cache in tests. Every package's tests
// are a process of their own; it spares each making the machine code again.
func cacheDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "target", "wazero-test"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found")
		}
		dir = parent
	}
}
