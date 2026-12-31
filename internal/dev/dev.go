// Package dev is the development server: every module unbundled, packages
// through an import map, and HMR over a WebSocket.
package dev

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/hot"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/reach"
	"github.com/foalk-inc/udone/internal/site"
	"github.com/foalk-inc/udone/internal/tailwind"
	"github.com/foalk-inc/udone/internal/viteenv"
	"github.com/foalk-inc/udone/internal/viteglob"
	"golang.org/x/sync/errgroup"
)

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

type fetcher interface {
	Fetch(ctx context.Context, cacheDir, pkgDir string, packages []npm.Package) error
}

// Options describe the app that Serve serves.
type Options struct {
	Compiler compiler // for development
	// Production compiles for production, only to find what a production
	// build imports for js.importmap.json.
	Production compiler
	// Styles runs Tailwind on the style sheets that import it, with the
	// executable Tailwind pins. Both are nil without the tailwind plugin.
	Styles   styleWatcher
	Tailwind *tailwind.Pin
	Fetcher  fetcher
	AppDir   string
	// Site is the site served where a request's host names none the app has,
	// as localhost does, and alone: "" for all, and there the app's first.
	Site     string
	CacheDir string // empty: no cache, packages load from CDN
	PkgDir   string // the unpacked packages of the lock; empty without a cache
	LockID   string
	Packages []npm.Package // as locked
	Declared npm.Manifest
	CDN      string
	Log      *slog.Logger
	// Check checks the app. Serve calls it in the background when it starts
	// and after a source changes, and prints what it found to Out when it
	// changes. Nil checks nothing.
	Check func(ctx context.Context) (Checked, error)
	Out   io.Writer // for what Check finds, and the errors of the pages
	// WalkCache is the file that keeps the walk of the app at the start of
	// dev, so that the next start need not walk it when the app has not
	// changed; empty keeps none. WalkKey names what else the walk depends on,
	// udone and the compiler: a walk kept with another key is not taken.
	WalkCache, WalkKey string
	// Tests, when not nil, make this the server of udone test.
	Tests *Tests
	// Sources, when not nil, finds the app's sources in what is served, for
	// the errors its caller hears from the pages itself.
	Sources *Sources
}

// Checked is what Options.Check found in the app.
type Checked struct {
	Errors   []string // the type errors, one a line, as udone check prints them
	Browsers string   // the browsers that run the app, as "Runs in Chrome 111, Safari 16.4"; empty: unknown
}

type server struct {
	c       compiler
	mapper  mapper             // c's, or nil if it has no source maps
	sheets  *sheets            // nil without the tailwind plugin
	dir     string             // the app on disk
	site    string             // where a request's host names none
	locals  []localpkg.Package // its local packages
	app     fs.FS              // the same app, with its local packages, as appFS has them
	plugins []string           // as package.json turns them on
	imports *mapping
	workers *importmap.WorkerBundler
	fetch   func(context.Context) error // unpacks the packages, once; nil without a cache
	prefix  string                      // where the package files are, as the import map has them
	clients *hub
	tests   *Tests        // nil but for udone test
	refresh bool          // the react-refresh plugin is on
	checks  chan struct{} // asks for Check; one waiting request stands for any number
	log     *slog.Logger
	// cssClasses holds, by name, the classes each CSS module last gave
	// the page.
	cssClasses sync.Map
	// named holds, by each module served, the files it names relative to
	// itself and the patterns of files it names (reach.Module), as served
	// last.
	named sync.Map
	// scripts holds, by its URL's path and query, each module served last
	// at it, as a script, for Sources.
	scripts sync.Map
	globs   sync.Map // module name to the patterns of its import.meta.glob calls
	// warnedLinks holds each link of index.html to a file the page will not
	// have (reach.MissingLinks) that dev has warned of, by what it said.
	warnedLinks sync.Map

	// files resolves the imports of the modules served, until a change
	// under src/ or to index.html drops it; see resolver.
	files atomic.Pointer[compat.Resolver]

	envMu     sync.Mutex
	envCached viteenv.Env
	envStamps [4]envStamp
	envReady  bool
	// envWatched is set while file notifications report the app's own
	// directory, and envChanges counts those that may have changed a .env
	// file. The files are looked at again only when envChanges has moved
	// since envSeen, the count when they were last looked at with
	// envWatched set; otherwise at every module.
	envWatched atomic.Bool
	envChanges atomic.Uint64
	envSeen    uint64
	envSeenOK  bool // envSeen counts: the files were looked at while watched
}

type envStamp struct {
	exists bool
	mod    time.Time
	size   int64
}

// Serve serves the app on ln until ctx is done.
func Serve(ctx context.Context, ln net.Listener, o Options) (err error) {
	serving := false
	defer func() {
		if !serving {
			_ = ln.Close()
		}
	}()
	proxy, err := newProxy(o.Declared.Udone.Proxy, os.Getenv, o.Log) // before the import map, so a typo fails at once
	if err != nil {
		return err
	}
	for _, r := range proxy {
		o.Log.Info("proxy", "prefix", r.prefix, "to", r.origin)
	}
	c := o.Compiler
	if o.Tests != nil {
		c = newCompileOnce(ctx, withoutRefresh(c))
	}
	imports := &mapping{
		c: c, production: o.Production, fetcher: o.Fetcher, appDir: o.AppDir, cacheDir: o.CacheDir, pkgDir: o.PkgDir,
		lockID: o.LockID, packages: o.Packages, declared: o.Declared, tailwind: o.Tailwind, log: o.Log,
		walks: walkCache{path: o.WalkCache, key: o.WalkKey, cacheDir: o.CacheDir},
		nonce: rand.Text()[:8],
	}
	if o.Tests != nil {
		if err := imports.forTests(ctx, o.Tests); err != nil {
			return err
		}
	} else {
		if err := imports.load(); err != nil {
			return err
		}
		if updated, err := imports.refresh(ctx); err != nil {
			return err
		} else if !updated {
			imports.warn() // refresh warns about a record it makes
		}
	}
	prefix, local := o.CDN, false
	if o.PkgDir != "" {
		if _, err := os.Stat(o.PkgDir); err == nil {
			prefix, local = "/@udone/npm/", true
		}
	}
	imports.local = local
	specifiers, hashed := imports.size()
	o.Log.Info("import map", "imports", specifiers, "hashed", hashed, "from", prefix)

	appRoot, err := os.OpenRoot(o.AppDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, appRoot.Close()) }()
	// Read once: a change to package.json needs a restart.
	locals, err := localpkg.Read(o.AppDir)
	if err != nil {
		return err
	}
	files := appFS{app: appRoot.FS(), locals: map[string]fs.FS{}}
	for _, p := range locals {
		root, openErr := os.OpenRoot(p.Dir)
		if openErr != nil {
			return fmt.Errorf("local package %s: %w", p.Name, openErr)
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		files.locals[p.Name] = root.FS()
	}
	s := &server{
		c: c, dir: o.AppDir, site: o.Site, locals: locals, app: files, imports: imports, prefix: prefix,
		plugins: o.Declared.Udone.Plugins,
		clients: &hub{log: o.Log, out: o.Out, conns: map[*websocket.Conn]bool{}}, log: o.Log,
		refresh: slices.Contains(o.Declared.Udone.Plugins, importmap.ReactRefreshPlugin),
		checks:  make(chan struct{}, 1),
		tests:   o.Tests,
	}
	s.mapper, _ = o.Compiler.(mapper)
	if o.Sources != nil {
		o.Sources.server.Store(s)
	}
	s.clients.source = s.stack
	s.workers = &importmap.WorkerBundler{
		Compiler: withoutRefresh(o.Compiler), AppDir: o.AppDir, Packages: o.Packages, JSR: o.Declared.JSR(), Plugins: o.Declared.Udone.Plugins, Module: s.workerModule,
	}
	if o.PkgDir != "" {
		s.workers.PkgDir = o.PkgDir
		// The page may load its packages from the CDN; a worker's bundle
		// takes them from disk.
		s.fetch = func(ctx context.Context) error { return o.Fetcher.Fetch(ctx, o.CacheDir, o.PkgDir, o.Packages) }
	}
	names, err := site.Names(files)
	if err != nil {
		return err
	}
	if s.site == "" && len(names) > 0 {
		s.site = names[0] // the apex, or the first of an app that has none
	}
	mux := http.NewServeMux()
	mux.Handle("GET /@udone/ws", s.clients)
	mux.HandleFunc("GET /@udone/client", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(clientJS) // not actionable: the page has gone
	})
	if local {
		pkgRoot, err := os.OpenRoot(o.PkgDir)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, pkgRoot.Close()) }()
		mux.Handle("GET /@udone/npm/", http.StripPrefix("/@udone/npm/", javascript(npm.Files(pkgRoot.FS(), o.Packages))))
	}
	mux.HandleFunc("GET /@udone/"+importmap.LoaderPath, func(w http.ResponseWriter, _ *http.Request) {
		code, err := imports.loader(prefix)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		module(w, code)
	})
	mux.HandleFunc("GET /@udone/"+importmap.ProcessPath, func(w http.ResponseWriter, _ *http.Request) {
		module(w, importmap.ProcessShim("development")) // a classic script, but served alike
	})
	mux.HandleFunc("GET /@udone/barrel/", func(w http.ResponseWriter, r *http.Request) {
		specifier := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/@udone/barrel/"), ".js")
		code, ok := imports.barrel(specifier)
		if !ok {
			http.NotFound(w, r)
			return
		}
		module(w, code)
	})
	mux.HandleFunc("GET /@udone/css/", func(w http.ResponseWriter, r *http.Request) {
		specifier := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/@udone/css/"), ".js")
		file, integrity, ok := imports.style(specifier)
		if !ok {
			http.NotFound(w, r)
			return
		}
		module(w, compat.StyleModule(prefix+file, integrity))
	})
	mux.HandleFunc("GET /@udone/cjs/", func(w http.ResponseWriter, r *http.Request) {
		specifier := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/@udone/cjs/"), ".js")
		code, ok, err := imports.wrapper(specifier)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		module(w, code)
	})
	mux.HandleFunc("GET /@udone/esm/", func(w http.ResponseWriter, r *http.Request) {
		code, file, err := imports.module(strings.TrimPrefix(r.URL.Path, "/@udone/"))
		switch {
		case err != nil:
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		case file == "":
			http.NotFound(w, r)
			return
		case code == "":
			http.Redirect(w, r, "/@udone/npm/"+file, http.StatusFound)
			return
		}
		// Its URL changes with each run of dev and each record, so the
		// browser can keep it, and the code it compiled from it, for good.
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = io.WriteString(w, code) // not actionable: the page has gone
	})
	page := s.page(prefix)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		app := reach.Site(s.app, s.siteOf(r))
		if rel := strings.TrimPrefix(path.Clean(r.URL.Path), "/"); staticFile(app, rel) && !reach.Hidden(rel) {
			if !s.referred(app, rel) {
				s.notServed(w, rel)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, app, rel)
			return
		}
		// A path with no extension is a route of the app, as static hosts such
		// as Cloudflare Pages treat it: the app reads location to show it.
		if path.Ext(r.URL.Path) != "" {
			http.NotFound(w, r)
			return
		}
		page(w, r)
	})
	mux.HandleFunc("GET /src/", s.source)
	mux.HandleFunc("GET "+workerPrefix, s.worker)
	mux.HandleFunc("GET /"+localpkg.Prefix, s.source)
	if o.Tests != nil {
		s.handleTests(mux, o.Tests, prefix)
	}

	s.logReady(ln.Addr(), names, o.Site != "" || o.Tests != nil)
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		imports.keep()
		return nil
	})
	if o.Styles != nil {
		s.sheets = &sheets{ctx: ctx, watcher: o.Styles, log: o.Log, running: map[string]*sheet{}, changed: func(name string) {
			s.log.Info("hmr: css", "id", "/"+name)
			s.clients.send(ctx, message{Type: "css", ID: "/" + name})
		}}
		defer s.sheets.wait()
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			o.Log.Debug("request", "method", r.Method, "path", r.URL.Path)
			if !localHost(r.Host) {
				// DNS rebinding: a site the user has open points its own name at
				// this server to read the app's source. The Origin check on the HMR
				// socket does not stop it, as Origin and Host then agree.
				http.Error(w, "udone dev answers only to localhost or an IP address, not "+r.Host, http.StatusForbidden)
				return
			}
			if o.Tests != nil && o.Tests.Bench {
				isolate(w)
			}
			if route, ok := proxy.match(r.URL.Path); ok {
				route.proxy.ServeHTTP(w, r)
				return
			}
			if o.Tests != nil && r.URL.Path != devToolsProbe {
				// A module that fails fails its test file with no more said
				// in the page than that it did not load.
				f := &failures{ResponseWriter: w, log: o.Log, path: r.URL.Path}
				defer f.abandoned(ctx, r, time.Now())
				w = f
			}
			mux.ServeHTTP(w, r)
		}),
		BaseContext:       func(net.Listener) context.Context { return ctx }, // ends HMR connections too
		ReadHeaderTimeout: 10 * time.Second,
	}
	if o.Tests == nil { // the tests run once, on the app as it is
		g.Go(func() error {
			s.watch(ctx)
			return nil
		})
	}
	if o.Check != nil {
		ask(s.checks)
		g.Go(func() error {
			s.check(ctx, o.Check, o.Out)
			return nil
		})
	}
	g.Go(func() error {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	})
	g.Go(func() error {
		serving = true
		if o.Tests != nil && o.Tests.Ready != nil {
			o.Tests.Ready() // the listener holds what comes meanwhile
		}
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	return g.Wait()
}

// ask asks the loop that waits on asked, check's, to go round again.
func ask(asked chan struct{}) {
	select {
	case asked <- struct{}{}:
	default: // already asked
	}
}

// maxTypeErrors is how many type errors dev prints; udone check prints all.
const maxTypeErrors = 10

// check checks the app whenever asked, until ctx is done, and prints what
// it found to out when it is not what it printed last: the type errors as a
// block, and the browsers that run the app as a line, so that the block and
// the line printed last are where the app stands. A failure to check is a
// warning, given once until it changes.
func (s *server) check(ctx context.Context, check func(context.Context) (Checked, error), out io.Writer) {
	var printed Checked
	var failed string
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.checks:
		}
		found, err := check(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if err.Error() != failed {
				s.log.Warn("type check", "err", err)
			}
			failed = err.Error()
			continue
		}
		failed = ""
		var b strings.Builder
		if !slices.Equal(found.Errors, printed.Errors) {
			b.WriteString(typeErrors(found.Errors))
		}
		if found.Browsers == "" {
			found.Browsers = printed.Browsers // unknown now: what was printed stands
		}
		if found.Browsers != printed.Browsers {
			b.WriteString(found.Browsers + "\n")
		}
		printed = found
		if b.Len() == 0 {
			continue
		}
		if _, err := io.WriteString(out, b.String()); err != nil {
			s.log.Debug("type check", "err", err) // not actionable: the terminal has gone
		}
	}
}

// typeErrors is the block dev prints for the app's type errors now.
func typeErrors(lines []string) string {
	if len(lines) == 0 {
		return "type errors now: none\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "type errors now: %d\n", len(lines))
	for _, line := range lines[:min(len(lines), maxTypeErrors)] {
		b.WriteString("  " + line + "\n")
	}
	if more := len(lines) - maxTypeErrors; more > 0 {
		fmt.Fprintf(&b, "  and %d more; udone check lists them all\n", more)
	}
	return b.String()
}

// localHost reports whether a request's Host names this machine in a way no
// other site can claim: localhost, a name under .localhost, or an IP address.
// A DNS name could be pointed here by whoever owns it.
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	_, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil
}

// staticFile reports whether rel, a clean slash path below the app, names a
// file that dev serves as it is: neither one compat.HiddenAppPath keeps out
// nor one inside such a directory, and named as its directory lists it. A
// name the file system also takes for another, such as ENV~1 for .env on
// Windows, or Package.json in another case, does not reach a hidden file.
func staticFile(app fs.FS, rel string) bool {
	if rel == "" || rel == "." {
		return false
	}
	dir := "."
	for part := range strings.SplitSeq(rel, "/") {
		name := path.Join(dir, part)
		if hidden(name) || !listed(app, dir, part) {
			return false
		}
		dir = name
	}
	info, err := fs.Stat(app, rel)
	return err == nil && !info.IsDir()
}

// hidden reports whether the path name of the app, or what is below it, is
// never served: what udone and the tools before it read, but for
// .well-known and the well-known files below it (reach.WellKnown).
func hidden(name string) bool {
	return compat.HiddenAppPath(name) && name != ".well-known" && !reach.WellKnown(name)
}

// listed reports whether the directory dir of app lists name, exactly.
func listed(app fs.FS, dir, name string) bool {
	entries, err := fs.ReadDir(app, dir) // sorted by name
	if err != nil {
		return false
	}
	_, found := slices.BinarySearchFunc(entries, name, func(e fs.DirEntry, name string) int { return strings.Compare(e.Name(), name) })
	return found
}

// siteOf is the name of the site r asks for by its host, as
// docs.localhost:5199 asks for docs, or s.site if the app has no such site.
func (s *server) siteOf(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	name := site.OfHost(host)
	if name == "" {
		return s.site
	}
	if info, err := fs.Stat(s.app, site.Page(name)); err != nil || info.IsDir() {
		return s.site
	}
	return name
}

// logReady says where the sites names of the app are: s.site at the address
// of the server, and, unless it is served alone, the others at their names
// below localhost.
func (s *server) logReady(addr net.Addr, names []string, alone bool) {
	s.log.Info("ready", "url", "http://"+addr.String()+"/")
	if alone {
		return
	}
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return
	}
	for _, name := range names {
		if name != s.site {
			s.log.Info("ready", "url", "http://"+name+".localhost:"+port+"/")
		}
	}
}

// page is the index.html of the site asked for with the import map and the HMR client, and with the
// react-refresh plugin the script that readies React Fast Refresh.
func (s *server) page(prefix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		app := reach.Site(s.app, s.siteOf(r))
		page, err := fs.ReadFile(app, "index.html")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.warnLinks(app, page)
		head, err := s.imports.head(prefix, "/@udone/")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !strings.Contains(string(page), "<!-- importmap -->") {
			http.Error(w, `index.html has no <!-- importmap --> marker; add <!-- importmap --> inside <head>, before any <script type="module">`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		tag := head
		if s.refresh {
			tag += "<script>" + hot.Refresh + "</script>"
		}
		tag += `<script type="module" src="/@udone/client"></script>`
		_, _ = io.WriteString(w, strings.Replace(string(page), "<!-- importmap -->", tag, 1)) // not actionable: the page has gone
	}
}

// warnLinks warns, once each, of the links by which page, app's index.html, loads
// a file that the page will not have (reach.MissingLinks): build stops for
// some of them, and warns of the others.
func (s *server) warnLinks(app fs.FS, page []byte) {
	for _, m := range reach.MissingLinks(app, page) {
		said := m.String()
		if m.Misplaced {
			said += "; build stops for this"
		}
		if _, warned := s.warnedLinks.LoadOrStore(said, true); !warned {
			s.log.Warn(said)
		}
	}
}

// source serves files below src, and those of the local packages,
// compiling TSX, TS and JSX.
func (s *server) source(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if path.Ext(name) == "" {
		http.Error(w, "import "+quote("/"+name)+" with its file name, extension included", http.StatusNotFound)
		return
	}
	if compat.IsTest(name) && !s.servesTest(name) {
		http.Error(w, quote("/"+name)+" is a test: tests are not part of the app", http.StatusNotFound)
		return
	}
	if isLocal(name) {
		// As build takes a local package: its modules, and the sheets an app
		// sheet @imports.
		imported := name
		if sheet, ok := strings.CutSuffix(name, ".js"); ok && path.Ext(sheet) == ".css" {
			imported = sheet
		}
		err := compat.LocalImport(imported, false)
		if imported == name && path.Ext(name) == ".css" && !compat.IsCSSModule(name) {
			err = nil
		}
		if err != nil {
			http.Error(w, quote("/"+name)+" is not served: it is "+err.Error(), http.StatusNotFound)
			return
		}
	}
	if sheet, ok := strings.CutSuffix(name, ".js"); ok && path.Ext(sheet) == ".css" {
		// A file of that name is served as it is.
		_, own := fs.Stat(s.app, name)
		if info, err := fs.Stat(s.app, sheet); err == nil && !info.IsDir() && errors.Is(own, fs.ErrNotExist) {
			code := compat.StyleModule("./"+path.Base(sheet), "")
			if compat.IsCSSModule(sheet) {
				_, classes, err := s.cssModule(sheet)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				code = compat.CSSModuleScript(classes, path.Base(sheet))
			}
			s.note(name, code)
			module(w, code)
			return
		}
	}
	plain := path.Ext(name) == ".js" || path.Ext(name) == ".mjs"
	if !importmap.Compiled(path.Ext(name)) && !plain && !isLocal(name) && !s.referred(reach.Site(s.app, s.siteOf(r)), name) {
		if _, err := fs.Stat(s.app, name); err == nil {
			s.notServed(w, name)
			return
		}
	}
	if compat.IsCSSModule(name) {
		css, _, err := s.cssModule(name)
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		pointed, err := s.imports.sheet(s.app, name, []byte(css), func(file string) string { return s.prefix + file })
		if err != nil {
			s.log.Error("style sheet", "err", err) // a page does not show why a style sheet failed
		}
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(pointed) // not actionable: the page has gone
		return
	}
	if path.Ext(name) == ".css" {
		if uses, err := tailwind.UsesFile(s.app, name); err == nil && uses {
			if isLocal(name) {
				http.Error(w, name+": a local package's style sheet that uses Tailwind is not supported", http.StatusInternalServerError)
				return
			}
			s.stylesheet(w, r, name)
			return
		}
		s.plainSheet(w, r, name)
		return
	}
	if !importmap.Compiled(path.Ext(name)) && !plain {
		http.ServeFileFS(w, r, s.app, name)
		return
	}
	source, err := fs.ReadFile(s.app, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	code, err := string(source), nil
	if !plain {
		code, err = s.c.Compile(r.Context(), path.Base(name), source)
	}
	if err == nil {
		code, err = s.module(name, code)
	}
	if r.Context().Err() != nil {
		return // the page gave up on it
	}
	if err != nil {
		s.log.Error("module", "file", name, "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.note(name, code)
	_, code, err = s.finish(name, code, r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.scripts.Store(scriptKey(name, r.URL.RawQuery), &script{sum: sha256.Sum256([]byte(code))})
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = io.WriteString(w, code) // not actionable: the page has gone
}

// finish is code, the module at name readied by module, as the page that asks
// for it with the query q gets it, and what that has before code's own, all
// on the first line.
func (s *server) finish(name, code string, q url.Values) (before, finished string, err error) {
	code = s.pointWorkers(name, code)
	if s.tests == nil { // a test is not hot
		finished = hot.WithContext("/@udone/client", "/"+name, code)
	} else if finished, err = wrapWorkerPrelude(code, q); err != nil {
		return "", "", err
	}
	return strings.TrimSuffix(finished, code), finished, nil
}

// globbed notes the patterns of the import.meta.glob calls of the module at
// name, which the watcher follows.
func (s *server) globbed(name string, patterns []string) {
	if len(patterns) == 0 {
		s.globs.Delete(name)
		return
	}
	s.globs.Store(name, patterns)
}

// globPatterns are the patterns of every module's import.meta.glob calls.
func (s *server) globPatterns() []string {
	var all []string
	s.globs.Range(func(_, v any) bool {
		all = append(all, v.([]string)...) // not actionable: globbed stores only []string
		return true
	})
	return all
}

// named is what a module names, as reach.Module finds it.
type named struct {
	files, patterns []string
}

// note notes what the module at name, served as code, names relative to
// itself, which referred then finds.
func (s *server) note(name, code string) {
	files, patterns := reach.Module(name, code)
	s.named.Store(name, named{files: files, patterns: patterns})
}

// referred reports whether the page refers to the app file at rel, so that
// build writes it, and dev serves it: index.html, a well-known file, what
// index.html or a module served names, and what those name in turn, as
// reach.Walk finds them, as build does. It reads them as they are, as a style
// sheet's @import of another, which build reads compiled. app is the app as
// the site asked for has it. What a module of another site names counts too,
// once that site has been opened, as the sites share the modules served.
func (s *server) referred(app fs.FS, rel string) bool {
	if rel == "index.html" || reach.WellKnown(rel) {
		return true
	}
	seeds := []string{"index.html"}
	var patterns []string
	s.named.Range(func(_, v any) bool {
		n := v.(named) // not actionable: note stores only named
		seeds, patterns = append(seeds, n.files...), append(patterns, n.patterns...)
		return true
	})
	for _, pattern := range patterns {
		files, err := reach.Glob(app, pattern)
		if err != nil {
			s.log.Warn("not served", "file", rel, "error", err)
			return false
		}
		seeds = append(seeds, files...)
	}
	found := false
	err := reach.Walk(app, seeds, func(file string, read bool) (reach.File, error) {
		if file == rel {
			found = true
		}
		if !read {
			return reach.File{}, nil
		}
		content, err := fs.ReadFile(app, file)
		if err != nil {
			return reach.File{}, nil // what the page names that is not there is the browser's to report
		}
		return reach.File{Content: content}, nil
	})
	if err != nil {
		s.log.Warn("not served", "file", rel, "error", err)
		return false
	}
	return found
}

// notServed answers for an app file that the page does not refer to: build
// leaves it out, so dev does not serve it either.
func (s *server) notServed(w http.ResponseWriter, rel string) {
	s.log.Warn("not served: the page does not refer to it, so build leaves it out", "file", rel)
	http.Error(w, rel+" is not served: nothing the page loaded refers to it, so build leaves it out. "+
		"Link it from index.html, import it, or name it with new URL("+quote("./"+path.Base(rel))+", import.meta.url) in the module that uses it. "+
		"A string URL is not followed: register a service worker with new URL(\"../sw.js\", import.meta.url) from src, not \"/sw.js\"", http.StatusNotFound)
}

// cssModule compiles the CSS module named name, as compat.CSSModule does, and
// notes the classes it gives, by which the next change to it tells whether
// the page must reload to have them.
func (s *server) cssModule(name string) (css, classes string, err error) {
	if uses, err := tailwind.UsesFile(s.app, name); err != nil {
		return "", "", err
	} else if uses {
		return "", "", fmt.Errorf("%s: a CSS module that uses Tailwind is not supported: use Tailwind in a plain style sheet, and keep CSS modules to plain CSS", name)
	}
	css, classes, err = compat.CSSModule(s.dir, name, false)
	if err == nil {
		s.cssClasses.Store(name, classes)
	}
	return css, classes, err
}

// module readies code, the compiled module of the app file named name, for
// the page: it gets import.meta.env, and its imports are rewritten as the
// plugins allow.
func (s *server) module(name, code string) (string, error) {
	env, err := s.env()
	if err == nil {
		code, err = env.Module(name, code)
	}
	if err == nil {
		var patterns []string
		code, patterns, err = viteglob.Module(s.app, name, code)
		s.globbed(name, patterns)
	}
	if err == nil {
		code, err = compat.Rewrite(s.resolver(), name, code, false)
	}
	return code, err
}

// resolver is what resolves the imports of the modules served: one for all
// requests, so that each folder is listed once, until a change drops it.
func (s *server) resolver() *compat.Resolver {
	if r := s.files.Load(); r != nil {
		return r
	}
	s.files.CompareAndSwap(nil, compat.NewResolver(s.dir))
	return s.files.Load()
}

// env is import.meta.env as the .env files have it now.
func (s *server) env() (viteenv.Env, error) {
	// Read before the files are looked at: a change after that moves it.
	watched, changes := s.envWatched.Load(), s.envChanges.Load()
	s.envMu.Lock()
	if s.envReady && watched && s.envSeenOK && s.envSeen == changes {
		defer s.envMu.Unlock()
		return s.envCached, nil
	}
	s.envMu.Unlock()
	var stamps [4]envStamp
	for i, name := range viteenv.Files("development") {
		if info, err := fs.Stat(s.app, name); err == nil && !info.IsDir() {
			stamps[i] = envStamp{exists: true, mod: info.ModTime(), size: info.Size()}
		}
	}
	s.envMu.Lock()
	defer s.envMu.Unlock()
	if !s.envReady || s.envStamps != stamps {
		env, err := viteenv.New(s.dir, "development", "/")
		if err != nil {
			return viteenv.Env{}, err
		}
		s.envCached = env.WithoutUnset()
		s.envStamps = stamps
		s.envReady = true
	}
	s.envSeen, s.envSeenOK = changes, watched
	return s.envCached, nil
}

// stylesheet serves what Tailwind makes of a style sheet, with the files that
// the packages' sheets it inlined name, such as fonts, where dev serves them.
func (s *server) stylesheet(w http.ResponseWriter, r *http.Request, name string) {
	var css []byte
	err := tailwind.NotEnabled(name)
	if s.sheets != nil {
		css, err = s.sheets.css(r.Context(), name)
	}
	if err == nil {
		css, err = tailwind.PackageURLs(css, func(file string) (string, error) { return s.prefix + file, nil })
	}
	if r.Context().Err() != nil {
		return // the page was left
	}
	if err != nil {
		s.log.Error("tailwind", "err", err) // a page does not show why a style sheet failed
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write(css) // not actionable: the page has gone
}

// plainSheet serves a style sheet the browser loads as it is written, but
// for its @imports of packages' sheets, which it points at their files.
func (s *server) plainSheet(w http.ResponseWriter, r *http.Request, name string) {
	css, err := fs.ReadFile(s.app, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	css, err = s.localImports(css)
	if err == nil {
		css, err = s.imports.sheet(s.app, name, css, func(file string) string { return s.prefix + file })
	}
	if err != nil {
		s.log.Error("style sheet", "err", err) // a page does not show why a style sheet failed
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write(css) // not actionable: the page has gone
}

// module answers with JavaScript that udone made.
func module(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, code) // not actionable: the page has gone
}

// javascript forces the module MIME type, which the OS registry may get wrong.
func javascript(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ext := path.Ext(r.URL.Path); ext == ".js" || ext == ".mjs" {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		next.ServeHTTP(w, r)
	})
}

// localImports points each @import in css of a local package's style sheet,
// by the package's name, at the sheet as dev serves it from the package.
func (s *server) localImports(css []byte) ([]byte, error) {
	var out []byte
	last := 0
	for _, at := range tailwind.ImportURLs(css) {
		specifier := string(css[at[0]:at[1]])
		if !importmap.LocalImport(s.app, specifier) {
			continue
		}
		file, ok, err := localpkg.Resolve(s.locals, specifier)
		if err == nil && !ok {
			err = errors.New("no local package has that name")
		}
		if err != nil {
			return css, fmt.Errorf("@import %q: %w", specifier, err)
		}
		name, _ := localpkg.Name(s.locals, file)
		out = append(append(out, css[last:at[0]]...), "/"+name...)
		last = at[1]
	}
	return append(out, css[last:]...), nil
}

// withoutRefresh is c compiling components without registering them for
// Fast Refresh, whose runtime only the app's pages have, not its tests or
// workers.
func withoutRefresh(c compiler) compiler {
	if r, ok := c.(jsx.Compiler); ok {
		r.Refresh = false
		return r
	}
	return c
}
