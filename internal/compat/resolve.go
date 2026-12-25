package compat

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/localpkg"
)

// probe marks a resolution that Resolver asked esbuild for, so that the
// OnResolve handlers it passes through leave it to esbuild.
type probe struct{}

// Probing reports whether args are of a resolution that Resolver asked
// esbuild for.
func Probing(args api.OnResolveArgs) bool {
	_, ok := args.PluginData.(probe)
	return ok
}

// extensionOrder is the order in which an import without its extension
// finds a file, as esbuild's and TypeScript's "bundler" resolution have it:
// ./App finds App.tsx before App.ts.
var extensionOrder = []string{".tsx", ".ts", ".jsx", ".js", ".css", ".json"}

// rewrittenExts are what an import of the file a module builds to finds,
// when that file is not there: ./utils.js finds utils.ts, as TypeScript
// has it.
var rewrittenExts = map[string][]string{
	".js":  {".ts", ".tsx"},
	".jsx": {".ts", ".tsx"},
	".mjs": {".mts"},
	".cjs": {".cts"},
}

// Resolver finds the file of the app, or of one of its local packages, an
// import of the app's modules means: one relative to the module, or one
// Paths maps, such as from the app's root (/src/...), from src (@/...), or
// by a local package's name, as TypeScript's "bundler" resolution does: the
// file as named, then with each of the extensions, then the .ts that a .js
// stands for, then a folder's index file. It reports false for a package of
// npm, a URL, and what resolves to nothing, or to a file outside the app and
// its local packages, or in node_modules. A local package reaches only its
// own files, and other local packages by their names: any other file it
// imports resolves to nothing.
//
// The name of a file must match its listing exactly, case included, as a
// browser asks a host that tells cases apart.
//
// A link is the file it links to, which must be in the app (or the local
// package), and so is a file below a linked folder: Resolver returns where
// it really is, below the app's directory, as esbuild does.
//
// Resolver lists each folder once, and reads the kind of each entry from
// the listing, without asking the file system about each one. A Resolver
// is for one build: what it knows of the disk is not seen to change.
//
// What it does not resolve itself it leaves to esbuild: imports from style
// sheets, "imports" of package.json (#name), a package's own name through
// its "exports", and a folder with a package.json, which may name its main
// file.
type Resolver struct {
	appDir    string
	paths     map[string][]string // Paths
	locals    []localpkg.Package
	localsErr error             // from reading locals: Rewrite's to report
	roots     map[string]string // the real path of the app's folder, and of each local package's, by its path
	// readDir is os.ReadDir.
	readDir func(string) ([]fs.DirEntry, error)

	mu     sync.Mutex
	dirs   map[string]*listing
	reals  map[string]string   // the real path of a folder, by its path
	selves map[string]selfName // by folder
	asked  map[esbuildKey]resolved
}

// listing is what a folder holds: the kind of each entry, by its name.
type listing struct {
	once    sync.Once
	entries map[string]fs.FileMode // nil when it cannot be listed
}

// esbuildKey is what esbuild's answer depends on: the import, and the
// conditions of the build that asked, as one Resolver serves builds with
// another, such as a walk's and dev's map with "development".
type esbuildKey struct {
	path, dir, namespace, conditions string
	kind                             api.ResolveKind
}

type resolved struct {
	file string
	ok   bool
}

// NewResolver makes a Resolver for the app at appDir, which it names as
// Real does.
func NewResolver(appDir string) *Resolver {
	appDir = Real(filepath.Clean(appDir))
	locals, err := localpkg.Read(appDir) // none: Paths has none to resolve to
	roots := map[string]string{appDir: appDir}
	for _, p := range locals {
		roots[p.Dir] = p.Dir
	}
	for dir := range roots {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			roots[dir] = real
		}
	}
	return &Resolver{
		appDir: appDir, paths: Paths(appDir), locals: locals, localsErr: err, roots: roots, readDir: os.ReadDir,
		dirs: map[string]*listing{}, reals: map[string]string{}, selves: map[string]selfName{}, asked: map[esbuildKey]resolved{},
	}
}

// AppDir is the directory of the app r resolves the imports of.
func (r *Resolver) AppDir() string {
	return r.appDir
}

// For is the function a plugin of the esbuild build b resolves the app's
// imports with. b resolves what Resolver leaves to esbuild.
func (r *Resolver) For(b api.PluginBuild) func(api.OnResolveArgs) (string, bool) {
	return func(args api.OnResolveArgs) (string, bool) {
		file, ok, _ := r.resolve(&b, args)
		return file, ok
	}
}

// resolve resolves args, through b where esbuild must. With no b, known is
// false where esbuild must, unless it has been asked the same before.
func (r *Resolver) resolve(b *api.PluginBuild, args api.OnResolveArgs) (file string, ok, known bool) {
	p := args.Path
	switch args.Kind {
	case api.ResolveCSSImportRule, api.ResolveCSSURLToken, api.ResolveCSSComposesFrom:
		return r.esbuild(b, args)
	}
	if args.ResolveDir == "" {
		return r.esbuild(b, args)
	}
	if p == "." || p == ".." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		return r.load(b, args, filepath.Join(args.ResolveDir, filepath.FromSlash(p)))
	}
	if targets, ok := match(r.paths, p); ok {
		for _, target := range targets {
			file, ok, known := r.load(b, args, target)
			if ok || !known {
				return file, ok, known
			}
		}
		if strings.HasPrefix(p, "/") {
			return "", false, true
		}
	}
	if strings.HasPrefix(p, "#") || bare(p) && (r.selfReferencing(args.ResolveDir, p) || r.localName(p)) {
		return r.esbuild(b, args)
	}
	return "", false, true // a package, or a URL
}

// localName reports whether p, a bare specifier, starts with the name of a
// local package: one that names no path the package exports, which esbuild
// may still find, as through a link in node_modules.
func (r *Resolver) localName(p string) bool {
	return slices.ContainsFunc(r.locals, func(l localpkg.Package) bool {
		return p == l.Name || strings.HasPrefix(p, l.Name+"/")
	})
}

// match is where p leads through paths, as tsconfig.json's paths: the
// targets of the pattern p is, if one without * is; or else of the pattern
// with * whose part before the * is the longest that p starts with, and
// whose part after it p ends with.
func match(paths map[string][]string, p string) ([]string, bool) {
	best, matched, longest := "", "", -1
	for pattern := range paths {
		prefix, suffix, wild := strings.Cut(pattern, "*")
		if !wild {
			if p == pattern {
				best, matched = pattern, ""
				break
			}
			continue
		}
		if len(prefix) > longest && len(p) >= len(prefix)+len(suffix) && strings.HasPrefix(p, prefix) && strings.HasSuffix(p, suffix) {
			best, matched, longest = pattern, p[len(prefix):len(p)-len(suffix)], len(prefix)
		}
	}
	targets, ok := paths[best]
	if !ok {
		return nil, false
	}
	found := make([]string, len(targets))
	for i, target := range targets {
		found[i] = filepath.Clean(filepath.FromSlash(strings.Replace(target, "*", matched, 1)))
	}
	return found, true
}

// load finds the file or folder base names, for the import of args.
func (r *Resolver) load(b *api.PluginBuild, args api.OnResolveArgs, base string) (file string, ok, known bool) {
	// An import that ends in a folder's name and a slash means the folder,
	// though a file of the same name is there.
	p := args.Path
	folder := p == "." || p == ".." || strings.HasSuffix(p, "/") || strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..")
	if !folder {
		if file, ok := r.loadFile(base); ok {
			file, ok = r.own(args, file)
			return file, ok, true
		}
	}
	entries := r.list(base)
	if entries == nil {
		return "", false, true
	}
	if mode, ok := entries["package.json"]; ok && mode.IsRegular() {
		return r.esbuild(b, args)
	}
	for _, ext := range extensionOrder {
		if r.isFile(base, "index"+ext) {
			file, ok = r.own(args, filepath.Join(base, "index"+ext))
			return file, ok, true
		}
	}
	return "", false, true
}

// loadFile finds the file base names, as written, with an extension, or as
// the .ts a .js stands for.
func (r *Resolver) loadFile(base string) (string, bool) {
	dir, name := filepath.Dir(base), filepath.Base(base)
	if r.isFile(dir, name) {
		return base, true
	}
	for _, ext := range extensionOrder {
		if r.isFile(dir, name+ext) {
			return base + ext, true
		}
	}
	ext := filepath.Ext(name)
	for _, to := range rewrittenExts[ext] {
		if rewritten := strings.TrimSuffix(name, ext) + to; r.isFile(dir, rewritten) {
			return filepath.Join(dir, rewritten), true
		}
	}
	return "", false
}

// list is what dir holds, listed once; nil when it cannot be listed, as
// when it is not a folder.
func (r *Resolver) list(dir string) map[string]fs.FileMode {
	r.mu.Lock()
	l, ok := r.dirs[dir]
	if !ok {
		l = &listing{}
		r.dirs[dir] = l
	}
	r.mu.Unlock()
	l.once.Do(func() {
		entries, err := r.readDir(dir)
		if err != nil {
			return
		}
		l.entries = make(map[string]fs.FileMode, len(entries))
		for _, e := range entries {
			l.entries[e.Name()] = e.Type()
		}
	})
	return l.entries
}

// isFile reports whether name in dir is a file, or links to one.
func (r *Resolver) isFile(dir, name string) bool {
	mode, ok := r.list(dir)[name]
	switch {
	case !ok || mode.IsDir():
		return false
	case mode.IsRegular():
		return true
	}
	info, err := os.Stat(filepath.Join(dir, name)) // a link, or what Windows does not say
	return err == nil && info.Mode().IsRegular()
}

// CaseMismatch is the error of an import of args, relative, by @/, or by a
// #name of package.json's "imports", that r found no file for, but that names one in another
// case, as ./app does App.tsx, or nil. Windows and macOS find such a file,
// and Linux, where a host builds, does not; r finds it nowhere, so that the
// app does not build on one only.
func (r *Resolver) CaseMismatch(args api.OnResolveArgs) error {
	p := args.Path
	var bases []string
	tries := append([]string{""}, extensionOrder...)
	switch _, _, fromLocal := localpkg.Holding(r.locals, args.ResolveDir); {
	case args.ResolveDir == "":
	case p == "." || p == ".." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../"):
		bases = []string{filepath.Join(args.ResolveDir, filepath.FromSlash(p))}
	case strings.HasPrefix(p, "@/") && !fromLocal:
		bases, _ = match(r.paths, p)
	case strings.HasPrefix(p, "#"):
		bases, _ = match(r.self(args.ResolveDir).imports, p)
		tries = tries[:1] // "imports" guesses no extension
	}
	for _, base := range bases {
		dir, name := filepath.Dir(base), filepath.Base(base)
		entries := r.list(dir)
		if slices.ContainsFunc(tries, func(ext string) bool { _, ok := entries[name+ext]; return ok }) {
			return nil // the case matches: it is missed for another reason
		}
		for entry := range entries {
			for _, ext := range tries {
				if strings.EqualFold(entry, name+ext) {
					return fmt.Errorf("imports %q, but the file is %s: write it in the same case", p, entry)
				}
			}
		}
	}
	return nil
}

// own is file, where it really is, if the import of args may load it: see
// reachable and within.
func (r *Resolver) own(args api.OnResolveArgs, file string) (string, bool) {
	if !reachable(r.locals, args, file) {
		return "", false
	}
	root := r.appDir
	if p, _, ok := localpkg.Holding(r.locals, file); ok {
		root = p.Dir
	}
	return r.within(root, file)
}

// reachable reports whether the import of args may load file: an import
// of the app may load any file of the app, and a local package's by that
// package's name; one of a local package only its own files, and another
// local package's by that package's name.
func reachable(packages []localpkg.Package, args api.OnResolveArgs, file string) bool {
	from, _, ok := localpkg.Holding(packages, args.ResolveDir)
	if !ok {
		_, _, toLocal := localpkg.Holding(packages, file)
		return !toLocal || bare(args.Path)
	}
	to, _, ok := localpkg.Holding(packages, file)
	return ok && (to.Name == from.Name || bare(args.Path))
}

// within is file, where it really is, if that is below root, the app's
// folder or a local package's, not in node_modules, and file's path does
// not leave root either.
func (r *Resolver) within(root, file string) (string, bool) {
	rel, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(rel) || inNodeModules(rel) {
		return "", false
	}
	dir, name := filepath.Dir(file), filepath.Base(file)
	var realFile string
	if mode, ok := r.list(dir)[name]; ok && mode.IsRegular() {
		realDir, err := r.realDir(dir)
		if err != nil {
			return "", false
		}
		realFile = filepath.Join(realDir, name)
	} else if realFile, err = filepath.EvalSymlinks(file); err != nil {
		return "", false
	}
	realRel, err := filepath.Rel(r.roots[root], realFile)
	if err != nil || !filepath.IsLocal(realRel) || inNodeModules(realRel) {
		return "", false
	}
	return filepath.Join(root, realRel), true
}

// realDir is where dir really is. A folder of the app, or of a local
// package, that its parent's listing has as a folder, not a link, is where
// its parent really is, so that only links cost the file system a look.
func (r *Resolver) realDir(dir string) (string, error) {
	if real, ok := r.roots[dir]; ok {
		return real, nil
	}
	r.mu.Lock()
	real, ok := r.reals[dir]
	r.mu.Unlock()
	if ok {
		return real, nil
	}
	parent, name := filepath.Dir(dir), filepath.Base(dir)
	var err error
	if r.rooted(parent) && r.list(parent)[name].IsDir() {
		real, err = r.realDir(parent)
		real = filepath.Join(real, name)
	} else {
		real, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	r.reals[dir] = real
	r.mu.Unlock()
	return real, nil
}

// rooted reports whether dir is the app's folder or a local package's, or
// below one.
func (r *Resolver) rooted(dir string) bool {
	for root := range r.roots {
		if rel, err := filepath.Rel(root, dir); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return true
		}
	}
	return false
}

// selfReferencing reports whether specifier, a bare one, starts with the
// name of the package.json nearest dir, up to the app, and that has
// "exports", through which its own name maps to its files.
func (r *Resolver) selfReferencing(dir, specifier string) bool {
	self := r.self(dir)
	if self.unread {
		return true // esbuild says what is wrong with it
	}
	return self.name != "" && (specifier == self.name || strings.HasPrefix(specifier, self.name+"/"))
}

// self is, once for each folder, what the package.json nearest dir says of
// its own names.
func (r *Resolver) self(dir string) selfName {
	r.mu.Lock()
	self, ok := r.selves[dir]
	r.mu.Unlock()
	if ok {
		return self
	}
	if mode, ok := r.list(dir)["package.json"]; ok && !mode.IsDir() {
		var manifest struct {
			Name    string          `json:"name"`
			Exports json.RawMessage `json:"exports"`
			Imports any             `json:"imports"`
		}
		content, err := os.ReadFile(filepath.Join(dir, "package.json"))
		switch {
		case err != nil || json.Unmarshal(content, &manifest) != nil:
			self.unread = true
		case manifest.Exports != nil:
			self.name = manifest.Name
		}
		if imports, ok := manifest.Imports.(map[string]any); ok {
			self.imports = make(map[string][]string, len(imports))
			for name, target := range imports {
				self.imports[name] = targetFiles(dir, target)
			}
		}
	} else if parent := filepath.Dir(dir); dir != r.appDir && parent != dir {
		self = r.self(parent)
	}
	r.mu.Lock()
	r.selves[dir] = self
	r.mu.Unlock()
	return self
}

// selfName is what Resolver.self finds.
type selfName struct {
	name   string // "" when the package.json has no "exports", or there is none
	unread bool   // it does not parse
	// imports are the files, on disk, that each name of its "imports" may
	// lead to, whatever the conditions.
	imports map[string][]string
}

// targetFiles are the files target, a value of "imports" of the package.json
// in dir, names: a path, or paths by condition or in order.
func targetFiles(dir string, target any) []string {
	var files []string
	switch target := target.(type) {
	case string:
		if strings.HasPrefix(target, "./") {
			files = append(files, filepath.Join(dir, filepath.FromSlash(target)))
		}
	case []any:
		for _, t := range target {
			files = append(files, targetFiles(dir, t)...)
		}
	case map[string]any:
		for _, condition := range slices.Sorted(maps.Keys(target)) {
			files = append(files, targetFiles(dir, target[condition])...)
		}
	}
	return files
}

// esbuild resolves args through b, once for each specifier, folder and kind
// of import: each resolution esbuild does for a plugin starts with nothing
// cached, and lists every folder from the importer's up. With no b, known
// is false unless esbuild has been asked before.
func (r *Resolver) esbuild(b *api.PluginBuild, args api.OnResolveArgs) (file string, ok, known bool) {
	k := esbuildKey{path: args.Path, dir: args.ResolveDir, namespace: args.Namespace, kind: args.Kind}
	if b != nil && b.InitialOptions != nil {
		k.conditions = strings.Join(b.InitialOptions.Conditions, "\x00")
	}
	r.mu.Lock()
	f, asked := r.asked[k]
	r.mu.Unlock()
	if asked {
		return f.file, f.ok, true
	}
	if b == nil {
		return "", false, false
	}
	found := b.Resolve(args.Path, api.ResolveOptions{
		Kind: args.Kind, Importer: args.Importer, Namespace: args.Namespace, ResolveDir: args.ResolveDir, PluginData: probe{},
	})
	if len(found.Errors) == 0 && !found.External {
		// Windows and macOS find a #name in another case too, as they would a
		// relative import: see CaseMismatch.
		_, sameCase := r.list(filepath.Dir(found.Path))[filepath.Base(found.Path)]
		if sameCase || !strings.HasPrefix(args.Path, "#") {
			f.file, f.ok = r.own(args, found.Path)
		}
	}
	r.mu.Lock()
	r.asked[k] = f
	r.mu.Unlock()
	return f.file, f.ok, true
}

func inNodeModules(rel string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), "node_modules")
}
