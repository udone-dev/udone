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
	"time"

	"github.com/foalk-inc/udone/internal/files"
	"github.com/foalk-inc/udone/internal/offline"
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
	return newHelper(ctx, publishedSHA256, func(ctx context.Context) ([]byte, error) {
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

// registry has a time limit, for a connection that stalls. Its transport is
// net/http's default, which -offline replaces.
var registry = &http.Client{Timeout: 2 * time.Minute}

const downloadAttempts = 3

// download gives the compiler from the npm registry, asking again after what
// may go better the next time: a network error, a 5xx and a 429.
func download(ctx context.Context) (module []byte, err error) {
	for attempt := range downloadAttempts {
		select {
		case <-ctx.Done():
			return nil, errors.Join(err, ctx.Err())
		case <-time.After(time.Duration(attempt) * time.Second):
		}
		var again bool
		if module, again, err = downloadOnce(ctx); err == nil || !again {
			return module, err
		}
	}
	return nil, err
}

// downloadOnce also reports whether asking again may give another answer.
func downloadOnce(ctx context.Context) (module []byte, again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, publishedArchive, nil)
	if err != nil {
		return nil, false, err
	}
	res, err := registry.Do(req)
	if err != nil {
		return nil, !errors.Is(err, offline.Err), err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		again := res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests
		return nil, again, fmt.Errorf("download %s: %s", publishedArchive, res.Status)
	}
	module, err = extract(res.Body)
	if err != nil {
		return nil, true, fmt.Errorf("download %s: %w", publishedArchive, err)
	}
	if !isPublished(module) {
		return nil, false, fmt.Errorf("%s is not the file udone knows by its hash, so it was not run", publishedArchive)
	}
	return module, false, nil
}

// extract gives publishedFile of an archive.
func extract(archive io.Reader) ([]byte, error) {
	unzipped, err := gzip.NewReader(archive)
	if err != nil {
		return nil, err
	}
	for files := tar.NewReader(unzipped); ; {
		header, err := files.Next()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", publishedFile, err)
		}
		if header.Name == publishedFile {
			return io.ReadAll(io.LimitReader(files, publishedMaxSize))
		}
	}
}

// DownloadForBrowser gives the compiler with its memory a plain one: a shared
// one needs a page that is isolated from other origins.
func DownloadForBrowser(ctx context.Context) ([]byte, error) {
	module, err := download(ctx)
	if err != nil {
		return nil, err
	}
	return unshared(module), nil
}
