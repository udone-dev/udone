package testrun

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/importmap"
)

// ShotOptions say which pages udone shot takes, and how.
type ShotOptions struct {
	// Dev is the app, as udone dev serves it. Nil with Built.
	Dev *dev.Options
	// Built is the app's built output, served as a static host serves it:
	// a path with no extension that names no file gets its index.html.
	Built string
	// Routes are the pages to take, such as / and /milestones. A route with
	// a fragment, as /docs#install, is taken as the screen it scrolls to:
	// the viewport with that element at its top, or with the top of the
	// page for # alone and #top. A fragment starting with / or !, as a hash
	// router's /#/settings, is part of the route, not an element.
	Routes []string
	// Out is where the shots go: a directory, where a route's shot is
	// named after it, or, for one route, a file ending in .png.
	Out string
	// Width and Height are the viewport's, in CSS pixels; the shot is of
	// the full page, however tall. Scale is the device's pixel ratio.
	Width, Height int
	Scale         float64
	Dark          bool // prefers-color-scheme: dark, else light
	// Screens takes each page as the screens a reader scrolls through, one
	// shot of the viewport each, from the top or the route's fragment to
	// the bottom, in place of one shot of the full page.
	Screens bool
	// Compare is a directory of earlier shots, as Out was for them: each
	// shot is compared with the one of the same name there, and Shot says
	// which differ, and where, and returns ErrChanged if any does.
	Compare string
	// Browser is the browser to take the shots in, as for Options.
	Browser browser.Options
	Verbose bool
	Log     io.Writer // for what the user should know, and where each shot went
}

// shotTimeout is how long a page has to settle: to load, to go a while
// with no requests, and to load its fonts.
const shotTimeout = time.Minute

// maxScreens is the most screens Screens takes of a page, which may load
// more as it is scrolled.
const maxScreens = 50

// Shot serves the app, opens each of o.Routes in a page of a headless
// browser, waits for it to settle, and writes a PNG of the full page, of
// the screen its fragment names, or, with o.Screens, of each screen. With
// o.Compare, it compares each with the earlier shot first.
func Shot(ctx context.Context, o ShotOptions) (err error) {
	dir, names, err := shotFiles(o.Routes, o.Out)
	if err != nil {
		return err
	}
	files := make([]string, len(names))
	for i, name := range names {
		files[i] = filepath.Join(dir, name)
	}
	if o.Compare != "" {
		// A directory that is not there, as a cache CI did not restore,
		// would have every route new, and pass.
		info, err := os.Stat(o.Compare)
		if err != nil {
			return fmt.Errorf("-compare: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("-compare: %s is not a directory of earlier shots", o.Compare)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	origin := "http://" + ln.Addr().String()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	served := make(chan error, 1)
	base := ""
	sources := &dev.Sources{}
	if o.Dev != nil {
		d := *o.Dev
		d.Sources = sources
		go func() { served <- dev.Serve(ctx, ln, d) }()
	} else {
		base = builtBase(os.DirFS(o.Built))
		go func() { served <- serveBuilt(ctx, ln, o.Built, base) }()
	}
	go func() {
		// The pages wait on the listener meanwhile; a server that cannot
		// start ends them.
		select {
		case err := <-served:
			served <- err // for the deferred wait
			cancel(fmt.Errorf("the server stopped: %w", err))
		case <-ctx.Done():
		}
	}()
	defer func() {
		cancel(nil)
		if e := <-served; e != nil && !errors.Is(e, context.Canceled) {
			err = errors.Join(err, e)
		}
	}()

	start := time.Now()
	b, err := browser.Launch(ctx, o.Browser)
	if err != nil {
		return o.why(ctx, err)
	}
	defer func() { err = errors.Join(err, b.Stop()) }()
	o.logf("browser ready in %s", time.Since(start).Round(time.Millisecond))
	var broken []string // the routes whose page threw
	changed := false
	for i, route := range o.Routes {
		start := time.Now()
		id, pinned := target(route)
		logged := &pageErrors{source: func(text string) string { return sources.Stack(ctx, origin, text) }}
		pageURL := origin + (&url.URL{Path: base}).EscapedPath() + route
		pngs, more, err := o.shoot(ctx, b, logged, pageURL, id, pinned)
		if err != nil {
			return o.why(ctx, fmt.Errorf("%s: %w", route, err))
		}
		if more {
			o.notef("%s: took the first %d screens, of a page that may load more as it is scrolled", route, maxScreens)
		}
		if err := os.MkdirAll(filepath.Dir(files[i]), 0o755); err != nil {
			return err
		}
		if o.Compare != "" {
			// Before the shots are written, which may be over the earlier.
			differs, err := o.compare(route, pngs, files[i], filepath.Join(o.Compare, names[i]), func() ([][]byte, error) {
				quiet := o // what the page said was said of the first take
				quiet.Log = nil
				again, _, err := quiet.shoot(ctx, b, &pageErrors{source: logged.source}, pageURL, id, pinned)
				return again, err
			})
			if err != nil {
				return o.why(ctx, fmt.Errorf("%s: %w", route, err))
			}
			changed = changed || differs
		}
		for n, png := range pngs {
			file := o.shotFile(files[i], n)
			if err := os.WriteFile(file, png, 0o644); err != nil {
				return err
			}
			if o.Log != nil {
				_, _ = fmt.Fprintf(o.Log, "wrote %s\n", file) // not actionable: only a note
			}
		}
		// The screens past these, of a run when the page was longer, would
		// be compared as gone, run after run.
		for n := len(pngs) + 1; o.Screens; n++ {
			err := os.Remove(screenFile(files[i], n))
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if err != nil {
				return err
			}
		}
		o.logf("%s in %s", route, time.Since(start).Round(time.Millisecond))
		if logged.threw() {
			broken = append(broken, route)
		}
	}
	if len(broken) > 0 {
		return fmt.Errorf("the page threw an error that nothing caught, so its shot may not show the app: %s", strings.Join(broken, ", "))
	}
	if changed {
		return ErrChanged
	}
	return nil
}

// screenFile is the file of the nth screen of a shot named file, as
// a.2.png for a.png.
func screenFile(file string, n int) string {
	ext := filepath.Ext(file)
	return fmt.Sprintf("%s.%d%s", strings.TrimSuffix(file, ext), n, ext)
}

// target is the element route's fragment names, as install for
// /docs#install, and whether it has one: # alone names the top. A fragment
// starting with / or !, as a hash router's /#/settings, names none.
func target(route string) (id string, ok bool) {
	_, fragment, ok := strings.Cut(route, "#")
	if !ok || strings.HasPrefix(fragment, "/") || strings.HasPrefix(fragment, "!") {
		return "", false
	}
	id, err := url.PathUnescape(fragment)
	if err != nil {
		id = fragment
	}
	return id, true
}

// why is err, or, once ctx has been canceled with a cause such as the
// server's error, that cause.
func (o ShotOptions) why(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

// shotFiles are the files the shots of routes go to, out: each route's
// name, as /milestones gives milestones.png and / gives index.png, in the
// directory out, or out itself, a file ending in .png, for one route. They
// are the names in dir, the directory they are in.
func shotFiles(routes []string, out string) (dir string, names []string, err error) {
	if len(routes) == 0 {
		return "", nil, errors.New("no route to take, such as / or /milestones")
	}
	if strings.EqualFold(filepath.Ext(out), ".png") {
		if len(routes) > 1 {
			return "", nil, fmt.Errorf("-o %s is one file, for one route: name a directory for %d routes", out, len(routes))
		}
		if err := checkRoute(routes[0]); err != nil {
			return "", nil, err
		}
		return filepath.Dir(out), []string{filepath.Base(out)}, nil
	}
	names = make([]string, len(routes))
	taken := map[string]string{} // route by name
	for i, route := range routes {
		name, err := shotName(route)
		if err != nil {
			return "", nil, err
		}
		name = filepath.FromSlash(name)
		if other, ok := taken[name]; ok {
			return "", nil, fmt.Errorf("%s and %s would both be written to %s", other, route, filepath.Join(out, name))
		}
		taken[name] = route
		names[i] = name
	}
	return out, names, nil
}

// shotFile is the file the n-th shot, from 0, of a route goes to, whose
// shot goes to file: with o.Screens, a file for each screen.
func (o ShotOptions) shotFile(file string, n int) string {
	if o.Screens {
		return screenFile(file, n+1)
	}
	return file
}

// checkRoute fails for what is not a path of the app, starting with /.
func checkRoute(route string) error {
	u, err := url.Parse(route)
	if err != nil || !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") || u.Host != "" {
		return fmt.Errorf("%q is not a route of the app: a route is a path, starting with /, such as /milestones", route)
	}
	return nil
}

// shotName is the slash-separated name of the shot of route: its path with
// .png added, as /milestones gives milestones.png and /docs/a gives
// docs/a.png, and / gives index.png. The query, if any, is not in it; the
// fragment is, as /docs#install gives docs.install.png, and /docs# gives
// docs.top.png, with - for each character but a letter, a digit, - and _,
// which a file name may not hold on every system.
func shotName(route string) (string, error) {
	if err := checkRoute(route); err != nil {
		return "", err
	}
	u, _ := url.Parse(route) // checked above
	name := strings.Trim(path.Clean(u.Path), "/")
	if name == "" {
		name = "index"
	}
	if id, ok := target(route); ok {
		if id == "" {
			id = "top"
		}
		name += "." + strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, id)
	}
	return name + ".png", nil
}

// shoot opens url in a page of b at o's size and color scheme, waits for it
// to settle, and returns a PNG of the full page; pinned, one of the screen
// that scrolls the element id names to the top of the viewport; with
// o.Screens, one of each screen from there, or the top, to the bottom, and
// whether the page scrolls on past the last of maxScreens.
func (o ShotOptions) shoot(ctx context.Context, b *browser.Browser, logged *pageErrors, url, id string, pinned bool) (_ [][]byte, more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, shotTimeout)
	defer cancel()
	life := newLifecycle()
	failed := &page{} // only its requests
	failures := requestFailures(failed.failed)
	t, err := b.Open(ctx, "about:blank", "", func(method string, params json.RawMessage) {
		failures(method, params)
		life.hear(method, params)
		logged.hear(method, params)
	})
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, t.Close()) }()
	// The browser logs a request that failed, a 404 and a module refused
	// for its MIME type, any of which may leave the page blank. Told at the
	// end, as scrolling runs more of the page.
	defer func() {
		for _, e := range logged.said() {
			o.notef("%s: the page %s", url, logged.source(e))
		}
	}()
	scheme := "light"
	if o.Dark {
		scheme = "dark"
	}
	steps := []struct {
		method string
		params any
	}{
		{"Page.enable", nil},
		{"Page.setLifecycleEventsEnabled", map[string]any{"enabled": true}},
		{"Log.enable", nil},
		{"Runtime.enable", nil},
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": o.Width, "height": o.Height, "deviceScaleFactor": o.Scale, "mobile": false}},
		// A shot of the viewport shows the page, not the browser's scrollbar.
		{"Emulation.setScrollbarsHidden", map[string]any{"hidden": true}},
		// A still of a page that plays something in shows how it ends, not
		// how far it got: pages that honor reduced motion skip to the end.
		{"Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
			{"name": "prefers-color-scheme", "value": scheme},
			{"name": "prefers-reduced-motion", "value": "reduce"},
		}}},
	}
	for _, s := range steps {
		if err := t.Call(ctx, s.method, s.params, nil); err != nil {
			return nil, false, err
		}
	}
	var navigated struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := t.Call(ctx, "Page.navigate", map[string]any{"url": url}, &navigated); err != nil {
		return nil, false, err
	}
	if navigated.ErrorText != "" {
		return nil, false, fmt.Errorf("%w: %s", browser.ErrNotLoaded, navigated.ErrorText)
	}
	loader := navigated.LoaderID
	if err := life.wait(ctx, loader, "networkIdle"); err != nil {
		return nil, false, settleError(err, failed)
	}
	if status := life.status(loader); status >= http.StatusBadRequest {
		return nil, false, fmt.Errorf("the server answered %d %s", status, http.StatusText(status))
	}
	// The fonts, and two frames, so that what they change is painted.
	settled := `document.fonts.ready.then(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))`
	if err := t.Call(ctx, "Runtime.evaluate", map[string]any{"expression": settled, "awaitPromise": true}, nil); err != nil {
		return nil, false, settleError(err, failed)
	}
	waitStill := func() error {
		return t.Call(ctx, "Runtime.evaluate", map[string]any{"expression": still, "awaitPromise": true}, nil)
	}
	if !pinned && !o.Screens {
		if err := waitStill(); err != nil {
			return nil, false, err
		}
		png, err := fullPage(ctx, t, o.Width, o.Height)
		return [][]byte{png}, false, err
	}
	if pinned {
		found, err := scroll(ctx, t, scrollTo(id))
		if err != nil {
			return nil, false, err
		}
		if !found {
			return nil, false, fmt.Errorf("the page has no element #%s to scroll to", id)
		}
	}
	var pngs [][]byte
	for {
		if err := waitStill(); err != nil {
			return nil, false, err
		}
		png, err := viewport(ctx, t)
		if err != nil {
			return nil, false, err
		}
		pngs = append(pngs, png)
		if !o.Screens {
			return pngs, false, nil
		}
		scrolled, err := scroll(ctx, t, nextScreen)
		if err != nil {
			return nil, false, err
		}
		if !scrolled || len(pngs) == maxScreens {
			return pngs, scrolled, nil
		}
	}
}

// still is a script that stops what would make two shots of the same page
// differ, as Playwright does by default: it hides the caret, which blinks,
// finishes the CSS animations and transitions, and those of the Web
// Animations API, that end, and cancels those that never do, back to how
// the page shows without them. Then it waits until that is painted. It runs
// before each shot, as scrolling may start more.
const still = `(() => {
	// A constructed sheet, which a page's Content Security Policy lets in
	// as it would not a <style>, so the page is shot under its own policy.
	if (!window.udoneShotSheet) {
		window.udoneShotSheet = new CSSStyleSheet();
		window.udoneShotSheet.replaceSync("*, *::before, *::after { caret-color: transparent !important; }");
		document.adoptedStyleSheets = [...document.adoptedStyleSheets, window.udoneShotSheet];
	}
	for (const a of document.getAnimations()) {
		if (a.effect?.getComputedTiming().endTime === Infinity) a.cancel();
		else try { a.finish(); } catch { a.cancel(); } // as one played at the rate 0
	}
	return new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
})()`

// painted is a script's function that waits for the images in the
// viewport to load, as those loading="lazy" that scrolling starts, then
// two frames, so that what scrolling changes is painted.
const painted = `() => Promise.all([...document.images].filter((img) => {
	const box = img.getBoundingClientRect();
	return !img.complete && box.bottom > 0 && box.top < innerHeight;
}).map((img) => new Promise((r) => {
	img.addEventListener("load", r, { once: true });
	img.addEventListener("error", r, { once: true });
}))).then(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))`

// nextScreen scrolls the page down by the viewport's height, which stops
// at its bottom, and is false if the page did not move, being there
// already. Then it waits until what scrolling changes is painted.
const nextScreen = `(() => {
	const y = scrollY;
	scrollTo({ top: y + innerHeight, behavior: "instant" });
	if (scrollY === y) return false;
	return (` + painted + `)().then(() => true);
})()`

// scrollTo is a script that scrolls the element id names, by its id or
// the name of an a element, to the top of the viewport, as following a
// link to #id does, and to the top of the page for "" and "top", then
// waits until that is painted. It is false if there is no such element.
func scrollTo(id string) string {
	quoted, _ := json.Marshal(id) // a string always marshals
	return `((id) => {
	const el = document.getElementById(id) ?? [...document.getElementsByName(id)].find((e) => e.localName === "a");
	if (el) el.scrollIntoView({ block: "start", behavior: "instant" });
	else if (id === "" || id.toLowerCase() === "top") scrollTo({ top: 0, behavior: "instant" });
	else return false;
	return (` + painted + `)().then(() => true);
})(` + string(quoted) + `)`
}

// scroll runs script, nextScreen or one of scrollTo, in the page, and
// returns whether it scrolled.
func scroll(ctx context.Context, t *browser.Page, script string) (bool, error) {
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := t.Call(ctx, "Runtime.evaluate", map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true}, &res); err != nil {
		return false, err
	}
	if res.ExceptionDetails != nil {
		return false, fmt.Errorf("scrolling the page: %s", res.ExceptionDetails.Text)
	}
	var scrolled bool
	err := json.Unmarshal(res.Result.Value, &scrolled)
	return scrolled, err
}

// viewport is a PNG of what the viewport shows.
func viewport(ctx context.Context, t *browser.Page) ([]byte, error) {
	var shot struct {
		Data string `json:"data"`
	}
	if err := t.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &shot); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(shot.Data)
}

// fullPage is a PNG of the full page, however tall, and at least width by
// height.
func fullPage(ctx context.Context, t *browser.Page, width, height int) ([]byte, error) {
	var metrics struct {
		CSSContentSize struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"cssContentSize"`
	}
	if err := t.Call(ctx, "Page.getLayoutMetrics", nil, &metrics); err != nil {
		return nil, err
	}
	clip := map[string]any{
		"x": 0, "y": 0, "scale": 1,
		"width":  max(float64(width), math.Ceil(metrics.CSSContentSize.Width)),
		"height": max(float64(height), math.Ceil(metrics.CSSContentSize.Height)),
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := t.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png", "captureBeyondViewport": true, "clip": clip}, &shot); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(shot.Data)
}

// settleError is err, from a page that did not settle, with the requests
// that failed in it.
func settleError(err error, p *page) error {
	_, failed := p.said()
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("the page did not settle in %s: it kept loading", shotTimeout)
	}
	if len(failed) > 0 {
		err = fmt.Errorf("%w; requests that failed in the browser:\n    %s", err, strings.Join(failed, "\n    "))
	}
	return err
}

// pageErrors keeps the errors and warnings a page logs, by the console or as
// the browser's own messages, and the exceptions its scripts do not catch.
type pageErrors struct {
	source func(text string) string // puts the places text names in the app's sources

	mu   sync.Mutex
	errs []pageError
}

// pageError is one of them.
type pageError struct {
	text      string // as "logged an error: …"
	exception int    // the browser's id of an exception nothing caught, or 0
}

// hear is a listener of the page's events that keeps its errors.
func (p *pageErrors) hear(method string, params json.RawMessage) {
	var e struct {
		Entry struct {
			Level string `json:"level"`
			Text  string `json:"text"`
			URL   string `json:"url"`
		} `json:"entry"`
		ExceptionID      int `json:"exceptionId"` // of one revoked
		ExceptionDetails struct {
			ID        int    `json:"exceptionId"`
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	said, text, exception := "logged an error", "", 0
	switch method {
	case "Log.entryAdded":
		if json.Unmarshal(params, &e) != nil || e.Entry.Level != "error" {
			return
		}
		text = e.Entry.Text
		if e.Entry.URL != "" && !strings.Contains(text, e.Entry.URL) {
			text = e.Entry.URL + ": " + text
		}
	case "Runtime.consoleAPICalled":
		var kind string
		switch kind, text = browser.Console(params); kind {
		case "error":
		case "warning":
			said = "logged a warning"
		default:
			return
		}
	case "Runtime.exceptionThrown":
		if json.Unmarshal(params, &e) != nil {
			return
		}
		said, exception = "threw", e.ExceptionDetails.ID
		text = e.ExceptionDetails.Exception.Description
		if text == "" {
			text = e.ExceptionDetails.Text
		}
		if strings.Contains(text, "ResizeObserver loop") {
			return // no fault of the page's
		}
	case "Runtime.exceptionRevoked": // a rejection handled after all
		if json.Unmarshal(params, &e) != nil {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.errs = slices.DeleteFunc(p.errs, func(old pageError) bool { return old.exception != 0 && old.exception == e.ExceptionID })
		return
	default:
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	text = strings.Map(func(r rune) rune { // what a page says is not for the terminal to obey
		if r != '\n' && !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, said+": "+strings.TrimSpace(text))
	p.errs = append(p.errs, pageError{text: strings.ReplaceAll(text, "\n", "\n  "), exception: exception})
}

// threw reports whether the page threw an error that nothing caught.
func (p *pageErrors) threw() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.errs, func(e pageError) bool { return e.exception != 0 })
}

// said is what the page logged and threw, each once.
func (p *pageErrors) said() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var said []string
	for _, e := range p.errs {
		if !slices.Contains(said, e.text) {
			said = append(said, e.text)
		}
	}
	return said
}

// lifecycle keeps the lifecycle events a page has fired, as networkIdle,
// and the HTTP status of its document, by loader.
type lifecycle struct {
	mu       sync.Mutex
	fired    map[[2]string]bool // loader, name
	statuses map[string]int     // of the document, by loader
	changed  chan struct{}      // closed and replaced at each lifecycle event
}

func newLifecycle() *lifecycle {
	return &lifecycle{fired: map[[2]string]bool{}, statuses: map[string]int{}, changed: make(chan struct{})}
}

// hear is a listener of the page's events that keeps its lifecycle events
// and the status of its documents.
func (l *lifecycle) hear(method string, params json.RawMessage) {
	var e struct {
		LoaderID string `json:"loaderId"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Response struct {
			Status int `json:"status"`
		} `json:"response"`
	}
	if (method != "Page.lifecycleEvent" && method != "Network.responseReceived") || json.Unmarshal(params, &e) != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if method == "Network.responseReceived" {
		if e.Type == "Document" {
			l.statuses[e.LoaderID] = e.Response.Status
		}
		return
	}
	l.fired[[2]string{e.LoaderID, e.Name}] = true
	close(l.changed)
	l.changed = make(chan struct{})
}

// status is the HTTP status of the document loader loaded, 0 if unknown.
func (l *lifecycle) status(loader string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.statuses[loader]
}

// wait waits until the page loaded by loader has fired the event name.
func (l *lifecycle) wait(ctx context.Context, loader, name string) error {
	for {
		l.mu.Lock()
		fired, changed := l.fired[[2]string{loader, name}], l.changed
		l.mu.Unlock()
		if fired {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// builtBase is the path the output app was built to be served at, without
// its trailing slash, as "/app" for udone build -base /app/, and "" for the
// root: what its page has before the name of a script the output holds.
func builtBase(app fs.FS) string {
	page, err := fs.ReadFile(app, "index.html")
	if err != nil {
		return "" // serveBuilt says so
	}
	scripts, err := importmap.PageEntries(page)
	if err != nil {
		return "" // a page with no script asks for none
	}
	for _, script := range scripts {
		base := ""
		for rest := script; rest != ""; {
			if _, err := fs.Stat(app, rest); err == nil {
				return base
			}
			first, after, _ := strings.Cut(rest, "/")
			base, rest = base+"/"+first, after
		}
	}
	return ""
}

// serveBuilt serves the built app in dir on ln at base, as builtBase gives
// it, as a static host does, until ctx is done.
func serveBuilt(ctx context.Context, ln net.Listener, dir, base string) (err error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist: run udone build first", dir)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if _, err := fs.Stat(root.FS(), "index.html"); err != nil {
		return fmt.Errorf("%s has no index.html: run udone build first", dir)
	}
	srv := &http.Server{Handler: http.StripPrefix(base, builtHandler(root.FS())), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close() // not actionable: the shots are taken
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return ctx.Err()
}

// builtHandler serves the files of app, and index.html for a path with no
// extension that names no file, a route of the app, as static hosts such
// as Cloudflare Pages do.
func builtHandler(app fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" || name == "." {
			name = "index.html"
		}
		if info, err := fs.Stat(app, name); err == nil {
			if info.IsDir() {
				name = path.Join(name, "index.html")
			}
			if _, err := fs.Stat(app, name); err == nil {
				// The type of a script, which Windows' registry may say is
				// text/plain for .mjs, and a browser then refuses.
				if ext := path.Ext(name); ext == ".js" || ext == ".mjs" {
					w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				}
				http.ServeFileFS(w, r, app, name)
				return
			}
		}
		if path.Ext(r.URL.Path) != "" {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, app, "index.html")
	})
}

// notef says what the user should know however the shots go.
func (o ShotOptions) notef(format string, args ...any) {
	if o.Log != nil {
		_, _ = fmt.Fprintf(o.Log, "udone shot: "+format+"\n", args...) // not actionable: only a note
	}
}

// sayf says what a comparison found.
func (o ShotOptions) sayf(format string, args ...any) {
	if o.Log != nil {
		_, _ = fmt.Fprintf(o.Log, format+"\n", args...) // not actionable: only a report, which the error returned stands for
	}
}

func (o ShotOptions) logf(format string, args ...any) {
	if o.Verbose && o.Log != nil {
		_, _ = fmt.Fprintf(o.Log, "udone shot: "+format+"\n", args...) // not actionable: only timings
	}
}
