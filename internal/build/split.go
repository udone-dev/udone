package build

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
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

// loadMark starts the external path of an import() of a module that another
// file of a split bundle holds, by its name in the metafile.
const loadMark = "udone-load:"

// chunkSpecifier starts the specifier the files of a split bundle import one
// another by, the page's file and the chunks alike, with the file's name
// before its hash, as @udone/chunk/src/main.js. The import map maps it to the
// file, so each file's name holds the hash of its own content alone: a change
// to one module renames its file and index.html, not every file that imports
// it. The page's file is mapped to the URL its <script> loads, so both are one
// module.
const chunkSpecifier = "@udone/chunk/"

var loadCall = regexp.MustCompile(`import\("` + regexp.QuoteMeta(loadMark) + `([^"]*)"\)`)

// splitPlan is which file of a split bundle holds each of the app's modules.
type splitPlan struct {
	entry string // the app's entry, by its name in the metafile
	// page is the page's file, relative to the output and before its hash,
	// as src/main.js.
	page string
	// home gives the file of each module, by its name in the metafile: 0 for
	// the page's file, i for the i-th chunk.
	home map[string]int
	// chunks are, for each chunk from 1, the file it is written as, relative
	// to the output and before its hash, as src/pages/Settings.js.
	chunks []string
	// loaders name, for each module another file import()s, the function its
	// own file exports that loads it.
	loaders map[string]string
	// needs gives, for each chunk from 1, the shared chunks its modules
	// import, directly or through another shared chunk, sorted: an import()
	// of it asks for them at once, rather than once it has run.
	needs map[int][]int
	// stubs are the modules that a module of another file imports, sorted:
	// the k-th, its own file, the page's or a shared chunk, exports as Sk.
	stubs []string
	// started are, sorted, the lazy modules of the page's file and of the
	// shared chunks that a stub may run: the stubs and what they reach, but
	// for what the page runs itself. A stub runs them at once, so none may await at its top (see
	// startsAwait).
	started []string
	// linked are the stubs that the page's file runs itself, modules the
	// page reaches by import statements alone and nothing require()s: a chunk, which loads once the page's
	// file has run, imports what it needs of them by name, as the page's
	// file exports it (see link), not through a stub. A stub's require()
	// would have esbuild wrap the module, and all it imports, in a function,
	// and keep every name it exports.
	linked map[string]bool
	// linkedNames gives, for each linked stub by its index in stubs, the
	// names the chunks import from it, sorted: the page's file exports them
	// as linkedName names them.
	linkedNames map[int][]string
}

// splitMeta is what planSplit reads of esbuild's metafile.
type splitMeta struct {
	Inputs map[string]struct {
		Imports []struct {
			Path     string `json:"path"`
			Kind     string `json:"kind"`
			External bool   `json:"external"`
		} `json:"imports"`
		Format string `json:"format"` // "esm", "cjs", or "" for neither
	} `json:"inputs"`
	Outputs map[string]struct {
		Inputs map[string]struct {
			BytesInOutput int `json:"bytesInOutput"`
		} `json:"inputs"`
	} `json:"outputs"`
}

// planSplit plans where the modules of the one-file bundle that rawMeta
// describes go, or returns nil to keep it one file: when what only
// import()s reach comes to less than splitAt, or when a chunk's .mjs or .mts
// module imports one of the page's file. esbuild gives such a module what
// Node.js would of a stub, which is CommonJS: all of it as the default.
//
// The page's file keeps what entry reaches through static imports. Each
// module an import() loads that the page does not hold, a target, has a
// chunk of what it alone reaches through static imports, if that comes to
// chunkAt, or if what it reaches with others does. What two or more targets
// reach, all of them with chunks, goes in a shared chunk: one for each set
// of targets whose modules come to chunkAt, as Rollup groups them, and one
// for the rest of such modules, so that no first visit loads code only lazy
// modules need. The rest stays in the page's file, as in one file: what a
// target without a chunk reaches. A module of the page's file or of a shared
// chunk runs when the first module that imports it does: a module of
// another file that imports it starts it there, in its place among that
// module's imports. So every module runs when and in the order it would
// unbundled, as in one file.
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
	// reachBy are the app's modules from reaches by the imports follow
	// takes, from included, less those in skip and what only they reach.
	reachBy := func(from string, skip map[string]bool, follow func(kind string) bool) []string {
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
				if !imp.External && follow(imp.Kind) && own(imp.Path) {
					stack = append(stack, imp.Path)
				}
			}
		}
		return slices.Sorted(maps.Keys(seen))
	}
	reach := func(from string, skip map[string]bool) []string {
		return reachBy(from, skip, func(kind string) bool { return kind != "dynamic-import" })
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
	withOthers := map[string]int{} // the size of what each target reaches with others
	for key, by := range reachers {
		if len(by) > 1 {
			for _, target := range by {
				withOthers[target] += sizes[key]
			}
		}
	}
	// A target that only reaches itself may have a chunk. One whose own code
	// is small has one only if it shares a chunk with others, below: loaded
	// with that one, its own costs no round trip more.
	mayChunk := map[string]bool{}
	for _, target := range targets {
		if len(reachers[target]) == 1 && (alone[target] >= chunkAt || withOthers[target] >= chunkAt) {
			mayChunk[target] = true
		}
	}
	// A shared .mjs or .mts module stays in the page's file with all it
	// reaches, as before shared chunks: in a chunk, what it imports from
	// another file would come from a stub, whose exports Node.js would take
	// as a CommonJS module's.
	pinned := map[string]bool{}
	for key, by := range reachers {
		if ext := path.Ext(key); len(by) > 1 && (ext == ".mjs" || ext == ".mts") {
			for _, k := range reach(key, page) {
				pinned[k] = true
			}
		}
	}
	shareable := map[string][]string{}
	for key, by := range reachers {
		if !pinned[key] {
			shareable[key] = by
		}
	}
	shared := sharedChunks(shareable, sizes, mayChunk)
	inShared := map[string]bool{}
	for _, c := range shared {
		for _, key := range c.modules {
			for _, target := range reachers[key] {
				inShared[target] = true
			}
		}
	}
	plan := &splitPlan{entry: entry, page: builtName(entry), home: map[string]int{}, loaders: map[string]string{}, needs: map[int][]int{}}
	addChunk := func(module string) int {
		// Beside the module, or below udone's files for a module of a local
		// package or one whose built name another file has, as src/A.tsx's
		// src/A.ts's, or the page's src/main.tsx's src/main.ts's.
		name := builtName(module)
		if module == "" || !strings.HasPrefix(module, "src/") || name == plan.page || slices.Contains(plan.chunks, name) {
			name = udone + "/chunk/" + strconv.Itoa(len(plan.chunks)+1) + ".js"
		}
		plan.chunks = append(plan.chunks, name)
		return len(plan.chunks)
	}
	chunk := map[string]int{} // target -> its chunk
	for _, target := range targets {
		if mayChunk[target] && (alone[target] >= chunkAt || inShared[target]) {
			chunk[target] = addChunk(target)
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
	for _, c := range shared {
		name := "" // the pool, of several groups, has a number
		if !c.pool {
			name = largest(c.modules, sizes)
		}
		n := addChunk(name)
		for _, key := range c.modules {
			plan.home[key] = n
		}
	}
	stubs := map[string]bool{}
	direct := map[int]map[int]bool{} // the shared chunks each file imports
	for _, key := range keys {
		if !own(key) {
			continue
		}
		for _, imp := range meta.Inputs[key].Imports {
			from, to := plan.home[key], plan.home[imp.Path]
			if imp.External || !own(imp.Path) || to == from {
				continue
			}
			if imp.Kind != "dynamic-import" {
				// What a chunk's module imports, its target alone reaches,
				// or others do too, and the page's file or a shared chunk
				// holds it.
				if ext := path.Ext(key); ext == ".mjs" || ext == ".mts" {
					return nil, nil
				}
				if to > 0 {
					if from == 0 {
						return nil, nil // the page would wait for a chunk: never planned
					}
					if direct[from] == nil {
						direct[from] = map[int]bool{}
					}
					direct[from][to] = true
				}
				stubs[imp.Path] = true
			} else if _, ok := plan.loaders[imp.Path]; !ok {
				plan.loaders[imp.Path] = "L" + strconv.Itoa(len(plan.loaders))
			}
		}
	}
	for file := range direct {
		seen := map[int]bool{}
		stack := slices.Collect(maps.Keys(direct[file]))
		for len(stack) > 0 {
			next := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !seen[next] {
				seen[next] = true
				stack = slices.AppendSeq(stack, maps.Keys(direct[next]))
			}
		}
		plan.needs[file] = slices.Sorted(maps.Keys(seen))
	}
	plan.stubs = slices.Sorted(maps.Keys(stubs))
	// Only a module that the page reaches by import statements alone, and
	// that nothing require()s, is linked. One that a require() reaches runs
	// when that require() does, which may be late or never, not when the
	// page's file starts, and esbuild wraps it in a function to run it then.
	// And a CommonJS module's names, exported again from the page's file,
	// would be copied once, not read when a chunk uses them. A module of
	// neither form, which esbuild gives no format, exports nothing.
	required := map[string]bool{}
	for _, key := range keys {
		for _, imp := range meta.Inputs[key].Imports {
			if imp.Kind == "require-call" || imp.Kind == "require-resolve" {
				required[imp.Path] = true
			}
		}
	}
	imported := reachBy(entry, nil, func(kind string) bool { return kind == "import-statement" })
	plan.linked = map[string]bool{}
	for _, stub := range plan.stubs {
		if _, ok := slices.BinarySearch(imported, stub); ok && !required[stub] && meta.Inputs[stub].Format != "cjs" {
			plan.linked[stub] = true
		}
	}
	started := map[string]bool{}
	for _, stub := range plan.stubs {
		for _, key := range reach(stub, page) {
			started[key] = true
		}
	}
	plan.started = slices.Sorted(maps.Keys(started))
	return plan, nil
}

// sharedChunk is a shared chunk's modules, by their names in the metafile:
// those one set of targets reaches, or, the pool, those of the sets too
// small for a chunk of their own.
type sharedChunk struct {
	modules []string
	pool    bool
}

// sharedChunks groups the modules that two or more targets reach, by
// reachers, all of which mayChunk, by the set of targets that reach them.
// A set whose modules come to chunkAt is a chunk; the smaller sets are one
// chunk together, the pool. A module that a target without a chunk reaches
// stays in the page's file, and so does all it imports, which that target
// reaches too.
func sharedChunks(reachers map[string][]string, sizes map[string]int, mayChunk map[string]bool) []sharedChunk {
	groups := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(reachers)) {
		by := reachers[key]
		if len(by) < 2 || slices.ContainsFunc(by, func(target string) bool { return !mayChunk[target] }) {
			continue
		}
		set := strings.Join(slices.Sorted(slices.Values(by)), "\x00")
		groups[set] = append(groups[set], key)
	}
	var chunks []sharedChunk
	var pool []string
	for _, set := range slices.Sorted(maps.Keys(groups)) {
		size := 0
		for _, key := range groups[set] {
			size += sizes[key]
		}
		if size >= chunkAt {
			chunks = append(chunks, sharedChunk{modules: groups[set]})
		} else {
			pool = append(pool, groups[set]...)
		}
	}
	if len(pool) > 0 {
		slices.Sort(pool)
		chunks = append(chunks, sharedChunk{modules: pool, pool: true})
	}
	return chunks
}

// largest is the module of modules with the most code, the first by name of
// those with as much.
func largest(modules []string, sizes map[string]int) string {
	best := modules[0]
	for _, key := range modules[1:] {
		if sizes[key] > sizes[best] {
			best = key
		}
	}
	return best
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

// startsAwait reports whether one of the modules of the app at keys, by
// their names in the metafile, awaits at its top. A stub runs a module as
// require() does, at once, so a chunk's module would take what it exports
// before the await is done; esbuild lets the require() be.
func startsAwait(appDir string, keys []string) (bool, error) {
	for _, key := range keys {
		source, err := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(key)))
		if err != nil {
			return false, err
		}
		if !strings.Contains(string(source), "await") {
			continue
		}
		loader := api.LoaderJS
		if importmap.Compiled(path.Ext(key)) {
			loader = jsx.Loader(key)
		}
		// A module that does not parse either keeps the page one file.
		result := api.Transform(string(source), api.TransformOptions{
			Loader: loader, Format: api.FormatESModule, LogLevel: api.LogLevelSilent,
			Supported: map[string]bool{"top-level-await": false},
		})
		if len(result.Errors) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// stubExt ends the path of a stub, which is CommonJS.
const stubExt = ".cjs"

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
		case p.linked[key]:
			k, _ := slices.BinarySearch(p.stubs, key)
			return api.OnResolveResult{Path: linkMark + strconv.Itoa(k), External: true}, true
		}
		// Not as key ends: esbuild reads no CommonJS in a .mjs.
		return api.OnResolveResult{Path: key + stubExt, Namespace: stubNamespace}, true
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
			return api.OnResolveResult{Path: args.Path, External: true}, nil // the page's file or a shared chunk
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: splitNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			n, _ := strconv.Atoi(args.Path) // splitNamespace's own paths
			code := p.entryCode(n)
			return api.OnLoadResult{Contents: &code, ResolveDir: appDir, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: stubNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			k, _ := slices.BinarySearch(p.stubs, strings.TrimSuffix(args.Path, stubExt))
			// CommonJS, for the names it exports are the module's, which the
			// page's file gives only once it has run the module.
			code := `module.exports=require(` + jsString(strconv.Itoa(k)) + `).default;`
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: startNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			k, _ := strconv.Atoi(args.Path) // startNamespace's own paths
			code := `import{S` + args.Path + `}from` + jsString(p.specifier(p.home[p.stubs[k]])) + `;export default S` + args.Path + `();`
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS}, nil
		})
	}}
}

// specifier is what the other files of a split bundle import file by.
func (p *splitPlan) specifier(file int) string {
	if file == 0 {
		return chunkSpecifier + p.page
	}
	return chunkSpecifier + p.chunks[file-1]
}

// entryCode is the entry of file: for the page's, an import of the app's
// entry; for each file, a function for each stub it holds that runs its
// module, if it has not run, and gives what it exports, and the functions
// that load what it holds that other files import().
func (p *splitPlan) entryCode(file int) string {
	var code strings.Builder
	if file == 0 {
		code.WriteString("import" + jsString(fileMark+p.entry) + ";\n")
	}
	for k, stub := range p.stubs {
		if p.linked[stub] {
			if file > 0 {
				continue
			}
			var exports []string
			for _, name := range p.linkedNames[k] {
				if name == importmap.WholeModule {
					code.WriteString("export*as " + linkedName(k, nil, name) + " from" + jsString(fileMark+stub) + ";\n")
				} else {
					exports = append(exports, name+" as "+linkedName(k, p.linkedNames[k], name))
				}
			}
			if len(exports) > 0 {
				code.WriteString("export{" + strings.Join(exports, ",") + "}from" + jsString(fileMark+stub) + ";\n")
			}
			continue
		}
		if p.home[stub] == file {
			// require, for it runs the module only when the stub is run, in
			// its place among what the importing module imports.
			code.WriteString("export const S" + strconv.Itoa(k) + "=()=>require(" + jsString(fileMark+stub) + ");\n")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(p.loaders)) {
		if p.home[key] == file {
			code.WriteString("export const " + p.loaders[key] + "=()=>import(" + jsString(fileMark+key) + ");\n")
		}
	}
	return code.String()
}

// jsString is s as a JavaScript string literal.
func jsString(s string) string {
	quoted, _ := json.Marshal(s) // not actionable: a string always marshals
	return string(quoted)
}

// preloadPackages is the function by which an import() of a chunk asks for
// the packages the chunk imports, by their specifiers, when it asks for the
// chunk: the browser would find them only once the chunk has arrived. It
// loads them without running them, which waits for the chunk's own imports.
// Chrome has import maps from 89 and import.meta.resolve from 105: between
// them, the packages load once the chunk has arrived. It notes what it asked
// for on itself, after a / so that no package has the name of a property that
// functions have, such as caller.
const preloadPackages = `function $udonePreload(...s){if(import.meta.resolve)for(const n of s)if(!$udonePreload["/"+n]){$udonePreload["/"+n]=1;const l=document.createElement("link");l.rel="modulepreload";l.href=import.meta.resolve(n);document.head.append(l)}}
`

// packageImport matches the import or export from statement of a package,
// marked, and not an import() of one, which has a parenthesis. Its last group
// is there for what is no JavaScript module, as JSON imported with its type.
var packageImport = regexp.MustCompile(`(?:import|from)\s*"` + regexp.QuoteMeta(packageMark) + `([^"]*)"(\s*with\b)?`)

// chunkPackages are, for each chunk of plan, from 1, the specifiers of the
// packages that it and the shared chunks it needs import, and the page's
// file does not, sorted, each as a string of JavaScript. codes are the
// files' as esbuild wrote them, which mark each package's.
func chunkPackages(plan *splitPlan, codes []string) map[int][]string {
	imported := make([][]string, len(codes))
	for file, code := range codes {
		for _, m := range packageImport.FindAllStringSubmatch(code, -1) {
			if m[2] == "" {
				imported[file] = append(imported[file], jsString(m[1]))
			}
		}
	}
	packages := map[int][]string{}
	for file := 1; file < len(codes); file++ {
		of := slices.Clone(imported[file])
		for _, need := range plan.needs[file] {
			of = append(of, imported[need]...)
		}
		slices.Sort(of)
		packages[file] = slices.DeleteFunc(slices.Compact(of), func(name string) bool { return slices.Contains(imported[0], name) })
	}
	return packages
}

// split writes made's files as plan has them: the page's, as plan.page, and
// a chunk for each of plan.chunks, each of which the import map maps
// chunkSpecifier and its name to, and the workers they start. options are
// those of the one-file bundle, and plugin makes the app's plugin for a build
// with a placer.
func (made *bundled) split(ctx context.Context, plan *splitPlan, options api.BuildOptions, plugin func(placer) api.Plugin, workers *workerBuilds, appDir string) error {
	codes := make([]string, len(plan.chunks)+1)
	metas := make([]string, len(codes))
	build := func(file int) error {
		out := plan.page
		if file > 0 {
			out = plan.chunks[file-1]
		}
		o := options
		o.EntryPointsAdvanced = []api.EntryPoint{{InputPath: splitNamespace + ":" + strconv.Itoa(file), OutputPath: strings.TrimSuffix(out, path.Ext(out))}}
		o.Plugins = []api.Plugin{splitModules(plan, appDir), plugin(plan.place(file))}
		result := api.Build(o)
		if len(result.Errors) > 0 {
			return bundleError(appDir, result.Errors[0])
		}
		if len(result.OutputFiles) != 1 {
			return fmt.Errorf("bundling a part of the app made %d files, not one", len(result.OutputFiles))
		}
		codes[file] = string(result.OutputFiles[0].Contents)
		metas[file] = result.Metafile
		return nil
	}
	// The chunks first, for the page's file exports what they import of
	// its linked modules. A linked module that a chunk imports in a way
	// linkedImports does not read takes a stub after all, and the chunks
	// that import it are built again.
	pending := make([]int, 0, len(plan.chunks))
	for file := 1; file < len(codes); file++ {
		pending = append(pending, file)
	}
	for len(pending) > 0 {
		for _, file := range pending {
			if err := build(file); err != nil {
				return err
			}
		}
		names, unlinked := linkedImports(codes[1:])
		plan.linkedNames = names
		pending = pending[:0]
		for file := 1; file < len(codes); file++ {
			if slices.ContainsFunc(unlinked, func(k int) bool {
				return strings.Contains(codes[file], `"`+linkMark+strconv.Itoa(k)+`"`)
			}) {
				pending = append(pending, file)
			}
		}
		for _, k := range unlinked {
			delete(plan.linked, plan.stubs[k])
		}
	}
	if err := build(0); err != nil {
		return err
	}
	for file := 1; file < len(codes); file++ {
		codes[file] = plan.link(codes[file])
	}
	packages := chunkPackages(plan, codes)
	finish := func(code, out string) (string, error) {
		preloads := false
		code, err := made.finish(ctx, code, out, options, workers)
		if err != nil {
			return "", err
		}
		code = loadCall.ReplaceAllStringFunc(code, func(found string) string {
			key := loadCall.FindStringSubmatch(found)[1]
			home := plan.home[key]
			preload := ""
			if home > 0 {
				// Asked for now, not once the chunk has arrived, but not run:
				// import() would run each as it comes, with the packages it
				// imports, not in the order the chunk imports them.
				early := slices.Clone(packages[home])
				for _, need := range plan.needs[home] {
					early = append(early, jsString(plan.specifier(need)))
				}
				if len(early) > 0 {
					preloads = true
					preload = "$udonePreload(" + strings.Join(early, ",") + "),"
				}
			}
			return "(" + preload + "import(" + jsString(plan.specifier(home)) + ")).then(m=>m." + plan.loaders[key] + "())"
		})
		if preloads {
			code += preloadPackages
		}
		return code, nil
	}
	code, err := finish(codes[0], plan.page)
	if err != nil {
		return err
	}
	made.script = contentName(plan.page, code)
	made.files[made.script] = code
	made.metas[made.script] = metas[0]
	// The page's <script> loads the same file, by the same URL (see
	// copier.page), so the browser runs it once.
	made.chunks = map[string]string{plan.specifier(0): made.script}
	for i, name := range plan.chunks {
		code, err := finish(codes[i+1], name)
		if err != nil {
			return err
		}
		file := contentName(name, code)
		made.files[file] = code
		made.metas[file] = metas[i+1]
		made.chunks[plan.specifier(i+1)] = file
	}
	made.addWorkers(workers)
	return nil
}
