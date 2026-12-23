package wasm

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/foalk-inc/udone/internal/files"
)

// The compiler that Solid publishes on npm (ADR 0019). A new version is taken
// by its number and its hash, once the tests pass with it: it may ask its
// host for more than napi.go has.
const (
	publishedVersion = "2.0.4"
	publishedSHA256  = "89dec0732ee19bdfb6e4c2e317749d7844ba3fad2ccc330db6a05d51f7446351" // of publishedFile
	publishedArchive = "https://registry.npmjs.org/@solidjs/compiler-wasm32-wasi/-/compiler-wasm32-wasi-" + publishedVersion + ".tgz"
	publishedFile    = "package/compiler.wasm32-wasi.wasm"
	publishedMaxSize = 64 << 20 // about ten times what it is
)

// PublishedFile is where NewPublished keeps the compiler in cacheDir.
func PublishedFile(cacheDir string) string {
	return filepath.Join(cacheDir, "solid", publishedVersion+".wasm")
}

// NewPublished returns the helper for the compiler that Solid publishes, kept
// in cacheDir with its machine code. The first Compile downloads it if it is
// not there, and calls downloading before.
func NewPublished(ctx context.Context, cacheDir string, downloading func(version string), log *slog.Logger) *Helper {
	name := PublishedFile(cacheDir)
	return newHelper(ctx, publishedSHA256, func() ([]byte, error) {
		module, err := os.ReadFile(name)
		if err == nil && isPublished(module) {
			return module, nil
		}
		downloading(publishedVersion)
		module, err = download(ctx)
		if err != nil {
			return nil, fmt.Errorf("the Solid compiler: %w", err)
		}
		// Kept for the next command; this one has it either way.
		if err := keep(name, module); err != nil {
			log.Warn("the Solid compiler is not kept, and is downloaded again next time", "error", err)
		}
		return module, nil
	}, filepath.Join(cacheDir, "wazero"), log)
}

func isPublished(module []byte) bool {
	sum := sha256.Sum256(module)
	return hex.EncodeToString(sum[:]) == publishedSHA256
}

func keep(name string, module []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	_, err := files.Replace(name, module)
	return err
}

// download gives the compiler from the npm registry, or an error if it is not
// the one of publishedSHA256.
func download(ctx context.Context) (module []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, publishedArchive, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", publishedArchive, res.Status)
	}
	unzipped, err := gzip.NewReader(res.Body)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", publishedArchive, err)
	}
	for archive := tar.NewReader(unzipped); ; {
		header, err := archive.Next()
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", publishedArchive, publishedFile, err)
		}
		if header.Name != publishedFile {
			continue
		}
		module, err := io.ReadAll(io.LimitReader(archive, publishedMaxSize))
		if err != nil {
			return nil, fmt.Errorf("download %s: %w", publishedArchive, err)
		}
		if !isPublished(module) {
			return nil, fmt.Errorf("%s is not the file udone knows by its hash, so it was not run", publishedArchive)
		}
		return module, nil
	}
}
