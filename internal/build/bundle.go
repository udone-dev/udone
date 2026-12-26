package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/reach"
)

// appEntry is the output, relative to the output directory and without .js,
// that joins the entries when the page has more than one.
const appEntry = udone + "/app"

// pathMark starts a string that bundle replaces, in the written files, with
// the URL of an app file relative to the file it is written into: where a
// module imports a file that is not a module, which copyApp writes.
const pathMark = "udone-path:"

// ownMark is pathMark for where a module asks for its own URL, which names
// the file the module would be written as, not one to write.
const ownMark = "udone-own:"

// joinNamespace is where the module that joins several entries lives.
const joinNamespace = "udone-join"

// assetNamespace is where an import of an asset becomes the asset's URL.
const assetNamespace = "udone-asset"

// styleNamespace holds empty modules for imported style sheets.
const styleNamespace = "udone-style"

// cssModuleNamespace holds the class names of the CSS modules the app imports.
const cssModuleNamespace = "udone-css-module"

// packageSheet starts, in styles, a style sheet of a package, by the specifier
// the app imports it by.
const packageSheet = "npm:"

// styleMark starts the external path for dynamic CSS imports, which bundle
// replaces with Promise.resolve({}).
const styleMark = "udone-style:"

var dynamicStyleImport = regexp.MustCompile(`import\("` + regexp.QuoteMeta(styleMark) + `([^"]*)"\)`)

// marked is a string bundle writes for pathMark or ownMark, which esbuild
// prints in double quotes because it holds none.
var marked = regexp.MustCompile(`"(` + regexp.QuoteMeta(pathMark) + `|` + regexp.QuoteMeta(ownMark) + `)([^"]*)"`)

// bundled is what bundle made.
type bundled struct {
	// script is, relative to the output, the file that holds the app's
	// modules.
	script string
	// entries maps each entry, relative to the app, to the file written for
	// it, relative to the output: script, or a file that imports it.
	entries map[string]string
	// styles are the style sheets the app's modules import, relative to the
	// app or, after packageSheet, by the specifier of a package's, in the
	// order they apply.
	styles []string
	// files are what write writes: code by its name relative to the output.
	files map[string]string
	// imports are the package specifiers the modules import, which the
	// bundle leaves to the import map.
	imports map[string]bool
	// names are, sorted, the names the bundle imports from each of imports,
	// as importmap.App has them.
	names map[string][]string
	// compiled holds the modules whose code the bundle changed before esbuild
	// read it, giving them the env or their own URL, and with it, perhaps,
	// what they import: each as compiled, as importmap.WalkApp reads it, by
	// its name relative to the app.
	compiled map[string]string
	// resolved holds, by the name of each module relative to the app, the
	// files of the app its imports resolved to.
	resolved map[string]map[string]bool
	// refs are the files of the app, relative to the output, that the
	// modules name and copyApp writes: the assets they import, what they
	// import with a type, and what they name by new URL() or
	// import.meta.resolve(). patterns are reach.Module's patterns of files.
	refs, patterns []string
	// chunks map the specifier of each file of a split bundle, the page's and
	// the chunks', to its file, relative to the output, for the import map.
	chunks map[string]string
	// metas are esbuild's metafiles of the builds that made the app's
	// files, each by the file it made, relative to the output: see metafile.
	metas map[string]string
}

// write writes the files of b into outDir.
func (b *bundled) write(outDir string) error {
	for _, name := range slices.Sorted(maps.Keys(b.files)) {
		if err := writeFile(outDir, name, b.files[name]); err != nil {
			return err
		}
	}
	return nil
}

// covers reports whether made has every package the bundle imports, and
// every name it imports from a barrel, which spares the build
// importmap.WalkApp: the walk would find no more. A module the bundle
// rewrote, the walk reads as compiled, so covers reads that too, and reports
// false when it imports a file of the app the rewritten one does not, from
// which the walk would go on. It reports false, too, when made falls short,
// for the walk to name what is missing. files resolves the imports, as the
// bundle's.
func (b *bundled) covers(files *compat.Resolver, made *importmap.Map) bool {
	for specifier := range b.imports {
		if _, ok := made.Imports[specifier]; !ok {
			return false
		}
	}
	if len(made.Stale(&importmap.App{Names: b.names})) > 0 {
		return false
	}
	for file, code := range b.compiled {
		module, err := importmap.ReadModule(files, file, code)
		if err != nil || !made.Covers(module) {
			return false
		}
		for _, imported := range module.Files {
			if !b.resolved[file][imported] {
				return false
			}
		}
	}
	return true
}

// bundle bundles the app's own modules, which the entries reach through
// static imports and import(), into one file, so that a large app needs as
// few requests as a small one. Packages are never bundled: their imports
// stay bare, for the import map to resolve. A relative import of a file that
// is not JavaScript or compiled stays an import of that file, which copyApp
// writes. An app of one entry whose lazy code is large is split instead:
// see planSplit.
//
// One entry is written where its own module would be: src/main.tsx as
// src/main.js. Several entries are joined in udone/app.js, and each one's
// own file only imports it: modules run once, in the order of the entries.
// The join starts each entry with import(), so that, as with separate
// scripts, one that awaits at the top or throws does not hold up the next.
//
// Every file bundle makes is named by its content, as src/main.1a2b3c4d.js,
// so that a host can keep it for good; index.html, which names them, is
// revalidated.
//
// esbuild keeps what the browser would do with the separate files: every
// module keeps its own scope, the app's modules run in the same order,
// circular imports and live bindings work, and a module that an import()
// reaches runs only when that import() does, though its code is in the same
// file. Not so the packages: they are imports of the one file, so they all
// load and run before the app's first module, even those only an import()
// needs.
//
// appDir has its links followed (compat.Real), as Build passes it: esbuild
// names the files it resolves by their real path.
//
// bundle writes nothing; bundled.write does.
func bundle(ctx context.Context, c compiler, env rewriter, files *compat.Resolver, workers *workerBuilds, appDir, outDir string, entries []string) (*bundled, error) {
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return nil, err
	}
	made := &bundled{
		entries: map[string]string{}, files: map[string]string{}, imports: map[string]bool{},
		compiled: map[string]string{}, resolved: map[string]map[string]bool{},
		metas: map[string]string{},
	}
	relEntries := make([]string, len(entries))
	for i, entry := range entries {
		rel, err := filepath.Rel(appDir, entry)
		if err != nil {
			return nil, err
		}
		relEntries[i] = filepath.ToSlash(rel)
		made.entries[relEntries[i]] = builtName(relEntries[i])
	}
	script, input := appEntry+".js", "app"
	if len(entries) == 1 {
		script, input = made.entries[relEntries[0]], entries[0]
	}
	points := []api.EntryPoint{{InputPath: input, OutputPath: strings.TrimSuffix(script, path.Ext(script))}}
	options := api.BuildOptions{
		EntryPointsAdvanced: points,
		AbsWorkingDir:       appDir,
		Outdir:              outDir,
		Bundle:              true, Write: false, Metafile: true,
		Platform: api.PlatformBrowser, Format: api.FormatESModule,
		// Unescaped, so that relativePaths reads app files' names as they are;
		// a module script is always UTF-8.
		Charset:          api.CharsetUTF8,
		MinifyWhitespace: true, MinifyIdentifiers: true, MinifySyntax: true,
		LegalComments: api.LegalCommentsNone,
		LogLevel:      api.LogLevelSilent,
		TsconfigRaw:   compat.Tsconfig(appDir),
	}
	b, ok := c.(bundler)
	loads := ok && b.Bundle(&options)
	plugin := func(place placer) api.Plugin {
		return appModules(ctx, c, loads, env, files, workers, appDir, locals, relEntries, made, place)
	}
	options.Plugins = []api.Plugin{plugin(nil)}
	result := api.Build(options)
	if len(result.Errors) > 0 {
		return nil, bundleError(appDir, result.Errors[0])
	}
	// Without code splitting, and with every other file external, the one
	// entry makes one file.
	if len(result.OutputFiles) != 1 {
		return nil, fmt.Errorf("bundling the app made %d files, not one", len(result.OutputFiles))
	}
	styles, err := bundleStyles(result.Metafile, appDir, entries)
	if err != nil {
		return nil, err
	}
	made.styles = styles
	// The bundle marks each package import for shareImports; the names are
	// those of the specifiers as the app writes them.
	unmarked := strings.ReplaceAll(string(result.OutputFiles[0].Contents), packageMark, "")
	if made.names, err = importmap.OutputNames([]byte(unmarked), strings.ReplaceAll(result.Metafile, packageMark, ""), made.imports); err != nil {
		return nil, err
	}
	if len(entries) == 1 {
		plan, err := planSplit(result.Metafile, relEntries[0])
		if err != nil {
			return nil, err
		}
		if plan != nil && !awaitsAtTop(string(result.OutputFiles[0].Contents)) {
			awaits, err := startsAwait(appDir, plan.started)
			if err != nil {
				return nil, err
			}
			if !awaits {
				if err := made.split(ctx, plan, options, plugin, workers, appDir); err != nil {
					return nil, err
				}
				made.entries[relEntries[0]] = made.script
				return made, nil
			}
		}
	}
	code, err := made.finish(ctx, string(result.OutputFiles[0].Contents), script, options, workers)
	if err != nil {
		return nil, err
	}
	made.addWorkers(workers)
	made.script = contentName(script, code)
	made.files[made.script] = code
	made.metas[made.script] = result.Metafile
	if len(entries) == 1 {
		made.entries[relEntries[0]] = made.script
		return made, nil
	}
	for _, entry := range relEntries {
		out := made.entries[entry]
		quotedURL, _ := json.Marshal(relativeURL(path.Dir(out), made.script))
		code := `import ` + string(quotedURL) + `;`
		made.entries[entry] = contentName(out, code)
		made.files[made.entries[entry]] = code
	}
	return made, nil
}

// finish gives code, as esbuild bundled it with options, what the app's
// file at out needs before it is named by its content: its package imports
// shared, and the URLs of the files and the workers it names. It adds those
// files to made.refs.
func (made *bundled) finish(ctx context.Context, code, out string, options api.BuildOptions, workers *workerBuilds) (string, error) {
	code, err := shareImports(code, options)
	if err != nil {
		return "", err
	}
	code = dynamicStyleImport.ReplaceAllString(code, "Promise.resolve({})")
	code, made.refs = relativePaths(code, path.Dir(out), made.refs)
	return workers.finish(ctx, code)
}

// addWorkers adds the workers that finish bundled, once every file of the
// app is finished.
func (made *bundled) addWorkers(workers *workerBuilds) {
	maps.Copy(made.files, workers.out)
	made.refs = append(made.refs, workers.refs...)
	slices.Sort(made.refs)
	made.refs = slices.Compact(made.refs)
}

// appModules resolves and loads the app's modules, and those of its local
// packages, for esbuild, as the browser would find them: by the exact file
// an import names. It notes in made the packages they import, as
// importmap.WalkApp finds them, the files of the app each module's imports
// resolve to, and the modules it rewrote, as compiled. With loads, esbuild
// compiles the files that c would, as c would (see bundler), but for those
// it may rewrite. A local package gives the bundle its modules only: its
// style sheets reach the page through an app sheet's @import of them, and
// its assets are not supported yet.
func appModules(ctx context.Context, c compiler, loads bool, env rewriter, files *compat.Resolver, workers *workerBuilds, appDir string, locals []localpkg.Package, entries []string, made *bundled, place placer) api.Plugin {
	var mu sync.Mutex
	return api.Plugin{Name: "app", Setup: func(b api.PluginBuild) {
		resolve := files.For(b)
		b.OnResolve(api.OnResolveOptions{Filter: `^app$`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			if args.Kind != api.ResolveEntryPoint {
				return api.OnResolveResult{}, nil
			}
			return api.OnResolveResult{Path: "app", Namespace: joinNamespace}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: joinNamespace}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
			var code strings.Builder
			for _, entry := range entries {
				quoted, _ := json.Marshal("./" + entry) // resolved from appDir, as esbuild reads it
				code.WriteString(`import(` + string(quoted) + `).catch(reportError);` + "\n")
			}
			joined := code.String()
			return api.OnLoadResult{Contents: &joined, ResolveDir: appDir, Loader: api.LoaderJS}, nil
		})
		b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			if args.Kind == api.ResolveEntryPoint || compat.Probing(args) {
				return api.OnResolveResult{}, nil
			}
			importer := args.Importer
			_, _, fromLocal := localpkg.Holding(locals, importer)
			if name, ok := compat.Name(appDir, locals, importer); ok {
				importer = name
			}
			file, ok := resolve(args)
			if !ok {
				if err := files.CaseMismatch(args); err != nil {
					return api.OnResolveResult{}, fmt.Errorf("%s %w", importer, err)
				}
			}
			switch {
			case !ok && fromLocal && (strings.HasPrefix(args.Path, "./") || strings.HasPrefix(args.Path, "../")):
				return api.OnResolveResult{}, fmt.Errorf("%s %w", importer, compat.OutsidePackage(args.Path))
			case !ok && (args.Path == "." || args.Path == ".." || strings.HasPrefix(args.Path, "./") || strings.HasPrefix(args.Path, "../")):
				return api.OnResolveResult{}, fmt.Errorf("%s %w", importer, outsideApp(appDir, locals, args))
			case !ok && path.Ext(args.Path) == ".css" && len(args.With) == 0 && !strings.HasPrefix(args.Path, "/") && !strings.Contains(args.Path, ":"):
				// A style sheet of a package, linked from index.html too.
				if args.Kind == api.ResolveJSDynamicImport {
					return api.OnResolveResult{Path: styleMark + packageSheet + args.Path, External: true}, nil
				}
				return api.OnResolveResult{Path: packageSheet + args.Path, Namespace: styleNamespace, SideEffects: api.SideEffectsFalse}, nil
			case !ok:
				// Packages, for the import map, and URLs.
				if !strings.HasPrefix(args.Path, ".") && !strings.HasPrefix(args.Path, "/") && !strings.Contains(args.Path, "://") {
					mu.Lock()
					made.imports[args.Path] = true
					mu.Unlock()
					// Marked, for shareImports to find.
					return api.OnResolveResult{Path: packageMark + args.Path, External: true}, nil
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			}
			// As dev serves the app's modules: see compat.Rewrite.
			rel, _ := compat.Name(appDir, locals, file) // resolve gives only those
			_, toLocal := localpkg.File(locals, rel)
			with := len(args.With) > 0
			mu.Lock()
			if made.resolved[importer] == nil {
				made.resolved[importer] = map[string]bool{}
			}
			made.resolved[importer][rel] = true
			mu.Unlock()
			if toLocal {
				if err := compat.LocalImport(rel, with); err != nil {
					return api.OnResolveResult{}, fmt.Errorf("%s imports %q, %w", importer, args.Path, err)
				}
			} else if !strings.HasPrefix(rel, "src/") {
				return api.OnResolveResult{}, fmt.Errorf("%s imports %q, which is outside src: only what is under src is served", importer, args.Path)
			}
			if compat.IsTest(rel) {
				return api.OnResolveResult{}, fmt.Errorf("%s imports %q, which is a test: tests are not part of the app", importer, args.Path)
			}
			switch {
			case with:
				// The web's own kind of import, of a file copyApp copies.
				return api.OnResolveResult{Path: pathMark + builtName(rel), External: true}, nil
			case compat.IsCSSModule(rel):
				// Its classes are bundled in; its sheet is linked from
				// index.html.
				return api.OnResolveResult{Path: rel, Namespace: cssModuleNamespace}, nil
			case compat.IsAsset(rel):
				// Bundled in as the asset's URL, which copyApp copies.
				return api.OnResolveResult{Path: rel, Namespace: assetNamespace}, nil
			case path.Ext(rel) == ".css":
				// Linked from index.html instead.
				if args.Kind == api.ResolveJSDynamicImport {
					return api.OnResolveResult{Path: styleMark + rel, External: true}, nil
				}
				return api.OnResolveResult{Path: rel, Namespace: styleNamespace, SideEffects: api.SideEffectsFalse}, nil
			case module(file):
				if place != nil {
					if key, err := filepath.Rel(appDir, file); err == nil {
						if result, ok := place(filepath.ToSlash(key), args.Kind == api.ResolveJSDynamicImport); ok {
							return result, nil
						}
					}
				}
				return api.OnResolveResult{Path: file}, nil
			case path.Ext(rel) == ".json":
				return api.OnResolveResult{}, fmt.Errorf("%s %w", importer, compat.NeedsJSON(args.Path))
			}
			return api.OnResolveResult{}, fmt.Errorf("%s imports %q, which is not a module a browser can run", importer, args.Path)
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: styleNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			empty := "export default {};\n"
			return api.OnLoadResult{Contents: &empty, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: cssModuleNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			_, classes, err := compat.CSSModule(appDir, args.Path, true)
			return api.OnLoadResult{Contents: &classes, Loader: api.LoaderJS}, err
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: assetNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			// Its URL is the file's own, as in dev.
			code := compat.AssetURL(pathMark + args.Path)
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "file"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			source, err := os.ReadFile(args.Path)
			if err != nil {
				return api.OnLoadResult{}, err
			}
			rel, ok := compat.Name(appDir, locals, args.Path)
			if !ok {
				return api.OnLoadResult{}, fmt.Errorf("%s is not a file of the app", args.Path)
			}
			code, loader := string(source), api.LoaderJS
			switch {
			case !importmap.Compiled(filepath.Ext(args.Path)):
			case loads && !strings.Contains(code, "import.meta"):
				// Neither the env nor compat.OwnURL rewrites it.
				loader = jsx.Loader(args.Path)
			default:
				code, err = c.Compile(ctx, filepath.Base(args.Path), source)
			}
			compiled := code
			if err == nil {
				code, err = env.Module(rel, code)
			}
			if err == nil {
				code = workers.mark(rel, code)
				files, patterns := reach.Module(builtName(rel), code)
				if _, local := localpkg.File(locals, rel); local && (len(files) > 0 || len(patterns) > 0) {
					return api.OnLoadResult{}, fmt.Errorf("%s names a file by its URL: %w", rel, compat.ErrLocalAsset)
				}
				mu.Lock()
				made.refs, made.patterns = append(made.refs, files...), append(made.patterns, patterns...)
				mu.Unlock()
				code, err = compat.OwnURL(code, ownMark+builtName(rel))
			}
			if err != nil {
				if strings.HasPrefix(err.Error(), rel+": ") { // the env and glob say it
					return api.OnLoadResult{}, err
				}
				return api.OnLoadResult{}, fmt.Errorf("%s: %w", rel, err)
			}
			if code != compiled {
				mu.Lock()
				made.compiled[filepath.ToSlash(rel)] = compiled
				mu.Unlock()
			}
			// It is a module, as the browser runs it, though it has no import
			// or export: else esbuild takes one that names module or exports,
			// or that only import() reaches, for CommonJS and wraps it.
			code += "\nexport {};"
			return api.OnLoadResult{Contents: &code, Loader: loader, ResolveDir: filepath.Dir(args.Path)}, nil
		})
	}}
}

// bundleStyles walks the esbuild metafile inputs in source import order and
// returns the unique style sheets imported by the bundle.
func bundleStyles(rawMeta, appDir string, entries []string) ([]string, error) {
	var meta struct {
		Inputs map[string]struct {
			Imports []struct {
				Path string `json:"path"`
			} `json:"imports"`
		} `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &meta); err != nil {
		return nil, err
	}
	var styles []string
	seen := map[string]bool{}
	var visit func(key string)
	visit = func(key string) {
		if seen[key] {
			return
		}
		seen[key] = true
		sheet, ok := strings.CutPrefix(key, styleNamespace+":")
		if !ok {
			sheet, ok = strings.CutPrefix(key, cssModuleNamespace+":")
		}
		if ok {
			if !slices.Contains(styles, sheet) {
				styles = append(styles, sheet)
			}
			return
		}
		if sheet, ok := strings.CutPrefix(key, styleMark); ok {
			if !slices.Contains(styles, sheet) {
				styles = append(styles, sheet)
			}
			return
		}
		for _, imp := range meta.Inputs[key].Imports {
			visit(imp.Path)
		}
	}
	if len(entries) == 1 {
		if rel, err := filepath.Rel(appDir, entries[0]); err == nil {
			visit(filepath.ToSlash(rel))
		}
	} else {
		visit(joinNamespace + ":app")
	}
	return styles, nil
}

// module reports whether the app file is a module that is bundled.
func module(file string) bool {
	ext := filepath.Ext(file)
	return ext == ".js" || ext == ".mjs" || importmap.Compiled(ext)
}

// bundleError names the app file an esbuild error comes from. The plugin's
// own errors name it already.
func bundleError(appDir string, m api.Message) error {
	if err, ok := m.Detail.(error); ok && m.PluginName != "" {
		return err
	}
	text := compat.CSSModuleError(m.Text)
	if m.Location == nil {
		return errors.New(text)
	}
	file := m.Location.File
	at := ""
	if source, err := os.ReadFile(filepath.Join(appDir, file)); err == nil && importmap.LineIs(source, m.Location.Line, m.Location.LineText) {
		at = fmt.Sprintf(":%d", m.Location.Line)
	}
	if rel, err := filepath.Rel(appDir, file); err == nil && filepath.IsLocal(rel) {
		file = rel
	}
	return fmt.Errorf("%s%s: %s", filepath.ToSlash(file), at, text)
}

// relativePaths replaces each marked app file with its URL relative to dir,
// the directory of the file the code is written into, and appends to refs
// those marked with pathMark, which are files to write.
func relativePaths(code, dir string, refs []string) (string, []string) {
	code = marked.ReplaceAllStringFunc(code, func(found string) string {
		m := marked.FindStringSubmatch(found)
		if m[1] == pathMark {
			refs = append(refs, m[2])
		}
		quoted, _ := json.Marshal(relativeURL(dir, m[2])) // not actionable: a string always marshals
		return string(quoted)
	})
	return code, refs
}

// relativeURL is the URL of the file target from the directory dir, both
// relative to the output.
func relativeURL(dir, target string) string {
	rel, err := filepath.Rel(filepath.FromSlash(dir), filepath.FromSlash(target))
	if err != nil {
		return target // both are relative to the output, so Rel does not fail
	}
	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, "../") {
		rel = "./" + rel
	}
	return rel
}

// contentName is name with the start of the SHA-256 of code before its
// extension: src/main.js as src/main.1a2b3c4d.js.
func contentName(name, code string) string {
	sum := sha256.Sum256([]byte(code))
	ext := path.Ext(name)
	return strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:4]) + ext
}

// writeFile writes code at rel below outDir.
func writeFile(outDir, rel, code string) error {
	target := filepath.Join(outDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(code), 0o644)
}

// cachedCompiler compiles each file once, though the build may read the
// app's modules twice: to bundle them, then to check the import map.
//
// If c says what its output depends on besides the file, by a CacheKey
// method, and pack and esbuild are not empty, it also keeps what c compiles
// in the file pack, by a hash of esbuild's version, that key, the file's name
// and its source, so that the next build reads a file it has not changed
// instead of compiling it again. The pack is one file for the whole app (see
// writePack), read on first use and written by keep.
type cachedCompiler struct {
	c       compiler
	pack    string
	esbuild string // the version of esbuild, as esbuildVersion gives it

	once sync.Once
	kept map[string][]byte // the pack as read, by entry; read-only after once

	mu       sync.Mutex
	done     map[string]string // by name and source
	used     map[string][]byte // by entry: what keep writes
	compiled bool              // whether c compiled a file it keeps
}

var _ compiler = (*cachedCompiler)(nil)

// keyed is a compiler whose output depends only on the file and on what
// CacheKey returns, given the same esbuild; an empty key keeps nothing.
type keyed interface {
	CacheKey() string
}

// bundler is a compiler that esbuild's own loaders can stand in for in the
// bundle, as jsx.Compiler can: Bundle sets the bundle's options to compile
// each file, loaded by jsx.Loader, as Compile would, if it reports true.
type bundler interface {
	Bundle(options *api.BuildOptions) bool
}

var _ bundler = (*cachedCompiler)(nil)

// Bundle is that of cc's compiler, if it has one. What the bundle compiles
// itself is not kept: reading it back would cost the bundle a parse all the
// same.
func (cc *cachedCompiler) Bundle(options *api.BuildOptions) bool {
	b, ok := cc.c.(bundler)
	return ok && b.Bundle(options)
}

func (cc *cachedCompiler) Compile(ctx context.Context, name string, source []byte) (string, error) {
	key := name + "\x00" + string(source)
	cc.mu.Lock()
	code, ok := cc.done[key]
	cc.mu.Unlock()
	if ok {
		return code, nil
	}
	var kept []byte
	entry := cc.entry(name, source)
	if entry != "" {
		cc.once.Do(func() { cc.kept = readPack(cc.pack, compiledHeader) })
		kept, ok = cc.kept[entry]
	}
	read := ok
	if read {
		code = string(kept)
	} else {
		var err error
		if code, err = cc.c.Compile(ctx, name, source); err != nil {
			return "", err // not kept: it may be the context's
		}
		kept = []byte(code)
	}
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if cc.done == nil {
		cc.done, cc.used = map[string]string{}, map[string][]byte{}
	}
	cc.done[key] = code
	if entry != "" {
		cc.used[entry] = kept
		cc.compiled = cc.compiled || !read
	}
	return code, nil
}

// entry is the key in the pack of what compiling source as name gives, or ""
// if cc keeps nothing.
func (cc *cachedCompiler) entry(name string, source []byte) string {
	k, ok := cc.c.(keyed)
	if !ok || cc.pack == "" || cc.esbuild == "" || k.CacheKey() == "" {
		return ""
	}
	return packKey(source, cc.esbuild, k.CacheKey(), name)
}

// compiledHeader starts a pack of compiled modules.
const compiledHeader = "udone compiled 2"

// keep writes into the pack what this build compiled and read, if it
// compiled anything: then the pack holds what the next build of the same
// files reads, and no more.
func (cc *cachedCompiler) keep() {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if !cc.compiled {
		return
	}
	keep(cc.pack, writePack(compiledHeader, cc.used))
}

// outsideApp is the error of an import by path, of args, that names no file
// of the app: one that leaves the app names the fix, the package's name for
// a file of a local package, and #/ for one below src.
func outsideApp(appDir string, locals []localpkg.Package, args api.OnResolveArgs) error {
	if file, query, ok := strings.Cut(args.Path, "?"); ok {
		return fmt.Errorf(`imports %q, but udone reads no ?%s in an import: without it, as %q, an image or the like is imported as its URL; import.meta.glob takes "?raw" and "?url"`, args.Path, query, file)
	}
	target := filepath.Join(args.ResolveDir, filepath.FromSlash(args.Path))
	if rel, err := filepath.Rel(appDir, target); err == nil && filepath.IsLocal(rel) {
		return fmt.Errorf("imports %q, which is not a file of the app", args.Path)
	}
	if p, _, ok := localpkg.Holding(locals, target); ok {
		return fmt.Errorf("imports %q, which is outside the app: import the local package %s by its name, as %q", args.Path, p.Name, p.Name)
	}
	return fmt.Errorf(`imports %q, which is outside the app: import a local package by its name, declared in package.json as "file:", and a file of the app below src as "#/...", with "imports": { "#/*": "./src/*" } in package.json`, args.Path)
}
