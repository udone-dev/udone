package importmap

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
)

// WorkerBundler bundles the scripts of the app's workers and worklets, each
// with the packages it imports. A browser gives them no import map, so unlike
// the page they cannot load a package by its name. dev and build both bundle
// them, so that a worker runs the same in each.
type WorkerBundler struct {
	Compiler compiler
	AppDir   string
	PkgDir   string            // the unpacked packages of the lock
	Packages []npm.Package     // as locked
	JSR      map[string]string // the JSR packages the app imports, by its names for them
	Plugins  []string
	// Production bundles what build writes: minified, with the packages'
	// production code. Otherwise the bundle carries its source map.
	Production bool
	// Module readies code, the compiled module of the app file name, as the
	// page's are, with each import naming a file as the browser would.
	Module func(name, code string) (string, error)
}

// WorkerBundle is what WorkerBundler.Bundle makes.
type WorkerBundle struct {
	Code  string
	Legal string // the legal comments of what it holds, in production
	// Warnings are for what the user should know: a file that a package's
	// module names beside itself, which is not beside the bundle.
	Warnings []string
}

// besideURL matches a URL of a file that a module names beside itself.
var besideURL = regexp.MustCompile("new\\s+URL\\(\\s*[\"'`](\\.{0,2}/?[^\"'`$:]+)[\"'`]\\s*,\\s*import\\.meta\\.url")

// beside are the files the packages' modules of a bundle name beside
// themselves: the name each is given, by the module, below the tree.
type beside struct {
	mu    sync.Mutex // esbuild loads modules at once
	named map[string][]string
}

func (b *beside) note(module string, source []byte) {
	for _, m := range besideURL.FindAllSubmatch(source, -1) {
		b.mu.Lock()
		b.named[module] = append(b.named[module], string(m[1]))
		b.mu.Unlock()
	}
}

// warnings are those for the files that code, the bundle, still names.
func (b *beside) warnings(worker, code string) []string {
	var all []string
	for _, module := range slices.Sorted(maps.Keys(b.named)) {
		for _, name := range slices.Compact(b.named[module]) {
			if strings.Contains(code, name) {
				all = append(all, fmt.Sprintf("worker %s: %s loads %s from beside itself, which udone does not put beside a worker yet: "+
					"copy it into src, and give the package its URL, new URL(\"./%s\", import.meta.url), if it takes one", worker, module, name, path.Base(name)))
			}
		}
	}
	return all
}

// Bundle bundles the module of the app at name, as src/w.ts.
func (w *WorkerBundler) Bundle(ctx context.Context, name string) (WorkerBundle, error) {
	appDir, pkgDir := compat.Real(w.AppDir), compat.Real(w.PkgDir)
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return WorkerBundle{}, err
	}
	conditions, nodeEnv := []string{"development"}, "development"
	if w.Production {
		conditions, nodeEnv = nil, "production"
	}
	named := &beside{named: map[string][]string{}}
	options := api.BuildOptions{
		EntryPoints:   []string{compat.File(appDir, locals, name)},
		AbsWorkingDir: appDir,
		NodePaths:     []string{pkgDir},
		Bundle:        true, Write: false, Outdir: appDir,
		Platform: api.PlatformBrowser, Format: api.FormatESModule, Charset: api.CharsetUTF8,
		Conditions: conditions, Define: map[string]string{"process.env.NODE_ENV": `"` + nodeEnv + `"`},
		Alias:         w.JSR,
		TsconfigRaw:   compat.Tsconfig(appDir),
		LegalComments: api.LegalCommentsNone,
		LogLevel:      api.LogLevelSilent,
		Plugins:       []api.Plugin{w.plugin(ctx, appDir, pkgDir, locals, conditions, named)},
	}
	if w.Production {
		options.MinifyWhitespace, options.MinifyIdentifiers, options.MinifySyntax = true, true, true
		options.LegalComments = api.LegalCommentsExternal
	} else {
		options.Sourcemap = api.SourceMapInline
	}
	result := api.Build(options)
	if len(result.Errors) > 0 {
		return WorkerBundle{}, buildError(appDir, appDir, result.Errors[0])
	}
	var made WorkerBundle
	for _, file := range result.OutputFiles {
		if strings.HasSuffix(file.Path, ".LEGAL.txt") {
			made.Legal = string(file.Contents)
		} else {
			made.Code = string(file.Contents)
		}
	}
	made.Warnings = named.warnings(name, made.Code)
	if strings.Contains(made.Code, "process.env") {
		// As the page has it: see processShim.
		made.Code = `globalThis.process??={env:{NODE_ENV:"` + nodeEnv + `"}};` + made.Code
	}
	return made, nil
}

// plugin resolves and loads the app's modules as the page's are, and the
// packages from pkgDir.
func (w *WorkerBundler) plugin(ctx context.Context, appDir, pkgDir string, locals []localpkg.Package, conditions []string, named *beside) api.Plugin {
	return api.Plugin{Name: "worker", Setup: func(b api.PluginBuild) {
		if slices.Contains(w.Plugins, PreactCompatPlugin) {
			b.OnResolve(api.OnResolveOptions{Filter: compatFilter}, toPreactCompat(b))
		}
		b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			if _, ok := args.PluginData.(inTreeData); ok || compat.Probing(args) || args.Kind == api.ResolveEntryPoint {
				return api.OnResolveResult{}, nil
			}
			if strings.Contains(args.Path, "://") {
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			}
			bare := !strings.HasPrefix(args.Path, ".") && !strings.HasPrefix(args.Path, "/")
			if bare {
				if target, ok, err := resolveGitPackage(pkgDir, w.Packages, args.Path, conditions); ok {
					return api.OnResolveResult{Path: target}, err
				}
			}
			if rel, err := filepath.Rel(pkgDir, args.Importer); err == nil && filepath.IsLocal(rel) {
				return api.OnResolveResult{}, nil // a package's own import
			}
			if bare {
				return fromTree(b, pkgDir, args), nil
			}
			importer, ok := compat.Name(appDir, locals, args.Importer)
			if !ok {
				return api.OnResolveResult{}, nil
			}
			name, ok := compat.ResolveURL(importer, args.Path)
			if !ok {
				return api.OnResolveResult{}, fmt.Errorf("%s imports %q, which is not a file of the app", importer, args.Path)
			}
			if path.Ext(strings.TrimSuffix(name, ".js")) == ".css" {
				return api.OnResolveResult{}, fmt.Errorf("%s imports %q: a worker has no page to style", importer, args.Path)
			}
			return api.OnResolveResult{Path: compat.File(appDir, locals, name)}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `\.(tsx?|jsx|m?js)$`, Namespace: "file"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			if rel, err := filepath.Rel(pkgDir, args.Path); err == nil && filepath.IsLocal(rel) {
				source, err := os.ReadFile(args.Path)
				if err != nil {
					return api.OnLoadResult{}, err
				}
				named.note(filepath.ToSlash(rel), source)
				return api.OnLoadResult{}, nil // for esbuild to load
			}
			name, ok := compat.Name(appDir, locals, args.Path)
			if !ok {
				return api.OnLoadResult{}, nil
			}
			source, err := os.ReadFile(args.Path)
			if err != nil {
				return api.OnLoadResult{}, err
			}
			code := string(source)
			if Compiled(path.Ext(name)) {
				if code, err = w.Compiler.Compile(ctx, path.Base(name), source); err != nil {
					return api.OnLoadResult{}, err
				}
			}
			if code, err = w.Module(name, code); err != nil {
				return api.OnLoadResult{}, fmt.Errorf("%s: %w", name, err)
			}
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS, ResolveDir: filepath.Dir(args.Path)}, nil
		})
	}}
}
