package dev

import (
	"context"
	"crypto/sha256"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/testapi"
)

// Tests make Serve the server of udone test: it serves the test files too,
// and a page that runs one, with an import map that covers what the tests
// import. It neither watches the app nor writes its js.importmap.json.
type Tests struct {
	// Files are the test files, relative to the app and slash-separated.
	Files []string
	// Report receives what the page running file says, as the page says it,
	// from the goroutine of that page's WebSocket.
	Report func(file string, e testapi.Event)
	// Ready is called once the server answers.
	Ready func()
	// Bench makes the pages load the files to run their benchmarks, not
	// their tests, cross-origin isolated (COOP and COEP). A file that cannot
	// have benchmarks is reported done at once.
	Bench bool
}

// PagePath is the page that runs the test file named by its query's file,
// and only its tests whose names match the regular expression run, if any.
const PagePath = "/@udone/test/page"

// devToolsProbe is where DevTools, open on a page as udone test -inspect
// opens it, asks whether the server maps the page to files on disk. The
// test server does not, which is not a failure to log.
const devToolsProbe = "/.well-known/appspecific/com.chrome.devtools.json"

// forTests makes the import map the tests need, from the packages of the
// lock unpacked in pkgDir, which it fetches first. A test it cannot cover
// is reported as one that does not load.
func (m *mapping) forTests(ctx context.Context, t *Tests) error {
	if m.pkgDir == "" {
		return errors.New("udone test needs the cache: the browser loads every package from it")
	}
	if err := m.fetcher.Fetch(ctx, m.cacheDir, m.pkgDir, m.packages); err != nil {
		return err
	}
	made, skipped, err := importmap.MakeTests(ctx, m.c, m.appDir, m.pkgDir, m.packages, m.declared.JSR(), m.declared.Udone.Plugins, t.Files)
	if err != nil {
		return err
	}
	for file, err := range skipped {
		t.Report(file, testapi.Event{Type: "load", Error: &testapi.Error{Message: err.Error()}})
		t.Report(file, testapi.Event{Type: "done"})
	}
	if t.Bench {
		// A file that, with all it imports, takes no bench from udone:test
		// registers no benchmark: it gets no page.
		for file, names := range made.TestNames {
			if !slices.Contains(names, "bench") && !slices.Contains(names, importmap.WholeModule) {
				t.Report(file, testapi.Event{Type: "done"})
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.made.Map = *made
	return nil
}

// handleTests adds what udone test needs to mux.
func (s *server) handleTests(mux *http.ServeMux, t *Tests, prefix string) {
	mux.HandleFunc("GET /@udone/"+testapi.Path, func(w http.ResponseWriter, _ *http.Request) {
		module(w, string(testapi.JS))
	})
	mux.HandleFunc("GET /@udone/"+testapi.BenchPath, func(w http.ResponseWriter, _ *http.Request) {
		module(w, string(testapi.BenchJS))
	})
	mux.HandleFunc("GET "+PagePath, func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("file")
		if !slices.Contains(t.Files, file) {
			http.Error(w, quote(file)+" is not a test udone test runs", http.StatusNotFound)
			return
		}
		head, err := s.imports.head(prefix, "/@udone/")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = io.WriteString(w, testPage(head, file, r.URL.Query().Get("run"), t.Bench)) // not actionable: the page has gone
	})
	mux.HandleFunc("GET /@udone/test/ws", func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("file")
		if !slices.Contains(t.Files, file) {
			http.Error(w, quote(file)+" is not a test udone test runs", http.StatusNotFound)
			return
		}
		conn, err := websocket.Accept(w, r, nil) // rejects other origins
		if err != nil {
			return // Accept has answered the request
		}
		defer conn.CloseNow() //nolint:errcheck // the page has gone either way
		conn.SetReadLimit(-1) // a stack, or what a test logs, can be long
		t.Report(file, testapi.Event{Type: "open"})
		// Read until the page goes, done or not: an error after done, as one
		// a timer throws, fails the file too.
		for {
			var e testapi.Event
			if err := wsjson.Read(r.Context(), conn, &e); err != nil {
				t.Report(file, testapi.Event{Type: "closed"})
				return
			}
			origin := r.Header.Get("Origin")
			e.Text = s.stack(r.Context(), origin, e.Text)
			if e.Error != nil {
				e.Error.Stack = s.stack(r.Context(), origin, e.Error.Stack)
			}
			t.Report(file, e)
		}
	})
}

// isolate makes a page that w answers with cross-origin isolated, where
// performance.now is precise to 5 µs, not 100. Every answer needs it, not the
// page's alone: an isolated page takes no worker whose script lacks it.
// credentialless, not require-corp, lets the page load from other origins
// what needs no credentials.
func isolate(w http.ResponseWriter) {
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
}

// testPage is the page that runs the test file named file, with head, the
// import map, in its head: its tests, or, for bench, none, only loading it.
func testPage(head, file, run string, bench bool) string {
	args := quote(file) + `, ` + quote(run)
	if bench {
		args += ", false"
	}
	return "<!doctype html>\n<html><head><meta charset=\"utf-8\"><link rel=\"icon\" href=\"data:,\"><title>" + html.EscapeString(file) + "</title>" + head +
		`<script type="module">import { runFile } from "/@udone/` + testapi.Path + `"; runFile(` + args + `);</script>` +
		"</head><body></body></html>\n"
}

// servesTest reports whether the server serves name, a test, as udone
// test's does.
func (s *server) servesTest(name string) bool {
	return s.tests != nil && slices.Contains(s.tests.Files, name)
}

// wrapWorkerPrelude wraps a worker script with an implicit import (or
// importScripts for classic workers) of the same-origin module named by
// __udone_prelude on the first line (preserving line numbers). Without
// __udone_prelude, it returns code as it is.
func wrapWorkerPrelude(code string, q url.Values) (string, error) {
	prelude := q.Get("__udone_prelude")
	if prelude == "" {
		return code, nil
	}
	if !validPreludePath(prelude) {
		return "", errors.New("invalid __udone_prelude parameter")
	}
	stmt := `import ` + quote(prelude) + `;`
	if q.Get("__udone_prelude_classic") == "1" {
		stmt = `importScripts(` + quote(prelude) + `);`
	}
	return stmt + code, nil
}

func validPreludePath(p string) bool {
	if len(p) > 256 {
		return false
	}
	if !strings.HasPrefix(p, "/src/") && !strings.HasPrefix(p, "/@udone/npm/") {
		return false
	}
	if strings.Contains(p, "..") || path.Clean(p) != p {
		return false
	}
	if !strings.HasSuffix(p, ".js") && !strings.HasSuffix(p, ".mjs") && !strings.HasSuffix(p, ".ts") {
		return false
	}
	for i := range len(p) {
		c := p[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '.' && c != '_' && c != '/' && c != '@' && c != '+' && c != '-' {
			return false
		}
	}
	return true
}

// failures logs the requests answered with an error, and those abandoned.
type failures struct {
	http.ResponseWriter
	log      *slog.Logger
	path     string
	answered bool
	cut      bool // a write failed: the browser got part of the answer
}

func (f *failures) WriteHeader(status int) {
	f.answered = true
	if status >= http.StatusBadRequest {
		f.log.Warn("request failed", "path", f.path, "status", status)
	}
	f.ResponseWriter.WriteHeader(status)
}

func (f *failures) Write(b []byte) (int, error) {
	f.answered = true
	n, err := f.ResponseWriter.Write(b)
	if err != nil && !f.cut {
		f.cut = true
		f.log.Warn("answer cut short", "path", f.path, "err", err)
	}
	return n, err
}

// Unwrap lets the WebSocket take the connection over.
func (f *failures) Unwrap() http.ResponseWriter { return f.ResponseWriter }

// compileOnce compiles each module once for udone test, whose app does not
// change while it runs: the walk that makes the import map and every page
// get the same compile of a file, keyed by its name and its content. A
// compile runs under ctx, the server's, not under the request that asked
// first, so that a page that gives up on a module cancels nothing that
// another page waits for.
type compileOnce struct {
	ctx context.Context
	c   compiler

	mu       sync.Mutex
	compiles map[compileKey]*compile
}

type compileKey struct {
	name string
	sum  [sha256.Size]byte
}

// compile is a compile of one file, done when done is closed.
type compile struct {
	done chan struct{}
	code string
	err  error
}

func newCompileOnce(ctx context.Context, c compiler) *compileOnce {
	return &compileOnce{ctx: ctx, c: c, compiles: map[compileKey]*compile{}}
}

// Compile returns the compile of source, starting it unless it has been;
// it stops waiting when ctx is done, but the compile goes on.
func (o *compileOnce) Compile(ctx context.Context, name string, source []byte) (string, error) {
	key := compileKey{name: name, sum: sha256.Sum256(source)}
	o.mu.Lock()
	c, ok := o.compiles[key]
	if !ok {
		c = &compile{done: make(chan struct{})}
		o.compiles[key] = c
		source := slices.Clone(source)
		go func() {
			defer close(c.done)
			c.code, c.err = o.c.Compile(o.ctx, name, source)
		}()
	}
	o.mu.Unlock()
	select {
	case <-c.done:
		return c.code, c.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// abandoned logs the request if the page gave up on it before it was
// answered, and why: a module a page gives up on fails its test file.
func (f *failures) abandoned(serverCtx context.Context, r *http.Request, start time.Time) {
	err := r.Context().Err()
	if f.answered || err == nil || serverCtx.Err() != nil {
		return // answered, or the server is stopping
	}
	why := "the browser closed the connection"
	if errors.Is(err, context.DeadlineExceeded) {
		why = "timed out"
	}
	f.log.Warn("request abandoned", "path", f.path, "why", why, "cause", context.Cause(r.Context()),
		"after", time.Since(start).Round(time.Millisecond))
}
