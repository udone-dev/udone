// Package importmap makes and keeps js.importmap.json, the record of which
// package file each bare import of the app loads, and finds what the app
// imports.
package importmap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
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
	"github.com/foalk-inc/udone/internal/files"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/tailwind"
	"github.com/foalk-inc/udone/internal/testapi"
)

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// esbuildCompiler is a compiler that is esbuild's own transform, as
// jsx.Compiler is: WalkApp lets the bundler read the files with what Walk
// sets, rather than compile each and parse what comes out, which parses it
// twice. Walk returns, by specifier, the names the compiled code may import
// beyond what the bundler's does.
type esbuildCompiler interface {
	Walk(o *api.BuildOptions) map[string][]string
}

// Record is js.importmap.json. Files are written as "name@version/path", which
// is the same below the local prefix and below the CDN. dev and the dev
// server use the embedded Map; build uses Production.
type Record struct {
	Lock string `json:"lock"` // LockID of the js.lock it was made from
	// Plugins are the plugins of package.json the record was made with.
	Plugins []string `json:"plugins,omitempty"`
	// Tailwind pins the executable the tailwind plugin runs.
	Tailwind   *tailwind.Pin `json:"tailwind,omitempty"`
	Map                      // the development files
	Production Map           `json:"production"` // the files of the production build
}

// Map is what the browser needs to load the packages of one build.
type Map struct {
	Imports   map[string]string `json:"imports"`
	Integrity map[string]string `json:"integrity"`
	// Redirects maps a path that a package's relative import names, such as
	// x@1.0.0/util, to the file it means, x@1.0.0/util.js. Bundlers try
	// extensions and index files; a browser loads the URL as written, so the
	// import map sends it to the real file.
	Redirects map[string]string `json:"redirects,omitempty"`
	// Barrels are the specifiers whose package entry only re-exports, each
	// with the wrapper the import map points it at instead.
	Barrels map[string]Barrel `json:"barrels,omitempty"`
	// Slow are the barrels the page loads whole nonetheless, which dev, tidy
	// and build warn about.
	Slow []Slow `json:"slow,omitempty"`
	// Process reports whether a package file the browser loads as a module
	// reads process.env, which bundlers replace and browsers do not have.
	Process bool `json:"process,omitempty"`

	// With the commonjs plugin: CommonJS lists, sorted, the specifiers in
	// Imports whose file is CommonJS. A browser cannot load those as modules,
	// so they load through the loader, which runs the files as published.
	CommonJS []string `json:"commonjs,omitempty"`
	// Requires tells the loader, for every CommonJS file, which file each
	// require in it loads. A file not in Requires is an ES module.
	Requires map[string]map[string]string `json:"requires,omitempty"`
	// Exports names what the CommonJS file of each specifier in CommonJS
	// exports, found statically, so that ES modules can import them by name.
	Exports map[string][]string `json:"exports,omitempty"`
	// Relative lists, sorted, the CommonJS files that an ES module of a
	// package imports by a relative path, as eventemitter3's index.mjs
	// imports "./index.js". The import map sends the URL of each to a
	// wrapper of its own, as for a CommonJS specifier, keyed by the file.
	Relative []string `json:"relative,omitempty"`
	// Styles lists, sorted, the specifiers in Imports whose file is a style
	// sheet, as "react-day-picker/style.css", which the app imports as
	// bundlers let it, or a style sheet of the app @imports. The import map
	// sends each to a module that adds the sheet to the page, at StylePath;
	// Sheet points the app's @import at the file.
	Styles []string `json:"styles,omitempty"`
	// Preload, in the production map only, lists, sorted, the ES module files
	// its entries reach through static imports. A page can declare them up
	// front, so the browser need not find them one import at a time. A file
	// only an import() reaches is left out.
	Preload []string `json:"preload,omitempty"`
	// Fetch, in the production map only, lists, sorted, the CommonJS files the
	// loader fetches for what its entries reach through static imports: each
	// such CommonJS file and all it requires. A page can declare them up front
	// too, so they need not wait until the modules have loaded.
	Fetch []string `json:"fetch,omitempty"`
	// Tests maps testapi.Specifier, which no package provides, to
	// testapi.Path below udone's own files. Only udone test's map has it; no
	// record keeps it.
	Tests bool `json:"-"`
	// TestNames are, in udone test's map, by test file, the names it and all
	// it imports take from testapi.Specifier, as App's.
	TestNames map[string][]string `json:"-"`
	// Chunks maps the specifiers of the app's own files that build writes
	// apart, as the chunks of a split bundle, to their URLs. Only build's map has them; no record keeps them.
	Chunks map[string]string `json:"-"`
}

// CommonJSPlugin is the plugin that lets packages be CommonJS.
const CommonJSPlugin = "commonjs"

// Features are the web features every page udone serves and builds uses, by
// their keys in web-features: its modules load through an import map.
var Features = []string{"html.elements.script.type.importmap"}

// JSONModules is the key in web-features of JSON modules, which udone loads a
// .json file a CommonJS file requires as: import … with { type: "json" }.
const JSONModules = "javascript.statements.import.import_attributes.type_json"

// RequiresJSON reports whether a CommonJS file of r, in dev or in the build,
// requires a .json file, which the page then loads as a JSON module.
func (r Record) RequiresJSON() bool {
	for _, m := range []Map{r.Map, r.Production} {
		for _, requires := range m.Requires {
			for _, target := range requires {
				if path.Ext(target) == ".json" {
					return true
				}
			}
		}
	}
	return false
}

// disabled starts the path esbuild gives a module that a package's browser
// field maps to false.
const disabled = "(disabled):"

// ReactRefreshPlugin is the plugin that keeps React state across edits in the
// dev server: the development build registers components with the runtime
// of the react-refresh package, which the app then imports like any other.
const ReactRefreshPlugin = "react-refresh"

// LockID names a js.lock content: the package tree in the cache and the
// record both refer to it.
func LockID(lock []byte) string {
	sum := sha256.Sum256(lock)
	return hex.EncodeToString(sum[:8])
}

// Read reads the record at name. A missing file gives an error matching
// fs.ErrNotExist.
func Read(name string) (Record, error) {
	var r Record
	content, err := os.ReadFile(name)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(content, &r); err != nil {
		return r, fmt.Errorf("%s: %w; delete it and run udone tidy, which makes it again", filepath.Base(name), err)
	}
	return r, nil
}

// Write writes r to name and reports whether the file changed.
func Write(name string, r *Record) (bool, error) {
	content, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return false, err
	}
	return files.Replace(name, append(content, '\n'))
}

// ProcessPath is where the process shim is, below udone's own files.
const ProcessPath = "process.js"

// ProcessShim is the script at ProcessPath. It gives packages written for
// bundlers the process.env.NODE_ENV a bundler would have put in its place,
// with nodeEnv as its value, and nothing else of Node: NODE_ENV is the de
// facto flag for development checks, while Buffer, global and the rest
// belong to Node itself. Head loads it as a classic script, which runs
// before any module, so it is in place before the packages load. It is a
// file, not an inline script, so that a Content Security Policy that allows
// the page's own scripts allows it too.
func ProcessShim(nodeEnv string) string {
	return `globalThis.process = { env: { NODE_ENV: "` + nodeEnv + `" } };` + "\n"
}

// Head is what index.html gets in place of <!-- importmap -->: the import map,
// with the URL url gives each package file, and, if a package needs it, the
// script that loads the process shim from ProcessPath. The CommonJS
// specifiers point at their Wrapper, and the barrels at theirs: udone gives
// the URL of each of udone's own files from its path below them, such as
// WrapperPath.
func (r *Map) Head(url func(file string) string, udone func(path string) string) (string, error) {
	imports, integrity := map[string]string{}, map[string]string{}
	for specifier, file := range r.Imports {
		imports[specifier] = url(file)
	}
	for _, specifier := range r.CommonJS {
		imports[specifier] = udone(WrapperPath(specifier))
	}
	for specifier := range r.Barrels {
		imports[specifier] = udone(BarrelPath(specifier))
	}
	for _, specifier := range r.Styles {
		imports[specifier] = udone(StylePath(specifier))
	}
	if r.Tests {
		imports[testapi.Specifier] = udone(testapi.Path)
	}
	maps.Copy(imports, r.Chunks)
	for written, file := range r.Redirects {
		imports[url(written)] = url(file)
	}
	// After the redirects: an import map does not map the URL it maps to
	// again, so one that names a relative CommonJS file goes to its wrapper.
	for _, file := range r.Relative {
		for written, to := range r.Redirects {
			if to == file {
				imports[url(written)] = udone(WrapperPath(file))
			}
		}
		imports[url(file)] = udone(WrapperPath(file))
	}
	for file, hash := range r.Integrity {
		// The browser checks an import map's integrity only when it fetches
		// a module. An asset, such as a font a package's style sheet names,
		// loads as no module: a package's import of one as a module is an
		// error of Make. Its hash is for build, which checks the file
		// against it before it writes it.
		if !compat.IsAsset(file) {
			integrity[url(file)] = hash
		}
	}
	page := map[string]any{"imports": imports}
	if len(integrity) > 0 {
		page["integrity"] = integrity
	}
	mapJSON, err := json.Marshal(page)
	if err != nil {
		return "", err
	}
	head := `<script type="importmap">` + string(mapJSON) + `</script>`
	if r.Process {
		head += `<script src="` + html.EscapeString(udone(ProcessPath)) + `"></script>`
	}
	return head, nil
}

// StylePath is where the module of the style sheet specifier is, below udone's
// own files.
func StylePath(specifier string) string {
	return "css/" + specifier + ".js"
}

// Style gives the file and the integrity of the style sheet that specifier
// names, if it is one of Styles.
func (r *Map) Style(specifier string) (file, integrity string, ok bool) {
	if !slices.Contains(r.Styles, specifier) {
		return "", "", false
	}
	file = r.Imports[specifier]
	return file, r.Integrity[file], true
}

// Make lets esbuild do the `exports` resolution: it walks the app from
// the entries once for the development files and once for the production
// files, writes nothing, and reports which files were reached. Every package
// file gets a hash, taken from the unpacked tree in pkgDir. The result's Lock
// is left for the caller to set.
//
// Each walk compiles the app's TSX with the compiler of its build, since
// what the compiled code imports, such as the JSX runtime, differs. The
// production walk also sets process.env.NODE_ENV to "production", so that a
// CommonJS package that picks its file by it reaches only the production one.
//
// jsr maps the name the app imports each JSR package by to the name of its
// package in the tree, as npm.Manifest.JSR gives them: the record keeps the
// name the app imports.
//
// A CommonJS package is an error unless plugins has CommonJSPlugin. With it,
// the record also holds what the loader needs to run the CommonJS files.
func Make(ctx context.Context, development, production compiler, appDir, pkgDir string, packages []npm.Package, jsr map[string]string, plugins []string) (*Record, error) {
	appDir, pkgDir = compat.Real(appDir), compat.Real(pkgDir)
	for _, plugin := range plugins {
		if _, retired := builtInSince061[plugin]; retired {
			continue // PluginWarnings says to take it out
		}
		if !slices.ContainsFunc(builtIn, func(p builtInPlugin) bool { return p.name == plugin }) {
			return nil, unknownPlugin(plugin)
		}
	}
	starts, sheets, err := wholeApp(appDir)
	if err != nil {
		return nil, err
	}
	developed, err := makeMap(ctx, development, appDir, pkgDir, packages, jsr, plugins, nil, false, starts, sheets)
	if err != nil {
		return nil, err
	}
	produced, err := makeMap(ctx, production, appDir, pkgDir, packages, jsr, plugins, nil, true, starts, sheets)
	if err != nil {
		return nil, err
	}
	return &Record{Plugins: plugins, Map: *developed, Production: *produced}, nil
}

// MakeSite is r's production map for the site named name alone, whose page
// links sheets: r is the record of the whole app, of which the site reaches a
// part, and a page must not load what only another site needs. The rest is as
// for Make. What the site needs and r does not have, or has with another
// hash, is an error that says to run tidy.
func (r *Record) MakeSite(ctx context.Context, production compiler, appDir, pkgDir string, packages []npm.Package, jsr map[string]string, name string, sheets []string) (*Map, error) {
	appDir, pkgDir = compat.Real(appDir), compat.Real(pkgDir)
	starts, err := SiteEntries(appDir, name)
	if err != nil {
		return nil, err
	}
	made, err := makeMap(ctx, production, appDir, pkgDir, packages, jsr, r.Plugins, nil, true, starts, sheets)
	if err != nil {
		return nil, err
	}
	var missing []string
	for file, hash := range made.Integrity {
		if r.Production.Integrity[file] != hash {
			missing = append(missing, file)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return nil, fmt.Errorf("js.importmap.json does not cover %s; run udone tidy", strings.Join(missing, ", "))
	}
	return made, nil
}

// MakeTests is the development map of Make for the app with its tests, the
// files named by tests relative to appDir, as entries too, and with Tests;
// jsr is as for Make.
// It is udone test's alone: what only the tests import is no part of the
// app's record. A test that fails the walk, as one that imports what the
// lock does not have, is left out, with why, in skipped, so that the others
// still run; the walk is made again without it. Another file that fails the
// walk, as a helper the tests import, fails it all.
func MakeTests(ctx context.Context, c compiler, appDir, pkgDir string, packages []npm.Package, jsr map[string]string, plugins, tests []string) (made *Map, skipped map[string]error, err error) {
	tests = slices.Clone(tests)
	entries, sheets, err := wholeApp(appDir)
	if err != nil {
		return nil, nil, err
	}
	for {
		starts := slices.Clone(entries)
		for _, test := range tests {
			starts = append(starts, filepath.Join(appDir, filepath.FromSlash(test)))
		}
		made, err = makeMap(ctx, c, appDir, pkgDir, packages, jsr, plugins, nil, false, starts, sheets)
		var at *FileError
		if errors.As(err, &at) && slices.Contains(tests, at.File) {
			if skipped == nil {
				skipped = map[string]error{}
			}
			skipped[at.File] = err
			tests = slices.DeleteFunc(tests, func(t string) bool { return t == at.File })
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		made.Tests = true
		return made, skipped, nil
	}
}

// FileError is an error of a walk in a file of the app or of a local package.
type FileError struct {
	File string // as compat.Name names it
	Line int    // of what failed; 0 if unknown
	Text string
}

func (e *FileError) Error() string {
	if e.Line == 0 {
		return e.File + ": " + e.Text
	}
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Text)
}

// ImportLine is the line of the first import of specifier in source, a
// module or a style sheet, or 0 if none looks like one.
func ImportLine(source []byte, specifier string) int {
	quoted := regexp.QuoteMeta(specifier)
	statement := regexp.MustCompile(`\b(?:from|import(?:\s*\(|\s+url\()?)\s*(?:"` + quoted + `"|'` + quoted + `')`)
	at := statement.FindIndex(source)
	if at == nil {
		return 0
	}
	return bytes.Count(source[:at[1]], []byte("\n")) + 1
}

// buildError is what esbuild says in msg, of a build in dir, as a
// FileError when it is in a file of the app at appDir or of its local
// packages.
func buildError(appDir, dir string, msg api.Message) error {
	if msg.Location == nil || msg.Location.File == "" {
		return errors.New(msg.Text)
	}
	file := msg.Location.File
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, filepath.FromSlash(file))
	}
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return err
	}
	name, ok := compat.Name(appDir, locals, file)
	if !ok {
		return errors.New(msg.Text)
	}
	failed := &FileError{File: name, Text: strings.TrimPrefix(msg.Text, name+" ")}
	at := msg.Location
	specifier := ""
	if end := at.Column + at.Length; end <= len(at.LineText) {
		specifier = strings.Trim(at.LineText[at.Column:end], `"'`)
	}
	if strings.HasPrefix(msg.Text, "No loader is configured") {
		failed.Text = notCompiled(specifier)
	}
	source, err := os.ReadFile(file)
	if err != nil {
		return failed // only the line is lost
	}
	// The location may be in the module as compiled, whose lines are not the
	// file's: the import it holds is looked for in the file.
	if specifier != "" {
		failed.Line = ImportLine(source, specifier)
	}
	if failed.Line == 0 && LineIs(source, at.Line, at.LineText) {
		failed.Line = at.Line
	}
	return failed
}

// unresolved matches what esbuild says of an import it cannot resolve, with
// the specifier.
var unresolved = regexp.MustCompile(`^Could not resolve "([^"]+)"`)

// withInstallScript adds to err, made of msg, an error of a walk whose
// packages are in pkgDir, that the package a file could not be resolved in
// makes files with an install script, when it does: the file may be one of
// them. The package is the one a bare specifier names, or the importer's.
func withInstallScript(err error, msg api.Message, pkgDir string, packages []npm.Package) error {
	m := unresolved.FindStringSubmatch(msg.Text)
	if m == nil {
		return err
	}
	name := ""
	switch specifier := m[1]; {
	case !strings.HasPrefix(specifier, ".") && !strings.HasPrefix(specifier, "/"):
		name = packageOf(specifier, packages)
	case msg.Location != nil:
		file := msg.Location.File
		if !filepath.IsAbs(file) {
			file = filepath.Join(pkgDir, filepath.FromSlash(file))
		}
		if rel, relErr := filepath.Rel(pkgDir, file); relErr == nil && filepath.IsLocal(rel) {
			name = packageOf(filepath.ToSlash(rel), packages)
		}
	}
	for _, p := range packages {
		if p.Name == name && p.Scripts {
			return fmt.Errorf("%w\n%s makes files with an install script, which udone does not run", err, name)
		}
	}
	return err
}

// LineIs reports whether text is the line of source at line, counted from 1:
// whether a place in what esbuild read is one in source, not in what a
// compiler made of it.
func LineIs(source []byte, line int, text string) bool {
	lines := strings.Split(string(source), "\n")
	return line >= 1 && line <= len(lines) && strings.TrimSuffix(lines[line-1], "\r") == text
}

// notCompiled says that udone cannot read the file specifier imports.
func notCompiled(specifier string) string {
	ext := path.Ext(specifier)
	instead := "a browser runs JavaScript, and udone compiles .ts, .tsx and .jsx to it"
	if slices.Contains([]string{".scss", ".sass", ".less", ".styl"}, ext) {
		instead = "write it as .css, or compile it to a .css file with its own tool, and import that"
	}
	return fmt.Sprintf("imports %q, but udone does not compile %s files: %s", specifier, ext, instead)
}

// ImportOf says which of the files a walked imports specifier, and the first
// line that looks like it, as: src/main.ts:3 imports "clsx". The app is at
// appDir, and locals are its local packages.
func (a *App) ImportOf(appDir string, locals []localpkg.Package, specifier string) string {
	for _, name := range slices.Sorted(maps.Keys(a.Files)) {
		content, err := os.ReadFile(compat.File(appDir, locals, name))
		if err != nil {
			continue // only the place is lost
		}
		if line := ImportLine(content, specifier); line > 0 {
			return fmt.Sprintf(`%s:%d imports "%s"`, name, line, specifier)
		}
	}
	return fmt.Sprintf(`the app imports "%s"`, specifier)
}

// makeMap walks the app once for the development or the production build:
// the `development` condition against none, and process.env.NODE_ENV set to
// "production" or not. Only the production map lists what to preload, since
// only build declares it. An app import of a barrel walks through its
// wrapper, unless published names the specifier: those load as published.
// starts are the modules it walks from, and sheets the style sheets a page
// links, relative to the app.
func makeMap(ctx context.Context, c compiler, appDir, pkgDir string, packages []npm.Package, jsr map[string]string, plugins, published []string, production bool, starts, sheets []string) (*Map, error) {
	// The alias applies to every importer, packages too.
	if err := npm.CheckJSRNames(jsr, packages); err != nil {
		return nil, err
	}
	conditions, define := []string{"development"}, map[string]string(nil)
	if production {
		conditions, define = nil, map[string]string{"process.env.NODE_ENV": `"production"`}
	}
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return nil, err
	}
	files := compat.NewResolver(appDir) // the walk's and the map's
	app, err := WalkApp(ctx, c, files, starts)
	if err != nil {
		return nil, err
	}
	type found struct {
		barrel *Barrel
		entry  string
		own    []string // the names the entry defines, when barrel is nil
	}
	var mu sync.Mutex
	barrels := map[string]found{}       // by specifier; a nil barrel loads as it is
	fromPackages := map[string]string{} // by specifier, a package that imports it
	result := api.Build(api.BuildOptions{
		EntryPoints:         starts,
		EntryPointsAdvanced: sheetEntries(appDir, sheets),
		AbsWorkingDir:       pkgDir,
		NodePaths:           []string{pkgDir},
		Bundle:              true, Write: false, Metafile: true, Outdir: "unused",
		Platform: api.PlatformBrowser, Format: api.FormatESModule,
		Conditions: conditions, Define: define,
		Alias:       jsr, // the metafile keeps the specifier as imported
		Loader:      assetLoaders(),
		TsconfigRaw: compat.Tsconfig(appDir),
		Plugins: []api.Plugin{{Name: "compiled", Setup: func(b api.PluginBuild) {
			resolveApp := files.For(b)
			styleSheetsAlone(b, appDir, pkgDir, packages)
			if slices.Contains(plugins, PreactCompatPlugin) {
				b.OnResolve(api.OnResolveOptions{Filter: compatFilter}, toPreactCompat(b))
			}
			b.OnResolve(api.OnResolveOptions{Filter: `^[^./]`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if _, ok := args.PluginData.(inTreeData); ok || compat.Probing(args) {
					return api.OnResolveResult{}, nil
				}
				if args.Path == testapi.Specifier {
					return api.OnResolveResult{Path: args.Path, External: true}, nil
				}
				// A package.json that names itself, or a local package's name,
				// makes a bare specifier a file of the app or of a local package.
				if relPkg, err := filepath.Rel(pkgDir, args.Importer); err != nil || !filepath.IsLocal(relPkg) {
					if _, ok := compat.Name(appDir, locals, args.Importer); ok && args.Namespace == "file" {
						if target, ok := resolveApp(args); ok {
							return api.OnResolveResult{Path: target}, nil
						}
					}
				}
				// A wrapper imports package files by path, whether or not the
				// package exports them, and as its entry wrote them.
				if args.Namespace == barrelNamespace {
					name := strings.TrimPrefix(args.Path, barrelFile)
					file := filepath.Join(pkgDir, filepath.FromSlash(name))
					if info, err := os.Stat(file); err == nil && !info.IsDir() {
						return api.OnResolveResult{Path: file}, nil
					}
					found := b.Resolve("./"+name, api.ResolveOptions{ResolveDir: pkgDir, Kind: args.Kind})
					if len(found.Errors) > 0 {
						return api.OnResolveResult{}, errors.New(found.Errors[0].Text)
					}
					return api.OnResolveResult{Path: found.Path}, nil
				}
				mu.Lock()
				defer mu.Unlock()
				if rel, err := filepath.Rel(pkgDir, args.Importer); err == nil && filepath.IsLocal(rel) {
					// The first by name, since esbuild resolves in any order.
					if by := packageOf(filepath.ToSlash(rel), packages); fromPackages[args.Path] == "" || by < fromPackages[args.Path] {
						fromPackages[args.Path] = by
					}
					if target, ok, err := resolveGitPackage(pkgDir, packages, args.Path, conditions); ok {
						return api.OnResolveResult{Path: target}, err
					}
					return api.OnResolveResult{}, nil
				}
				if args.Kind != api.ResolveJSImportStatement || slices.Contains(published, args.Path) {
					if target, ok, err := resolveGitPackage(pkgDir, packages, args.Path, conditions); ok {
						return api.OnResolveResult{Path: target}, err
					}
					return fromTree(b, pkgDir, args), nil
				}
				f, ok := barrels[args.Path]
				if !ok {
					b, entry, own, err := barrel(pkgDir, packages, inTree(jsr, args.Path), app.Names[args.Path], conditions, define)
					if err != nil {
						return api.OnResolveResult{}, err
					}
					f = found{b, entry, own}
					barrels[args.Path] = f
				}
				if f.barrel == nil {
					if target, ok, err := resolveGitPackage(pkgDir, packages, args.Path, conditions); ok {
						return api.OnResolveResult{Path: target}, err
					}
					return fromTree(b, pkgDir, args), nil
				}
				return api.OnResolveResult{Path: args.Path, Namespace: barrelNamespace}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: barrelNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				mu.Lock()
				defer mu.Unlock()
				return api.OnLoadResult{Contents: &barrels[args.Path].barrel.Module, ResolveDir: pkgDir, Loader: api.LoaderJS}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: compiledFilter}, loader(ctx, c))
		}}},
	})
	if len(result.Errors) > 0 {
		return nil, withInstallScript(buildError(appDir, pkgDir, result.Errors[0]), result.Errors[0], pkgDir, packages)
	}
	// An import map is for the whole page: a package that imports a barrel
	// would get the wrapper too, without the names it needs. Walk again with
	// that specifier as published.
	var shared []string
	for specifier, f := range barrels {
		if f.barrel != nil && fromPackages[specifier] != "" {
			shared = append(shared, specifier)
		}
	}
	if len(shared) > 0 {
		return makeMap(ctx, c, appDir, pkgDir, packages, jsr, plugins, append(shared, published...), production, starts, sheets)
	}
	var meta metafile
	if err := json.Unmarshal([]byte(result.Metafile), &meta); err != nil {
		return nil, err
	}
	for file := range meta.Inputs {
		// An input of no file, which filepath.IsLocal calls a local path on
		// Linux; the imports of it are dealt with below.
		if strings.HasPrefix(file, disabled) {
			delete(meta.Inputs, file)
		}
	}
	versioned := func(file string) (string, error) {
		if name, ok := npm.VersionedFile(packages, file); ok {
			return name, nil
		}
		return "", fmt.Errorf("%s is not part of a locked package", file)
	}
	made := &Map{Imports: map[string]string{}, Integrity: map[string]string{}, TestNames: app.TestNames}
	// needed are the plugins the app needs and does not have, each with the
	// first thing that needs it, so that one error can name them all.
	needed := map[string]string{}
	runtime, err := Runtime(plugins)
	if err != nil {
		return nil, err
	}
	need := func(plugin, why string) {
		if _, ok := needed[plugin]; !ok {
			needed[plugin] = why
		}
	}
	if !slices.Contains(plugins, tailwind.Plugin) {
		sheets, err := tailwind.Sheets(os.DirFS(appDir))
		if err != nil {
			return nil, err
		}
		if len(sheets) > 0 {
			need(tailwind.Plugin, sheets[0]+" uses Tailwind")
		}
	}
	commonJS := slices.Contains(plugins, CommonJSPlugin)
	if commonJS {
		made.Requires, made.Exports = map[string]map[string]string{}, map[string][]string{}
	}
	// Only package files count: esbuild may call an app module CommonJS too.
	isCommonJS := func(file string) bool {
		return filepath.IsLocal(file) && meta.Inputs[file].Format == "cjs"
	}
	isBarrel := func(file string) bool { return strings.HasPrefix(file, barrelNamespace+":") }
	// appName is the name of a file of the app, or of a local package, as
	// compat.Name gives it.
	appName := func(file string) (string, bool) {
		if isBarrel(file) || filepath.IsLocal(file) {
			return "", false
		}
		file = inputPath(pkgDir, file)
		if rel, err := filepath.Rel(pkgDir, file); err == nil && filepath.IsLocal(rel) {
			return "", false
		}
		return compat.Name(appDir, locals, file)
	}
	hash := func(file string) (name string, body []byte, err error) {
		if name, err = versioned(file); err != nil {
			return "", nil, err
		}
		if body, err = os.ReadFile(filepath.Join(pkgDir, filepath.FromSlash(file))); err != nil {
			return "", nil, err
		}
		made.Integrity[name] = Integrity(body)
		return name, body, nil
	}
	// hashReferenced hashes the file that url, in the package's sheet file,
	// names, such as a font, for it to be served as the sheet names it.
	hashReferenced := func(file, url string) error {
		target, ok := referenced(file, url)
		if !ok {
			return nil
		}
		if info, err := os.Stat(filepath.Join(pkgDir, filepath.FromSlash(target))); err != nil || info.IsDir() {
			return nil // the browser does not find it either
		}
		if _, err := versioned(target); err != nil {
			return nil // outside the locked packages
		}
		_, _, err := hash(target)
		return err
	}
	if slices.Contains(plugins, tailwind.Plugin) {
		// The sheets Tailwind inlines are not served, but what they refer
		// to is: see tailwind.PackageURLs.
		loaded := slices.Clone(sheets)
		for file := range meta.Inputs {
			if name, ok := compat.Name(appDir, locals, inputPath(pkgDir, file)); ok && path.Ext(name) == ".css" {
				loaded = append(loaded, name) // a module imports it
			}
		}
		inlined, err := inlinedSheets(appDir, pkgDir, loaded)
		if err != nil {
			return nil, err
		}
		for _, file := range slices.Sorted(maps.Keys(inlined)) {
			for _, url := range inlined[file] {
				if err := hashReferenced(file, url); err != nil {
					return nil, err
				}
			}
		}
	}
	for specifier, f := range barrels {
		if f.barrel == nil {
			continue
		}
		if made.Barrels == nil {
			made.Barrels = map[string]Barrel{}
		}
		made.Barrels[specifier] = *f.barrel
		if made.Imports[specifier], err = versioned(f.entry); err != nil {
			return nil, err
		}
	}
	entries := map[string]bool{} // the CommonJS files that specifiers load
	var seenRuntime string
	for file, input := range meta.Inputs {
		if isBarrel(file) {
			for _, imp := range input.Imports {
				target, err := versioned(imp.Path)
				if err != nil {
					return nil, err
				}
				if isCommonJS(imp.Path) {
					if !commonJS {
						need(CommonJSPlugin, fmt.Sprintf("%s imports %q", file, imp.Original))
						continue
					}
					if !slices.Contains(made.CommonJS, imp.Original) {
						made.CommonJS = append(made.CommonJS, imp.Original)
					}
					entries[target] = true
				}
				made.Imports[imp.Original] = target
			}
			continue
		}
		if isCommonJS(file) {
			if !commonJS {
				continue // the import that reaches it fails below
			}
			name, _, err := hash(file)
			if err != nil {
				return nil, err
			}
			requires := map[string]string{}
			for _, imp := range input.Imports {
				// An optional require that does not resolve throws in the
				// browser too, where the package catches it; so does one of
				// a module its browser field maps to false, as typescript's
				// of fs, which a package requires only on Node.
				if imp.Kind != "require-call" || imp.External || strings.HasPrefix(imp.Path, disabled) {
					continue
				}
				if requires[imp.Original], err = versioned(imp.Path); err != nil {
					return nil, err
				}
			}
			made.Requires[name] = requires
			continue
		}
		inPackage := filepath.IsLocal(file) // app files are outside pkgDir
		importer, ofApp := appName(file)
		ofApp = ofApp && !inPackage
		shown := file // how an error names the importer
		if ofApp {
			shown = importer
		}
		if ofApp && path.Ext(file) == ".css" {
			// The browser, or Tailwind, loads what it refers to; but for the
			// packages' sheets it @imports, dev and build point it at their
			// files, which the record has in Styles.
			for _, imp := range input.Imports {
				if imp.Kind != "import-rule" || imp.External || !filepath.IsLocal(imp.Path) {
					continue // not a package's
				}
				target, err := versioned(imp.Path)
				if err != nil {
					return nil, err
				}
				if old, ok := made.Imports[imp.Original]; ok && old != target {
					return nil, fmt.Errorf("%q resolves to both %s and %s", imp.Original, old, target)
				}
				made.Imports[imp.Original] = target
				if !slices.Contains(made.Styles, imp.Original) {
					made.Styles = append(made.Styles, imp.Original)
				}
			}
			continue
		}
		if compat.IsAsset(file) {
			if !ofApp {
				return nil, fmt.Errorf("%s is imported as a module, which a browser cannot load", file)
			}
			continue // not a module: its importer's turn says what it needs
		}
		if inPackage {
			_, body, err := hash(file)
			if err != nil {
				return nil, err
			}
			made.Process = made.Process || bytes.Contains(body, []byte("process.env"))
		}
		if inPackage && path.Ext(file) == ".css" {
			// What the sheet refers to, such as its fonts, is served beside it.
			for _, imp := range input.Imports {
				if imp.Kind == "import-rule" && imp.External && !strings.Contains(imp.Path, ":") {
					return nil, fmt.Errorf("%s imports %q, a style sheet of another package, which udone does not serve", file, imp.Path)
				}
				if imp.Kind != "url-token" {
					continue // a sheet it imports is an input of its own
				}
				if err := hashReferenced(file, imp.Path); err != nil {
					return nil, err
				}
			}
			continue
		}
		for _, imp := range input.Imports {
			// esbuild leaves an import() that handles its own failure
			// unresolved. In a package that is an optional dependency, and
			// the browser fails the same way the package expects. The app's
			// own imports must all be covered, or the record never is.
			if imp.External {
				if inPackage || imp.Path == testapi.Specifier {
					continue
				}
				name := file // as esbuild writes it
				if !filepath.IsAbs(file) {
					if rel, err := filepath.Rel(appDir, inputPath(pkgDir, file)); err == nil {
						name = filepath.ToSlash(rel)
					}
				}
				return nil, fmt.Errorf("%s imports %q, which no locked package provides", name, imp.Path)
			}
			if imp.Original == "" {
				continue
			}
			if target, ok := appName(imp.Path); ofApp && ok {
				with := len(imp.With) > 0
				if path.Ext(target) == ".json" && !with {
					return nil, fmt.Errorf("%s %w", importer, compat.NeedsJSON(imp.Original))
				}
				continue
			}
			if ext := path.Ext(imp.Path); ext == ".css" && len(imp.With) == 0 && ofApp && !strings.HasPrefix(imp.Original, ".") {
				// A style sheet of a package, which the import map sends to
				// a module that adds it to the page.
				if strings.HasSuffix(imp.Path, ".module.css") {
					return nil, fmt.Errorf("%s imports %q, a CSS module of a package, which udone does not load: udone compiles only the CSS modules of the app, below src", importer, imp.Original)
				}
				target, err := versioned(imp.Path)
				if err != nil {
					return nil, err
				}
				if old, ok := made.Imports[imp.Original]; ok && old != target {
					return nil, fmt.Errorf("%q resolves to both %s and %s", imp.Original, old, target)
				}
				made.Imports[imp.Original] = target
				if !slices.Contains(made.Styles, imp.Original) {
					made.Styles = append(made.Styles, imp.Original)
				}
				continue
			}
			if ext := path.Ext(imp.Path); (ext == ".css" || ext == ".json") && len(imp.With) == 0 {
				return nil, fmt.Errorf("%s imports %q, a %s file of a package, which a browser cannot load as a module", shown, imp.Original, ext)
			}
			if strings.HasPrefix(imp.Original, ".") {
				// A browser loads the file as written, without trying
				// extensions or index files as esbuild did.
				if written := path.Join(path.Dir(file), imp.Original); inPackage && (written != imp.Path || strings.HasSuffix(imp.Original, "/")) {
					if imp.Original == "." || imp.Original == ".." || strings.HasSuffix(imp.Original, "/") || strings.HasSuffix(imp.Original, "/.") || strings.HasSuffix(imp.Original, "/..") {
						return nil, fmt.Errorf("%s imports %q, a directory URL ending in \"/\", which an import map cannot redirect to %s", shown, imp.Original, imp.Path)
					}
					from, err := versioned(written)
					if err != nil {
						return nil, err
					}
					to, err := versioned(imp.Path)
					if err != nil {
						return nil, err
					}
					if made.Redirects == nil {
						made.Redirects = map[string]string{}
					}
					made.Redirects[from] = to
				}
				if isCommonJS(imp.Path) {
					if !commonJS {
						need(CommonJSPlugin, fmt.Sprintf("%s imports %q", shown, imp.Original))
						continue
					}
					target, err := versioned(imp.Path)
					if err != nil {
						return nil, err
					}
					if !slices.Contains(made.Relative, target) {
						made.Relative = append(made.Relative, target)
					}
					entries[target] = true
				}
				continue
			}
			if r := RuntimeOf(Aliased(plugins, imp.Original)); ofApp && r != "" && r != runtime {
				if runtime != "" {
					return nil, fmt.Errorf("%s imports %q, which is for %s, but the app's runtime plugin is %s: its JSX compiles for one framework", importer, imp.Original, r, runtime)
				}
				if seenRuntime != "" && seenRuntime != r {
					return nil, fmt.Errorf("%s imports %q (for %s), but another module imports %s: an app can use only one runtime framework", importer, imp.Original, r, seenRuntime)
				}
				seenRuntime = r
				need(r, fmt.Sprintf("%s imports %q", importer, imp.Original))
			}
			if isBarrel(imp.Path) {
				continue // in made.Imports already
			}
			if strings.HasPrefix(imp.Path, disabled) {
				return nil, fmt.Errorf("%s imports %q, which its package's browser field maps to false: udone has no empty module to give it", shown, imp.Original)
			}
			target, err := versioned(imp.Path)
			if err != nil {
				return nil, err
			}
			if isCommonJS(imp.Path) {
				if !commonJS {
					need(CommonJSPlugin, fmt.Sprintf("%s imports %q", shown, imp.Original))
					continue
				}
				if !slices.Contains(made.CommonJS, imp.Original) {
					made.CommonJS = append(made.CommonJS, imp.Original)
				}
				entries[target] = true
			}
			if old, ok := made.Imports[imp.Original]; ok && old != target {
				return nil, fmt.Errorf("%q resolves to both %s and %s", imp.Original, old, target)
			}
			made.Imports[imp.Original] = target
		}
	}
	if len(needed) > 0 {
		return nil, needPlugins(plugins, needed)
	}
	slices.Sort(made.CommonJS)
	slices.Sort(made.Relative)
	slices.Sort(made.Styles)
	own := map[string][]string{} // by specifier
	for specifier, f := range barrels {
		own[specifier] = f.own
	}
	if made.Slow, err = slow(pkgDir, packages, app, fromPackages, own, meta.sizes(), jsr, conditions, define); err != nil {
		return nil, err
	}
	if production {
		roots := make([]string, len(starts))
		for i, entry := range starts {
			roots[i] = metaName(pkgDir, entry)
		}
		var stack []string // the CommonJS files to fetch, and what they require
		for file := range meta.static(roots) {
			if !filepath.IsLocal(file) || isBarrel(file) {
				continue
			}
			name, err := versioned(file)
			if err != nil {
				return nil, err
			}
			if isCommonJS(file) {
				stack = append(stack, name)
			} else if ext := path.Ext(file); ext != ".json" && ext != ".css" {
				made.Preload = append(made.Preload, name)
			}
		}
		slices.Sort(made.Preload)
		fetched := map[string]bool{}
		for len(stack) > 0 {
			file := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			requires, ok := made.Requires[file]
			if !ok || fetched[file] {
				continue // seen, or an ES module, which the loader imports
			}
			fetched[file] = true
			for _, target := range requires {
				stack = append(stack, target)
			}
		}
		made.Fetch = slices.Sorted(maps.Keys(fetched))
	}
	for file := range entries {
		names, err := exportNames(pkgDir, made.Requires, file, map[string]bool{})
		if err != nil {
			return nil, err
		}
		made.Exports[file] = names
	}
	return made, nil
}

// metafile is the part of esbuild's metafile that the walks read. File names
// are relative to the working directory of the build.
type metafile struct {
	Inputs map[string]struct {
		Imports []struct {
			Path     string `json:"path"`
			Kind     string `json:"kind"`
			Original string `json:"original"`
			External bool   `json:"external"`
			// With are the import's attributes, such as type: "json".
			With map[string]string `json:"with"`
		} `json:"imports"`
		Format string `json:"format"`
		Bytes  int    `json:"bytes"`
	} `json:"inputs"`
	Outputs map[string]struct {
		EntryPoint string              `json:"entryPoint"`
		Inputs     map[string]struct{} `json:"inputs"` // the files bundled into it
	} `json:"outputs"`
}

// sizes are the bytes of each input file, by its name.
func (m metafile) sizes() map[string]int {
	sizes := make(map[string]int, len(m.Inputs))
	for file, input := range m.Inputs {
		sizes[file] = input.Bytes
	}
	return sizes
}

// metaName is the name esbuild's metafile gives file when it runs in dir:
// relative to dir, or the absolute path when there is none, as for a file
// on another Windows volume than the cache. Either way with forward slashes.
func metaName(dir, file string) string {
	if rel, err := filepath.Rel(dir, file); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(file)
}

// static is the set of files that roots reach through static imports, the
// roots included. A file only an import() reaches is not in it, since the
// page loads it later, if at all.
func (m metafile) static(roots []string) map[string]bool {
	reached := map[string]bool{}
	stack := slices.Clone(roots)
	for len(stack) > 0 {
		file := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if reached[file] {
			continue
		}
		reached[file] = true
		for _, imp := range m.Inputs[file].Imports {
			if imp.Kind == "import-statement" && !imp.External {
				stack = append(stack, imp.Path)
			}
		}
	}
	return reached
}

// inputPath is the full path of the file named name in the metafile of a
// build run in dir: relative to dir, unless absolute.
func inputPath(dir, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(dir, filepath.FromSlash(name))
}

// App is what a walk of the app's own modules finds.
type App struct {
	// Imports are the package specifiers the modules import.
	Imports map[string]bool
	// Names are, sorted, the names the modules import from each specifier,
	// "default" for a default import. "*" means the module as a whole, as
	// with import * as, export * from or import(), or an import WalkApp
	// could not read.
	Names map[string][]string
	// Whole names, by specifier, a module that uses it as a whole.
	Whole map[string]string
	// NamedIn names, by specifier and then by name, a module that imports
	// the name from it.
	NamedIn map[string]map[string]string
	// Files are the files of the app and its local packages the walk read,
	// as compat.Name names them: the entries and all they reach.
	Files map[string]bool
	// Importers are, by file of Files, the files of Files that import it
	// by an import statement, sorted.
	Importers map[string][]string
	// Outside tells that the walk read a file that is neither, which Files
	// leaves out, as one a relative import reaches beside the app.
	Outside bool
	// TestNames are, by entry that is a test, the names it and all it
	// imports, statically or by import(), take from testapi.Specifier, as
	// Names are.
	TestNames map[string][]string
}

// WalkApp finds what the app's own modules import, starting from entries,
// resolving their imports with resolver, whose app it walks. It needs no
// package files.
func WalkApp(ctx context.Context, c compiler, resolver *compat.Resolver, entries []string) (*App, error) {
	appDir := resolver.AppDir()
	sheets, err := appSheets(appDir)
	if err != nil {
		return nil, err
	}
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	found := map[string]bool{}
	native, isNative := c.(esbuildCompiler)
	options := api.BuildOptions{
		EntryPoints:         entries,
		EntryPointsAdvanced: sheetEntries(appDir, sheets),
		AbsWorkingDir:       appDir,
		Bundle:              true, Write: false, Metafile: true, Outdir: "unused",
		EntryNames: "[dir]/[name]-[hash]", // a.ts and a.tsx must not collide
		Platform:   api.PlatformBrowser, Format: api.FormatESModule,
		Loader:      assetLoaders(),
		LogLevel:    api.LogLevelSilent,
		TsconfigRaw: compat.Tsconfig(appDir),
		Plugins: []api.Plugin{{Name: "imports", Setup: func(b api.PluginBuild) {
			resolveApp := resolver.For(b)
			styleSheetsAlone(b, appDir, "", nil)
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint || strings.Contains(args.Path, "://") || compat.Probing(args) {
					return api.OnResolveResult{}, nil
				}
				if args.Path == testapi.Specifier { // udone's, not a package's
					return api.OnResolveResult{Path: args.Path, External: true}, nil
				}
				// A package.json that names itself, or a local package's name,
				// makes a bare specifier a file of the app or of a local
				// package too.
				if target, ok := resolveApp(args); ok {
					return api.OnResolveResult{Path: target}, nil
				}
				if err := resolver.CaseMismatch(args); err != nil {
					return api.OnResolveResult{}, err
				}
				if strings.HasPrefix(args.Path, ".") || strings.HasPrefix(args.Path, "/") {
					return api.OnResolveResult{}, nil // esbuild says what is wrong
				}
				if strings.HasPrefix(args.Path, "@/") {
					if _, _, fromLocal := localpkg.Holding(locals, args.ResolveDir); fromLocal {
						return api.OnResolveResult{}, compat.RootOfApp(args.Path)
					}
					return api.OnResolveResult{}, fmt.Errorf("imports %q, which is not a file of the app", args.Path)
				}
				// No package's name has a colon, as node:fs and npm:x do, and
				// a URL with a host was let through above.
				if strings.Contains(args.Path, ":") && !filepath.IsAbs(args.Path) {
					return api.OnResolveResult{}, fmt.Errorf("imports %q, which udone cannot resolve", args.Path)
				}
				if strings.HasPrefix(args.Path, "#/") {
					return api.OnResolveResult{}, fmt.Errorf(`imports %q, which names no file: write its extension, and have "imports" in package.json map it, as "#/*": "./src/*"`, args.Path)
				}
				mu.Lock()
				defer mu.Unlock()
				found[args.Path] = true
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
			if !isNative {
				b.OnLoad(api.OnLoadOptions{Filter: compiledFilter}, loader(ctx, c))
			}
		}}},
	}
	var added map[string][]string
	if isNative {
		added = native.Walk(&options)
	}
	result := api.Build(options)
	if len(result.Errors) > 0 {
		return nil, buildError(appDir, appDir, result.Errors[0])
	}
	var meta metafile
	if err := json.Unmarshal([]byte(result.Metafile), &meta); err != nil {
		return nil, err
	}
	inputs := make(map[string]bool, len(meta.Inputs))
	files := make(map[string]bool, len(meta.Inputs))
	outside := false
	for file := range meta.Inputs {
		inputs[file] = true
		if name, ok := compat.Name(appDir, locals, filepath.Join(appDir, filepath.FromSlash(file))); ok {
			files[name] = true
		} else {
			outside = true
		}
	}
	for _, file := range slices.Sorted(maps.Keys(inputs)) {
		if compat.IsTest(file) {
			continue
		}
		for _, imp := range meta.Inputs[file].Imports {
			if !imp.External && compat.IsTest(imp.Path) {
				return nil, fmt.Errorf("%s imports %q, which is a test: tests are not part of the app", file, imp.Original)
			}
		}
	}
	importers := map[string][]string{}
	for file, input := range meta.Inputs {
		from, ok := compat.Name(appDir, locals, filepath.Join(appDir, filepath.FromSlash(file)))
		if !ok {
			continue
		}
		for _, imp := range input.Imports {
			if imp.External || imp.Kind != "import-statement" {
				continue
			}
			if to, ok := compat.Name(appDir, locals, filepath.Join(appDir, filepath.FromSlash(imp.Path))); ok && to != from {
				importers[to] = append(importers[to], from)
			}
		}
	}
	for to := range importers {
		importers[to] = slices.Compact(slices.Sorted(slices.Values(importers[to])))
	}
	app := &App{Imports: found, Files: files, Importers: importers, Outside: outside, TestNames: testNames(appDir, result.OutputFiles, meta)}
	app.Names, app.Whole, app.NamedIn = importedNames(result.OutputFiles, meta, found)
	for specifier, names := range added {
		found[specifier] = true
		app.Names[specifier] = slices.Compact(slices.Sorted(slices.Values(append(app.Names[specifier], names...))))
	}
	return app, nil
}

// testNames reads, from the bundle of each entry that is a test, the names
// it takes from testapi.Specifier, and whether a file in it loads that as a
// whole, by import().
func testNames(appDir string, outputs []api.OutputFile, meta metafile) map[string][]string {
	specifiers := map[string]bool{testapi.Specifier: true}
	names := map[string][]string{}
	for _, output := range outputs {
		out, ok := meta.Outputs[metaName(appDir, output.Path)]
		if !ok || !compat.IsTest(out.EntryPoint) {
			continue
		}
		used := readNames(output.Contents, specifiers)[testapi.Specifier]
		for input := range out.Inputs {
			if len(meta.loads(input, specifiers)) > 0 {
				used = append(used, WholeModule)
			}
		}
		slices.Sort(used)
		names[out.EntryPoint] = slices.Compact(used)
	}
	return names
}

// CheckEdit fails, as WalkApp would, if a module imports a name that a
// module of the app it imports does not export, one level around the
// module file, whose code, compiled, is code: between it and the modules
// it imports, and between importers, the files that import it, and it.
// Every other import it leaves unread, so a name that comes through one,
// as by export * from, is never missing. resolver resolves the imports.
func CheckEdit(ctx context.Context, c compiler, resolver *compat.Resolver, file, code string, importers []string) error {
	appDir := resolver.AppDir()
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return err
	}
	edited := compat.File(appDir, locals, file)
	entries := []string{edited}
	for _, importer := range importers {
		entries = append(entries, compat.File(appDir, locals, importer))
	}
	native, isNative := c.(esbuildCompiler)
	options := api.BuildOptions{
		EntryPoints:   entries,
		AbsWorkingDir: appDir,
		Bundle:        true, Write: false, Outdir: "unused",
		EntryNames: "[dir]/[name]-[hash]",
		Platform:   api.PlatformBrowser, Format: api.FormatESModule,
		LogLevel:    api.LogLevelSilent,
		TsconfigRaw: compat.Tsconfig(appDir),
		Plugins: []api.Plugin{{Name: "check-edit", Setup: func(b api.PluginBuild) {
			resolveApp := resolver.For(b)
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint || compat.Probing(args) {
					return api.OnResolveResult{}, nil
				}
				target, ok := resolveApp(args)
				script := ok && (Compiled(filepath.Ext(target)) || filepath.Ext(target) == ".js" || filepath.Ext(target) == ".mjs")
				if script && args.Kind == api.ResolveJSImportStatement && (target == edited || args.Importer == edited) {
					return api.OnResolveResult{Path: target}, nil
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				if args.Path != edited {
					return api.OnLoadResult{}, nil
				}
				return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS, ResolveDir: filepath.Dir(edited)}, nil
			})
			if !isNative {
				b.OnLoad(api.OnLoadOptions{Filter: compiledFilter}, loader(ctx, c))
			}
		}}},
	}
	if isNative {
		native.Walk(&options)
	}
	result := api.Build(options)
	if len(result.Errors) > 0 {
		return buildError(appDir, appDir, result.Errors[0])
	}
	return nil
}

// Module is what one module of the app imports, read from its own code.
type Module struct {
	// Names are, sorted, the names it imports from each package specifier,
	// as in App. Taken from the whole module, they may be more than a walk
	// finds, which leaves out what no other module uses.
	Names map[string][]string
	// Files are the files of the app and its local packages it imports, as
	// compat.Name names them.
	Files []string
}

// ReadModule reads what a module of the app imports, from code, the module
// as WalkApp compiles it, and file, its name relative to appDir. It resolves
// the imports as WalkApp does, but follows none of them. An import that
// names neither a package nor a file of the app is an error, as one is that
// resolves to nothing. resolver resolves the imports; its app is the
// module's.
func ReadModule(resolver *compat.Resolver, file, code string) (*Module, error) {
	appDir := resolver.AppDir()
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	found := map[string]bool{}
	files := map[string]bool{}
	result := api.Build(api.BuildOptions{
		Stdin: &api.StdinOptions{
			Contents: code, Sourcefile: path.Base(file), Loader: api.LoaderJS,
			ResolveDir: filepath.Dir(compat.File(appDir, locals, file)),
		},
		AbsWorkingDir: appDir,
		Bundle:        true, Write: false, Metafile: true,
		Platform: api.PlatformBrowser, Format: api.FormatESModule,
		LogLevel:    api.LogLevelSilent,
		TsconfigRaw: compat.Tsconfig(appDir),
		Plugins: []api.Plugin{{Name: "imports", Setup: func(b api.PluginBuild) {
			resolveApp := resolver.For(b)
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint || compat.Probing(args) {
					return api.OnResolveResult{}, nil
				}
				external := api.OnResolveResult{Path: args.Path, External: true}
				if target, ok := resolveApp(args); ok {
					mu.Lock()
					defer mu.Unlock()
					name, _ := compat.Name(appDir, locals, target) // resolveApp gives only those
					files[name] = true
					return external, nil
				}
				if strings.HasPrefix(args.Path, ".") || strings.HasPrefix(args.Path, "/") || strings.Contains(args.Path, "://") {
					return external, fmt.Errorf("%s imports %q, which is not a file of the app", file, args.Path)
				}
				mu.Lock()
				defer mu.Unlock()
				found[args.Path] = true
				return external, nil
			})
		}}},
	})
	if len(result.Errors) > 0 {
		return nil, errors.New(result.Errors[0].Text)
	}
	read, err := OutputNames(result.OutputFiles[0].Contents, result.Metafile, found) // with the imports of files of the app
	if err != nil {
		return nil, err
	}
	names := map[string][]string{}
	for specifier := range found { // each package, even one the output leaves out
		names[specifier] = read[specifier]
	}
	return &Module{Names: names, Files: slices.Sorted(maps.Keys(files))}, nil
}

// Covers reports whether r has all that m imports: each specifier, and each
// name m imports from a barrel in its wrapper.
func (r *Map) Covers(m *Module) bool {
	for specifier, names := range m.Names {
		if _, ok := r.Imports[specifier]; !ok {
			return false
		}
		if b, ok := r.Barrels[specifier]; ok {
			for _, name := range names {
				if !slices.Contains(b.Names, name) {
					return false
				}
			}
		}
	}
	return true
}

// referenced is the file, relative to the package tree, that a url() in the
// style sheet file refers to, if it names one there: not a URL of its own,
// such as data: or https:, nor one from the root of the origin.
func referenced(file, url string) (string, bool) {
	if i := strings.IndexAny(url, "?#"); i >= 0 {
		url = url[:i] // a font's query, as in font.eot?#iefix
	}
	if url == "" || strings.HasPrefix(url, "/") || strings.Contains(url, ":") {
		return "", false
	}
	target := path.Join(path.Dir(file), url)
	return target, filepath.IsLocal(filepath.FromSlash(target))
}

// styleSheetsAlone keeps the walk from following what a style sheet refers to:
// the browser, or Tailwind, loads that, not the import map. But a plain
// style sheet of the app below appDir is walked through its @import rules of
// packages' sheets, as sheetImport resolves them, and a style sheet of a
// package below pkgDir, unless it is "", through its relative ones, so that
// the record has each sheet the app's sheets pull in.
func styleSheetsAlone(b api.PluginBuild, appDir, pkgDir string, packages []npm.Package) {
	b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
		switch args.Kind {
		case api.ResolveCSSImportRule:
			if rel, err := filepath.Rel(pkgDir, args.Importer); pkgDir != "" && err == nil && filepath.IsLocal(rel) {
				if strings.HasPrefix(args.Path, ".") {
					return api.OnResolveResult{}, nil
				}
			} else if result, ok, err := sheetImport(appDir, pkgDir, packages, args); ok {
				return result, err
			}
			return api.OnResolveResult{Path: args.Path, External: true}, nil
		case api.ResolveCSSURLToken, api.ResolveCSSComposesFrom:
			return api.OnResolveResult{Path: args.Path, External: true}, nil
		}
		return api.OnResolveResult{}, nil
	})
}

// assetLoaders let esbuild take the assets the app imports, which are not
// modules, as empty: what matters is that they are imported.
func assetLoaders() map[string]api.Loader {
	loaders := map[string]api.Loader{}
	for _, ext := range compat.AssetExts {
		loaders[ext] = api.LoaderEmpty
	}
	return loaders
}

// loader lets esbuild read the files that c compiles.
func loader(ctx context.Context, c compiler) func(api.OnLoadArgs) (api.OnLoadResult, error) {
	return func(args api.OnLoadArgs) (api.OnLoadResult, error) {
		source, err := os.ReadFile(args.Path)
		if err != nil {
			return api.OnLoadResult{}, err
		}
		code, err := c.Compile(ctx, filepath.Base(args.Path), source)
		if err != nil {
			// With the file it is in: esbuild would say the one that imports it.
			return api.OnLoadResult{Errors: []api.Message{{Text: err.Error(), Location: &api.Location{File: args.Path}}}}, nil
		}
		return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS, ResolveDir: filepath.Dir(args.Path)}, nil
	}
}

// PackageName is "name" or "@scope/name" of a specifier.
func PackageName(specifier string) string {
	parts := strings.SplitN(specifier, "/", 3)
	if strings.HasPrefix(specifier, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// fromTree resolves a package that a module of the app or of a local package
// imports in the package tree, as the import map does. Left to esbuild, it
// would be looked for in a node_modules beside the importer first, such as a
// local package's own, or one above the app.
func fromTree(b api.PluginBuild, pkgDir string, args api.OnResolveArgs) api.OnResolveResult {
	if args.Kind == api.ResolveCSSImportRule {
		// A sheet's, which styleSheetsAlone has let through: asked again, it
		// would take it for one of its own.
		return api.OnResolveResult{}
	}
	found := b.Resolve(args.Path, api.ResolveOptions{ResolveDir: pkgDir, Kind: args.Kind, With: args.With, PluginData: inTreeData{}})
	if len(found.Errors) > 0 {
		// Not in the tree: esbuild says so, as it would of any import, or
		// leaves an import() that handles its own failure, and the record
		// says which import nothing provides.
		return api.OnResolveResult{}
	}
	sideEffects := api.SideEffectsTrue
	if !found.SideEffects {
		sideEffects = api.SideEffectsFalse
	}
	return api.OnResolveResult{
		Path: found.Path, Namespace: found.Namespace, Suffix: found.Suffix, External: found.External, SideEffects: sideEffects,
	}
}

// inTreeData marks the resolution fromTree asks esbuild for, which the
// plugin leaves to esbuild.
type inTreeData struct{}

// inTree is specifier with the name of a JSR package, as the app imports it,
// replaced by the name of its package in the tree, as jsr maps them.
func inTree(jsr map[string]string, specifier string) string {
	name := PackageName(specifier)
	if to, ok := jsr[name]; ok {
		return to + specifier[len(name):]
	}
	return specifier
}

// Integrity is the Subresource Integrity hash that the record keeps for a
// package file as published: a sha384 of content.
func Integrity(content []byte) string {
	sum := sha512.Sum384(content)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}
