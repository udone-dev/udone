package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Browser is a headless Chromium driven over the DevTools protocol: one
// udone started, with a profile of its own, or one it connected to.
type Browser struct {
	cmd     *exec.Cmd     // nil for a browser udone connected to
	exited  chan struct{} // closed once the process has ended
	stderr  *prefix       // what the browser printed first
	profile string
	cdp     *cdp
	untie   func() error // ends what is left of the browser's processes
	waited  error        // what waiting for the process gave, once exited is closed
}

// browserArgs start a browser with the profile in dir that listens for
// the DevTools protocol on a port of its choice, which it writes to
// dir/DevToolsActivePort. Audio may start without a click, and pages in
// the background are not slowed, since tests run in several at once. The
// language is English whatever the machine's, so that what a test gets of
// Intl and navigator.language does not change from one machine to another.
// extra come last, such as --headless and the sandbox's.
func browserArgs(dir string, extra []string) []string {
	args := []string{
		"--user-data-dir=" + dir,
		"--remote-debugging-port=0",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-sync",
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding",
		"--autoplay-policy=no-user-gesture-required",
		"--lang=en-US",
	}
	return append(append(args, extra...), "about:blank")
}

// startBrowser starts the browser at exe, with a new profile and the
// arguments extra, and connects to it. stop ends it and removes the
// profile, also when it fails to start.
func startBrowser(ctx context.Context, exe string, extra []string) (*Browser, error) {
	profile, err := os.MkdirTemp("", "udone-browser-*")
	if err != nil {
		return nil, err
	}
	b := &Browser{profile: profile, exited: make(chan struct{}), stderr: &prefix{max: 4 << 10}}
	// Not CommandContext: stop asks the browser to close first, so that it
	// lets go of the profile.
	b.cmd = exec.Command(exe, browserArgs(profile, extra)...)
	b.cmd.Stderr = b.stderr       // a library the system lacks, say
	b.cmd.WaitDelay = time.Second // for its helpers, which share stderr
	if err := b.cmd.Start(); err != nil {
		return nil, errors.Join(fmt.Errorf("start %s: %w", exe, err), b.Stop())
	}
	go func() {
		b.waited = b.cmd.Wait()
		close(b.exited)
	}()
	b.untie, err = tie(b.cmd.Process)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("tie the browser to udone: %w", err), b.Stop())
	}
	ws, err := b.endpoint(ctx)
	if err == nil {
		b.cdp, err = dialCDP(ctx, ws)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", exe, err), b.Stop())
	}
	return b, nil
}

// browserStartTimeout is how long a browser has to start listening.
const browserStartTimeout = 30 * time.Second

// endpoint waits for the browser to write the address of its DevTools
// endpoint into the profile.
func (b *Browser) endpoint(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, browserStartTimeout)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		content, err := os.ReadFile(filepath.Join(b.profile, "DevToolsActivePort"))
		if err == nil {
			if url, ok := activePort(string(content)); ok {
				return url, nil
			}
		}
		select {
		case <-b.exited:
			state := "exit status 0"
			if b.waited != nil {
				state = b.waited.Error()
			}
			return "", exitedEarly(state, b.stderr.String())
		case <-ctx.Done():
			return "", fmt.Errorf("the browser did not listen for the DevTools protocol: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// exitedEarly is the error of a browser that exited, as state says, before
// it listened, having printed stderr.
func exitedEarly(state, stderr string) error {
	said := strings.TrimSpace(stderr)
	hint := ""
	if strings.Contains(said, "No usable sandbox") {
		hint = "\n" + noSandboxHint
	}
	if said != "" {
		said = ":\n" + said
	}
	return fmt.Errorf("the browser exited (%s) before it listened%s%s", state, said, hint)
}

// activePort is the WebSocket URL of the browser in the content of
// DevToolsActivePort: its port on the first line, its path on the second.
func activePort(content string) (string, bool) {
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) != 2 {
		return "", false // being written
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	path := strings.TrimSpace(lines[1])
	if err != nil || port <= 0 || !strings.HasPrefix(path, "/devtools/browser/") {
		return "", false
	}
	return "ws://127.0.0.1:" + strconv.Itoa(port) + path, true
}

// Version is the browser's product, as HeadlessChrome/159.0.8154.59.
func (b *Browser) Version(ctx context.Context) (string, error) {
	var version struct {
		Product string `json:"product"`
	}
	err := b.cdp.call(ctx, "Browser.getVersion", nil, &version)
	return version.Product, err
}

// Call sends the DevTools command method with params to the browser itself,
// not to a page, and decodes its result into result, which may be nil.
func (b *Browser) Call(ctx context.Context, method string, params, result any) error {
	return b.cdp.call(ctx, method, params, result)
}

// ErrNotLoaded is the error of Open when the browser could not load the
// page at all, as net::ERR_CONNECTION_REFUSED says.
var ErrNotLoaded = errors.New("the browser could not load the page")

// Page is a page that Open opened.
type Page struct {
	b       *Browser
	target  string
	session string
	close   func() error
}

// Open opens url in a page of a browser context of its own, so that pages
// share no storage. listen hears each of the page's Network events, one at a
// time, from its first request, and those of the domains enabled later, and
// Target.detachedFromTarget if the page closes before Close. script, unless it is "", runs in the page
// before any script of the page's own.
//
// The browser disposes of the context when udone's connection ends, so that
// a browser UDONE_BROWSER names keeps no pages of a run stopped by Ctrl-C.
func (b *Browser) Open(ctx context.Context, url, script string, listen func(method string, params json.RawMessage)) (*Page, error) {
	return b.open(ctx, url, script, "", listen)
}

// OpenProxied is Open with every request of the page's browser context,
// of its workers and the pages it opens too, sent through the HTTP proxy at
// proxy, host:port, those to loopback addresses included.
func (b *Browser) OpenProxied(ctx context.Context, url, script, proxy string, listen func(method string, params json.RawMessage)) (*Page, error) {
	return b.open(ctx, url, script, proxy, listen)
}

func (b *Browser) open(ctx context.Context, url, script, proxy string, listen func(method string, params json.RawMessage)) (*Page, error) {
	var bc struct {
		BrowserContextID string `json:"browserContextId"`
	}
	params := map[string]any{"disposeOnDetach": true}
	if proxy != "" {
		params["proxyServer"] = "http://" + proxy
		params["proxyBypassList"] = "<-loopback>" // loopback is not bypassed
	}
	if err := b.cdp.call(ctx, "Target.createBrowserContext", params, &bc); err != nil {
		return nil, err
	}
	unlisten := func() {}
	dispose := func() error {
		unlisten()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		// Closes its pages.
		return b.cdp.call(ctx, "Target.disposeBrowserContext", map[string]any{"browserContextId": bc.BrowserContextID}, nil)
	}
	// The page starts blank, so that its requests are heard from the first.
	var target struct {
		TargetID string `json:"targetId"`
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	err := b.cdp.call(ctx, "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": bc.BrowserContextID}, &target)
	if err == nil {
		err = b.cdp.call(ctx, "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	}
	if err == nil {
		unlisten = b.cdp.listen(attached.SessionID, listen)
		err = b.cdp.callIn(ctx, attached.SessionID, "Network.enable", nil, nil)
	}
	if err == nil && script != "" {
		// The page's domain, which runs the script, must be enabled first.
		err = b.cdp.callIn(ctx, attached.SessionID, "Page.enable", nil, nil)
		if err == nil {
			err = b.cdp.callIn(ctx, attached.SessionID, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": script}, nil)
		}
	}
	p := &Page{b: b, target: target.TargetID, session: attached.SessionID, close: dispose}
	if err == nil {
		err = p.Navigate(ctx, url)
	}
	if err != nil {
		return nil, errors.Join(err, dispose())
	}
	return p, nil
}

// Navigate loads url in the page; ErrNotLoaded if the browser could not.
func (p *Page) Navigate(ctx context.Context, url string) error {
	var navigated struct {
		ErrorText string `json:"errorText"`
	}
	if err := p.Call(ctx, "Page.navigate", map[string]any{"url": url}, &navigated); err != nil {
		return err
	}
	if navigated.ErrorText != "" {
		return fmt.Errorf("%w: %s", ErrNotLoaded, navigated.ErrorText)
	}
	return nil
}

// Close closes the page and its browser context.
func (p *Page) Close() error { return p.close() }

// Call sends the DevTools command method with params to the page, and
// decodes its result into result, which may be nil.
func (p *Page) Call(ctx context.Context, method string, params, result any) error {
	return p.b.cdp.callIn(ctx, p.session, method, params, result)
}

// Eval evaluates the JavaScript expression expr in the page, awaiting it if
// it is a promise, and decodes its value, as JSON, into result. An
// exception thrown is an error.
func (p *Page) Eval(ctx context.Context, expr string, result any) error {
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
	if err := p.b.cdp.callIn(ctx, p.session, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true}, &out); err != nil {
		return err
	}
	if out.Exception != nil {
		if d := out.Exception.Exception.Description; d != "" {
			return errors.New(d)
		}
		return errors.New(out.Exception.Text)
	}
	if result == nil || len(out.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(out.Result.Value, result)
}

// browserStopTimeout is how long a browser has to close by itself before
// it is killed.
const browserStopTimeout = 5 * time.Second

// Stop closes the browser, kills it if it does not close, and removes its
// profile, failing if it cannot. A browser udone connected to is left
// running: stop only disconnects.
func (b *Browser) Stop() error {
	if b.cmd == nil {
		if b.cdp != nil {
			return b.cdp.close()
		}
		return nil
	}
	var err error
	if b.cmd.Process != nil {
		var closed error
		if b.cdp != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			// The connection may end before the reply: closed matters only
			// if the browser then does not exit.
			closed = b.cdp.call(ctx, "Browser.close", nil, nil)
			cancel()
			err = b.cdp.close()
		}
		if kill := end(b.exited, b.cmd.Process.Kill); kill != nil {
			err = errors.Join(err, fmt.Errorf("the browser did not close (%v), nor could it be killed: %w", closed, kill))
		}
	}
	if b.untie != nil {
		err = errors.Join(err, b.untie()) // the helper processes, should one be left
	}
	return errors.Join(err, removeAll(b.profile))
}

// end waits for a process that was asked to close, and kills it if it does
// not. A kill may fail because the process is just ending, as Windows then
// denies access to it: that is an error only if the process stays.
func end(exited <-chan struct{}, kill func() error) error {
	select {
	case <-exited:
		return nil
	case <-time.After(browserStopTimeout):
	}
	err := kill()
	if err == nil {
		<-exited
		return nil
	}
	select {
	case <-exited:
		return nil
	case <-time.After(browserStopTimeout):
		return err
	}
}

// removeAll removes dir, retrying for a while: on Windows the browser's
// helper processes may hold its files for a moment after it has exited.
func removeAll(dir string) error {
	var err error
	for range 50 {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("remove the browser's profile: %w", err)
}

// prefix keeps the first max bytes written to it.
type prefix struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (p *prefix) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if room := p.max - len(p.buf); room > 0 {
		p.buf = append(p.buf, data[:min(room, len(data))]...)
	}
	return len(data), nil
}

func (p *prefix) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.buf)
}
