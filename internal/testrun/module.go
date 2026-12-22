package testrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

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
		Files: []string{o.File}, Run: true, Report: func(_ string, e testapi.Event) { r.hear(e) },
		Ready: func() { close(ready) },
	}
	if len(o.Dev.Declared.Udone.Proxy) > 0 && !o.Net.All {
		// Its routes would take the module to the hosts behind them.
		serveOptions.Declared.Udone.Proxy = nil
		r.write(o.Log, "udone run: udone.proxy of package.json is off: its routes reach other hosts; -allow-net, alone, turns it on\n")
	}
	go func() { served <- dev.Serve(ctx, ln, serveOptions) }()
	defer func() {
		cancel()
		if e := <-served; !errors.Is(e, context.Canceled) {
			err = errors.Join(err, e)
		}
	}()

	if !o.Net.All {
		// WebRTC only by a proxy, which is the gate's: no UDP of its own.
		o.Browser.Args = append(o.Browser.Args, "--force-webrtc-ip-handling-policy=disable_non_proxied_udp")
		if o.Browser.Endpoint != nil {
			r.write(o.Log, "udone run: the browser UDONE_BROWSER names takes no flags from udone: unless it was started with --force-webrtc-ip-handling-policy=disable_non_proxied_udp, WebRTC in a frame of another process may reach the network\n")
		}
	}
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
	page := origin + dev.PagePath + "?" + url.Values{"file": {o.File}}.Encode()
	if o.Net.All {
		p, err := b.Open(ctx, page, "", nil)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, p.Close()) }()
	} else {
		gateAddr, stopGate, err := r.serveGate(ctx, ln.Addr().String())
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, stopGate()) }()
		p, err := b.OpenProxied(ctx, page, noRTC, gateAddr, nil)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, p.Close()) }()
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

// noRTC takes WebRTC out of every document of the page and its frames in
// its process, for a browser that UDONE_BROWSER names, which udone cannot
// start with the policy that keeps WebRTC to the gate, and WebTransport,
// over QUIC, which the browser should not send by a proxy at all; the page
// may open no other (dev.Tests.Run).
const noRTC = `for (const name of ["RTCPeerConnection", "webkitRTCPeerConnection", "WebTransport"]) delete globalThis[name];`

// serveGate serves the gate that holds the module to own, udone's server,
// and the hosts r.o.Net allows, until stop is called; it returns where.
func (r *moduleRun) serveGate(ctx context.Context, own string) (addr string, stop func() error, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	g := newGate(ctx, own, r.o.Net, func(host string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.block(host)
	})
	srv := &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	return ln.Addr().String(), func() error {
		cancel()
		err := srv.Close()
		g.wg.Wait()
		if e := <-served; !errors.Is(e, http.ErrServerClosed) {
			err = errors.Join(err, e)
		}
		return err
	}, nil
}

// block says that a request to host was blocked, once a host. r.mu is
// held.
func (r *moduleRun) block(host string) {
	if r.blocked == nil {
		r.blocked = map[string]bool{}
	}
	if !r.blocked[host] {
		r.blocked[host] = true
		r.write(r.o.Log, fmt.Sprintf("udone run: blocked a request to %s: the module reaches only the app; -allow-net=%s lets it reach that host, -allow-net every host\n", host, host))
	}
}

// writableDirs are the directories of the app a module may write below:
// its sources and the files it serves as they are. Not the app's own
// configuration, nor what runs on the machine, as a Makefile or a hook in
// .git does.
var writableDirs = []string{"src", "public"}

// shortName matches a name such as GIT~1, which Windows may take for
// another, longer one.
var shortName = regexp.MustCompile(`~[0-9]`)

// writable fails unless name, slash-separated, is a file below one of
// writableDirs of the app in root, by a path no other names: no part is
// hidden, ends in a dot or a space, which Windows drops, holds a colon,
// which names a stream there, or looks like a short name, as GIT~1; each
// that exists is listed by its directory as it is written, and none is a
// link, which could lead to another directory of the app.
func writable(root *os.Root, name string) error {
	parts := strings.Split(name, "/")
	if len(parts) < 2 || !slices.Contains(writableDirs, parts[0]) || strings.Contains(name, `\`) || path.Clean(name) != name {
		return fmt.Errorf("a module writes only below %s, as src/tokens.css", strings.Join(writableDirs, " or "))
	}
	for i, part := range parts {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.Contains(part, ":") || shortName.MatchString(part) {
			return errors.New("a module writes no hidden file, and no name that ends in a dot or a space, holds a colon, or has ~ and a digit, as a short name of Windows")
		}
		info, err := root.Lstat(filepath.FromSlash(strings.Join(parts[:i+1], "/")))
		if errors.Is(err, fs.ErrNotExist) {
			return nil // nor what would be below it
		}
		if err != nil {
			return err
		}
		if !dev.Listed(root.FS(), path.Join(append([]string{"."}, parts[:i]...)...), part) {
			return fmt.Errorf("%s is another name of a file of the app: write it as its directory lists it", strings.Join(parts[:i+1], "/"))
		}
		if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return errors.New("a link is on the way; a module writes through none")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("%s is a file", strings.Join(parts[:i+1], "/"))
		}
	}
	return nil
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
	root, err := os.OpenRoot(appDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	for _, f := range r.files {
		if err := writable(root, f.path); err != nil {
			return fmt.Errorf("files: %q: %w", f.path, err)
		}
	}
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
