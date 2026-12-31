// Package vue is a prototype for issue #683, not a feature: it compiles a
// single-file component (.vue) with @vue/compiler-sfc as Vue publishes it on
// npm, run by QuickJS on wazero, so with no Node.js. Nothing in udone uses it.
package vue

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/fastschema/qjs"
)

// The browser build of the compiler, one file with everything it needs: Babel's
// parser, PostCSS and the template compiler.
const (
	compilerVersion = "3.5.48"
	compilerSHA256  = "413ef8355542098642d07e35e7ebde23d2ef37adb2643835fedd9e2afa8ab8e1" // of compilerFile
	compilerArchive = "https://registry.npmjs.org/@vue/compiler-sfc/-/compiler-sfc-" + compilerVersion + ".tgz"
	compilerFile    = "package/dist/compiler-sfc.esm-browser.js"
)

//go:embed compile.js
var compileJS string

// Download gives the compiler from the npm registry, checked by its hash.
func Download(ctx context.Context) (lib []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, compilerArchive, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", compilerArchive, res.Status)
	}
	unzipped, err := gzip.NewReader(res.Body)
	if err != nil {
		return nil, err
	}
	for files := tar.NewReader(unzipped); ; {
		header, err := files.Next()
		if err != nil {
			return nil, fmt.Errorf("%s in %s: %w", compilerFile, compilerArchive, err)
		}
		if header.Name != compilerFile {
			continue
		}
		lib, err := io.ReadAll(io.LimitReader(files, 16<<20))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(lib)
		if hex.EncodeToString(sum[:]) != compilerSHA256 {
			return nil, fmt.Errorf("%s is not the file udone knows by its hash", compilerArchive)
		}
		return lib, nil
	}
}

// Compiler is one QuickJS with the compiler loaded. It compiles one file at a
// time.
type Compiler struct {
	mu sync.Mutex
	rt *qjs.Runtime
}

// New loads lib, as Download gives it. cacheDir keeps QuickJS's machine code.
func New(ctx context.Context, lib []byte, cacheDir string) (*Compiler, error) {
	// QuickJS runs a script, not an ES module with exports: esbuild makes
	// it one that sets the global VueSFC.
	script := api.Transform(string(lib), api.TransformOptions{
		Format: api.FormatIIFE, GlobalName: "VueSFC", Target: api.ES2022,
		MinifySyntax: true, MinifyWhitespace: true,
	})
	if len(script.Errors) > 0 {
		return nil, fmt.Errorf("the Vue compiler: %s", script.Errors[0].Text)
	}
	rt, err := qjs.New(qjs.Option{Context: ctx, CacheDir: cacheDir})
	if err != nil {
		return nil, err
	}
	// btoa is only for the source maps of inline styles, which are not asked for.
	code := "globalThis.btoa = (s) => s;\n" + string(script.Code) + "\nglobalThis.VueSFC = VueSFC;\n" + compileJS
	if _, err := rt.Context().Eval("compiler-sfc.js", qjs.Code(code)); err != nil {
		rt.Close()
		return nil, fmt.Errorf("the Vue compiler: %w", err)
	}
	return &Compiler{rt: rt}, nil
}

// Close frees the QuickJS.
func (c *Compiler) Close() {
	c.rt.Close()
}

// Result is what a .vue file compiles to.
type Result struct {
	Script string   // a module whose default export is the component
	Lang   string   // of Script: "ts" when the file's script is TypeScript, which esbuild strips
	CSS    []string // a sheet for each <style>, scoped ones scoped
}

// Compile compiles source, the file filename. id is the file's own, as the
// hash of its path, and names the attribute of its scoped styles. dev compiles
// it for Vue's HMR.
func (c *Compiler) Compile(source, filename, id string, dev bool) (Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := c.rt.Context().Global().Invoke("udoneCompile", source, filename, id, dev)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", filename, err)
	}
	defer v.Free()
	var r Result
	if err := json.Unmarshal([]byte(v.String()), &r); err != nil {
		return Result{}, fmt.Errorf("%s: %w", filename, err)
	}
	return r, nil
}
