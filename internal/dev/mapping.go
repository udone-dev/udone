package dev

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/tailwind"
)

// mapping keeps js.importmap.json covering what the app imports while dev runs.
// It never changes js.lock: only locked versions can appear in it.
type mapping struct {
	c          compiler
	production compiler // only for making the record
	fetcher    fetcher
	appDir     string
	cacheDir   string // empty: no cache
	pkgDir     string // empty: no cache
	lockID     string
	packages   []npm.Package
	declared   npm.Manifest
	tailwind   *tailwind.Pin
	log        *slog.Logger
	// walks keeps the walk at the start of dev, which the page waits for. A
	// walk after an edit is neither kept nor taken from it.
	walks walkCache
	// warned is whether the app was told that it has no runtime plugin: once,
	// not at every edit. With refreshMu held.
	warned bool

	mu        sync.Mutex
	refreshMu sync.Mutex
	made      importmap.Record
	// esm is what of made runs as ES modules, made on first use; nil
	// until then and after made changes.
	esm *esm
	// nonce makes the URLs of the modules of esm differ from those of
	// another run of dev, which may have made them differently.
	nonce string
	// generation counts the changes of made, for the same.
	generation int
	// local is whether dev serves the package files from pkgDir, below
	// /@udone/npm/, rather than the page getting them from the CDN.
	local bool
	// walked is what the last walk of the app saw, so that an edit that
	// imports nothing new need not walk it again. It is nil before the first
	// walk and after one that failed, when only a walk can tell.
	walked *walked
	// keeping writes the start's walk, for keep to call once dev is ready.
	keeping func() error
}

// walked is what a walk of the app saw.
type walked struct {
	entries   []string
	files     map[string]bool     // the files of the app it read, relative to it
	importers map[string][]string // by file, the files that import it, kept up by edits
}

// imports records that the file named name now imports files, so that an
// edit of one of them checks name too. It leaves the slices it had as they
// are, which the walk kept for the next start may share.
func (w *walked) imports(name string, files []string) {
	for to, from := range w.importers {
		if slices.Contains(from, name) && !slices.Contains(files, to) {
			w.importers[to] = slices.DeleteFunc(slices.Clone(from), func(f string) bool { return f == name })
		}
	}
	for _, to := range files {
		if from := w.importers[to]; to != name && !slices.Contains(from, name) {
			w.importers[to] = append(slices.Clip(from), name)
		}
	}
}

func (m *mapping) path() string { return filepath.Join(m.appDir, "js.importmap.json") }

// load reads the record. A missing or outdated one, or one made before the
// production map existed, is left empty, so that the next refresh makes it
// again.
func (m *mapping) load() error {
	made, err := importmap.Read(m.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if made.Lock == m.lockID && slices.Equal(made.Plugins, m.declared.Udone.Plugins) && made.Production.Imports != nil {
		m.made = made
	}
	return nil
}

// size counts the specifiers and the hashed files of the record.
func (m *mapping) size() (imports, hashed int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.made.Imports), len(m.made.Integrity)
}

// head is what the page gets in place of <!-- importmap -->. It also warns in
// the browser console of what slows the page, since that is where one is
// looking when it is slow.
func (m *mapping) head(prefix, udone string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	head, err := m.made.Head(func(file string) string { return prefix + file }, func(path string) string { return udone + path })
	if err != nil {
		return "", err
	}
	for _, slow := range m.made.Slow {
		message, err := json.Marshal("udone: slow import: " + slow.String()) // escapes <, so it stays inside the script
		if err != nil {
			return "", err
		}
		head += "<script>console.warn(" + string(message) + ")</script>"
	}
	return head, nil
}

func (m *mapping) loader(prefix string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := m.esmLocked()
	if err != nil {
		return "", err
	}
	urls := make(map[string]string, len(e.modules))
	for file := range e.modules {
		urls[file] = e.url(file)
	}
	return m.made.Loader(prefix, "development", urls)
}

func (m *mapping) wrapper(specifier string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := m.esmLocked()
	if err != nil {
		return "", false, err
	}
	code, ok := m.made.ModuleWrapper(specifier, e.modules, e.url)
	return code, ok, nil
}

// esm is the CommonJS files of a record that dev serves as ES modules of
// their own, below dir.
type esm struct {
	modules map[string]bool
	dir     string            // the path below udone's own files, ending in /
	codes   map[string]string // the modules made so far
}

// url is the URL of a package file for a module of e: the module of a
// CommonJS file of modules, or the file itself.
func (e *esm) url(file string) string {
	if e.modules[file] {
		return "/@udone/" + e.dir + file
	}
	return "/@udone/npm/" + file
}

// esmLocked is m.esm, made if need be, with m.mu held. Without the packages
// on disk to serve, when the page gets them from the CDN, nothing runs as a
// module.
func (m *mapping) esmLocked() (*esm, error) {
	if m.esm != nil {
		return m.esm, nil
	}
	e := &esm{dir: fmt.Sprintf("esm/%s-%d/", m.nonce, m.generation), modules: map[string]bool{}, codes: map[string]string{}}
	if m.local {
		var err error
		if e.modules, err = m.made.Modules(m.read); err != nil {
			return nil, err
		}
	}
	m.esm = e
	return e, nil
}

// read is the package file in pkgDir.
func (m *mapping) read(file string) ([]byte, error) {
	treePath, err := importmap.TreePath(file)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(m.pkgDir, filepath.FromSlash(treePath)))
}

// source is the package file as published, checked against the record.
func (m *mapping) source(file string) ([]byte, error) {
	code, err := m.read(file)
	if err != nil {
		return nil, err
	}
	if importmap.Integrity(code) != m.made.Integrity[file] {
		return nil, fmt.Errorf("%s in the cache does not match js.importmap.json; delete %s and restart dev", file, m.pkgDir)
	}
	return code, nil
}

// module is what dev serves at rel, a path below udone's own files in the
// directory of the modules: the module of a CommonJS file, made if need be,
// or else the package file at that path, to redirect to, such as the
// source map a module's comment names. Both are empty for any other path.
func (m *mapping) module(rel string) (code, file string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := m.esmLocked()
	if err != nil {
		return "", "", err
	}
	file, ok := strings.CutPrefix(rel, e.dir)
	if !ok || !m.local {
		return "", "", nil
	}
	if !e.modules[file] {
		return "", file, nil
	}
	if code, ok := e.codes[file]; ok {
		return code, file, nil
	}
	source, err := m.source(file)
	if err != nil {
		return "", "", err
	}
	if code, err = m.made.Module(file, source, "development", e.url); err != nil {
		return "", "", err
	}
	e.codes[file] = code
	return code, file, nil
}

func (m *mapping) style(specifier string) (file, integrity string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.made.Style(specifier)
}

// sheet points the @imports of packages' sheets in css, the style sheet name
// of app, plain or a compiled CSS module, at url of their files, as importmap.Map.Sheet does.
// When url is the CDN's, such a package sheet loads from the CDN without
// integrity, as a CSS @import has no way to carry it; build hosts the sheet
// and checks it.
func (m *mapping) sheet(app fs.FS, name string, css []byte, url func(file string) string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.made.Sheet(app, name, css, url)
}

// sheetEdited is refresh after an edit of the style sheet name of app, when
// it is a plain sheet or a CSS module that @imports a package's sheet the
// record lacks.
func (m *mapping) sheetEdited(ctx context.Context, app fs.FS, name string) (updated bool, err error) {
	if !importmap.PointedSheet(app, name) {
		return false, nil
	}
	css, err := fs.ReadFile(app, name)
	if err != nil {
		return false, nil // gone, as an editor's file is while saving
	}
	if _, err := m.sheet(app, name, css, func(file string) string { return file }); err == nil {
		return false, nil
	}
	return m.refresh(ctx)
}

func (m *mapping) barrel(specifier string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.made.BarrelModule(specifier)
}

// refresh remakes the record when the app imports something it does not cover,
// such as a name a barrel's wrapper does not export, and reports whether it did. Without a cache the packages are unpacked into a
// temporary directory that is removed again.
func (m *mapping) refresh(ctx context.Context) (updated bool, err error) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	return m.walk(ctx)
}

// edited is refresh after an edit of the app file named name, whose module,
// compiled, is code. It walks the app only if the edit can have changed
// what the record must cover; else it checks the names the module and the
// modules next to it import of each other, as the walk would.
func (m *mapping) edited(ctx context.Context, name, code string) (updated bool, err error) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	made, w := m.made, m.walked
	m.mu.Unlock()
	module := covers(m.appDir, &made, w, name, code)
	if module == nil {
		return m.walk(ctx)
	}
	w.imports(name, module.Files) // only edited and walk, under refreshMu, use importers
	return false, importmap.CheckEdit(ctx, m.c, compat.NewResolver(m.appDir), name, code, w.importers[name])
}

// covers gives the module of the file named name, read, if the record still
// covers the app after an edit of it, without a walk: the last walk read the file and
// succeeded, and the module imports no package, name of a barrel or file of
// the app that the record and that walk do not have. What the edit removed
// changes nothing then, unless it ends the use of a slow barrel as a whole
// (Mended), which only a walk can tell.
func covers(appDir string, made *importmap.Record, w *walked, name, code string) *importmap.Module {
	if w == nil || !w.files[name] || slices.ContainsFunc(made.Slow, func(s importmap.Slow) bool { return s.App != "" }) {
		return nil
	}
	entries, err := importmap.Entries(appDir)
	if err != nil || !slices.Equal(entries, w.entries) {
		return nil
	}
	module, err := importmap.ReadModule(compat.NewResolver(appDir), name, code)
	if err != nil || !made.Covers(module) {
		return nil
	}
	for _, file := range module.Files {
		if !w.files[file] {
			return nil
		}
	}
	locals, err := localpkg.Read(appDir)
	if err != nil || !present(appDir, locals, w.files) {
		return nil
	}
	return module
}

// present reports whether the files, named as compat.Name names them, are
// all still there, since the walk would fail at an import of one that is
// gone.
func present(appDir string, locals []localpkg.Package, files map[string]bool) bool {
	listed := map[string]map[string]bool{} // the names in each directory
	for file := range files {
		dir, base := filepath.Split(compat.File(appDir, locals, file))
		names, ok := listed[dir]
		if !ok {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return false
			}
			names = make(map[string]bool, len(entries))
			for _, e := range entries {
				names[e.Name()] = true
			}
			listed[dir] = names
		}
		if !names[base] {
			return false
		}
	}
	return true
}

// walk is refresh with refreshMu held (without holding mu across I/O).
func (m *mapping) walk(ctx context.Context) (updated bool, err error) {
	m.mu.Lock()
	m.walked = nil
	cur := m.made
	m.mu.Unlock()

	entries, err := importmap.Entries(m.appDir)
	if err != nil {
		return false, err
	}
	walks := m.walks
	m.walks = walkCache{}
	loading := time.Now()
	app, keep := walks.load(m.appDir, m.lockID, entries)
	if app != nil {
		m.log.Debug("walk taken from the last start", "took", time.Since(loading).Round(time.Microsecond))
	} else if app, err = importmap.WalkApp(ctx, m.c, compat.NewResolver(m.appDir), entries); err != nil {
		return false, err
	}
	defer func() {
		if err == nil {
			m.mu.Lock()
			m.walked = &walked{entries: entries, files: app.Files, importers: maps.Clone(app.Importers)}
			m.mu.Unlock()
			// Whether or not the record was made again: the next start checks
			// the walk against the record it finds.
			if keep != nil && walks.holds(m.appDir, app) {
				keep.App = app
				m.keeping = func() error { return walks.save(keep) }
			}
		}
	}()
	if w := importmap.RuntimeWarning(m.declared.Udone.Plugins, app.Imports); w != "" && !m.warned {
		m.warned = true
		m.log.Warn(w)
	}
	var missing []string
	for specifier := range app.Imports {
		if _, ok := cur.Imports[specifier]; !ok {
			if _, ok := m.declared.DeclaredPackage(specifier); !ok && !importmap.Provided(m.declared.Udone.Plugins, specifier) {
				locals, err := localpkg.Read(m.appDir)
				if err != nil {
					return false, err
				}
				return false, fmt.Errorf("%s, but %s is not in package.json; run udone tidy and start dev again", app.ImportOf(m.appDir, locals, specifier), importmap.PackageName(specifier))
			}
			missing = append(missing, specifier)
		}
	}
	missing = append(missing, cur.Stale(app)...)
	missing = append(missing, cur.Mended(app)...)
	if len(missing) == 0 {
		return false, nil
	}

	start := time.Now()
	cacheDir, pkgDir := m.cacheDir, m.pkgDir
	if cacheDir == "" {
		temp, err := os.MkdirTemp("", "udone-*")
		if err != nil {
			return false, err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(temp)) }()
		cacheDir, pkgDir = temp, filepath.Join(temp, "tree")
	}
	if err := m.fetcher.Fetch(ctx, cacheDir, pkgDir, m.packages); err != nil {
		return false, err
	}
	made, err := importmap.Make(ctx, m.c, m.production, m.appDir, pkgDir, m.packages, m.declared.JSR(), m.declared.Udone.Plugins)
	if err != nil {
		return false, err
	}
	made.Lock, made.Tailwind = m.lockID, m.tailwind
	if _, err := importmap.Write(m.path(), made); err != nil {
		return false, err
	}
	m.mu.Lock()
	m.made = *made
	m.esm = nil
	m.generation++
	m.mu.Unlock()
	m.log.Info("import map updated", "for", strings.Join(missing, ", "), "took", time.Since(start).Round(time.Millisecond))
	m.warnMade(made)
	return true, nil
}

// keep writes the walk at the start of dev for the next start, if it may be
// kept. It is not called while the start's refresh runs.
func (m *mapping) keep() {
	if m.keeping == nil {
		return
	}
	start := time.Now()
	if err := m.keeping(); err != nil {
		m.log.Debug("walk not kept", "err", err)
	} else {
		m.log.Debug("walk kept for the next start", "took", time.Since(start).Round(time.Microsecond))
	}
}

// warn logs what in the record makes the page slow.
func (m *mapping) warn() {
	m.mu.Lock()
	made := m.made
	m.mu.Unlock()
	m.warnMade(&made)
}

func (m *mapping) warnMade(made *importmap.Record) {
	for _, slow := range made.Slow {
		m.log.Warn("slow import: " + slow.String())
	}
}
