package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/importmap"
)

// packageNamespace is esbuild's namespace for package files read from codes
// while joining ES modules.
const packageNamespace = "udone-package"

// esImport is a relative import of a package's ES module: the file it loads,
// or "" if it names no file of the record, and whether it is an import().
type esImport struct {
	target  string
	dynamic bool
}

// joinESModules writes the ES module files of a package that only one of the
// package's own modules reaches into that module, as joinedFiles does for
// CommonJS: the page then requests a module per package entry rather than per
// file. codes holds each file's minified code, and gets each joined module in
// place of the module's file, without the files joined to it, which it
// returns. made, which it changes, gets each wrapper's joined module, and
// held, by each module it joins, the files whose code esbuild kept in it.
//
// A file keeps a module of its own if the import map names it, if a
// CommonJS module or a file of another package imports it, if an import()
// loads it, or if it reads import.meta, whose URL would change; so does a
// file that more than one such module reaches, so that it still runs once
// and every module that imports it shares its state, as Solid's packages
// share their reactive owner. The import map still points every specifier
// at the same URL, and a module imports the files of other modules by their
// URLs and packages by their specifiers.
//
// The wrapper of a barrel is a module too, which reaches the files it
// imports: the files only it reaches are written into it, so that a page
// that imports 70 icons loads one module for them, holding those icons and
// no others. The map then names those files no more.
//
// A module that imports a file outside it now loads it before any of the
// files joined to it, rather than in the order of the imports, as any
// bundler that splits code does. A module that is in a cycle of imports with
// another module keeps its files apart, since there the order would change
// more than that. So does every file of a package that loads files by a
// pattern, as import(`./locale/${name}.js`) does: the files it may load are
// not known, and each must stay at its own URL.
//
// With a shaker, the modules of packages that declare their side effects
// are left for its run to write, which shakes them to hold only what the
// modules that import them take: see shaker.run.
func joinESModules(ctx context.Context, codes map[string][]byte, held map[string][]string, made *importmap.Map, shake *shaker) ([]string, error) {
	var files []string
	for file := range codes {
		if _, commonJS := made.Requires[file]; !commonJS && isScript(file) {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	if len(files) == 0 {
		return nil, nil
	}
	imports, patterned, err := esImports(files, codes, made)
	if err != nil {
		return nil, err
	}
	isES := make(map[string]bool, len(files))
	for _, file := range files {
		isES[file] = true
	}
	wrapped := map[string]bool{} // the specifiers only wrappers import
	for _, b := range made.Barrels {
		for _, specifier := range b.Files() {
			wrapped[specifier] = true
		}
	}
	own := map[string]bool{}
	for specifier, file := range made.Imports {
		if !wrapped[specifier] {
			own[file] = true
		}
	}
	for _, requires := range made.Requires {
		for _, target := range requires {
			own[target] = true
		}
	}
	// What loads a file by other than a static relative import of its own
	// package: it is written even if no module imports it once shaken.
	pinned := maps.Clone(own)
	edges := make(map[string][]string, len(files))
	for _, file := range files {
		edges[file] = nil
		if patterned[packageDir(file)] || bytes.Contains(codes[file], []byte("import.meta")) {
			own[file] = true
		}
		for _, imp := range imports[file] {
			switch {
			case imp.target == "":
				own[file] = true // the import stays as written, relative to the file
			case imp.dynamic, packageDir(imp.target) != packageDir(file):
				own[imp.target], pinned[imp.target] = true, true
			case isES[imp.target]:
				edges[file] = append(edges[file], imp.target)
			}
		}
	}
	wrappers := map[string]string{} // by the name of its module in edges
	for specifier, b := range made.Barrels {
		module := importmap.BarrelPath(specifier) // no package file, which has a version
		wrappers[module] = specifier
		own[module], pinned[module] = true, true
		edges[module] = nil
		for _, imported := range b.Files() {
			if target := made.Imports[imported]; isES[target] {
				edges[module] = append(edges[module], target)
			} else {
				own[target] = true
			}
		}
	}
	modules := groupFiles(edges, own)
	for {
		looped := false
		for module, joined := range modules {
			if len(joined) > 0 && inCycle(module, modules, imports) {
				looped = true
				for _, f := range joined {
					own[f] = true
				}
			}
		}
		if !looped {
			break
		}
		modules = groupFiles(edges, own)
	}
	published, recorded := maps.Clone(codes), maps.Clone(made.Barrels)
	var shaken map[string]*shakeable
	if shake != nil {
		// A package that loads files by a pattern may load any of them
		// whole, which no importer's code says: none of its modules is
		// shaken.
		declared := maps.Clone(shake.effects)
		for dir := range patterned {
			delete(declared, dir)
		}
		shaken = shakeables(modules, wrappers, isES, codes, held, published, recorded, made, declared)
	}
	// The modules that join files, but for those a shaker writes: they are
	// joined only once, shaken or not. Each ES module is bundled apart from
	// the others, at once; the wrappers one at a time, for each adds to the
	// map.
	type join struct {
		module string
		code   []byte
		held   []string
		err    error
	}
	var joins []*join
	var removed []string
	for _, module := range slices.Sorted(maps.Keys(modules)) {
		joined := modules[module]
		if len(joined) == 0 {
			continue
		}
		for _, f := range joined {
			delete(codes, f)
		}
		removed = append(removed, joined...)
		if shaken[module] == nil {
			joins = append(joins, &join{module: module})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for _, j := range joins {
			if specifier, ok := wrappers[j.module]; ok {
				b := made.Barrels[specifier]
				j.code, j.held, j.err = wrapperModule(specifier, b, wrapperFiles(b, made), modules[j.module], published, made, nil)
			}
		}
	})
	for _, j := range joins {
		if _, ok := wrappers[j.module]; !ok {
			wg.Go(func() { j.code, j.held, j.err = esModule(j.module, modules[j.module], published, made, nil) })
		}
	}
	wg.Wait()
	for _, j := range joins {
		if j.err != nil {
			return nil, j.err
		}
		held[j.module] = j.held
		if specifier, ok := wrappers[j.module]; ok {
			b := made.Barrels[specifier]
			b.Module = string(j.code)
			made.Barrels[specifier] = b
		} else {
			codes[j.module] = j.code
		}
	}
	if shake != nil {
		shake.made, shake.published = made, published
		err := shake.prepare(shaken, pinned, imports, func() map[string][]byte {
			written := map[string][]byte{}
			for file, code := range codes {
				if isScript(file) {
					written[file] = code
				}
			}
			for module, specifier := range wrappers {
				written[module] = []byte(made.Barrels[specifier].Module)
			}
			return written
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(removed)
	// Only a wrapper imported a joined file by a specifier, and holds it now.
	maps.DeleteFunc(made.Imports, func(_, file string) bool { return slices.Contains(removed, file) })
	return removed, nil
}

// inCycle reports whether the module, with the files modules joins to it,
// imports another module that imports it in turn, through any others.
func inCycle(module string, modules map[string][]string, imports map[string][]esImport) bool {
	of := map[string]string{} // a file -> the module it is written in
	for mod, joined := range modules {
		of[mod] = mod
		for _, f := range joined {
			of[f] = mod
		}
	}
	next := func(mod string) []string {
		var out []string
		for _, f := range append([]string{mod}, modules[mod]...) {
			for _, imp := range imports[f] {
				if to, ok := of[imp.target]; ok && !imp.dynamic && to != mod {
					out = append(out, to)
				}
			}
		}
		return out
	}
	seen := map[string]bool{}
	stack := next(module)
	for len(stack) > 0 {
		mod := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if mod == module {
			return true
		}
		if !seen[mod] {
			seen[mod] = true
			stack = append(stack, next(mod)...)
		}
	}
	return false
}

// relativeFile is the file of the record that the import specifier names
// from the package file importer, if it is a relative import that names one,
// as written or through a redirect.
func relativeFile(made *importmap.Map, importer, specifier string) (string, bool) {
	if !strings.HasPrefix(specifier, "./") && !strings.HasPrefix(specifier, "../") {
		return "", false
	}
	written := path.Join(path.Dir(importer), specifier)
	if _, ok := made.Integrity[written]; ok {
		return written, true
	}
	if to, ok := made.Redirects[written]; ok {
		return to, true
	}
	return "", false
}

// esImports finds the relative imports of each ES module file, from its code
// in codes. A bare specifier names a package, which the import map resolves,
// so it is not one. It also gives the packages, by packageDir, with a file
// that imports or requires files by a pattern, as import(`./${name}.js`)
// does, which esbuild reads as a glob it cannot resolve here.
func esImports(files []string, codes map[string][]byte, made *importmap.Map) (map[string][]esImport, map[string]bool, error) {
	var mu sync.Mutex
	imports := map[string][]esImport{}
	// Each entry has an output of its own name: by their own, index.js and
	// index.mjs would both be written as index.js, which esbuild refuses.
	entries := make([]api.EntryPoint, len(files))
	for i, file := range files {
		entries[i] = api.EntryPoint{InputPath: file, OutputPath: strconv.Itoa(i)}
	}
	result := api.Build(api.BuildOptions{
		EntryPointsAdvanced: entries,
		Bundle:              true,
		Write:               false,
		Format:              api.FormatESModule,
		Outdir:              "out",
		LogLevel:            api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "udone-imports", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint {
					return api.OnResolveResult{Path: args.Path, Namespace: packageNamespace}, nil
				}
				if !strings.HasPrefix(args.Path, ".") {
					return api.OnResolveResult{Path: args.Path, External: true}, nil
				}
				imp := esImport{dynamic: args.Kind == api.ResolveJSDynamicImport}
				if target, ok := relativeFile(made, args.Importer, args.Path); ok && (imp.dynamic || args.Kind == api.ResolveJSImportStatement) {
					imp.target = target
				}
				mu.Lock()
				defer mu.Unlock()
				imports[args.Importer] = append(imports[args.Importer], imp)
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: packageNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				code := string(codes[args.Path])
				return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS}, nil
			})
		}}},
	})
	patterned := map[string]bool{}
	for _, m := range result.Errors {
		file, ok := "", false
		if m.Location != nil {
			file, ok = strings.CutPrefix(m.Location.File, packageNamespace+":")
		}
		// The plugin resolves every import but those by a pattern.
		if !ok || m.PluginName != "" || !strings.HasPrefix(m.Text, "Could not resolve ") {
			return nil, nil, errors.New(m.Text)
		}
		patterned[packageDir(file)] = true
	}
	for file := range imports {
		slices.SortFunc(imports[file], func(a, b esImport) int { return strings.Compare(a.target, b.target) })
	}
	return imports, patterned, nil
}

// wrapperFiles maps the specifiers by which the wrapper b imports files of
// the record to those files.
func wrapperFiles(b importmap.Barrel, made *importmap.Map) map[string]string {
	files := map[string]string{}
	for _, specifier := range b.Files() {
		files[specifier] = made.Imports[specifier]
	}
	return files
}

// esModule bundles the ES module file module with the files joined to it,
// from their code in codes. It leaves every other import as it is, but for
// one of a file of the record, which it makes relative to the module.
func esModule(module string, joined []string, codes map[string][]byte, made *importmap.Map, sh *shape) ([]byte, []string, error) {
	return joinModule(module, codes[module], nil, joined, codes, made, sh, func(target string) (string, error) {
		return relativeURL(path.Dir(hostedPath(module)), hostedPath(target)), nil
	})
}

// wrapperModule bundles the wrapper b with the files joined to it, from their
// code in codes; files are the files it imports, by specifier, as
// wrapperFiles gives them before the map names the joined ones no more. The
// wrapper is not below the package files, so it imports any other file of
// the record by a specifier, which it adds to the map.
func wrapperModule(specifier string, b importmap.Barrel, files map[string]string, joined []string, codes map[string][]byte, made *importmap.Map, sh *shape) ([]byte, []string, error) {
	var mu sync.Mutex
	return joinModule(importmap.BarrelPath(specifier), []byte(b.Module), files, joined, codes, made, sh, func(target string) (string, error) {
		specifier, err := importmap.FileSpecifier(target)
		if err != nil {
			return "", err
		}
		mu.Lock()
		defer mu.Unlock()
		made.Imports[specifier] = target
		return specifier, nil
	})
}

// joinModule bundles code, the module's, with the files joined to it, from
// their code in codes. files maps the specifiers by which the module imports
// files of the record, besides relative ones. It leaves every other import
// as it is, but for one of a file of the record, which outside names.
// The code has no legal comments: minify took them out. With a shape, the
// module exports only what the shape's entry does, and esbuild leaves out
// the code that needs none of it, and the files of the record the shape
// says are free of side effects whose exports it does not use. It returns
// the module's files whose code esbuild kept, the module's own among them,
// sorted.
func joinModule(module string, code []byte, files map[string]string, joined []string, codes map[string][]byte, made *importmap.Map, sh *shape, outside func(target string) (string, error)) ([]byte, []string, error) {
	member := map[string]bool{module: true}
	for _, f := range joined {
		member[f] = true
	}
	entry := module
	if sh != nil {
		entry = shakeNamespace + ":" + shakeEntry
	}
	marked := func(target string) api.SideEffects {
		if sh != nil && sh.free(target) {
			return api.SideEffectsFalse
		}
		return api.SideEffectsTrue
	}
	result := api.Build(api.BuildOptions{
		EntryPoints:       []string{entry},
		Bundle:            true,
		Write:             false,
		Format:            api.FormatESModule,
		Charset:           api.CharsetUTF8,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		LegalComments:     api.LegalCommentsNone,
		Metafile:          true,
		LogLevel:          api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "udone-join", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				switch {
				case args.Kind == api.ResolveEntryPoint && sh != nil:
					return api.OnResolveResult{Path: shakeEntry, Namespace: shakeNamespace}, nil
				case args.Kind == api.ResolveEntryPoint:
					return api.OnResolveResult{Path: args.Path, Namespace: packageNamespace}, nil
				case args.Namespace == shakeNamespace && strings.HasPrefix(args.Path, namespacePrefix):
					return api.OnResolveResult{Path: args.Path, Namespace: shakeNamespace}, nil
				}
				// The shape names the module and the files of the record as
				// they are.
				target, ok := args.Path, args.Namespace == shakeNamespace
				if !ok {
					target, ok = relativeFile(made, args.Importer, args.Path)
				}
				if !ok && args.Importer == module {
					target, ok = files[args.Path]
				}
				switch {
				case ok && member[target] && args.Kind != api.ResolveJSDynamicImport:
					return api.OnResolveResult{Path: target, Namespace: packageNamespace, SideEffects: marked(target)}, nil
				case ok:
					name, err := outside(target)
					return api.OnResolveResult{Path: name, External: true, SideEffects: marked(target)}, err
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: shakeNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				contents := sh.entry
				if name, ok := strings.CutPrefix(args.Path, namespacePrefix); ok {
					contents = sh.namespaces[name]
				}
				return api.OnLoadResult{Contents: &contents, Loader: api.LoaderJS}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: packageNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				contents := string(codes[args.Path])
				if args.Path == module {
					contents = string(code)
				}
				return api.OnLoadResult{Contents: &contents, Loader: api.LoaderJS}, nil
			})
		}}},
	})
	if len(result.Errors) > 0 {
		return nil, nil, errors.New(module + ": " + result.Errors[0].Text)
	}
	// The metafile lists, as the inputs of the output, the files esbuild
	// kept code of.
	var meta struct {
		Outputs map[string]struct {
			Inputs map[string]json.RawMessage `json:"inputs"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(result.Metafile), &meta); err != nil {
		return nil, nil, fmt.Errorf("%s: esbuild's metafile: %w", module, err)
	}
	var held []string
	for _, output := range meta.Outputs {
		for input := range output.Inputs {
			if file, ok := strings.CutPrefix(input, packageNamespace+":"); ok {
				held = append(held, file)
			}
		}
	}
	slices.Sort(held)
	return result.OutputFiles[0].Contents, held, nil
}
