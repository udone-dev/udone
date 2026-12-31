// Package testrun is udone test: it serves the app and its tests as udone
// dev does, opens each test file in a page of a headless browser, and
// prints how the tests went as go test does. udone shot, in shot.go, takes
// pages of the app with the same browser.
package testrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/testapi"
)

// Options say what to test and how.
type Options struct {
	// Dev is the app, as udone dev serves it; its Tests are set by Run.
	Dev   dev.Options
	Files []string // the test files, relative to the app, slash-separated
	Run   string   // a regular expression the names of the tests to run match
	// Browser is the browser to run the tests in: the one UDONE_BROWSER
	// names, or chrome-headless-shell.
	Browser browser.Options
	// Timeout ends a test file's page that has not finished by then; 0, never.
	Timeout  time.Duration
	Parallel int // pages at once; 0: up to 4, fewer on fewer CPUs; 1 with Bench
	// Inspect runs one file at a time with no timeout, each page waiting in
	// the debugger before its tests until DevTools resumes it, and tells Log
	// where DevTools opens it. Browser.DevTools opens DevTools by itself.
	Inspect bool
	Verbose bool
	Out     io.Writer // for the results
	Log     io.Writer // for the timings, with Verbose, and the DevTools URLs
	// Bench, unless nil, runs the files' benchmarks, one file at a time, in
	// place of their tests.
	Bench *Bench
	// Coverage has V8 count the lines of the app's src that the tests run,
	// and writes them as lcov to coverage/lcov.info of the app, with a
	// summary to Out. Workers are not counted.
	Coverage bool
}

// ErrFailed is what Run returns when a test failed, once it has said so.
var ErrFailed = errors.New("tests failed")

// Named are the test files names name, of those found of the app at
// appDir: each path relative to the current directory, or absolute, as a
// shell completes it. They come relative to appDir and slash-separated, as
// Find gives them, in the order named, each once. A name that is not one of
// them is an error that says so.
func Named(appDir string, found, names []string) ([]string, error) {
	app, err := filepath.Abs(appDir)
	if err != nil {
		return nil, err
	}
	var named []string
	for _, name := range names {
		abs, err := filepath.Abs(name)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(app, abs)
		file := filepath.ToSlash(rel)
		if err != nil || !slices.Contains(found, file) {
			return nil, fmt.Errorf("%s is not a test file of the app at %s: tests are the files below its src named as a_test.ts, a.test.tsx or a.spec.ts", name, appDir)
		}
		if !slices.Contains(named, file) {
			named = append(named, file)
		}
	}
	return named, nil
}

// Find lists the test files of the app at appDir, relative to it and
// slash-separated, in order.
func Find(appDir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(filepath.Join(appDir, "src"), func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == filepath.Join(appDir, "src") {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(appDir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if compat.HiddenAppPath(rel) {
				return fs.SkipDir
			}
			return nil
		}
		if compat.IsTest(rel) && !compat.HiddenAppPath(rel) {
			files = append(files, rel)
		}
		return nil
	})
	return files, err
}

// page holds what the page of one test file has said, and which of its
// requests failed in the browser.
type page struct {
	mu       sync.Mutex
	events   []testapi.Event
	requests []string
	ended    chan struct{} // closed on done or closed
	once     sync.Once
}

func (p *page) failed(request string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, request)
}

func (p *page) add(e testapi.Event) {
	p.mu.Lock()
	p.events = append(p.events, e)
	p.mu.Unlock()
	if e.Type == "done" || e.Type == "closed" {
		p.once.Do(func() { close(p.ended) })
	}
}

func (p *page) said() ([]testapi.Event, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events), slices.Clone(p.requests)
}

// reachTimeout is how long the first page has to reach udone's test server
// before udone gives up on the browser.
const reachTimeout = 10 * time.Second

// reach watches whether the browser reaches udone's test server at all: a
// browser elsewhere, as one UDONE_BROWSER names in another container, would
// otherwise time out each file in turn.
type reach struct {
	reached event // a page has connected to the server
	opened  event // a page has been opened
	origin  string
	// endpoint is where the browser UDONE_BROWSER names listens, "" for one
	// udone started.
	endpoint string
}

func newReach(origin, endpoint string) *reach {
	return &reach{reached: newEvent(), opened: newEvent(), origin: origin, endpoint: endpoint}
}

// event is something that happens once, or more but counts once.
type event struct {
	ch   chan struct{}
	once *sync.Once
}

func newEvent() event { return event{ch: make(chan struct{}), once: &sync.Once{}} }

func (e event) happen() { e.once.Do(func() { close(e.ch) }) }

// err is the error that the browser did not reach the server, until a page
// has; then nil.
func (r *reach) err() error {
	select {
	case <-r.reached.ch:
		return nil
	default:
	}
	err := fmt.Errorf("the browser did not reach udone's test server at %s", r.origin)
	if r.endpoint != "" {
		err = fmt.Errorf("%w: the browser UDONE_BROWSER names, at %s, must run on this machine, where udone listens on 127.0.0.1 only", err, r.endpoint)
	}
	return err
}

// watch returns, once a page has been opened, err if no page has reached
// the server within reachTimeout; nil once one has, or ctx is done. A page
// that does not load before any has reached it, Run tells by itself.
func (r *reach) watch(ctx context.Context) error {
	select {
	case <-r.opened.ch:
	case <-r.reached.ch:
		return nil
	case <-ctx.Done():
		return nil
	}
	timer := time.NewTimer(reachTimeout)
	defer timer.Stop()
	select {
	case <-r.reached.ch:
		return nil
	case <-ctx.Done():
		return nil
	case <-timer.C:
	}
	return r.err()
}

// Run runs the tests of o.Files, printing how each file went to o.Out in
// order, and returns ErrFailed if one failed.
func Run(ctx context.Context, o Options) (err error) {
	if _, err := regexp.Compile(o.Run); err != nil {
		return fmt.Errorf("-run: %w", err)
	}
	parallel := o.Parallel
	if parallel <= 0 {
		parallel = min(4, runtime.NumCPU())
	}
	if o.Bench != nil {
		parallel = 1 // benchmarks do not share the CPU
	}
	if o.Inspect {
		// One page waits in the debugger at a time, for as long as it takes.
		parallel, o.Timeout = 1, 0
	}
	pages := make(map[string]*page, len(o.Files))
	for _, file := range o.Files {
		pages[file] = &page{ended: make(chan struct{})}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	origin := "http://" + ln.Addr().String()
	where := ""
	if o.Browser.Endpoint != nil {
		where = o.Browser.Endpoint.Host
	}
	reach := newReach(origin, where)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan struct{})
	served := make(chan error, 1)
	start := time.Now()
	serveOptions := o.Dev
	sources := &dev.Sources{}
	if o.Coverage {
		serveOptions.Sources = sources
	}
	serveOptions.Tests = &dev.Tests{
		Files: o.Files,
		Report: func(file string, e testapi.Event) {
			if e.Type == "open" {
				reach.reached.happen()
			}
			pages[file].add(e)
		},
		Ready: func() { close(ready) },
		Bench: o.Bench != nil,
	}
	go func() { served <- dev.Serve(ctx, ln, serveOptions) }()
	defer func() {
		cancel()
		if e := <-served; !errors.Is(e, context.Canceled) { // canceled just above
			err = errors.Join(err, e)
		}
	}()

	// The browser starts while the server makes its import map.
	b, err := browser.Launch(ctx, o.Browser)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, b.Stop()) }()
	if o.Verbose {
		version, _ := b.Version(ctx) // not actionable: only for the log
		o.logf("browser %s ready in %s", version, time.Since(start).Round(time.Millisecond))
	}
	select {
	case <-ready:
		o.logf("server ready in %s", time.Since(start).Round(time.Millisecond))
	case err := <-served:
		served <- err // for the deferred wait
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
	if o.Bench != nil {
		if err := o.Bench.oneFile(o.Files, pages); err != nil {
			return err
		}
	}

	unreached := make(chan error, 1)
	go func() {
		if err := reach.watch(ctx); err != nil {
			unreached <- err
			cancel()
		}
	}()
	results := make([]chan fileResult, len(o.Files))
	for i := range results {
		results[i] = make(chan fileResult, 1)
	}
	slots := make(chan struct{}, parallel)
	go func() {
		for i, file := range o.Files {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			go func() {
				defer func() { <-slots }()
				results[i] <- o.runFile(ctx, b, origin, file, pages[file], reach)
			}()
		}
	}()
	failed, printed := false, false
	covered := coverage{}
	var coverErr error
	for i := range o.Files {
		var r fileResult
		select {
		case r = <-results[i]:
		case <-ctx.Done():
			select {
			case err := <-unreached:
				return err
			default:
				return ctx.Err()
			}
		}
		if r.notLoaded {
			if err := reach.err(); err != nil {
				return err
			}
		}
		covered.add(ctx, sources, origin, r.coverage)
		if r.coverErr != nil {
			coverErr = errors.Join(coverErr, fmt.Errorf("coverage of %s: %w", r.file, r.coverErr))
		}
		text, ok := report(r, origin, o.Verbose)
		failed = failed || !ok
		printed = printed || text != ""
		if _, err := io.WriteString(o.Out, text); err != nil {
			return err
		}
	}
	o.logf("%d files in %s", len(o.Files), time.Since(start).Round(time.Millisecond))
	if !printed {
		what := "tests, only benchmarks, which -bench runs"
		if o.Bench != nil {
			what = "benchmarks to run"
		}
		_, err := fmt.Fprintln(o.Out, "no "+what)
		return err
	}
	if o.Coverage {
		if coverErr != nil {
			return coverErr
		}
		written := filepath.Join(o.Dev.AppDir, coverageFile)
		if err := covered.write(written); err != nil {
			return err
		}
		if _, err := io.WriteString(o.Out, covered.summary(written)); err != nil {
			return err
		}
	}
	if failed {
		_, err := fmt.Fprintln(o.Out, "FAIL")
		return errors.Join(err, ErrFailed)
	}
	return nil
}

// settleTimeout is how long a page that has ended has to tell of its
// requests that failed.
const settleTimeout = 5 * time.Second

// runFile runs the test file named file in a page of b, and waits until it
// ends, times out or ctx is done.
func (o Options) runFile(ctx context.Context, b *browser.Browser, origin, file string, p *page, reach *reach) fileResult {
	start := time.Now()
	q := url.Values{"file": {file}}
	if o.Run != "" {
		q.Set("run", o.Run)
	}
	r := fileResult{file: file}
	select {
	case <-p.ended: // the server could not serve it, or, with Bench, it has no benchmarks
		r.events, r.requests = p.said()
		r.quiet = o.Bench != nil
		return r
	default:
	}
	listen := requestFailures(p.failed)
	var trace *traceRecorder
	if o.Bench != nil {
		trace = newTraceRecorder()
		listen = trace.listen(listen)
	}
	pg, err := o.open(ctx, b, origin, file, origin+dev.PagePath+"?"+q.Encode(), listen)
	switch {
	case errors.Is(err, browser.ErrNotLoaded):
		reach.opened.happen()
		r.ended, r.notLoaded = err.Error(), true
	case err != nil:
		r.ended = "the browser did not open the page: " + err.Error()
	case o.Bench != nil:
		reach.opened.happen()
		r.ended, r.quiet = o.runBenches(ctx, b, pg, file, p, trace), true
		_ = pg.Close() // not actionable, as below
	default:
		reach.opened.happen()
		var timedOut <-chan time.Time // never, with no timeout
		if o.Timeout > 0 {
			timeout := time.NewTimer(o.Timeout)
			defer timeout.Stop()
			timedOut = timeout.C
		}
		select {
		case <-p.ended:
			// Why a module did not load may come after the page said it ended:
			// the page tells udone's test server over a socket of its own, and
			// the browser tells of the request over CDP. The page sends its
			// events and replies in order, so once a reply comes, the events
			// before it have been heard. The reply says whether the file has
			// benchmarks, as well.
			settle, cancel := context.WithTimeout(ctx, settleTimeout)
			var benches int
			_ = pg.Eval(settle, "import("+jsString(benchModule)+").then((m) => m.count())", &benches) // not actionable: a request's failure goes unsaid
			cancel()
			r.quiet = benches > 0
		case <-timedOut:
			r.ended = fmt.Sprintf("timed out after %s", o.Timeout)
		case <-ctx.Done():
			r.ended = "stopped"
		}
		if o.Coverage && ctx.Err() == nil {
			r.coverage, r.coverErr = takeCoverage(ctx, pg)
		}
		_ = pg.Close() // not actionable: the browser disposes of the page's context when udone disconnects
	}
	r.elapsed = time.Since(start)
	r.events, r.requests = p.said()
	return r
}

// open opens page, the URL of the test file named file, in b. With
// o.Coverage, V8 counts what runs from the first script. With o.Inspect,
// the page waits in the debugger before the file's first statement, once
// the modules it imports have run, and so before its tests: a breakpoint
// udone sets, which DevTools shows as any pause.
func (o Options) open(ctx context.Context, b *browser.Browser, origin, file, page string, listen func(string, json.RawMessage)) (*browser.Page, error) {
	if !o.Inspect && !o.Coverage {
		return b.Open(ctx, page, "", listen)
	}
	pg, err := b.Open(ctx, "about:blank", "", listen)
	if err != nil {
		return nil, err
	}
	if o.Coverage {
		err = startCoverage(ctx, pg)
	}
	if err == nil && o.Inspect {
		err = pg.Call(ctx, "Debugger.enable", nil, nil)
		if err == nil {
			err = pg.Call(ctx, "Debugger.setBreakpointByUrl", map[string]any{"url": origin + "/" + browserPath(file), "lineNumber": 0}, nil)
		}
		if err == nil {
			o.notef("%s waits before its tests: resume it in DevTools, at %s", file, pg.DevToolsURL())
		}
	}
	if err == nil {
		err = pg.Navigate(ctx, page)
	}
	if err != nil {
		return nil, errors.Join(err, pg.Close())
	}
	return pg, nil
}

// browserPath is path as a browser writes it in the URL of a module that
// import() names by it: escaped by the URL standard, which leaves brackets
// and parentheses as they are, where url.URL.EscapedPath does not.
func browserPath(path string) string {
	var out strings.Builder
	for i := range len(path) {
		if c := path[i]; c <= ' ' || c >= 0x7f || strings.IndexByte("\"#<>?^`{}", c) >= 0 {
			fmt.Fprintf(&out, "%%%02X", c)
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

// notef tells Log what the user should know, verbose or not.
func (o Options) notef(format string, args ...any) {
	if o.Log != nil {
		_, _ = fmt.Fprintf(o.Log, "udone test: "+format+"\n", args...) // not actionable: the run goes on
	}
}

// logf tells Log the timings, with Verbose.
func (o Options) logf(format string, args ...any) {
	if o.Verbose {
		o.notef(format, args...)
	}
}

// requestFailures is a listener of a page's Network events that tells
// failed of each request that fails, but those the page canceled, as
// "url: net::ERR_…": why a module did not load when the server saw nothing
// wrong.
func requestFailures(failed func(string)) func(method string, params json.RawMessage) {
	urls := map[string]string{} // by request; the listener is called one event at a time
	return func(method string, params json.RawMessage) {
		var e struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL string `json:"url"`
			} `json:"request"`
			ErrorText string `json:"errorText"`
			Canceled  bool   `json:"canceled"`
		}
		switch method {
		case "Network.requestWillBeSent":
			if json.Unmarshal(params, &e) == nil {
				urls[e.RequestID] = e.Request.URL
			}
		case "Network.loadingFinished":
			if json.Unmarshal(params, &e) == nil {
				delete(urls, e.RequestID)
			}
		case "Network.loadingFailed":
			if json.Unmarshal(params, &e) == nil && !e.Canceled {
				failed(urls[e.RequestID] + ": " + e.ErrorText)
				delete(urls, e.RequestID)
			}
		}
	}
}
