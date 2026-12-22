package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// splitAt is how much of the app's own code, minified but not compressed,
// only import()s may reach before build splits the bundle: below it, the
// app is one file, as #470 measured to paint soonest. Splitting costs a page
// that needs a lazy module a round trip, as the import() asks for its file
// only once the page's has run, and spares every page the lazy code it does
// not need. 400 KiB of minified code is about 120 kB with gzip, what a link
// of 10 Mbit/s with 100 ms of latency, the slow link #470 measured, carries
// in a round trip.
const splitAt = 400 << 10

// chunkAt is how much code an import()ed module must alone reach, minified,
// to be a chunk of its own once the bundle splits. A smaller one stays in
// the page's file, as before: about a packet's worth compressed, it costs
// the pages that do not need it next to nothing, and would cost the page
// that does a round trip.
const chunkAt = 4 << 10

// splitNamespace holds the entry of each file of a split bundle, by its
// index: 0 for the page's, which imports the app's entry, 1 on for the
// chunks. Each exports the functions other files call to load what it
// holds.
const splitNamespace = "udone-split"

// stubNamespace holds, in a chunk, a module of the page's file that a module
// of the chunk imports, by its name in the metafile. It is CommonJS: it
// takes what the page's module exports when the chunk's module imports it,
// so that both share one module and its state.
const stubNamespace = "udone-stub"

// startNamespace holds, by the stub's index, what a stub takes from the
// page's file: the module, run if it has not run yet.
const startNamespace = "udone-start"

// fileMark starts, in a split entry, the specifier of a module of the app by
// its name in the metafile.
const fileMark = "udone-file:"

// mainMark is, in a chunk, the specifier of the page's file until that has
// its name.
const mainMark = "udone-split:main"

// loadMark starts the external path of an import() of a module that another
// file of a split bundle holds, by its name in the metafile.
const loadMark = "udone-load:"

// chunkSpecifier starts the specifier the page's file and the chunks import
// a chunk by, which the import map maps to its file: the chunk names the
// page's file by its content's hash, so the page's file cannot name the
// chunk's by its own.
const chunkSpecifier = "@udone/chunk/"

var (
	loadCall   = regexp.MustCompile(`import\("` + regexp.QuoteMeta(loadMark) + `([^"]*)"\)`)
	mainImport = regexp.MustCompile(`"` + regexp.QuoteMeta(mainMark) + `"`)
)

// errSplitAwait is the error of a split bundle whose page's file would take
// a module that awaits at its top as a stub: a chunk cannot wait for it.
var errSplitAwait = errors.New("a lazy module the chunks share awaits at its top")

// splitPlan is which file of a split bundle holds each of the app's modules.
type splitPlan struct {
	entry string // the app's entry, by its name in the metafile
	// home gives the file of each module, by its name in the metafile: 0 for
	// the page's file, i for the i-th chunk.
	home map[string]int
	// chunks are, for each chunk from 1, the file it is written as, relative
	// to the output and before its hash, as src/pages/Settings.js.
	chunks []string
	// loaders name, for each module another file import()s, the function its
	// own file exports that loads it.
	loaders map[string]string
	// stubs are the modules of the page's file that chunks import, sorted:
	// the k-th, the page's file starts with Sk.
	stubs []string
}

// splitMeta is what planSplit reads of esbuild's metafile.
type splitMeta struct {
	Inputs map[string]struct {
		Imports []struct {
			Path     string `json:"path"`
			Kind     string `json:"kind"`
			External bool   `json:"external"`
		} `json:"imports"`
	} `json:"inputs"`
	Outputs map[string]struct {
		Inputs map[string]struct {
			BytesInOutput int `json:"bytesInOutput"`
		} `json:"inputs"`
	} `json:"outputs"`
}

// planSplit plans where the modules of the one-file bundle that rawMeta
// describes go, or returns nil to keep it one file: when what only
// import()s reach comes to less than splitAt.
//
// The page's file keeps what entry reaches through static imports. Each
// module an import() loads that the page does not hold has a chunk of what
// it alone reaches through static imports, if that comes to chunkAt. The
// rest stays in the page's file, as in one file: what two of them reach,
// and what a smaller one reaches. It runs when the first module that imports
// it does: a chunk's module that imports it starts it there, in its place
// among the chunk's imports. So every module runs when and in the order it
// would unbundled, as in one file.
func planSplit(rawMeta, entry string) (*splitPlan, error) {
	var meta splitMeta
	if err := json.Unmarshal([]byte(rawMeta), &meta); err != nil {
		return nil, err
	}
	if _, ok := meta.Inputs[entry]; !ok {
		return nil, nil
	}
	sizes := map[string]int{}
	for _, out := range meta.Outputs {
		for key, in := range out.Inputs {
			sizes[key] = in.BytesInOutput
		}
	}
	keys := slices.Sorted(maps.Keys(meta.Inputs))
	// Only the app's own modules have a place: a style sheet's empty module,
	// an asset's URL and a CSS module's names hold no state, and are in
	// every file that imports them.
	own := func(key string) bool {
		_, ok := meta.Inputs[key]
		return ok && !namespaced(key)
	}
	reach := func(from string, skip map[string]bool) []string {
		seen := map[string]bool{}
		stack := []string{from}
		for len(stack) > 0 {
			key := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[key] || skip[key] {
				continue
			}
			seen[key] = true
			for _, imp := range meta.Inputs[key].Imports {
				if !imp.External && imp.Kind != "dynamic-import" && own(imp.Path) {
					stack = append(stack, imp.Path)
				}
			}
		}
		return slices.Sorted(maps.Keys(seen))
	}
	page := map[string]bool{}
	for _, key := range reach(entry, nil) {
		page[key] = true
	}
	// The modules import()s load that the page does not hold, and those
	// each reaches.
	loaded := map[string]bool{}
	for _, key := range keys {
		for _, imp := range meta.Inputs[key].Imports {
			if !imp.External && imp.Kind == "dynamic-import" && own(imp.Path) && !page[imp.Path] {
				loaded[imp.Path] = true
			}
		}
	}
	targets := slices.Sorted(maps.Keys(loaded))
	reachers := map[string][]string{} // the targets that reach each lazy module
	for _, target := range targets {
		for _, key := range reach(target, page) {
			reachers[key] = append(reachers[key], target)
		}
	}
	lazy := 0
	alone := map[string]int{} // the size of what each target alone reaches
	for key, by := range reachers {
		lazy += sizes[key]
		if len(by) == 1 {
			alone[by[0]] += sizes[key]
		}
	}
	if lazy < splitAt {
		return nil, nil
	}
	plan := &splitPlan{entry: entry, home: map[string]int{}, loaders: map[string]string{}}
	chunk := map[string]int{} // target -> its chunk
	for _, target := range targets {
		if by := reachers[target]; len(by) == 1 && alone[target] >= chunkAt {
			// Only it reaches itself: it has a chunk, beside it, or below
			// udone's files for a module of a local package.
			name := builtName(target)
			if !strings.HasPrefix(target, "src/") {
				name = udone + "/chunk/" + strconv.Itoa(len(plan.chunks)+1) + ".js"
			}
			plan.chunks = append(plan.chunks, name)
			chunk[target] = len(plan.chunks)
		}
	}
	if len(plan.chunks) == 0 {
		return nil, nil
	}
	for _, key := range keys {
		if own(key) {
			plan.home[key] = 0
			if by := reachers[key]; len(by) == 1 {
				plan.home[key] = chunk[by[0]] // 0 if it has none
			}
		}
	}
	stubs := map[string]bool{}
	for _, key := range keys {
		if !own(key) {
			continue
		}
		for _, imp := range meta.Inputs[key].Imports {
			if imp.External || !own(imp.Path) || plan.home[imp.Path] == plan.home[key] {
				continue
			}
			switch {
			case imp.Kind == "dynamic-import":
				if _, ok := plan.loaders[imp.Path]; !ok {
					plan.loaders[imp.Path] = "L" + strconv.Itoa(len(plan.loaders))
				}
			case plan.home[imp.Path] == 0:
				stubs[imp.Path] = true
			default:
				// What a chunk's module imports, its target alone reaches,
				// or others do too, and the page's file holds it.
				return nil, fmt.Errorf("splitting the bundle: %s imports %s, which is in another chunk", key, imp.Path)
			}
		}
	}
	plan.stubs = slices.Sorted(maps.Keys(stubs))
	return plan, nil
}

// namespaced reports whether key, a name in esbuild's metafile, is a module
// of one of the bundle's namespaces rather than a file.
func namespaced(key string) bool {
	for _, ns := range []string{joinNamespace, assetNamespace, styleNamespace, cssModuleNamespace} {
		if strings.HasPrefix(key, ns+":") {
			return true
		}
	}
	return false
}

// awaitsAtTop reports whether code, the one-file bundle, awaits at its top
// level, as when a module the page holds awaits an import(). A chunk imports
// the page's file, so it would wait for it, and the page for the chunk.
func awaitsAtTop(code string) bool {
	result := api.Transform(code, api.TransformOptions{
		Loader: api.LoaderJS, Format: api.FormatESModule, LogLevel: api.LogLevelSilent,
		Supported: map[string]bool{"top-level-await": false},
	})
	return len(result.Errors) > 0
}

// placer gives, for a module of the app by its name in the metafile, how a
// build of one file of a split bundle resolves an import of it, if another
// file holds it.
type placer func(key string, dynamic bool) (api.OnResolveResult, bool)

// place is the placer of file.
func (p *splitPlan) place(file int) placer {
	return func(key string, dynamic bool) (api.OnResolveResult, bool) {
		home, ok := p.home[key]
		switch {
		case !ok || home == file:
			return api.OnResolveResult{}, false
		case dynamic:
			return api.OnResolveResult{Path: loadMark + key, External: true}, true
		}
		return api.OnResolveResult{Path: key, Namespace: stubNamespace}, true
	}
}

// splitModules gives the builds of a split bundle the entry of file, the
// stubs of a chunk, and the modules the entry imports by their names in the
// metafile.
func splitModules(p *splitPlan, appDir string) api.Plugin {
	return api.Plugin{Name: "split", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^` + splitNamespace + `:\d+$`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: strings.TrimPrefix(args.Path, splitNamespace+":"), Namespace: splitNamespace}, nil
		})
		b.OnResolve(api.OnResolveOptions{Filter: `^` + fileMark}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: filepath.Join(appDir, filepath.FromSlash(strings.TrimPrefix(args.Path, fileMark)))}, nil
		})
		b.OnResolve(api.OnResolveOptions{Filter: `.*`, Namespace: stubNamespace}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: args.Path, Namespace: startNamespace}, nil
		})
		b.OnResolve(api.OnResolveOptions{Filter: `.*`, Namespace: startNamespace}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: args.Path, External: true}, nil // the page's file
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: splitNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			n, _ := strconv.Atoi(args.Path) // splitNamespace's own paths
			code := p.entryCode(n)
			return api.OnLoadResult{Contents: &code, ResolveDir: appDir, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: stubNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			k, _ := slices.BinarySearch(p.stubs, args.Path)
			// CommonJS, for the names it exports are the module's, which the
			// page's file gives only once it has run the module.
			code := `module.exports=require(` + jsString(strconv.Itoa(k)) + `).default;`
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: startNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			code := `import{S` + args.Path + `}from` + jsString(mainMark) + `;export default S` + args.Path + `();`
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS}, nil
		})
	}}
}

// entryCode is the entry of file: for the page's, an import of the app's
// entry, and a function for each stub that runs its module, if it has not
// run, and gives what it exports; for each file, the functions that load
// what it holds that other files import().
func (p *splitPlan) entryCode(file int) string {
	var code strings.Builder
	if file == 0 {
		code.WriteString("import" + jsString(fileMark+p.entry) + ";\n")
		for k, stub := range p.stubs {
			// require, for it runs the module only when the stub is run, in
			// its place among what the chunk's module imports.
			code.WriteString("export const S" + strconv.Itoa(k) + "=()=>require(" + jsString(fileMark+stub) + ");\n")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(p.loaders)) {
		if p.home[key] == file {
			code.WriteString("export const " + p.loaders[key] + "=()=>import(" + jsString(fileMark+key) + ");\n")
		}
	}
	if code.Len() == 0 {
		code.WriteString("export{};")
	}
	return code.String()
}

// jsString is s as a JavaScript string literal.
func jsString(s string) string {
	quoted, _ := json.Marshal(s) // not actionable: a string always marshals
	return string(quoted)
}

// split writes made's files as plan has them: the page's, as script, and a
// chunk for each of plan.chunks, which the import map maps chunkSpecifier
// and its name to, and the workers they start. options are those of the
// one-file bundle, and plugin makes the app's plugin for a build with a
// placer.
func (made *bundled) split(ctx context.Context, plan *splitPlan, options api.BuildOptions, plugin func(placer) api.Plugin, workers *workerBuilds, appDir, script string) error {
	codes := make([]string, len(plan.chunks)+1)
	for file := range codes {
		out := script
		if file > 0 {
			out = plan.chunks[file-1]
		}
		o := options
		o.EntryPointsAdvanced = []api.EntryPoint{{InputPath: splitNamespace + ":" + strconv.Itoa(file), OutputPath: strings.TrimSuffix(out, path.Ext(out))}}
		o.Plugins = []api.Plugin{splitModules(plan, appDir), plugin(plan.place(file))}
		result := api.Build(o)
		if len(result.Errors) > 0 {
			if file == 0 && strings.Contains(result.Errors[0].Text, "top-level await") {
				return errSplitAwait
			}
			return bundleError(appDir, result.Errors[0])
		}
		if len(result.OutputFiles) != 1 {
			return fmt.Errorf("bundling a part of the app made %d files, not one", len(result.OutputFiles))
		}
		codes[file] = string(result.OutputFiles[0].Contents)
	}
	finish := func(code, out string) (string, error) {
		code, err := shareImports(code, options)
		if err != nil {
			return "", err
		}
		code = dynamicStyleImport.ReplaceAllString(code, "Promise.resolve({})")
		code = loadCall.ReplaceAllStringFunc(code, func(found string) string {
			key := loadCall.FindStringSubmatch(found)[1]
			from := relativeURL(path.Dir(out), made.script)
			if home := plan.home[key]; home > 0 {
				from = chunkSpecifier + plan.chunks[home-1]
			}
			return "import(" + jsString(from) + ").then(m=>m." + plan.loaders[key] + "())"
		})
		code = mainImport.ReplaceAllString(code, jsString(relativeURL(path.Dir(out), made.script)))
		code, made.refs = relativePaths(code, path.Dir(out), made.refs)
		return workers.finish(ctx, code)
	}
	// The page's file first: the chunks name it by its hash.
	code, err := finish(codes[0], script)
	if err != nil {
		return err
	}
	made.script = contentName(script, code)
	made.files[made.script] = code
	made.chunks = map[string]string{}
	for i, name := range plan.chunks {
		code, err := finish(codes[i+1], name)
		if err != nil {
			return err
		}
		file := contentName(name, code)
		made.files[file] = code
		made.chunks[chunkSpecifier+name] = href(file)
	}
	maps.Copy(made.files, workers.out)
	made.refs = append(made.refs, workers.refs...)
	slices.Sort(made.refs)
	made.refs = slices.Compact(made.refs)
	return nil
}
