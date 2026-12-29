package build

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/importmap"
)

// hostPackages minifies every package file of made, for hostedPackages.shake
// to finish and hostedPackages.write to write below udone/npm/<hash>/ in
// the output, as hostedPath lays them out, so that the page loads its
// packages from its own origin. Each file is read from the unpacked tree in
// pkgDir and must have the hash the record gives it, the hash of the file
// as published; the map shake leaves holds the hashes of the files as
// written instead.
//
// hash is of every file written, so the directory's URL changes whenever a
// file does, and a host can keep them all for good, like the app's scripts.
// A package's relative imports still find their files.
//
// The module of a CommonJS file that a specifier names and no other file
// requires is what the specifier loads: it exports what the wrapper would,
// and the map lists the specifier no longer in CommonJS, which is what needs
// a wrapper. That saves the page a request for each.
//
// The files that only one module of their package reaches are written into
// that module, CommonJS files by joinedFiles and ES modules by
// joinESModules, so that the page requests a file per package entry rather
// than per package file.
//
// The modules of packages that declare their side effects in package.json
// hold only what the modules that import them take, the app's scripts among
// them: hostPackages needs nothing of the app, and reads the rest, and shake
// reads the app's scripts and shakes them. See shaker. What each kept is
// written as shakeReportPath, below udone. page is index.html, whose inline
// module scripts must import none of them.
//
// Minifying takes out what esbuild calls legal comments, such as React's
// @license header, which shake gathers for one file of the output from
// the packages the output holds a file of, so that the page does not
// download them. Files that are not JavaScript are copied as they are.
func hostPackages(ctx context.Context, pkgDir string, m *minifier, made *importmap.Map, page []byte) (*hostedPackages, error) {
	files := slices.Sorted(maps.Keys(made.Integrity))
	effects, err := readSideEffects(pkgDir, files)
	if err != nil {
		return nil, err
	}
	// Each file is read and minified apart, at once; the first error, in
	// the files' order, is the one returned.
	type minified struct {
		code     []byte
		legal    []string
		commonJS bool
		err      error
	}
	results := make([]minified, len(files))
	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, file := range files {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			r := &results[i]
			if r.err = ctx.Err(); r.err != nil {
				return
			}
			treePath, err := importmap.TreePath(file)
			if err != nil {
				r.err = fmt.Errorf("package file %s: %w", file, err)
				return
			}
			hash := made.Integrity[file]
			// Read only when m does not keep the file minified already.
			source := func() ([]byte, error) {
				source, err := os.ReadFile(filepath.Join(pkgDir, filepath.FromSlash(treePath)))
				if err != nil {
					return nil, fmt.Errorf("package file %s: %w", file, err)
				}
				if importmap.Integrity(source) != hash {
					return nil, fmt.Errorf("%s in the cache does not match js.importmap.json; delete %s and build again", file, pkgDir)
				}
				return source, nil
			}
			_, commonJS := made.Requires[file]
			if !commonJS || !isScript(file) {
				// A file of a package that declares its side effects keeps its
				// whitespace, and with it the comments that mark a call free of
				// side effects, /* @__PURE__ */, which esbuild drops with the
				// whitespace: shaking leaves out what they mark, and minifies
				// the module fully when it writes it.
				r.code, r.legal, r.err = m.packageFile(file, hash, api.FormatESModule, !effects.declared(file), source)
				return
			}
			// Minified first on its own, where process.env.NODE_ENV is
			// replaced: in the function commonJSModule puts it in, process is
			// a parameter.
			r.commonJS = true
			r.code, r.legal, r.err = m.packageFile(file, hash, api.FormatCommonJS, true, source)
		})
	}
	wg.Wait()
	codes := make(map[string][]byte, len(files))
	bodies := map[string][]byte{}  // each CommonJS file's code, minified
	legal := map[string][]string{} // the legal comments of each package, by packageDir
	for i, file := range files {
		switch r := results[i]; {
		case r.err != nil:
			return nil, r.err
		case r.commonJS:
			bodies[file] = r.code
		default:
			codes[file] = r.code
		}
		legal[packageDir(file)] = append(legal[packageDir(file)], results[i].legal...)
	}
	hosted := withoutForwarders(made, bodies)
	required := requiredFiles(hosted)
	modules := joinedFiles(hosted)
	var evals []string
	for _, file := range slices.Sorted(maps.Keys(modules)) {
		var err error
		var comments []string
		if codes[file], comments, err = commonJSModule(m, append([]string{file}, modules[file]...), bodies, hosted, required[file]); err != nil {
			return nil, err
		}
		legal[packageDir(file)] = append(legal[packageDir(file)], comments...)
		if slices.ContainsFunc(append([]string{file}, modules[file]...), func(f string) bool { return !importmap.Strict(bodies[f]) }) {
			evals = append(evals, packageName(file))
		}
	}
	// A file joined to another's module is no file of the output.
	for _, joined := range modules {
		for _, f := range joined {
			delete(hosted.Integrity, f)
			delete(hosted.Requires, f)
		}
	}
	hosted.Barrels = maps.Clone(hosted.Barrels) // joinESModules writes files into wrappers
	if err := checkInlineImports(page, hosted, effects); err != nil {
		return nil, err
	}
	shake := &shaker{effects: effects}
	removed, err := joinESModules(ctx, codes, hosted, shake)
	if err != nil {
		return nil, err
	}
	var inline [][]byte
	for _, code := range importmap.InlineModules(page) {
		inline = append(inline, []byte(code))
	}
	return &hostedPackages{made: hosted, codes: codes, legal: legal, removed: removed, shaker: shake, inline: inline, evals: slices.Compact(evals)}, nil
}

// hostedPackages is what hostPackages made.
type hostedPackages struct {
	// dir holds the package files, relative to the output, with a trailing
	// slash, once shaken.
	dir string
	// made is the record of the files as written.
	made *importmap.Map
	// codes are the files to write below dir, by their path there.
	codes map[string][]byte

	// legal holds the legal comments of each package, by packageDir. shake
	// gathers from it licenses, what licensesFile holds, if anything: the
	// comments of every package the output holds a file of.
	legal map[string][]string
	// workers holds the legal comments of the workers' bundles, by the file
	// each is written as.
	workers  map[string][]string
	licenses []byte

	// evals names, sorted, the packages with a CommonJS file that is not
	// strict, which commonJSModule runs by new Function.
	evals []string

	removed []string // the files written into others' modules
	shaker  *shaker

	// inline are the module scripts index.html holds itself, which import
	// packages as the app's scripts do.
	inline [][]byte
}

// shake shakes the modules of h with what app, the app's scripts, takes of
// them, and finishes the record and dir with the files as they are then.
func (h *hostedPackages) shake(app [][]byte) error {
	hosted, codes := h.made, h.codes
	dropped, err := h.shaker.run(app)
	if err != nil {
		return err
	}
	dropped = append(dropped, unloadedEntries(hosted, codes, h.shaker.published, slices.Concat(app, h.inline))...)
	removed := append(h.removed, dropped...)
	// A wrapper may have imported a dropped module by a specifier before it
	// was shaken.
	maps.DeleteFunc(hosted.Imports, func(_, file string) bool { return slices.Contains(dropped, file) })
	for _, f := range removed {
		delete(hosted.Integrity, f)
	}
	// What redirected to a joined file was an import of the module it is in
	// now, which names no URL.
	hosted.Redirects = maps.Clone(hosted.Redirects)
	maps.DeleteFunc(hosted.Redirects, func(_, file string) bool { return slices.Contains(removed, file) })
	gone := func(file string) bool {
		_, ok := hosted.Integrity[file]
		return !ok
	}
	hosted.Fetch = slices.DeleteFunc(hosted.Fetch, gone)
	hosted.Preload = slices.DeleteFunc(slices.Clone(hosted.Preload), gone)
	// The file of each CommonJS specifier, and each file of Relative, now
	// exports what its wrapper would, so the specifier loads it with no
	// wrapper, and the ES module that imports it needs no entry in the
	// import map.
	hosted.CommonJS, hosted.Relative = nil, nil
	whole := sha256.New()
	for _, file := range slices.Sorted(maps.Keys(codes)) {
		whole.Write(fmt.Appendf(nil, "%s\x00%d\x00", file, len(codes[file])))
		whole.Write(codes[file])
	}
	h.dir = udone + "/npm/" + hex.EncodeToString(whole.Sum(nil)[:4]) + "/"
	legal := h.legalOfOutput()
	maps.Copy(legal, h.workers)
	h.licenses = licenses(legal)
	for file, code := range codes {
		hosted.Integrity[file] = integrity(code)
	}
	return hostFiles(hosted, codes)
}

// preload adds to the record's Preload the modules that page, the code of
// the page's file, loads through static imports. The record lists those the
// app's modules reach so, with what they import in turn; a package that only
// a lazy module imports is among them too once the bundle holds that module,
// as the page's file then imports the package itself. It returns, sorted,
// the specifiers of the style sheets page imports, each of which a module of
// udone's own adds.
func (h *hostedPackages) preload(page string) ([]string, error) {
	var styles []string
	listed := map[string]bool{}
	for _, file := range slices.Concat(h.made.Preload, h.made.Fetch) {
		listed[file] = true
	}
	var follow func(importer, code string) error
	follow = func(importer, code string) error {
		specifiers, err := staticImports(code)
		if err != nil {
			return err
		}
		for _, specifier := range specifiers {
			if barrel, ok := h.made.BarrelModule(specifier); ok {
				// preloads lists the wrapper itself.
				if err := follow("", barrel); err != nil {
					return err
				}
				continue
			}
			if slices.Contains(h.made.Styles, specifier) {
				styles = append(styles, specifier)
				continue
			}
			file, ok := h.made.Imports[specifier]
			if !ok {
				file, ok = relativeFile(h.made, importer, specifier)
			}
			if !ok || listed[file] || !isScript(file) {
				continue // not a package's, listed with what it imports, or JSON
			}
			listed[file] = true
			h.made.Preload = append(h.made.Preload, file)
			if err := follow(file, string(h.codes[file])); err != nil {
				return err
			}
		}
		return nil
	}
	if err := follow("", page); err != nil {
		return nil, err
	}
	slices.Sort(h.made.Preload)
	slices.Sort(styles)
	return slices.Compact(styles), nil
}

// staticImports are the specifiers of code's import and export from
// statements.
func staticImports(code string) ([]string, error) {
	var mu sync.Mutex
	var specifiers []string
	result := api.Build(api.BuildOptions{
		Stdin:    &api.StdinOptions{Contents: code, Loader: api.LoaderJS},
		Bundle:   true,
		Write:    false,
		Format:   api.FormatESModule,
		LogLevel: api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "udone-static", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveJSImportStatement {
					mu.Lock()
					defer mu.Unlock()
					specifiers = append(specifiers, args.Path)
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
		}}},
	})
	for _, m := range result.Errors {
		// esbuild resolves an import() by a pattern itself, and cannot here
		// (see esImports): it is no static import.
		if !strings.HasPrefix(m.Text, "Could not resolve ") {
			return nil, fmt.Errorf("reading the imports of a module: %s", m.Text)
		}
	}
	slices.Sort(specifiers)
	return specifiers, nil
}

// legalOfOutput is the legal comments of the packages the output holds a
// file of, as licenses takes them: all of a package's comments, as its
// license covers the package and not the file that states it.
func (h *hostedPackages) legalOfOutput() map[string][]string {
	shipped := map[string][]string{}
	add := func(file string) {
		if dir := packageDir(file); h.legal[dir] != nil {
			shipped[dir] = h.legal[dir]
		}
	}
	for file := range h.codes {
		add(file)
	}
	// A wrapper's files are joined to it, and the map still names the
	// package file its specifier was.
	for specifier := range h.made.Barrels {
		add(h.made.Imports[specifier])
	}
	return shipped
}

// licensesFile is where the output holds the legal comments of the
// packages, relative to it. The page does not load it: it is there to be
// read, as a package's own LICENSE file is.
const licensesFile = udone + "/licenses.txt"

// licenses is the text of licensesFile: each package of legal, by its
// name@version, in order, then its legal comments, each once, in the order
// it first came. It is empty if no package has any.
func licenses(legal map[string][]string) []byte {
	var b strings.Builder
	for _, pkg := range slices.Sorted(maps.Keys(legal)) {
		seen := map[string]bool{}
		for _, comment := range legal[pkg] {
			if seen[comment] {
				continue
			}
			if len(seen) == 0 {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(pkg + ":\n")
			}
			seen[comment] = true
			b.WriteString("\n" + comment + "\n")
		}
	}
	return []byte(b.String())
}

// legalComments splits what esbuild gives as a file's legal comments, each
// followed by a newline, into the comments.
func legalComments(text []byte) []string {
	var comments []string
	rest := string(text)
	for rest != "" {
		var end int
		if strings.HasPrefix(rest, "/*") {
			if end = strings.Index(rest, "*/"); end >= 0 {
				end += len("*/")
			}
		} else {
			end = strings.IndexByte(rest, '\n') // a // comment
		}
		if end < 0 {
			end = len(rest)
		}
		comments = append(comments, rest[:end])
		rest = strings.TrimPrefix(rest[end:], "\n")
	}
	return comments
}

// hostedPath is where the package file written as "name@version/path" is in
// the output, below the packages' directory: name/version/path, with no @,
// as radix-ui/react-dialog/1.2.3/dist/index.mjs for @radix-ui/react-dialog.
// A host may answer a URL with @ by redirecting to its percent-encoded
// form, as Cloudflare does, and a module that comes through a redirect can
// load twice: React then has two copies whose hooks do not see each other
// (#242).
func hostedPath(file string) string {
	at := strings.Index(file[1:], "@") + 1
	if at == 0 {
		return file
	}
	return strings.TrimPrefix(file[:at], "@") + "/" + file[at+1:]
}

// hostFiles renames each package file of made, and of codes, to its
// hostedPath, so that what reads the record names the files as written. Two
// files that would be written at one path are an error.
func hostFiles(made *importmap.Map, codes map[string][]byte) error {
	from := map[string]string{} // hosted path -> file
	for file := range codes {
		hosted := hostedPath(file)
		if other, ok := from[hosted]; ok {
			return fmt.Errorf("package files %s and %s would both be written as %s", other, file, hosted)
		}
		from[hosted] = file
	}
	renamed := make(map[string][]byte, len(codes))
	for file, code := range codes {
		renamed[hostedPath(file)] = code
	}
	clear(codes)
	maps.Copy(codes, renamed)
	keys := func(m map[string]string) map[string]string {
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[hostedPath(k)] = v
		}
		return out
	}
	values := func(m map[string]string) map[string]string {
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = hostedPath(v)
		}
		return out
	}
	list := func(files []string) []string {
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = hostedPath(f)
		}
		return out
	}
	made.Imports = values(made.Imports)
	made.Integrity = keys(made.Integrity)
	made.Redirects = values(keys(made.Redirects))
	requires := make(map[string]map[string]string, len(made.Requires))
	for file, r := range made.Requires {
		requires[hostedPath(file)] = values(r)
	}
	made.Requires = requires
	exports := make(map[string][]string, len(made.Exports))
	for file, names := range made.Exports {
		exports[hostedPath(file)] = names
	}
	made.Exports = exports
	made.Relative, made.Preload, made.Fetch = list(made.Relative), list(made.Preload), list(made.Fetch)
	return nil
}

// write writes the package files of h into outDir, what shaking kept, and
// licensesFile if they have legal comments.
func (h *hostedPackages) write(outDir string) error {
	if err := writeShakeReport(outDir, h.shaker.decided); err != nil {
		return err
	}
	for file, code := range h.codes {
		if err := writeFile(outDir, h.dir+file, string(code)); err != nil {
			return err
		}
	}
	if len(h.licenses) == 0 {
		return nil
	}
	return writeFile(outDir, licensesFile, string(h.licenses))
}

// forwarder matches the minified code of a CommonJS file that only replaces
// its exports with another file's: module.exports = require("./x").
var forwarder = regexp.MustCompile(`^(?:"use strict";)?module\.exports=require\(("(?:[^"\\]|\\.)*")\);?\s*$`)

// withoutForwarders is made without the CommonJS files that only forward to
// another file, which is what a package's entry that picks its build by
// process.env.NODE_ENV comes to once that is set: what requires a forwarder
// requires its file instead, and a specifier that names one points at its
// file. Requiring the file directly runs the same code at the same moment
// and returns the same exports. bodies holds each CommonJS file's minified
// code.
func withoutForwarders(made *importmap.Map, bodies map[string][]byte) *importmap.Map {
	to := map[string]string{} // forwarder -> the file it forwards to
	for file, body := range bodies {
		m := forwarder.FindSubmatch(body)
		if m == nil {
			continue
		}
		var specifier string
		if json.Unmarshal(m[1], &specifier) != nil {
			continue
		}
		if slices.Contains(made.Relative, file) {
			continue // an ES module imports it by its URL
		}
		if target, ok := made.Requires[file][specifier]; ok && target != file {
			if _, isCJS := made.Requires[target]; isCJS {
				to[file] = target
			}
		}
	}
	// Break any cycle of forwarders so at least one member remains in the output.
	for _, file := range slices.Sorted(maps.Keys(to)) {
		seen := map[string]bool{}
		cur := file
		for {
			next, ok := to[cur]
			if !ok {
				break
			}
			if seen[next] {
				delete(to, cur)
				break
			}
			seen[cur] = true
			cur = next
		}
	}
	resolve := func(file string) string {
		for {
			next, ok := to[file]
			if !ok {
				return file
			}
			file = next
		}
	}
	hosted := *made
	hosted.Imports, hosted.Integrity = maps.Clone(made.Imports), map[string]string{}
	hosted.Requires, hosted.Exports, hosted.Fetch = map[string]map[string]string{}, map[string][]string{}, nil
	for file, hash := range made.Integrity {
		if _, ok := to[file]; !ok {
			hosted.Integrity[file] = hash
		}
	}
	for file, requires := range made.Requires {
		if _, ok := to[file]; ok {
			continue
		}
		hosted.Requires[file] = map[string]string{}
		for specifier, target := range requires {
			hosted.Requires[file][specifier] = resolve(target)
		}
	}
	for _, specifier := range made.CommonJS {
		file := resolve(made.Imports[specifier])
		hosted.Imports[specifier] = file
		names := append(slices.Clone(hosted.Exports[file]), made.Exports[made.Imports[specifier]]...)
		slices.Sort(names)
		hosted.Exports[file] = slices.Compact(names)
	}
	for _, file := range made.Relative {
		hosted.Exports[file] = made.Exports[file]
	}
	for _, file := range made.Fetch {
		if _, ok := to[file]; !ok {
			hosted.Fetch = append(hosted.Fetch, file)
		}
	}
	return &hosted
}

// requiredFiles are the files that a CommonJS file requires.
func requiredFiles(made *importmap.Map) map[string]bool {
	required := map[string]bool{}
	for _, requires := range made.Requires {
		for _, target := range requires {
			required[target] = true
		}
	}
	return required
}

// joinedFiles gives the module each CommonJS file is written in: it maps the
// file each module is written as to the other files it holds, sorted. A file
// keeps a module of its own if the page or an ES module imports it by its
// URL, which a specifier or made.Relative tells, if a file of another package
// requires it, or if more than one such module reaches it; any other file is
// joined to the one module that reaches it, so that the page need not
// request it alone. Files only join files of their own package, so the
// output has no more of a package than the package itself holds, and a
// file's code still runs only when it is first required.
func joinedFiles(made *importmap.Map) map[string][]string {
	own := map[string]bool{} // the files a module is written as
	edges := make(map[string][]string, len(made.Requires))
	for file, requires := range made.Requires {
		if exported(made, file) {
			own[file] = true
		}
		edges[file] = nil
		for _, target := range requires {
			if _, commonJS := made.Requires[target]; !commonJS {
				continue
			}
			edges[file] = append(edges[file], target)
			if packageDir(target) != packageDir(file) {
				own[target] = true
			}
		}
	}
	return groupFiles(edges, own)
}

// groupFiles gives the module each file of edges is written in, as
// joinedFiles does: edges maps each file to those it loads, all of them keys
// of edges, and own holds the files that must keep a module of their own. A
// file that more than one module reaches gets one too, and so on until every
// other file has the one module that reaches it.
func groupFiles(edges map[string][]string, own map[string]bool) map[string][]string {
	own = maps.Clone(own)
	for {
		reached := map[string]string{} // a file -> the one module that reaches it, or "" for several
		for _, file := range slices.Sorted(maps.Keys(own)) {
			seen := map[string]bool{}
			var walk func(string)
			walk = func(f string) {
				for _, target := range edges[f] {
					if own[target] || seen[target] {
						continue
					}
					seen[target] = true
					if by, ok := reached[target]; ok && by != file {
						reached[target] = ""
					} else {
						reached[target] = file
					}
					walk(target)
				}
			}
			walk(file)
		}
		// A file that several modules reach gets its own, but not one that
		// only such files require, which may join that file's module then.
		shared := map[string]bool{}
		for f, targets := range edges {
			for _, target := range targets {
				by, ok := reached[f]
				if several, reachedTarget := reached[target]; reachedTarget && several == "" && (own[f] || ok && by != "") {
					shared[target] = true
				}
			}
		}
		for f := range shared {
			own[f] = true
		}
		if len(shared) > 0 {
			continue
		}
		modules := map[string][]string{}
		for file := range edges {
			switch by, ok := reached[file]; {
			case own[file]:
				if _, ok := modules[file]; !ok {
					modules[file] = nil
				}
			case ok:
				modules[by] = append(modules[by], file)
			default:
				modules[file] = nil // no module reaches it
			}
		}
		for _, joined := range modules {
			slices.Sort(joined)
		}
		return modules
	}
}

// packageName is the name of the package that holds the package file.
func packageName(file string) string {
	name, _, _ := strings.Cut(file[1:], "@") // a scope starts with @ too
	return file[:1] + name
}

// packageDir is the name@version directory that holds the package file.
func packageDir(file string) string {
	at := strings.Index(file[1:], "@") + 1 // a scope starts with @ too
	if slash := strings.Index(file[at:], "/"); at > 0 && slash >= 0 {
		return file[:at+slash]
	}
	return file
}

// isScript reports whether a package file is JavaScript, which hostPackages
// minifies.
func isScript(file string) bool {
	switch path.Ext(file) {
	case ".js", ".mjs", ".cjs":
		return true
	}
	return false
}

// commonJSModule converts CommonJS files to one ES module that the browser
// loads like any other, so that it needs no loader. Each file's code runs
// once, on the first call of its run function, which returns its
// module.exports, as the loader's require does. The module imports the r of
// each CommonJS file outside it that the code can require, and the namespace
// of each ES module, and each file's require returns those, or calls the run
// function of a file in the module, so the code runs when it is first
// required, as in Node. The module is written as the first file, and exports
// its run function as r if another file requires it. The other files are
// those only the first one reaches, which joinedFiles gives.
//
// Each file's code runs in a function with module, exports, require and
// process, as the loader runs it. A file that starts with "use strict" is
// that function's body; any other is the source of a new Function, as in the
// loader, since a module is always strict. All r needs is hoisted, so that it
// works even when a cycle of imports calls it before the module itself has
// run.
//
// The file of a CommonJS specifier, and a file of made.Relative, which an ES
// module of its package imports by its URL, also export what a wrapper of the
// file would, so that the specifier, or the ES module, loads the file itself
// and not a wrapper too: that saves the page a request for each. Such a
// module runs the code when it runs itself, as a bundler's does. If another
// file requires it as well, the code runs when the first module that imports
// it runs, rather than at that require, which only gets its exports: a
// moment earlier, in the same evaluation of the modules, since the page
// imports the specifier, or the ES module, anyway.
//
// bodies holds each file's code, minified as CommonJS, and m minifies the
// module, returning its legal comments apart, as minify does.
func commonJSModule(m *minifier, files []string, bodies map[string][]byte, made *importmap.Map, required bool) ([]byte, []string, error) {
	file := files[0]
	index := make(map[string]int, len(files))
	for i, f := range files {
		index[f] = i
	}
	var head, b strings.Builder
	imported := map[string]string{} // a file outside the module -> its local name
	for i, f := range files {
		requires := made.Requires[f]
		var cases strings.Builder
		for _, specifier := range slices.Sorted(maps.Keys(requires)) {
			target := requires[specifier]
			quotedSpec, _ := json.Marshal(specifier)
			if j, ok := index[target]; ok {
				fmt.Fprintf(&cases, "case %s: return __udone_run_%d();\n", quotedSpec, j)
				continue
			}
			_, commonJS := made.Requires[target]
			local, ok := imported[target]
			if !ok {
				local = fmt.Sprintf("__udone_import_%d", len(imported))
				imported[target] = local
				quotedURL, _ := json.Marshal(relativeURL(path.Dir(hostedPath(file)), hostedPath(target)))
				switch {
				case commonJS:
					fmt.Fprintf(&head, "import { r as %s } from %s;\n", local, quotedURL)
				case path.Ext(target) == ".json":
					fmt.Fprintf(&head, "import %s from %s with { type: \"json\" };\n", local, quotedURL)
				default:
					fmt.Fprintf(&head, "import * as %s from %s;\n", local, quotedURL)
				}
			}
			if commonJS {
				fmt.Fprintf(&cases, "case %s: return %s();\n", quotedSpec, local)
			} else {
				fmt.Fprintf(&cases, "case %s: return %s;\n", quotedSpec, local)
			}
		}
		name, err := json.Marshal(f)
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(&b, `function __udone_require_%[1]d(specifier) {
switch (specifier) {
%[2]s}
var error = new Error("Cannot find module '" + specifier + "' from " + %[3]s);
error.code = "MODULE_NOT_FOUND";
throw error;
}
var __udone_module_%[1]d;
function __udone_run_%[1]d() {
if (__udone_module_%[1]d === undefined) {
__udone_module_%[1]d = { exports: {} };
__udone_code_%[1]d.call(__udone_module_%[1]d.exports, __udone_module_%[1]d, __udone_module_%[1]d.exports, __udone_require_%[1]d, { env: { NODE_ENV: "production" } });
}
return __udone_module_%[1]d.exports;
}
`, i, cases.String(), name)
		body := bodies[f]
		if importmap.Strict(body) {
			fmt.Fprintf(&b, "function __udone_code_%d(module, exports, require, process) {\n%s\n}\n", i, body)
			continue
		}
		quoted, err := json.Marshal(string(body))
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(&b, `function __udone_code_%d(module, exports, require, process) {
return new Function("module", "exports", "require", "process", %s).call(this, module, exports, require, process);
}
`, i, quoted)
	}
	named := exported(made, file)
	if required || !named {
		b.WriteString("export { __udone_run_0 as r };\n")
	}
	if named {
		b.WriteString("const m = __udone_run_0();\n")
		made.ReExport(&b, file)
	}
	return m.minify(file, []byte(head.String()+b.String()), api.FormatESModule)
}

// exported reports whether the module of the CommonJS file exports what a
// wrapper of it would: whether a CommonJS specifier names the file, or an ES
// module imports it by its URL.
func exported(made *importmap.Map, file string) bool {
	return slices.Contains(made.Relative, file) || slices.ContainsFunc(made.CommonJS, func(specifier string) bool {
		return made.Imports[specifier] == file
	})
}

// integrity is the Subresource Integrity hash of a file build writes, which
// index.html carries for the browser to check: a sha256 of content, shorter
// than the record's sha384 of the file as published, which importmap.Integrity
// gives and which build checks only against the cache.
func integrity(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}
