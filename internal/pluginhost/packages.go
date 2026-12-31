package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/npm"
)

// entries are the files, below pkgDir, that the packages' names lead to in a
// browser, as esbuild resolves them for one (exports with "browser" and
// "import", or the browser, module and main fields), so that a package's own
// modules may import another package by its bare name, as napi-rs loaders
// import @napi-rs/wasm-runtime. A package with no entry is left out.
func entries(pkgDir string, packages []npm.Package) (map[string]string, error) {
	var stdin strings.Builder
	for _, p := range packages {
		fmt.Fprintf(&stdin, "import %s;\n", importmap.Quote(p.Name))
	}
	found := map[string]string{}
	var mu sync.Mutex // esbuild resolves at once
	type asked struct{}
	result := api.Build(api.BuildOptions{
		Stdin:         &api.StdinOptions{Contents: stdin.String(), ResolveDir: pkgDir},
		NodePaths:     []string{pkgDir},
		Bundle:        true,
		Write:         false,
		Platform:      api.PlatformBrowser,
		Format:        api.FormatESModule,
		Conditions:    []string{}, // not "module", which bundlers alone take
		LogLevel:      api.LogLevelSilent,
		AbsWorkingDir: pkgDir,
		Plugins: []api.Plugin{{Name: "entries", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if _, ok := args.PluginData.(asked); ok || args.Importer != "<stdin>" {
					return api.OnResolveResult{}, nil
				}
				r := b.Resolve(args.Path, api.ResolveOptions{ResolveDir: pkgDir, Kind: args.Kind, PluginData: asked{}})
				if len(r.Errors) == 0 && r.Namespace == "file" {
					if rel, err := filepath.Rel(pkgDir, r.Path); err == nil && filepath.IsLocal(rel) {
						mu.Lock()
						found[args.Path] = filepath.ToSlash(rel)
						mu.Unlock()
					}
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
		}}},
	})
	if len(result.Errors) > 0 {
		return nil, errors.New(result.Errors[0].Text)
	}
	return found, nil
}

// workers serves, bundled with udone's own worker bundler, the scripts that
// the packages' modules start as workers: a browser gives a worker no import
// map, so it cannot load the packages its script imports by name. A request
// is a worker's when the browser says so (Sec-Fetch-Dest). The script is
// named as the package's module names it: beside itself, which gives
// /npm/i/name@version/file, or, as napi-rs loaders do for a bundler to
// rewrite, by its package's name below the module's directory. Anything
// else goes to next.
type workers struct {
	ctx      context.Context
	pkgDir   string
	packages []npm.Package
	next     http.Handler

	mu      sync.Mutex
	bundles map[string]string // by the script's path below pkgDir
}

func (wk *workers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Sec-Fetch-Dest") != "worker" {
		wk.next.ServeHTTP(w, r)
		return
	}
	name, ok := wk.script(r.URL.Path)
	if !ok {
		wk.next.ServeHTTP(w, r)
		return
	}
	code, err := wk.bundle(name)
	if err != nil {
		http.Error(w, fmt.Sprintf("bundle the worker %s: %v", name, err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write([]byte(code)) // not actionable: the worker sees its own failure
}

// script is the file below pkgDir that the URL path, below the npm prefix,
// names, if it is one.
func (wk *workers) script(urlPath string) (string, bool) {
	for _, p := range wk.packages {
		rest, ok := strings.CutPrefix(urlPath, p.Name+"@"+p.Version+"/")
		if !ok {
			continue
		}
		for _, name := range []string{p.Name + "/" + rest, rest} {
			name = path.Clean(name)
			if !fs.ValidPath(name) {
				continue
			}
			if info, err := os.Stat(filepath.Join(wk.pkgDir, filepath.FromSlash(name))); err == nil && !info.IsDir() {
				return name, true
			}
		}
	}
	return "", false
}

func (wk *workers) bundle(name string) (string, error) {
	wk.mu.Lock()
	defer wk.mu.Unlock()
	if code, ok := wk.bundles[name]; ok {
		return code, nil
	}
	// The tree stands in for the app: the script is a file of it, and so
	// every module the bundle holds is a package's.
	b := importmap.WorkerBundler{AppDir: wk.pkgDir, PkgDir: wk.pkgDir, Packages: wk.packages, Production: true}
	made, err := b.Bundle(wk.ctx, name)
	if err != nil {
		return "", err
	}
	wk.bundles[name] = made.Code
	return made.Code, nil
}
