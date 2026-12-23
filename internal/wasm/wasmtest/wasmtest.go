// Package wasmtest gives tests the compiled helper.
package wasmtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"github.com/foalk-inc/udone/internal/files"
	"github.com/stretchr/testify/assert"
	"io"
	"log/slog"
	"net"
	"net/http"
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

// The compiler that Solid publishes, of the version that the one built from
// internal/solid is of (its Cargo.toml has the revision).
const (
	publishedTarball   = "https://registry.npmjs.org/@solidjs/compiler-wasm32-wasi/-/compiler-wasm32-wasi-2.0.4.tgz"
	publishedIntegrity = "sha512-OlEZ3YFoEezbaYkhHYzuXJd3JNULEMb0rnpvvI5zZQXfaChVRT0xLNdAfcWxke7cjnbUTxrKISkdOAwnVfLTaQ=="
	publishedFile      = "package/compiler.wasm32-wasi.wasm"
)

// Published is Paths for the compiler that Solid publishes, which it fetches
// once. The test is skipped where the registry cannot be reached.
func Published(tb testing.TB) (wasm, cache string) {
	tb.Helper()
	root, err := moduleRoot()
	require.NoError(tb, err)
	name := filepath.Join(root, "target", "solid-published", "2.0.4.wasm")
	if _, err := os.Stat(name); err == nil {
		return name, cacheDir(root)
	}
	res, err := http.Get(publishedTarball)
	var netErr net.Error
	if errors.As(err, &netErr) {
		tb.Skip(err)
	}
	require.NoError(tb, err)
	defer func() { assert.NoError(tb, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(tb, err)
	sum := sha512.Sum512(body)
	require.Equal(tb, publishedIntegrity, "sha512-"+base64.StdEncoding.EncodeToString(sum[:]))
	unzipped, err := gzip.NewReader(bytes.NewReader(body))
	require.NoError(tb, err)
	for archive := tar.NewReader(unzipped); ; {
		header, err := archive.Next()
		require.NoError(tb, err, "%s is in the archive", publishedFile)
		if header.Name != publishedFile {
			continue
		}
		module, err := io.ReadAll(archive)
		require.NoError(tb, err)
		require.NoError(tb, os.MkdirAll(filepath.Dir(name), 0o755))
		_, err = files.Replace(name, module)
		require.NoError(tb, err)
		return name, cacheDir(root)
	}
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
