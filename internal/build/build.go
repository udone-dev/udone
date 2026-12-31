// Package build writes an app as static files.
package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io/fs"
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
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/reach"
	"github.com/foalk-inc/udone/internal/site"
	"github.com/foalk-inc/udone/internal/tailwind"
	"github.com/foalk-inc/udone/internal/viteenv"
	"github.com/tdewolff/parse/v2"
	htmllex "github.com/tdewolff/parse/v2/html"
)

// udone is where the output holds udone's own files, relative to it.
const udone = "udone"

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

type styleCompiler interface {
	Compile(ctx context.Context, file string, minify bool) ([]byte, error)
}

// Result is what the user should know of a build that did not stop it.
type Result struct {
	// Warnings are what may make the page not work as meant.
	Warnings []string
	// LeftOut is what is at the top of the app that the output has nothing
	// of, a directory with a trailing /: see copyApp.
	LeftOut []string
	// Evals are the packages that a Content Security Policy blocks without
	// 'unsafe-eval' in script-src: see hostedPackages.evals.
	Evals []string
}

// Options are what Build builds, from where, and into where.
type Options struct {
	// Compiler compiles the app's modules; it must compile for production.
	// If it has a CacheKey method, what it compiles is kept below CacheDir,
	// so that the next build compiles only the files that changed.
	Compiler compiler
	// Styles compiles the style sheets that import Tailwind; it is nil
	// without the tailwind plugin. CSS under src is minified here.
	Styles styleCompiler
	// AppDir is the app's directory.
	AppDir string
	// Name is the site to build, whose page the app has as site.Page names
	// it, and which the output has as index.html: see reach.Site. The
	// output of a site of several holds the packages it reaches, not all of
	// the record.
	Name string
	// OutDir is where the static files go.
	OutDir string
	// PkgDir is the unpacked tree of the packages, which are written into
	// OutDir too, minified.
	PkgDir string
	// CacheDir keeps what Build minifies, unless it is "", so that the next
	// build of the same packages need not minify them again.
	CacheDir string
	// LockID and Plugins are the js.lock and the plugins the production
	// import map recorded in js.importmap.json, which Build only reads,
	// must have been made from.
	LockID  string
	Plugins []string
	// Base is the path a static host serves the files below: see the
	// function Base.
	Base string
	// Locked are the packages of js.lock, and JSR the app's names for JSR's,
	// that a worker's script is bundled with, since a browser gives a worker
	// no import map (see importmap.WorkerBundler).
	Locked []npm.Package
	JSR    map[string]string
	// Metafile, unless "", is where Build writes esbuild's metafile of the
	// app's scripts, for its bundle analyzer: see bundled.metafile.
	Metafile string
}

// Build writes the app as static files into o.OutDir, for a static host that
// serves them below o.Base: the URLs index.html has of the files build
// writes start with it, so that they name the same files whatever page of
// the app a host answers with index.html, as a host with a
// single-page-application fallback does for /blog/a-post. The packages load
// through the production import map recorded in js.importmap.json. With
// CommonJS packages or barrels the output also holds the wrappers.
//
// The output holds index.html and what the page refers to, but for the
// packages and udone's own files: see copyApp. prerender says that package
// prerender will write the page's first render into its HTML.
//
// It returns what the user should know of the build: see Result.
func Build(ctx context.Context, o Options) (Result, error) {
	appDir, outDir, pkgDir := o.AppDir, o.OutDir, o.PkgDir
	if o.Metafile != "" {
		// Written before the output is cleared, a metafile inside it would
		// be cleared with it.
		abs, err := filepath.Abs(o.Metafile)
		if err != nil {
			return Result{}, err
		}
		if rel, err := filepath.Rel(outDir, abs); err == nil && filepath.IsLocal(rel) {
			return Result{}, fmt.Errorf("-metafile %s is inside the output, %s, which a build clears: write it outside", o.Metafile, outDir)
		}
	}
	// esbuild names files by their real paths (#350). clearOut takes the
	// directories as given: an -out that is a link is removed as a link, not
	// emptied where it leads.
	givenApp, givenOut := appDir, outDir
	appDir, outDir, pkgDir = compat.Real(appDir), compat.Real(outDir), compat.Real(pkgDir)
	minified, pack := "", ""
	if o.CacheDir != "" {
		// The pack of one app, by its directory: builds of two apps at once
		// write two. So too for each site, as a pack keeps what the last
		// build used.
		key := appDir
		if o.Name != "" {
			key = filepath.Join(appDir, site.Page(o.Name))
		}
		sum := sha256.Sum256([]byte(key))
		file := hex.EncodeToString(sum[:8]) + ".pack"
		minified, pack = filepath.Join(o.CacheDir, "minified", file), filepath.Join(o.CacheDir, "compiled", file)
	}
	version := esbuildVersion()
	cc := &cachedCompiler{c: o.Compiler, pack: pack, esbuild: version}
	o.Compiler = cc
	app := reach.Site(os.DirFS(appDir), o.Name)
	made, entries, err := builtRecord(appDir, o.Name, o.LockID, o.Plugins)
	if err != nil {
		return Result{}, err
	}
	links, err := pageLinks(app)
	if err != nil {
		return Result{}, err
	}
	// The packages are minified and joined meanwhile, and what they take of
	// each other read: they need nothing of the bundle, which leaves cores
	// idle. Their errors come after the bundle's, as they would if they
	// were minified after it. A return before then stops them, and waits for
	// them to stop.
	page, err := fs.ReadFile(app, "index.html")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Result{}, err
	}
	names, err := site.Names(os.DirFS(appDir))
	if err != nil {
		return Result{}, err
	}
	if len(names) > 1 {
		sheets, err := siteSheets(ctx, o.Compiler, app, appDir, entries)
		if err != nil {
			return Result{}, err
		}
		alone, err := made.MakeSite(ctx, o.Compiler, appDir, pkgDir, o.Locked, o.JSR, o.Name, sheets)
		if err != nil {
			return Result{}, err
		}
		made.Production = *alone
	}
	hostCtx, cancelHost := context.WithCancel(ctx)
	var hosted *hostedPackages
	var hostErr error
	var minifying sync.WaitGroup
	defer minifying.Wait()
	defer cancelHost()
	minifying.Go(func() {
		m := &minifier{pack: minified, esbuild: version, define: importmap.Defines(o.Plugins)}
		if hosted, hostErr = hostPackages(hostCtx, pkgDir, m, &made.Production, page); hostErr == nil {
			m.keep()
		}
	})
	// The bundle finds the packages the app imports, which spares a walk of
	// the app's modules to check the record, but for when it cannot tell, or
	// fails: then the walk's error comes first, as it would without the
	// bundle, and nothing is written before the record is checked.
	files := compat.NewResolver(appDir) // the bundle's, the walk's and the copy's
	viteEnv, envErr := viteenv.New(appDir, "production", o.Base)
	env := rewriter{env: viteEnv, app: os.DirFS(appDir)}
	workers := newWorkerBuilds(importmap.WorkerBundler{
		Compiler: o.Compiler, AppDir: appDir, PkgDir: pkgDir, Packages: o.Locked, JSR: o.JSR, Plugins: o.Plugins, Production: true,
	}, env, files)
	var scripts *bundled
	bundleErr := envErr
	if envErr == nil {
		scripts, bundleErr = bundle(ctx, o.Compiler, env, files, workers, appDir, outDir, entries)
	}
	if bundleErr != nil || !scripts.covers(files, &made.Production) {
		if err := walkedRecord(ctx, o.Compiler, files, entries, made); err != nil {
			return Result{}, err
		}
	}
	cc.keep()
	if bundleErr != nil {
		return Result{}, bundleErr
	}
	minifying.Wait()
	if hostErr != nil {
		return Result{}, hostErr
	}
	// The packages are shaken with what the app's scripts take of them.
	var appScripts [][]byte
	for _, name := range slices.Sorted(maps.Keys(scripts.files)) {
		appScripts = append(appScripts, []byte(scripts.files[name]))
	}
	hosted.workers = workers.legal
	if err := hosted.shake(appScripts); err != nil {
		return Result{}, err
	}
	pageStyles, err := hosted.preload(scripts.files[scripts.script])
	if err != nil {
		return Result{}, err
	}
	// The metafile first, so that a path it cannot be written to leaves
	// the last build as it was.
	if o.Metafile != "" {
		if err := scripts.writeMetafile(o.Metafile); err != nil {
			return Result{}, err
		}
	}
	// Only a build that got this far replaces the last one.
	if err := clearOut(givenApp, givenOut); err != nil {
		return Result{}, err
	}
	outDir = compat.Real(givenOut)
	if err := scripts.write(outDir); err != nil {
		return Result{}, err
	}
	if err := hosted.write(outDir); err != nil {
		return Result{}, err
	}
	dir, packages := hosted.dir, hosted.made
	own, err := writeModules(outDir, dir, packages)
	if err != nil {
		return Result{}, err
	}
	packageURL := func(file string) string { return href(o.Base, dir+file) }
	ownURL := func(path string) string { return own.url(o.Base, path) }
	pageMap := withoutPreloadedHashes(packages)
	pageMap.Chunks = maps.Clone(scripts.chunks)
	for specifier, file := range pageMap.Chunks {
		pageMap.Chunks[specifier] = href(o.Base, file)
	}
	head, err := pageMap.Head(packageURL, ownURL)
	if err != nil {
		return Result{}, err
	}
	head += preloads(o.Base, packageURL, scripts, packages, pageStyles, own)
	sheetOf := func(specifier string) (url, integrity string, ok bool) {
		file, integrity, ok := packages.Style(specifier)
		return packageURL(file), integrity, ok
	}
	sheetImports := func(name string, css []byte) ([]byte, error) {
		// A sheet this leaves as it is, not joined, would keep its @import
		// of a local package's sheet, which the output does not have.
		for _, at := range tailwind.ImportURLs(css) {
			if specifier := string(css[at[0]:at[1]]); importmap.LocalImport(app, specifier) {
				return nil, fmt.Errorf("%s imports %q, a local package's sheet, which only a plain style sheet of the app that build joins may @import", name, specifier)
			}
		}
		return packages.Sheet(app, name, css, func(file string) string { return relativeURL(path.Dir(name), dir+file) })
	}
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return Result{}, err
	}
	sheets := sheetJoiner{appDir: appDir, pkgDir: pkgDir, dir: dir, made: &made.Production, locals: locals}
	var unjoined []string
	joinSheet := func(name string, css []byte) ([]byte, error) {
		joined, hoisted, err := sheets.join(name)
		if err != nil || hoisted == "" {
			return joined, err
		}
		unjoined = append(unjoined, fmt.Sprintf("%s keeps its @imports, for joining them would move its @import of %q ahead of rules that come before it", name, hoisted))
		if css, err = sheetImports(name, css); err != nil {
			return nil, err
		}
		return minifiedSheet(name, css)
	}
	leftOut, rooted, err := copyApp(ctx, o.Styles, env, files, app, appDir, outDir, head, scripts, sheetOf, sheetImports, joinSheet, sheets, o.Base)
	if err != nil {
		return Result{}, err
	}
	var noRuntime []string
	if w := importmap.RuntimeWarning(o.Plugins, scripts.imports); w != "" {
		noRuntime = []string{w}
	}
	return Result{
		Warnings: slices.Concat(noRuntime, links, env.env.Unset(), unjoined, workers.warnings, rooted),
		LeftOut:  leftOut,
		Evals:    hosted.evals,
	}, nil
}

// siteSheets are the style sheets that the files of a site refer to: its
// pages, as index.html and 404.html, and, by new URL(), the modules its
// entries and the workers they start reach. Those the modules import, the
// walk of the site finds.
func siteSheets(ctx context.Context, c compiler, app fs.FS, appDir string, entries []string) ([]string, error) {
	seeds := []string{"index.html"}
	read := map[string]bool{}
	for len(entries) > 0 {
		walked, err := importmap.WalkApp(ctx, c, compat.NewResolver(appDir), entries)
		if err != nil {
			return nil, err
		}
		entries = nil
		for _, file := range slices.Sorted(maps.Keys(walked.Files)) {
			if !module(file) || read[file] {
				continue
			}
			read[file] = true
			code, err := fs.ReadFile(app, file)
			if err != nil {
				continue // a local package's, which names no sheet of the app
			}
			files, patterns := reach.Module(file, string(code))
			for _, pattern := range patterns {
				matched, err := reach.Glob(app, pattern)
				if err != nil {
					return nil, err
				}
				files = append(files, matched...)
			}
			seeds = append(seeds, files...)
			for _, named := range files {
				if info, err := fs.Stat(app, named); module(named) && !read[named] && err == nil && !info.IsDir() {
					entries = append(entries, filepath.Join(appDir, filepath.FromSlash(named))) // a worker's
				}
			}
		}
	}
	var sheets []string
	err := reach.Walk(app, seeds, func(file string, read bool) (reach.File, error) {
		if path.Ext(file) == ".css" {
			sheets = append(sheets, file)
		}
		if !read {
			return reach.File{}, nil
		}
		content, err := fs.ReadFile(app, file)
		if err != nil {
			return reach.File{}, nil // not there, or the host's: build says so later
		}
		return reach.File{Content: content}, nil
	})
	return sheets, err
}

// pageLinks checks the links by which index.html loads files of the app
// against what build writes (reach.MissingLinks). A file the app has where
// udone does not serve it from, as under Vite's public/, is an error; one it
// does not have is a warning, as the host may serve it.
func pageLinks(app fs.FS) (warnings []string, err error) {
	page, err := fs.ReadFile(app, "index.html")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var misplaced []error
	for _, m := range reach.MissingLinks(app, page) {
		if m.Misplaced {
			misplaced = append(misplaced, errors.New(m.String()))
			continue
		}
		warnings = append(warnings, m.String())
	}
	return warnings, errors.Join(misplaced...)
}

// preloads declares up front the modules the page loads whatever it does: the
// file that joins the app's entries, if they are several, and the packages',
// which the record lists with their hashes, so that the browser need not find
// them one import at a time. That includes udone's own modules, the wrappers
// of barrels, and the CommonJS files, which hostPackages made modules; those
// the record lists to fetch; and the modules that add the style sheets of
// packages, those of styles, the specifiers the page's file imports them by.
// packageURL gives the URL of a package file, and the others start with
// base. The page's own scripts need no preload.
func preloads(base string, packageURL func(file string) string, scripts *bundled, made *importmap.Map, styles []string, own ownModules) string {
	var b strings.Builder
	link := func(href, integrity string) {
		b.WriteString(`<link rel="modulepreload" href="` + html.EscapeString(href) + `"`)
		if integrity != "" {
			b.WriteString(` integrity="` + html.EscapeString(integrity) + `"`)
		}
		b.WriteString(">")
	}
	if !slices.Contains(slices.Collect(maps.Values(scripts.entries)), scripts.script) {
		link(href(base, scripts.script), "")
	}
	for _, specifier := range slices.Sorted(maps.Keys(made.Barrels)) {
		link(own.url(base, importmap.BarrelPath(specifier)), "")
	}
	for _, specifier := range styles {
		link(own.url(base, importmap.StylePath(specifier)), "")
	}
	for _, file := range made.Preload {
		link(packageURL(file), made.Integrity[file])
	}
	for _, file := range made.Fetch {
		link(packageURL(file), made.Integrity[file])
	}
	return b.String()
}

// withoutPreloadedHashes is made without the integrity of the files that
// preloads declares, each of which its link checks against the same hash: the
// hash is then in the page once. The browser loads a module once for its URL, so an
// import of a preloaded file takes the module its link fetched and checked,
// or fails as the link did, and the links come before any module of the page
// starts. A file only an import() reaches keeps its hash in the import map.
func withoutPreloadedHashes(made *importmap.Map) *importmap.Map {
	m := *made
	m.Integrity = maps.Clone(made.Integrity)
	for _, file := range slices.Concat(made.Preload, made.Fetch) {
		delete(m.Integrity, file)
	}
	return &m
}

// builtName is the name, relative to the output, of the file at name below
// src: compiled files are written as .js.
func builtName(name string) string {
	if ext := path.Ext(name); strings.HasPrefix(name, "src/") && importmap.Compiled(ext) {
		return strings.TrimSuffix(name, ext) + ".js"
	}
	return name
}

// ownModules maps the path of each of udone's own modules below udone's
// files, such as importmap.BarrelPath, to the name it is written as.
type ownModules map[string]string

// url is the URL the page has of the module at path (see href).
func (o ownModules) url(base, path string) string {
	return href(base, udone+"/"+o[path])
}

// href is the URL the page has of the file at name, relative to the output:
// base, as Base gives it, then name as it is. The paths udone chooses have
// no @ (see hostedPath), and a package's own file keeps its name, as
// logo@2x.png, so that the URL is the one the package's own imports ask for.
// Written another way, as %40, the browser would hold the module twice and
// run it twice.
func href(base, name string) string {
	return base + name
}

// windowsPath matches the start of a Windows path, as C:/.
var windowsPath = regexp.MustCompile(`^[A-Za-z]:[/\\]`)

// Base is where a host serves the output, as udone build -base gives it,
// made what Build takes: "/" for the root of the host, a path below it with
// a trailing slash, as "/app/", or "./" for URLs relative to index.html,
// which name the files only from a page at the top of the output. The path
// is written into the page as it is, so it may hold no character that HTML
// or a URL reads otherwise: an & can start a character reference, a
// browser reads \ as /, and escapes brackets, ! and * otherwise than Go.
func Base(given string) (string, error) {
	switch {
	case given == "." || given == "./":
		return "./", nil
	case windowsPath.MatchString(given):
		return "", fmt.Errorf("-base %q is a path of this computer, not of the host: Git Bash makes /app/ one; set MSYS_NO_PATHCONV=1 for the command", given)
	case !strings.HasPrefix(given, "/") || strings.HasPrefix(given, "//"):
		return "", fmt.Errorf("-base %q: give the path the output is served at, starting with /, as /app/, or ./ for URLs relative to the page", given)
	case strings.ContainsAny(given, "?#%&\\\"<>' \t()[]!*") || slices.ContainsFunc(strings.Split(given, "/"), func(s string) bool { return s == "." || s == ".." }):
		return "", fmt.Errorf("-base %q is not a plain URL path: leave out a query, a fragment, escapes, &, \\, . and .., spaces, quotes, brackets, ! and *", given)
	}
	if !strings.HasSuffix(given, "/") {
		given += "/"
	}
	return given, nil
}

// writeModules writes udone's own modules: a module per style sheet a
// specifier names, which adds the sheet below dir to the page, a wrapper per
// barrel, and the process shim, a classic script, if a package needs it. Like
// the app's scripts, each is named by its content, so that a host can keep it
// for good: a returning visit then revalidates index.html alone.
func writeModules(outDir, dir string, made *importmap.Map) (ownModules, error) {
	own := ownModules{}
	write := func(path, code string) error {
		own[path] = contentName(ownPath(path), code)
		return writeFile(outDir, udone+"/"+own[path], code)
	}
	for _, specifier := range made.Styles {
		module := udone + "/" + ownPath(importmap.StylePath(specifier))
		file, integrity, _ := made.Style(specifier) // one of Styles
		if err := write(importmap.StylePath(specifier), compat.StyleModule(relativeURL(path.Dir(module), dir+file), integrity)); err != nil {
			return nil, err
		}
	}
	for specifier, b := range made.Barrels {
		if err := write(importmap.BarrelPath(specifier), b.Module); err != nil {
			return nil, err
		}
	}
	if made.Process {
		if err := write(importmap.ProcessPath, importmap.ProcessShim("production")); err != nil {
			return nil, err
		}
	}
	return own, nil
}

// ownPath is where udone's own module at path is written, below udone's
// files: without the @ of a scoped specifier, which a host may redirect
// (see hostedPath).
func ownPath(path string) string {
	return strings.ReplaceAll(path, "@", "")
}

// copyApp writes into outDir what the page refers to, but for the modules
// that bundle wrote into scripts, and inserts the import map into
// index.html: index.html; the files that it, the bundle, the style sheets
// and the copied files name; and the well-known files beside index.html that
// something asks for by a fixed URL, such as favicon.ico and robots.txt (see
// reach.WellKnown). Nothing else of the app is written. A plain .js under src
// that the bundle holds is written too only if something names it by URL, as
// a Worker's new URL() does.
//
// Each style sheet under src that index.html links or the bundled modules
// import is written under a name that carries its content's hash, as
// src/style.1a2b3c4d.css, which index.html links to, so that a host can keep
// it for good; under its own name too only if something refers to it by
// that, as a CSS module's @import does. index.html also links each style
// sheet the bundled modules import, so that the page is styled when it first
// shows; sheetOf gives the URL and integrity of a package's, by the
// specifier the app imports it by. A CSS module's @imports of packages'
// sheets are pointed at their files by sheetImports, as importmap.Map.Sheet
// does. A plain style sheet is what joinSheet gives for it: the sheet,
// minified, with the sheets it @imports joined in where that keeps their
// order.
//
// As every page shows something before its scripts run, since prerender
// writes its first render into it, the
// @font-face rules of a plain sheet the page loads are taken out of the file
// its hashed name holds into one of their own (splitFaces), which the head
// preloads and the end of the body links (faceLinks); not for a sheet the
// page links under a media condition. The sheet's own name, which a module
// or another sheet may name it by, holds all of it. So too for a package's
// sheet a bundled module imports, which joiner joins: see splitPackageSheet.
//
// It returns what it left out at the top of the app, a directory with a
// trailing /, but for what udone and the tools before it read
// (compat.HiddenAppPath): the user may have meant the page to have it.
func copyApp(ctx context.Context, styles styleCompiler, env rewriter, files *compat.Resolver, app fs.FS, appDir, outDir, head string, scripts *bundled, sheetOf func(specifier string) (href, integrity string, ok bool), sheetImports, joinSheet func(name string, css []byte) ([]byte, error), joiner sheetJoiner, base string) (leftOut, warnings []string, err error) {
	c := &copier{
		ctx: ctx, styles: styles, env: env, files: files, sheetImports: sheetImports, joinSheet: joinSheet, joiner: joiner, appDir: appDir, outDir: outDir, app: app, base: base,
		written: map[string]string{}, reserved: map[string]string{}, done: map[string]copied{},
	}
	for name := range scripts.files {
		c.written[name] = ""
	}
	for entry := range scripts.entries {
		// bundle names the entry's file by its content, but the entry's
		// import.meta.url names where its module would be, as src/main.js, and
		// nothing else may be written there.
		c.reserved[builtName(entry)] = entry
	}
	page, err := fs.ReadFile(app, "index.html")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	var seeds []string
	if page != nil {
		if seeds, err = c.page(string(page), head, scripts, sheetOf); err != nil {
			return nil, nil, err
		}
	}
	seeds = append(seeds, scripts.refs...)
	for _, pattern := range scripts.patterns {
		files, err := reach.Glob(c.app, pattern)
		if err != nil {
			return nil, nil, err
		}
		seeds = append(seeds, files...)
	}
	if err := reach.Walk(c.app, seeds, c.visit); err != nil {
		return nil, nil, err
	}
	leftOut, err = c.leftOut()
	return leftOut, c.warnings, err
}

// copier writes the files of the app that the page refers to.
type copier struct {
	ctx    context.Context
	styles styleCompiler
	env    rewriter
	// files resolves the imports of the plain modules it copies.
	files *compat.Resolver
	// sheetImports points a sheet's @imports of packages' sheets at their files.
	sheetImports func(name string, css []byte) ([]byte, error)
	// joinSheet gives a plain sheet, which holds css, with the sheets it
	// @imports joined in.
	joinSheet func(name string, css []byte) ([]byte, error)
	// joiner joins a package's sheet, as for splitPackageSheet.
	joiner         sheetJoiner
	appDir, outDir string
	app            fs.FS
	// base starts the URLs the page has of the files build writes (see href).
	base string
	// written holds each file written, relative to the output, with the app
	// file it came from, or "" for one udone made.
	written map[string]string
	// reserved holds where each entry's module would be, as src/main.js,
	// with the entry.
	reserved map[string]string
	// done holds what content made of each app file, which may be written
	// under two names.
	done map[string]copied
	// warnings are for the URLs that base does not reach.
	warnings []string
}

// copied is what copier.content made of an app file.
type copied struct {
	content []byte
	// refs, if not nil, are the files a module names, relative to the
	// output; reach.Walk reads what other files name in content.
	refs []string
}

// file is made as reach.Walk reads it.
func (made copied) file() reach.File {
	return reach.File{Content: made.content, Refs: made.refs}
}

// page writes index.html, with head and the links to the style sheets, and
// the sheets it links under the names that carry their hashes. It returns
// the files it wrote, for reach.Walk to read.
func (c *copier) page(page, head string, scripts *bundled, sheetOf func(specifier string) (href, integrity string, ok bool)) ([]string, error) {
	hashed := maps.Clone(scripts.entries) // app file -> the file index.html links to
	linked, conditioned := linkedSheets(page)
	var sheets []string                // under src, linked or imported, in the order they apply
	faces := map[string]writtenSheet{} // sheet, as in scripts.styles -> the @font-face rules taken out of it
	wrote := []string{"index.html"}
	for _, sheet := range linked {
		if strings.HasPrefix(sheet, "src/") && path.Ext(sheet) == ".css" {
			sheets = append(sheets, sheet)
		}
	}
	for _, sheet := range scripts.styles {
		if !strings.HasPrefix(sheet, packageSheet) && !slices.Contains(sheets, sheet) {
			sheets = append(sheets, sheet)
		}
	}
	for _, sheet := range sheets {
		if info, err := fs.Stat(c.app, sheet); err != nil || !info.Mode().IsRegular() {
			continue // what the page links that is not there is the browser's to report
		}
		made, err := c.content(sheet)
		if err != nil {
			return nil, err
		}
		// The hashed name, which the page links, holds what is left once
		// the @font-face rules are taken out; reach.Walk still reads all of
		// the sheet for it, from c.done, and the rules' file is beside it.
		linkedContent := made.content
		if !slices.Contains(conditioned, sheet) && importmap.PlainSheet(c.app, sheet) {
			if rest, faceRules := splitFaces(string(made.content)); faceRules != "" {
				file := contentName(strings.TrimSuffix(sheet, ".css")+".fonts.css", faceRules)
				if err := c.write(file, "", copied{content: []byte(faceRules)}); err != nil {
					return nil, err
				}
				faces[sheet] = writtenSheet{file: file}
				linkedContent = []byte(rest)
			}
		}
		hashed[sheet] = contentName(sheet, string(linkedContent))
		if err := c.write(hashed[sheet], sheet, copied{content: linkedContent}); err != nil {
			return nil, err
		}
		wrote = append(wrote, hashed[sheet])
	}
	for _, sheet := range scripts.styles {
		if specifier, ok := strings.CutPrefix(sheet, packageSheet); ok {
			href, integrity, ok := sheetOf(specifier)
			if !ok {
				return nil, fmt.Errorf("the app imports %q, which js.importmap.json does not list as a style sheet; run udone tidy", specifier)
			}
			rest, moved, err := c.splitPackageSheet(specifier)
			if err != nil {
				return nil, err
			}
			if moved.file != "" {
				faces[sheet] = moved
				href, integrity = rest.href(c.base), rest.integrity
			}
			if href != "" {
				head += `<link rel="stylesheet" href="` + html.EscapeString(href) + `" integrity="` + html.EscapeString(integrity) + `" crossorigin="anonymous">`
			}
			continue
		}
		if !slices.Contains(linked, sheet) { // unless the page links it already
			built, ok := hashed[sheet]
			if !ok {
				built = sheet
			}
			head += `<link rel="stylesheet" href="` + html.EscapeString(href(c.base, built)) + `">`
		}
	}
	var faceSheets []writtenSheet // the @font-face rules of the sheets the page loads, in its order
	for _, sheet := range slices.Concat(linked, scripts.styles) {
		if face, ok := faces[sheet]; ok {
			delete(faces, sheet) // linked once, at its first place
			faceSheets = append(faceSheets, face)
			head += `<link rel="preload" as="style"` + face.attributes(c.base) + `>`
		}
	}
	built, err := builtPage(page, head, hashed, c.base)
	if err != nil {
		return nil, err
	}
	built = faceLinks(built, faceSheets, c.base)
	if c.base != "/" && pageRootURL.MatchString(page) {
		c.warnings = append(c.warnings, fmt.Sprintf("index.html names a file from the root of the host in srcset, poster or CSS, which -base %s does not change: write the URL with the path the app is served at", c.base))
	}
	// reach.Walk finds the files by the URLs they have with no base.
	rooted, err := builtPage(page, head, hashed, "/")
	if err != nil {
		return nil, err
	}
	c.done["index.html"] = copied{content: []byte(rooted)}
	return wrote, c.write("index.html", "index.html", copied{content: []byte(built)})
}

// visit writes the output's file at name, as reach.Walk visits it, and
// gives what reach.Walk reads of it.
func (c *copier) visit(name string, _ bool) (reach.File, error) {
	if from, ok := c.written[name]; ok {
		if from == "" {
			return reach.File{}, nil // udone's
		}
		return c.done[from].file(), nil // written by page
	}
	return c.copy(name)
}

// copy writes the file that the output's file at name comes from, if the app
// has one that build writes as it is: a module under src that the bundle
// holds, what udone and the tools before it read, and what is in the output
// already are not. It returns what reach.Walk reads of what it wrote. A
// missing file is skipped: a URL that the page names may be the host's, or a
// route of the app's, and one that names nothing is the browser's to report.
func (c *copier) copy(name string) (reach.File, error) {
	if _, ok := c.written[name]; ok || strings.HasPrefix(name, udone+"/") {
		return reach.File{}, nil
	}
	if reach.Hidden(name) || compat.IsTest(name) {
		return reach.File{}, nil // udone's own files, and the tests
	}
	file := filepath.Join(c.appDir, filepath.FromSlash(name))
	if inOut, err := filepath.Rel(c.outDir, file); err == nil && (inOut == "." || filepath.IsLocal(inOut)) {
		return reach.File{}, nil
	}
	if sheet, ok := strings.CutSuffix(name, ".css.js"); ok {
		if _, err := fs.Stat(c.app, name); errors.Is(err, fs.ErrNotExist) {
			return c.styleModule(sheet + ".css")
		}
	}
	info, err := fs.Stat(c.app, name)
	if err != nil || !info.Mode().IsRegular() {
		return reach.File{}, nil
	}
	if strings.HasPrefix(name, "src/") && importmap.Compiled(path.Ext(name)) {
		return reach.File{}, nil // bundled
	}
	if entry, ok := c.reserved[name]; ok {
		if entry == name {
			return reach.File{}, nil // a plain entry, which bundle wrote
		}
		return reach.File{}, fmt.Errorf("%s and %s both build to %s", entry, name, name)
	}
	made, err := c.content(name)
	if err != nil {
		return reach.File{}, err
	}
	return made.file(), c.write(name, name, made)
}

// styleModule writes what an import of the style sheet by a copied module
// loads, as in dev, beside the sheet, which it refers to.
func (c *copier) styleModule(sheet string) (reach.File, error) {
	if info, err := fs.Stat(c.app, sheet); err != nil || !info.Mode().IsRegular() {
		return reach.File{}, nil
	}
	if _, ok := c.reserved[sheet+".js"]; ok {
		return reach.File{}, fmt.Errorf("%s.js is what an import of %[1]s builds to; rename it", sheet)
	}
	code := compat.StyleModule("./"+path.Base(sheet), "")
	if compat.IsCSSModule(sheet) {
		_, classes, err := compat.CSSModule(c.appDir, sheet, false)
		if err != nil {
			return reach.File{}, err
		}
		code = compat.CSSModuleScript(classes, path.Base(sheet))
	}
	made := copied{content: []byte(code), refs: []string{sheet}}
	return made.file(), c.write(sheet+".js", "", made)
}

// write writes made as the output's file at name, from the app file from.
func (c *copier) write(name, from string, made copied) error {
	c.written[name] = from
	return writeFile(c.outDir, name, string(made.content))
}

// content is what the output holds of the app file at name, and for a
// module, the files it refers to. A style sheet under src is minified, or compiled if it is a
// CSS module or imports Tailwind. A plain module under src has its imports
// pointed at the built files, and import.meta.env written in if a plugin
// gives it. Other files are as they are.
func (c *copier) content(name string) (copied, error) {
	if made, ok := c.done[name]; ok {
		return made, nil
	}
	content, err := fs.ReadFile(c.app, name)
	if err != nil {
		return copied{}, err
	}
	inSrc := strings.HasPrefix(name, "src/")
	var refs []string // nil but for a module
	switch ext := path.Ext(name); {
	case inSrc && ext == ".css":
		if content, err = c.sheet(name, content); err != nil {
			return copied{}, err
		}
	case inSrc && (ext == ".js" || ext == ".mjs"):
		code, err := c.env.Module(name, string(content))
		if err == nil {
			code, err = compat.Rewrite(c.files, name, code, false)
		}
		if err == nil {
			content, refs, err = relativeImports(c.appDir, name, code)
		}
		if err != nil {
			return copied{}, fmt.Errorf("%s: %w", name, err)
		}
		files, patterns := reach.Module(name, string(content))
		refs = append(refs, files...)
		for _, pattern := range patterns {
			matched, err := reach.Glob(c.app, pattern)
			if err != nil {
				return copied{}, fmt.Errorf("%s: %w", name, err)
			}
			refs = append(refs, matched...)
		}
		if refs == nil {
			refs = []string{} // what Walk need not read
		}
	}
	made := copied{content: content, refs: refs}
	c.done[name] = made
	return made, nil
}

// sheet is what the output holds of the style sheet under src at name, which
// holds content.
func (c *copier) sheet(name string, content []byte) ([]byte, error) {
	css, err := c.compiledSheet(name, content)
	if err == nil && c.base != "/" && cssRootURL.Match(css) {
		c.warnings = append(c.warnings, fmt.Sprintf("%s names a file from the root of the host, by url(/...), which -base %s does not change: name it from the sheet, as url(../...)", name, c.base))
	}
	return css, err
}

// cssRootURL matches a url() in CSS of a path from the root of the host.
var cssRootURL = regexp.MustCompile(`url\(\s*["']?/[^/]`)

// pageRootURL matches what of a page's URLs from the root build leaves as it
// is: those in an attribute that lists or styles, and in a <style>.
var pageRootURL = regexp.MustCompile(`(?i)\s(?:poster|(?:image)?srcset)\s*=\s*(?:["']\s*|["'][^"']*,\s*)?/[^/]|url\(\s*(?:["']|&quot;|&#39;)?/[^/]`)

// compiledSheet is sheet, without its warning.
func (c *copier) compiledSheet(name string, content []byte) ([]byte, error) {
	usesTailwind, err := tailwind.UsesFile(c.app, name)
	if err != nil {
		return nil, err
	}
	switch {
	case compat.IsCSSModule(name):
		if usesTailwind {
			return nil, fmt.Errorf("%s: a CSS module that uses Tailwind is not supported: use Tailwind in a plain style sheet, and keep CSS modules to plain CSS", name)
		}
		css, _, err := compat.CSSModule(c.appDir, name, true)
		if err != nil {
			return nil, err
		}
		return c.sheetImports(name, []byte(css))
	case usesTailwind:
		if c.styles == nil {
			return nil, tailwind.NotEnabled(name)
		}
		css, err := c.styles.Compile(c.ctx, name, true)
		if err != nil {
			return nil, err
		}
		return c.joiner.packageURLs(name, css)
	}
	return c.joinSheet(name, content)
}

// leftOut is what copyApp returns: what is at the top of the app that the
// output has nothing of.
func (c *copier) leftOut() ([]string, error) {
	top, err := fs.ReadDir(c.app, ".")
	if err != nil {
		return nil, err
	}
	has := map[string]bool{} // the names at the top that a written file comes from
	for _, from := range c.written {
		if from != "" {
			first, _, _ := strings.Cut(from, "/")
			has[first] = true
		}
	}
	var left []string
	for _, entry := range top {
		name := entry.Name()
		if has[name] || name == "src" || compat.HiddenAppPath(name) || filepath.Join(c.appDir, name) == filepath.Clean(c.outDir) {
			continue
		}
		if entry.IsDir() {
			name += "/"
		}
		left = append(left, name)
	}
	return left, nil
}

// builtRecord reads js.importmap.json and checks that it was made from the
// current js.lock and plugins. It returns the record and the entries of the
// site named name.
func builtRecord(appDir, name, lockID string, plugins []string) (*importmap.Record, []string, error) {
	made, err := importmap.Read(filepath.Join(appDir, "js.importmap.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, errors.New("js.importmap.json is missing; run udone tidy")
	} else if err != nil {
		return nil, nil, err
	}
	if made.Lock != lockID {
		return nil, nil, errors.New("js.importmap.json was made from another js.lock; run udone tidy")
	}
	if !slices.Equal(made.Plugins, plugins) {
		return nil, nil, errors.New("js.importmap.json was made with other plugins; run udone tidy")
	}
	entries, err := importmap.SiteEntries(appDir, name)
	if err != nil {
		return nil, nil, err
	}
	return &made, entries, nil
}

// walkedRecord checks that made covers every package the app's modules
// import from entries, and every name they import from a barrel.
func walkedRecord(ctx context.Context, c compiler, files *compat.Resolver, entries []string, made *importmap.Record) error {
	app, err := importmap.WalkApp(ctx, c, files, entries)
	if err != nil {
		return err
	}
	var missing []string
	for specifier := range app.Imports {
		if _, ok := made.Production.Imports[specifier]; !ok {
			missing = append(missing, specifier)
		}
	}
	missing = append(missing, made.Production.Stale(app)...)
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("js.importmap.json does not cover %s; run udone tidy", strings.Join(missing, ", "))
	}
	return nil
}

// clearOut empties outDir when it is inside the app. One outside the app may
// hold files that are not a previous build, so it is only written over. A
// directory that holds the app is refused.
func clearOut(appDir, outDir string) error {
	// On different Windows volumes, Rel fails: neither holds the other.
	if rel, err := filepath.Rel(outDir, appDir); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return fmt.Errorf("-out %s contains the app; choose a directory of its own", outDir)
	}
	if inSrc, err := filepath.Rel(filepath.Join(appDir, "src"), outDir); err == nil && (inSrc == "." || filepath.IsLocal(inSrc)) {
		return fmt.Errorf("-out %s is inside src", outDir)
	}
	if inApp, err := filepath.Rel(appDir, outDir); err == nil && filepath.IsLocal(inApp) {
		if err := os.RemoveAll(outDir); err != nil {
			return err
		}
	}
	return os.MkdirAll(outDir, 0o755)
}

// builtPage inserts head and starts the page's own root-relative URLs with
// base (see href), pointing those of hashed, the entries and style sheets, at
// the files named by their content, however the page writes them; its other
// relative URLs it leaves as they are. It rewrites the src and href of the
// page's tags, as importmap.PageEntries reads them, not text that looks like
// one, as in a script.
func builtPage(page, head string, hashed map[string]string, base string) (string, error) {
	if !strings.Contains(page, "<!-- importmap -->") {
		return "", errors.New(`index.html has no <!-- importmap --> marker; add <!-- importmap --> inside <head>, before any <script type="module">`)
	}
	var built strings.Builder
	last := 0
	for _, at := range tagURLs([]byte(page)) {
		raw := page[at[0]:at[1]]
		url, quote := raw, `"`
		if n := len(raw); n >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[n-1] == raw[0] {
			url, quote = raw[1:n-1], raw[:1]
		}
		var to string
		if file, ok := compat.ResolveURL("index.html", html.UnescapeString(url)); ok && hashed[file] != "" {
			to = href(base, hashed[file])
		} else if root, ok := strings.CutPrefix(url, "/"); ok && !strings.HasPrefix(root, "/") && (root != "" || base != "./") {
			// But for / alone with ./, as in <base href="/">, which would
			// then no more name the root for the page at a deeper route.
			to = href(base, builtName(root))
		} else {
			continue // relative already, or another origin's
		}
		built.WriteString(page[last:at[0]])
		built.WriteString(quote + to + quote)
		last = at[1]
	}
	built.WriteString(page[last:])
	return strings.Replace(built.String(), "<!-- importmap -->", head, 1), nil
}

// tagURLs finds the value of each src and href attribute of page's tags, with
// its quotes, as offsets into page.
func tagURLs(page []byte) [][2]int {
	var found [][2]int
	// A copy: the lexer writes into what it reads.
	in := parse.NewInputString(string(page))
	l := htmllex.NewLexer(in)
	for {
		tt, _ := l.Next()
		if tt == htmllex.ErrorToken {
			return found
		}
		if key := strings.ToLower(string(l.AttrKey())); tt == htmllex.AttributeToken && (key == "src" || key == "href") {
			// An attribute's token ends with its value, where the input now
			// is. The tokens leave out some spaces, so their lengths do not
			// add up to it.
			if value := l.AttrVal(); len(value) > 0 {
				end := in.Offset()
				found = append(found, [2]int{end - len(value), end})
			}
		}
	}
}

var (
	htmlComments = regexp.MustCompile(`(?s)<!--.*?-->`)
	linkTag      = regexp.MustCompile(`(?i)<link\b[^>]*>`)
	styleRelAttr = regexp.MustCompile(`(?i)\brel\s*=\s*["']stylesheet["']`)
	hrefAttr     = regexp.MustCompile(`(?i)\bhref\s*=\s*["']([^"']+)["']`)
	mediaAttr    = regexp.MustCompile(`(?i)\bmedia\s*=`)
)

// linkedSheets gives the style sheets the page links, in its order, by their
// names relative to the app, and those of them it links under a media
// condition, as media="print".
func linkedSheets(page string) (linked, conditioned []string) {
	stripped := htmlComments.ReplaceAllString(page, "")
	for _, tag := range linkTag.FindAllString(stripped, -1) {
		if !styleRelAttr.MatchString(tag) {
			continue
		}
		m := hrefAttr.FindStringSubmatch(tag)
		if m == nil {
			continue
		}
		href := strings.TrimPrefix(strings.TrimPrefix(m[1], "/"), "./")
		if href = path.Clean(href); !slices.Contains(linked, href) {
			linked = append(linked, href)
		}
		if mediaAttr.MatchString(tag) {
			conditioned = append(conditioned, href)
		}
	}
	return linked, conditioned
}

// writtenSheet is a sheet build writes and the page links: the @font-face
// rules taken out of a style sheet, or what is left of a package's.
type writtenSheet struct {
	file string // relative to the output
	// integrity is the hash of what build wrote, for a package's sheet, whose
	// link carries it as the hosted sheet's did; an app's carries none.
	integrity string
}

// href is the URL the page has of the sheet (see href), or "" if there is
// none.
func (f writtenSheet) href(base string) string {
	if f.file == "" {
		return ""
	}
	return href(base, f.file)
}

// attributes are the href of the sheet's link and, with an integrity, the
// attributes that make the browser check it.
func (f writtenSheet) attributes(base string) string {
	a := ` href="` + html.EscapeString(f.href(base)) + `"`
	if f.integrity != "" {
		a += ` integrity="` + html.EscapeString(f.integrity) + `" crossorigin="anonymous"`
	}
	return a
}

// splitPackageSheet takes the @font-face rules out of the style sheet of a
// package that specifier names, as splitFaces takes them out of an app's,
// so that they need not hold up the page's first paint. The sheet is joined
// from the package tree, checked against the hash js.importmap.json records,
// and the two parts are written below udone's own files, as
// udone/css/<specifier> (see ownPath), named by their content, with the hash
// of what was written for their links' integrity. faces names no file if no
// rule could be taken out, and then the page links the hosted sheet as
// before; rest names no file if all that is left is comments, which the
// faces' sheet holds too.
func (c *copier) splitPackageSheet(specifier string) (rest, faces writtenSheet, err error) {
	name := udone + "/" + ownPath("css/"+specifier)
	css, hoisted, err := c.joiner.joinPackage(specifier, name)
	if err != nil || hoisted != "" {
		return writtenSheet{}, writtenSheet{}, err
	}
	left, faceRules := splitFaces(string(css))
	if faceRules == "" {
		return writtenSheet{}, writtenSheet{}, nil
	}
	write := func(name, code string) (writtenSheet, error) {
		file := contentName(name, code)
		return writtenSheet{file: file, integrity: integrity([]byte(code))}, c.write(file, "", copied{content: []byte(code)})
	}
	if faces, err = write(strings.TrimSuffix(name, ".css")+".fonts.css", faceRules); err != nil {
		return writtenSheet{}, writtenSheet{}, err
	}
	if strings.TrimSpace(cssComment.ReplaceAllString(left, "")) != "" {
		if rest, err = write(name, left); err != nil {
			return writtenSheet{}, writtenSheet{}, err
		}
	}
	return rest, faces, nil
}

// bodyEnd finds the end tag of the page's body.
var bodyEnd = regexp.MustCompile(`(?i)</body\s*>`)

// faceLinks links each of sheets, the files of the @font-face rules taken out
// of the sheets the page links, at the end of the page's body, after what it
// shows, where the browser does not wait for it to paint as it does for a
// sheet the head links. The head preloads them, so that they arrive as soon as
// the head's sheets would have, and each face is ready to load as early as
// it was in them. The links need no script, so a Content-Security-Policy that
// allows no inline script or style lets them through.
func faceLinks(page string, sheets []writtenSheet, base string) string {
	var links strings.Builder
	for _, face := range sheets {
		links.WriteString(`<link rel="stylesheet"` + face.attributes(base) + `>`)
	}
	// Each comment is blanked, keeping the page's length, so that an end tag
	// in one is not taken for the body's.
	blanked := htmlComments.ReplaceAllStringFunc(page, func(comment string) string { return strings.Repeat(" ", len(comment)) })
	ends := bodyEnd.FindAllStringIndex(blanked, -1)
	if len(ends) == 0 {
		return page + links.String()
	}
	at := ends[len(ends)-1][0]
	return page[:at] + links.String() + page[at:]
}

// relativeImports points relative imports in a copied .js/.mjs module at the
// built files: an import of Counter.tsx must load Counter.js. It returns the
// files the module imports, relative to the output, such as the style.css.js
// that an import of a style sheet loads.
func relativeImports(appDir, file, code string) ([]byte, []string, error) {
	dir := path.Dir(file)
	var mu sync.Mutex
	changed := false
	var imported []string
	result := api.Build(api.BuildOptions{
		Stdin:         &api.StdinOptions{Contents: code, ResolveDir: filepath.Dir(filepath.Join(appDir, filepath.FromSlash(file))), Sourcefile: path.Base(file), Loader: api.LoaderJS},
		AbsWorkingDir: appDir,
		Bundle:        true, Write: false, TreeShaking: api.TreeShakingFalse,
		Platform: api.PlatformNeutral, Format: api.FormatESModule, Charset: api.CharsetUTF8,
		LogLevel: api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "relative-imports", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint {
					return api.OnResolveResult{}, nil
				}
				specifier := args.Path
				if strings.HasPrefix(specifier, "./") || strings.HasPrefix(specifier, "../") {
					ext := path.Ext(specifier)
					switch {
					case ext == "":
						return api.OnResolveResult{}, fmt.Errorf("imports %q, which is not a file of the app", specifier)
					case importmap.Compiled(ext):
						specifier = strings.TrimSuffix(specifier, ext) + ".js"
						mu.Lock()
						changed = true
						mu.Unlock()
					}
					mu.Lock()
					imported = append(imported, path.Join(dir, specifier))
					mu.Unlock()
				}
				return api.OnResolveResult{Path: specifier, External: true}, nil
			})
		}}},
	})
	if len(result.Errors) > 0 {
		return nil, nil, errors.New(result.Errors[0].Text)
	}
	slices.Sort(imported)
	if !changed {
		return []byte(code), imported, nil
	}
	return result.OutputFiles[0].Contents, imported, nil
}
