package testrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/testapi"
)

// ModuleOptions say which module udone run runs, and how.
type ModuleOptions struct {
	// Dev is the app, as udone dev serves it; its Tests are set by Module.
	Dev  dev.Options
	File string // the module, relative to the app, slash-separated
	// Browser is the browser to run it in, as for Options.
	Browser browser.Options
	// Net is what the module may reach beyond udone's server: every host
	// with All, else the hosts, as example.com or example.com:8080.
	Net Net
	Out io.Writer // for the default export and console.log
	Log io.Writer // for console.error and console.warn, and udone's notes
}

// Net is what of the network a module may reach.
type Net struct {
	All   bool
	Hosts []string
}

// allows reports whether n lets a request go to u.
func (n Net) allows(u *url.URL) bool {
	return n.All || slices.Contains(n.Hosts, u.Host) || slices.Contains(n.Hosts, u.Hostname())
}

// ErrThrew is what Module returns when the module threw, once it has said so.
var ErrThrew = errors.New("the module threw")

// Module serves the app, runs o.File in a page of a headless browser,
// streaming what it logs, and once it has ended prints its default export
// to o.Out and writes the files it exports, only inside the app.
func Module(ctx context.Context, o ModuleOptions) (err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	origin := "http://" + ln.Addr().String()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &moduleRun{o: o, origin: origin, ended: make(chan struct{})}
	ready := make(chan struct{})
	served := make(chan error, 1)
	serveOptions := o.Dev
	serveOptions.Tests = &dev.Tests{
		Files: []string{o.File}, Run: true, Policy: connectSources(o.Net), Report: func(_ string, e testapi.Event) { r.hear(e) },
		Ready: func() { close(ready) },
	}
	go func() { served <- dev.Serve(ctx, ln, serveOptions) }()
	defer func() {
		cancel()
		if e := <-served; !errors.Is(e, context.Canceled) {
			err = errors.Join(err, e)
		}
	}()

	b, err := browser.Launch(ctx, o.Browser)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, b.Stop()) }()
	select {
	case <-ready:
	case err := <-served:
		served <- err // for the deferred wait
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
	// Blank first, so that Fetch is enabled before the module's first
	// request; no request pauses before, so p is set by then.
	var p *browser.Page
	p, err = b.Open(ctx, "about:blank", "", func(method string, params json.RawMessage) {
		if method == "Fetch.requestPaused" {
			go r.decide(ctx, p, params)
		}
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.Close()) }()
	if !o.Net.All {
		// Every request pauses, so that the module reaches no other host.
		// WebSockets do not: udone's Content-Security-Policy holds them.
		if err := p.Call(ctx, "Fetch.enable", map[string]any{"patterns": []map[string]string{{"urlPattern": "*"}}}, nil); err != nil {
			return err
		}
	}
	var navigated struct {
		ErrorText string `json:"errorText"`
	}
	page := origin + dev.PagePath + "?" + url.Values{"file": {o.File}}.Encode()
	if err := p.Call(ctx, "Page.navigate", map[string]any{"url": page}, &navigated); err != nil {
		return err
	}
	if navigated.ErrorText != "" {
		return fmt.Errorf("%w: %s", browser.ErrNotLoaded, navigated.ErrorText)
	}
	select {
	case <-r.ended:
	case <-ctx.Done():
		return ctx.Err()
	}
	return r.finish(o.Dev.AppDir)
}

// moduleRun is what the page of one module has said.
type moduleRun struct {
	o      ModuleOptions
	origin string
	ended  chan struct{} // closed on done or closed

	mu      sync.Mutex
	failed  bool
	done    bool
	result  *string
	files   []moduleFile
	blocked map[string]bool // the hosts udone has said it blocked
	writeTo error           // the first write to o.Out or o.Log that failed
}

type moduleFile struct{ path, contents string }

// hear takes an event of the page, as the page sends them, one at a time.
func (r *moduleRun) hear(e testapi.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done && e.Type != "closed" {
		return
	}
	switch e.Type {
	case "console":
		w := r.o.Out
		if e.Level == "error" || e.Level == "warn" {
			w = r.o.Log
		}
		r.write(w, clean(e.Text, r.origin)+"\n")
	case "fail", "uncaught", "load":
		r.failed = true
		r.write(r.o.Log, errorText(*e.Error, r.origin)+"\n")
	case "file":
		r.files = append(r.files, moduleFile{e.Name, e.Text})
	case "result":
		r.result = &e.Text
	case "blocked":
		r.block(e.Text)
	case "done", "closed":
		if !r.done && e.Type == "closed" {
			r.failed = true
			r.write(r.o.Log, "the page closed before the module ended\n")
		}
		if !r.done {
			r.done = true
			close(r.ended)
		}
	}
}

func (r *moduleRun) write(w io.Writer, s string) {
	if _, err := io.WriteString(w, s); err != nil && r.writeTo == nil {
		r.writeTo = err
	}
}

// decide lets the paused request go on if it is to udone's server or a
// host r.o.Net allows, and fails it otherwise.
func (r *moduleRun) decide(ctx context.Context, p *browser.Page, params json.RawMessage) {
	var e struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL string `json:"url"`
		} `json:"request"`
	}
	if json.Unmarshal(params, &e) != nil {
		return
	}
	u, err := url.Parse(e.Request.URL)
	if err == nil && ("http://"+u.Host == r.origin || r.o.Net.allows(u)) {
		_ = p.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": e.RequestID}, nil) // not actionable: the page has gone
		return
	}
	r.mu.Lock()
	r.block(e.Request.URL)
	r.mu.Unlock()
	_ = p.Call(ctx, "Fetch.failRequest", map[string]any{"requestId": e.RequestID, "errorReason": "BlockedByClient"}, nil) // not actionable: the page has gone
}

// block says that a request to address, a URL, was blocked, once a host.
// r.mu is held.
func (r *moduleRun) block(address string) {
	host := address
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		host = u.Host
	}
	if r.blocked == nil {
		r.blocked = map[string]bool{}
	}
	if !r.blocked[host] {
		r.blocked[host] = true
		r.write(r.o.Log, fmt.Sprintf("udone run: blocked a request to %s: the module reaches only the app; -allow-net=%s lets it reach that host, -allow-net every host\n", host, host))
	}
}

// connectSources is the Content-Security-Policy that keeps the WebSockets
// of a module, which Fetch.requestPaused does not hear of, to udone's server
// and the hosts n allows; "" with every host allowed. Requests over HTTP it
// leaves to Fetch.requestPaused, which says what it blocked.
func connectSources(n Net) string {
	if n.All {
		return ""
	}
	csp := "connect-src 'self' http: https:"
	for _, host := range n.Hosts {
		csp += " ws://" + host + " wss://" + host
	}
	return csp
}

// finish prints the default export and writes the files of a module that
// ended without throwing, once it has checked every path is in appDir.
func (r *moduleRun) finish(appDir string) (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed {
		return errors.Join(r.writeTo, ErrThrew)
	}
	if r.result != nil {
		r.write(r.o.Out, strings.TrimSuffix(*r.result, "\n")+"\n")
	}
	if r.writeTo != nil || len(r.files) == 0 {
		return r.writeTo
	}
	for _, f := range r.files {
		if !filepath.IsLocal(filepath.FromSlash(f.path)) {
			return fmt.Errorf("files: %q is not a path inside the app, relative to it", f.path)
		}
	}
	root, err := os.OpenRoot(appDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	var list strings.Builder
	count := fmt.Sprintf("%d files", len(r.files))
	if len(r.files) == 1 {
		count = "1 file"
	}
	fmt.Fprintf(&list, "udone run: writing %s in %s:\n", count, appDir)
	for _, f := range r.files {
		fmt.Fprintf(&list, "  %s\n", f.path)
	}
	if _, err := io.WriteString(r.o.Log, list.String()); err != nil {
		return err
	}
	for _, f := range r.files {
		name := filepath.FromSlash(f.path)
		if dir := filepath.Dir(name); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := root.WriteFile(name, []byte(f.contents), 0o644); err != nil {
			return err
		}
	}
	return nil
}
