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
	"slices"
	"strings"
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
}

// Host is the page that runs the plugins.
type Host struct {
	plugins []plugin
	b       *browser.Browser
	page    *browser.Page
	srv     *http.Server
	gateSrv *http.Server
	gate    *gate
	// transform is the page's transform function, by its remote object ID.
	transform string
	served    chan error // of srv and gateSrv, once each has ended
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
// starts the browser and opens the page, which imports the plugins. Close
// ends it all.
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
		for _, p := range packages {
			imports[p.Name+"/"] = npmPrefix + p.Name + "@" + p.Version + "/"
		}
		scopes[prefix] = imports
		mux.Handle(prefix, http.StripPrefix(prefix, http.FileServerFS(os.DirFS(dir))))
		if len(packages) > 0 {
			mux.Handle(npmPrefix, http.StripPrefix(npmPrefix, npm.Files(os.DirFS(pkgDir), packages)))
		}
		urls = append(urls, prefix+"plugin.js")
	}
	importMap, err := json.Marshal(map[string]any{"scopes": scopes})
	if err != nil {
		return nil, err
	}
	page := `<!doctype html><meta charset="utf-8"><title>udone plugins</title><script type="importmap">` + string(importMap) + `</script>`
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page)) // not actionable: the page sees its own failure
	})
	mux.HandleFunc("/host.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(hostJS) // not actionable, as above
	})

	h := &Host{served: make(chan error, 2)}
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

	bo := o.Browser
	// WebRTC only by a proxy, which is the gate's: no UDP of its own.
	bo.Args = append(slices.Clone(bo.Args), "--force-webrtc-ip-handling-policy=disable_non_proxied_udp")
	if h.b, err = browser.Launch(ctx, bo); err != nil {
		return nil, err
	}
	origin := "http://" + ln.Addr().String()
	if h.page, err = h.b.OpenProxied(ctx, origin+"/", noRTC, gateLn.Addr().String(), nil); err != nil {
		return nil, err
	}
	if err := h.waitLoaded(ctx); err != nil {
		return nil, err
	}
	urlsJSON, err := json.Marshal(urls)
	if err != nil {
		return nil, err
	}
	if err := h.page.Eval(ctx, fmt.Sprintf(`import("/host.js").then((h) => h.load(%s))`, urlsJSON), &h.plugins); err != nil {
		return nil, fmt.Errorf("load the plugins: %w", err)
	}
	var fn struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := h.page.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "__udoneHost.transform"}, &fn); err != nil {
		return nil, err
	}
	h.transform = fn.Result.ObjectID
	for i, p := range h.plugins {
		if p.Filter == nil {
			continue
		}
		if h.plugins[i].filter, err = goRegexp(p.Filter.Source, p.Filter.Flags); err != nil {
			return nil, fmt.Errorf("plugin %s: its filter: %w", p.Name, err)
		}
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

// waitLoaded waits for the page to have loaded its document.
func (h *Host) waitLoaded(ctx context.Context) error {
	for range 500 {
		var ready bool
		if err := h.page.Eval(ctx, `document.readyState === "complete" && location.pathname === "/"`, &ready); err == nil && ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return errors.New("the plugin page did not load")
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

// Transformed is what Transform gives.
type Transformed struct {
	Code    string
	Changed bool          // whether some plugin transformed the file
	InPage  time.Duration // what the hooks took in the page, the protocol aside
}

// Transform runs, for command ("dev" or "build"), the transform hook of each
// plugin that takes the file id on code, in order, each on what the one before
// gave.
func (h *Host) Transform(ctx context.Context, command, id, code string) (Transformed, error) {
	t := Transformed{Code: code}
	for i, p := range h.plugins {
		if !p.takes(id) {
			continue
		}
		var out *struct {
			Code string  `json:"code"`
			MS   float64 `json:"ms"`
		}
		if err := h.call(ctx, &out, i, command, t.Code, id); err != nil {
			return Transformed{}, fmt.Errorf("plugin %s: %w", p.Name, err)
		}
		if out != nil {
			t.Code, t.Changed = out.Code, true
			t.InPage += time.Duration(out.MS * float64(time.Millisecond))
		}
	}
	return t, nil
}

// call calls the page's transform with args, by value, and decodes what it
// gives into result. The arguments go as values of the protocol, not in an
// expression, so that the page does not parse the code as a string literal.
func (h *Host) call(ctx context.Context, result any, args ...any) error {
	values := make([]map[string]any, len(args))
	for i, a := range args {
		values[i] = map[string]any{"value": a}
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := h.page.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId": h.transform, "functionDeclaration": "function (...args) { return this(...args); }",
		"arguments": values, "awaitPromise": true, "returnByValue": true,
	}, &out)
	if err != nil {
		return err
	}
	if out.Exception != nil {
		if d := out.Exception.Exception.Description; d != "" {
			return errors.New(d)
		}
		return errors.New(out.Exception.Text)
	}
	if len(out.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(out.Result.Value, result)
}

// Refused are the hosts the page tried to reach and the gate refused.
func (h *Host) Refused() []string { return h.gate.refused() }

// Close closes the page and the browser and stops serving.
func (h *Host) Close() error {
	var err error
	if h.page != nil {
		err = errors.Join(err, h.page.Close())
	}
	if h.b != nil {
		err = errors.Join(err, h.b.Stop())
	}
	for _, srv := range []*http.Server{h.srv, h.gateSrv} {
		if srv == nil {
			continue
		}
		err = errors.Join(err, srv.Close())
		if e := <-h.served; !errors.Is(e, http.ErrServerClosed) {
			err = errors.Join(err, e)
		}
	}
	return err
}
