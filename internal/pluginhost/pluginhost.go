// Package pluginhost runs plugins written by others in chrome-headless-shell,
// the browser udone already drives, and never in a JavaScript runtime of its
// own. It is an experiment, for the revision of ADR 0006 (#14, #376), which
// only UDONE_PLUGIN_HOST turns on.
//
// The host is one page, opened once and kept through dev or build. A plugin
// is a directory with plugin.js, an ES module whose default export makes a
// plugin shaped as Rollup's (see host.js), and a package.json whose
// dependencies udone fetches, verified, as it fetches an app's: the page
// imports them by their names through an import map. The page reaches
// nothing but the host's own server, through the gate.
package pluginhost

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/npm"
)

//go:embed host.js
var hostJS []byte

// Options say what Start starts.
type Options struct {
	Browser  browser.Options
	Plugins  []string    // the plugins' directories
	Client   *npm.Client // fetches their dependencies
	CacheDir string
	// Pages is how many pages run the plugins, each with instances of its
	// own, so that as many files transform at once. 0: defaultPages().
	Pages int
	// Timeout is how long a transform may take before its page is given up
	// for a new one. 0: defaultTimeout.
	Timeout time.Duration
	// Workers gives the plugins real workers: a script a package starts as
	// one is served bundled (see workers). Without, the page's Worker runs
	// nothing: it answers what napi-rs loaders wait for as they start, and
	// fails the transform if it is asked to do work (see host.js).
	Workers bool
}

// defaultTimeout is the timeout of Options that say 0.
const defaultTimeout = 30 * time.Second

// defaultPages is the pages of Options that say 0: one for every two of the
// machine's threads, up to 4. On a 12-thread laptop more pages ran no
// faster, each hook slowing down as they shared the CPU, and each page
// holds about 100 MB with Solid's compiler.
func defaultPages() int { return min(4, max(1, runtime.NumCPU()/2)) }

// Host is the pages that run the plugins, in a browser of their own.
type Host struct {
	plugins []plugin // as the first page reported them
	urls    []string // of the plugins' modules, which each page imports
	workers bool     // Options.Workers
	origin  string   // of the host's server
	proxy   string   // the gate's address
	launch  browser.Options
	timeout time.Duration
	srv     *http.Server
	gateSrv *http.Server
	gate    *gate
	served  chan error // of srv and gateSrv, once each has ended

	idle    chan *page // the pages no transform has, all of them when none runs
	ctx     context.Context
	cancel  context.CancelFunc // ends ctx, at Close
	opening sync.WaitGroup     // the pages Start left opening

	closeOnce sync.Once
	closeErr  error

	mu     sync.Mutex
	b      *browser.Browser // nil once it could not be started again
	closed bool
}

// plugin is one plugin as the page reported it.
type plugin struct {
	Name      string `json:"name"`
	Transform bool   `json:"transform"`
	Filter    *struct {
		Source string `json:"source"`
		Flags  string `json:"flags"`
	} `json:"filter"`
	filter *regexp.Regexp // nil: every file
}

// takes reports whether p transforms the file id.
func (p plugin) takes(id string) bool {
	return p.Transform && (p.filter == nil || p.filter.MatchString(id))
}

// Start fetches the plugins' dependencies, serves them with the plugins,
// starts the browser and opens the first page, which imports the plugins,
// and leaves the others opening. Close ends it all.
func Start(ctx context.Context, o Options) (_ *Host, err error) {
	mux := http.NewServeMux()
	var scopes = map[string]map[string]string{}
	var urls []string
	for i, dir := range o.Plugins {
		prefix := fmt.Sprintf("/plugin/%d/", i)
		npmPrefix := fmt.Sprintf("/npm/%d/", i)
		packages, pkgDir, err := dependencies(ctx, o.Client, o.CacheDir, dir)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", dir, err)
		}
		imports := map[string]string{}
		if len(packages) > 0 {
			entry, err := entries(pkgDir, packages)
			if err != nil {
				return nil, fmt.Errorf("plugin %s: its packages' entries: %w", dir, err)
			}
			for _, p := range packages {
				at := npmPrefix + p.Name + "@" + p.Version + "/"
				imports[p.Name+"/"] = at
				if file, ok := entry[p.Name]; ok {
					imports[p.Name] = at + strings.TrimPrefix(file, p.Name+"/")
				}
			}
		}
		// The packages' own modules import each other by name too.
		scopes[prefix], scopes[npmPrefix] = imports, imports
		mux.Handle(prefix, http.StripPrefix(prefix, http.FileServerFS(os.DirFS(dir))))
		if len(packages) > 0 {
			var files http.Handler = npm.Files(os.DirFS(pkgDir), packages)
			if o.Workers {
				files = &workers{ctx: context.WithoutCancel(ctx), pkgDir: pkgDir, packages: packages, next: files, bundles: map[string]string{}}
			}
			mux.Handle(npmPrefix, http.StripPrefix(npmPrefix, files))
		}
		urls = append(urls, prefix+"plugin.js")
	}
	importMap, err := json.Marshal(map[string]any{"scopes": scopes})
	if err != nil {
		return nil, err
	}
	html := `<!doctype html><meta charset="utf-8"><title>udone plugins</title><script type="importmap">` + string(importMap) + `</script>`
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html)) // not actionable: the page sees its own failure
	})
	mux.HandleFunc("/host.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(hostJS) // not actionable, as above
	})

	pages := cmp.Or(o.Pages, defaultPages())
	h := &Host{urls: urls, workers: o.Workers, timeout: cmp.Or(o.Timeout, defaultTimeout), served: make(chan error, 2), idle: make(chan *page, pages)}
	h.ctx, h.cancel = context.WithCancel(context.WithoutCancel(ctx))
	defer func() {
		if err != nil {
			err = errors.Join(err, h.Close())
		}
	}()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	h.srv = &http.Server{Handler: isolated(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() { h.served <- h.srv.Serve(ln) }()
	gateLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	h.gate = newGate(ln.Addr().String())
	h.gateSrv = &http.Server{Handler: h.gate, ReadHeaderTimeout: 10 * time.Second}
	go func() { h.served <- h.gateSrv.Serve(gateLn) }()
	h.origin, h.proxy = "http://"+ln.Addr().String(), gateLn.Addr().String()

	h.launch = o.Browser
	// WebRTC only by a proxy, which is the gate's: no UDP of its own.
	h.launch.Args = append(slices.Clone(h.launch.Args), "--force-webrtc-ip-handling-policy=disable_non_proxied_udp")
	if h.b, err = browser.Launch(ctx, h.launch); err != nil {
		return nil, err
	}
	first, err := h.open(ctx, h.b)
	if err != nil {
		return nil, err
	}
	h.plugins = first.plugins
	for i, p := range h.plugins {
		if p.Filter == nil {
			continue
		}
		if h.plugins[i].filter, err = goRegexp(p.Filter.Source, p.Filter.Flags); err != nil {
			return nil, fmt.Errorf("plugin %s: its filter: %w", p.Name, err)
		}
	}
	h.idle <- first
	for range pages - 1 {
		h.opening.Go(func() {
			p := &page{}
			p.err = h.renew(h.ctx, p) // tried again when a transform takes it
			h.idle <- p
		})
	}
	return h, nil
}

// noRTC takes WebRTC and WebTransport out of the page, as udone run did: the
// flag above keeps WebRTC to the proxy only in a browser udone starts.
const noRTC = `for (const name of ["RTCPeerConnection", "webkitRTCPeerConnection", "WebTransport"]) delete globalThis[name];`

// isolated serves the page isolated from other origins, so that it may
// share memory, as the compiler that Solid publishes asks for.
func isolated(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		switch path.Ext(r.URL.Path) {
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case ".wasm":
			w.Header().Set("Content-Type", "application/wasm")
		}
		h.ServeHTTP(w, r)
	})
}

// dependencies resolves the dependencies of the plugin in dir, with its
// js.lock, which it writes when it changes, and fetches them into cacheDir.
func dependencies(ctx context.Context, client *npm.Client, cacheDir, dir string) ([]npm.Package, string, error) {
	content, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	var manifest struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(content, &manifest); err != nil {
		return nil, "", fmt.Errorf("package.json: %w", err)
	}
	if len(manifest.Dependencies) == 0 {
		return nil, "", nil
	}
	var reqs []string
	for name, version := range manifest.Dependencies {
		reqs = append(reqs, name+"@"+version)
	}
	slices.Sort(reqs)
	lockFile := filepath.Join(dir, "js.lock")
	lock, err := os.ReadFile(lockFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	packages, written, err := client.Resolve(ctx, reqs, lock, false)
	if err != nil {
		return nil, "", err
	}
	if string(written) != string(lock) {
		if err := os.WriteFile(lockFile, written, 0o644); err != nil {
			return nil, "", err
		}
	}
	pkgDir := filepath.Join(cacheDir, "plugin-trees", importmap.LockID(written))
	if err := client.Fetch(ctx, cacheDir, pkgDir, packages); err != nil {
		return nil, "", err
	}
	return packages, pkgDir, nil
}

// goRegexp is the RegExp of source and flags as a Go regexp: RE2 lacks
// lookaround and backreferences, which a filter then cannot have.
func goRegexp(source, flags string) (*regexp.Regexp, error) {
	prefix := ""
	if strings.Contains(flags, "i") {
		prefix += "(?i)"
	}
	if strings.Contains(flags, "s") {
		prefix += "(?s)"
	}
	return regexp.Compile(prefix + source)
}

// Takes reports whether some plugin transforms the file id.
func (h *Host) Takes(id string) bool {
	return slices.ContainsFunc(h.plugins, func(p plugin) bool { return p.takes(id) })
}

// Names are the plugins' names, in order.
func (h *Host) Names() []string {
	var names []string
	for _, p := range h.plugins {
		names = append(names, p.Name)
	}
	return names
}

// Refused are the hosts the page tried to reach and the gate refused.
func (h *Host) Refused() []string { return h.gate.refused() }
