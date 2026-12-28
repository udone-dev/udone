package dev

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/testapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reports holds what Tests.Report was given, by file.
type reports struct {
	mu     sync.Mutex
	events map[string][]testapi.Event
}

func (r *reports) add(file string, e testapi.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events[file] = append(r.events[file], e)
}

func (r *reports) of(file string) []testapi.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.events[file]
}

func TestServe_Tests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// Only the test imports greet: the app's own record would not have it.
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = () => "hi";`,
	})
	app := apptest.App(t, map[string]string{
		"index.html":         `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":        `export const main = 1;`,
		"src/a_test.ts":      `import { test } from "udone:test"; import { hello } from "greet"; import "./fake_test.ts"; test("hi", () => { hello(); });`,
		"src/fake_test.ts":   `export const fake = 1; export const hot = import.meta.hot;`,
		"src/broken_test.ts": `import "missing";`,
	})
	files := []string{"src/a_test.ts", "src/broken_test.ts", "src/fake_test.ts"}
	got := &reports{events: map[string][]testapi.Event{}}
	ready := make(chan struct{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	cache := t.TempDir()
	served := make(chan error, 1)
	c := &fakeCompiler{c: jsx.Compiler{}}
	go func() {
		served <- Serve(ctx, ln, Options{
			Compiler: c, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{greet}, Declared: npm.Manifest{DevDependencies: map[string]string{"greet": "^1.0.0"}},
			Log:   slog.New(slog.DiscardHandler),
			Tests: &Tests{Files: files, Report: got.add, Ready: func() { close(ready) }},
		})
	}()
	select {
	case <-ready:
	case err := <-served:
		require.NoError(t, err)
	}
	base := "http://" + ln.Addr().String()
	walked := c.compiled.Load()

	status, _, page := testGet(t, ctx, base+PagePath+"?file=src/a_test.ts&run=hi")
	assert.Equal(t, 200, status)
	assert.Contains(t, page, `"udone:test":"/@udone/test.js"`)
	assert.Contains(t, page, `"greet":"/@udone/npm/greet@1.0.0/index.js"`, "what only the tests import is mapped")
	assert.Contains(t, page, `runFile("src/a_test.ts", "hi")`)

	status, contentType, module := testGet(t, ctx, base+"/@udone/test.js")
	assert.Equal(t, 200, status)
	assert.Equal(t, "text/javascript; charset=utf-8", contentType)
	assert.Contains(t, module, "export function test(")
	assert.Contains(t, module, `export { bench } from "./bench.js";`)
	status, _, module = testGet(t, ctx, base+"/@udone/bench.js")
	assert.Equal(t, 200, status)
	assert.Contains(t, module, "export function bench(")

	status, _, code := testGet(t, ctx, base+"/src/a_test.ts")
	assert.Equal(t, 200, status, code)
	assert.Contains(t, code, `"./fake_test.ts"`, "a test may import a helper named as a test")
	status, _, code = testGet(t, ctx, base+"/src/fake_test.ts")
	assert.Equal(t, 200, status, code)
	assert.NotContains(t, code, "/@udone/client", "a test is not hot: its page needs no HMR client")
	status, _, _ = testGet(t, ctx, base+"/src/a_test.ts")
	assert.Equal(t, 200, status)
	assert.Equal(t, walked, c.compiled.Load(), "the pages get the walk's compiles")

	status, _, _ = testGet(t, ctx, base+PagePath+"?file=src/main.ts")
	assert.Equal(t, 404, status, "only a test has a page")

	assert.Equal(t, []testapi.Event{
		{Type: "load", Error: &testapi.Error{Message: `src/broken_test.ts:1: Could not resolve "missing"`}},
		{Type: "done"},
	}, got.of("src/broken_test.ts"), "a test the walk fails on is reported, and the others run")

	conn, _, err := websocket.Dial(ctx, strings.Replace(base, "http", "ws", 1)+"/@udone/test/ws?file=src/a_test.ts", nil) //nolint:bodyclose // the library closes it
	require.NoError(t, err)
	sent := []testapi.Event{
		{Type: "start", Name: "hi"}, {Type: "pass", Name: "hi", Ms: 1}, {Type: "done"},
		{Type: "uncaught", Error: &testapi.Error{Message: "Error: from a timer"}},
	}
	for _, e := range sent {
		require.NoError(t, wsjson.Write(ctx, conn, e))
	}
	require.NoError(t, conn.Close(websocket.StatusNormalClosure, ""))
	assert.Eventually(t, func() bool { return len(got.of("src/a_test.ts")) == len(sent)+2 }, 10*time.Second, 10*time.Millisecond)
	want := append(append([]testapi.Event{{Type: "open"}}, sent...), testapi.Event{Type: "closed"})
	assert.Equal(t, want, got.of("src/a_test.ts"), "what comes after done is reported too, until the page goes")

	_, err = os.Stat(filepath.Join(app, "js.importmap.json"))
	assert.ErrorIs(t, err, os.ErrNotExist, "udone test does not write the app's record")
	cancel()
	assert.NoError(t, <-served)
}

func TestServe_Tests_BrokenHelper(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	app := apptest.App(t, map[string]string{
		"index.html":    `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":   `export const main = 1;`,
		"src/fake.ts":   `import "missing";`,
		"src/a_test.ts": `import "./fake.ts";`,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	cache := t.TempDir()

	err = Serve(ctx, ln, Options{
		Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
		LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		Tests: &Tests{Files: []string{"src/a_test.ts"}, Report: func(string, testapi.Event) {}, Ready: func() {}},
	})

	assert.EqualError(t, err, `src/fake.ts:1: Could not resolve "missing"`, "a helper that fails the walk fails it all, and is named")
}

// TestServe_Tests_Refresh serves a component to a test in an app with the
// react-refresh plugin: the test's page has no Fast Refresh runtime, so the
// component is compiled without what registers it with one.
func TestServe_Tests_Refresh(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	app := apptest.App(t, map[string]string{
		"index.html":     `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":    `export const main = 1;`,
		"src/Hello.tsx":  `export function Hello() { return <p>hi</p>; }`,
		"src/a_test.tsx": `import { Hello } from "./Hello.tsx"; export const a = <Hello />;`,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	cache := t.TempDir()
	ready := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, ln, Options{
			Compiler: jsx.Compiler{Refresh: true}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
			Tests: &Tests{Files: []string{"src/a_test.tsx"}, Report: func(string, testapi.Event) {}, Ready: func() { close(ready) }},
		})
	}()
	select {
	case <-ready:
	case err := <-served:
		require.NoError(t, err)
	}

	status, _, code := testGet(t, ctx, "http://"+ln.Addr().String()+"/src/Hello.tsx")

	assert.Equal(t, 200, status, code)
	assert.Contains(t, code, "function Hello(")
	assert.NotContains(t, code, "__udoneRefresh")
	cancel()
	assert.NoError(t, <-served)
}

// TestServe_Tests_DevToolsProbe asks for what DevTools asks every page's
// server for, which the test server lacks without logging it as a failure.
func TestServe_Tests_DevToolsProbe(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	app := apptest.App(t, map[string]string{
		"index.html":    `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":   `export const main = 1;`,
		"src/a_test.ts": `export const a = 1;`,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	cache := t.TempDir()
	var logged bytes.Buffer
	ready := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, ln, Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.NewTextHandler(&logged, nil)),
			Tests: &Tests{Files: []string{"src/a_test.ts"}, Report: func(string, testapi.Event) {}, Ready: func() { close(ready) }},
		})
	}()
	select {
	case <-ready:
	case err := <-served:
		require.NoError(t, err)
	}
	base := "http://" + ln.Addr().String()

	probe, _, _ := testGet(t, ctx, base+devToolsProbe)
	missing, _, _ := testGet(t, ctx, base+"/src/missing.ts")

	assert.Equal(t, 404, probe)
	assert.Equal(t, 404, missing)
	cancel()
	assert.NoError(t, <-served)
	assert.NotContains(t, logged.String(), "com.chrome.devtools.json")
	assert.Contains(t, logged.String(), "path=/src/missing.ts", "what else fails is logged")
}

func TestServe_Tests_NotServedByDev(t *testing.T) {
	s := &server{}

	assert.False(t, s.servesTest("src/a_test.ts"))
	s.tests = &Tests{Files: []string{"src/a_test.ts"}}
	assert.True(t, s.servesTest("src/a_test.ts"))
	assert.False(t, s.servesTest("src/b_test.ts"), "not one udone test found")
	assert.False(t, s.servesTest("src/a.ts"))
}

// blockingCompiler compiles once release is closed, under the context it
// was given, and counts the files it was given.
type blockingCompiler struct {
	release  chan struct{}
	compiled atomic.Int32
	ctxErr   atomic.Value // what the last compile's context said when it ended
}

func (b *blockingCompiler) Compile(ctx context.Context, name string, source []byte) (string, error) {
	b.compiled.Add(1)
	<-b.release
	b.ctxErr.Store(fmt.Sprint(ctx.Err()))
	return name + ":" + string(source), nil
}

func TestCompileOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &blockingCompiler{release: make(chan struct{})}
		o := newCompileOnce(t.Context(), b)
		gaveUp, giveUp := context.WithCancel(t.Context())
		first := make(chan error, 1)
		go func() {
			_, err := o.Compile(gaveUp, "a.ts", []byte("a"))
			first <- err
		}()
		synctest.Wait() // the page that gives up asked first
		second := make(chan string, 1)
		go func() {
			code, err := o.Compile(t.Context(), "a.ts", []byte("a"))
			assert.NoError(t, err)
			second <- code
		}()
		synctest.Wait()

		giveUp()
		assert.ErrorIs(t, <-first, context.Canceled, "a page that gives up stops waiting")
		close(b.release)
		assert.Equal(t, "a.ts:a", <-second, "and the page that waits gets the compile")
		assert.Equal(t, "<nil>", b.ctxErr.Load(), "which the page that gave up did not cancel")
		assert.Equal(t, int32(1), b.compiled.Load(), "both asked for one compile")

		code, err := o.Compile(t.Context(), "a.ts", []byte("a"))
		require.NoError(t, err)
		assert.Equal(t, "a.ts:a", code)
		assert.Equal(t, int32(1), b.compiled.Load(), "a file compiled is not compiled again")

		code, err = o.Compile(t.Context(), "a.ts", []byte("b"))
		require.NoError(t, err)
		assert.Equal(t, "a.ts:b", code)
		code, err = o.Compile(t.Context(), "b.ts", []byte("b"))
		require.NoError(t, err)
		assert.Equal(t, "b.ts:b", code)
		assert.Equal(t, int32(3), b.compiled.Load(), "another content, or another name, is another compile")
	})
}

func TestFailures_Abandoned(t *testing.T) {
	deadline, cancelDeadline := context.WithDeadline(t.Context(), time.Now())
	defer cancelDeadline()
	closed, closeConn := context.WithCancel(t.Context())
	closeConn()
	stopped, stop := context.WithCancel(t.Context())
	stop()
	tests := map[string]struct {
		reqCtx    context.Context
		serverCtx context.Context
		answer    bool
		want      string
	}{
		"browser closed the connection": {reqCtx: closed, serverCtx: t.Context(), want: "why=\"the browser closed the connection\""},
		"timed out":                     {reqCtx: deadline, serverCtx: t.Context(), want: "why=\"timed out\""},
		"answered before":               {reqCtx: closed, serverCtx: t.Context(), answer: true},
		"waiting":                       {reqCtx: t.Context(), serverCtx: t.Context()},
		"server stopping":               {reqCtx: closed, serverCtx: stopped},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			f := &failures{ResponseWriter: httptest.NewRecorder(), log: slog.New(slog.NewTextHandler(&logged, nil)), path: "/src/a.ts"}
			r := httptest.NewRequestWithContext(tt.reqCtx, http.MethodGet, "/src/a.ts", nil)
			if tt.answer {
				_, err := f.Write([]byte("ok"))
				require.NoError(t, err)
			}

			f.abandoned(tt.serverCtx, r, time.Now())

			if tt.want == "" {
				assert.Empty(t, logged.String())
				return
			}
			assert.Contains(t, logged.String(), `msg="request abandoned" path=/src/a.ts`)
			assert.Contains(t, logged.String(), tt.want)
		})
	}
}

// brokenWriter is a response whose connection has gone.
type brokenWriter struct{ *httptest.ResponseRecorder }

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestFailures_CutShort(t *testing.T) {
	var logged bytes.Buffer
	f := &failures{ResponseWriter: brokenWriter{httptest.NewRecorder()}, log: slog.New(slog.NewTextHandler(&logged, nil)), path: "/src/a.ts"}

	_, err := f.Write([]byte("export"))
	assert.Error(t, err)
	_, err = f.Write([]byte(" const a = 1;"))
	assert.Error(t, err)

	assert.Equal(t, 1, strings.Count(logged.String(), `msg="answer cut short" path=/src/a.ts err="connection reset"`), logged.String())
}

func TestWrapWorkerPrelude(t *testing.T) {
	longPath := "/src/" + strings.Repeat("a", 256) + ".js"
	tests := map[string]struct {
		query   url.Values
		want    string
		wantErr bool
	}{
		"absent":         {query: url.Values{}, want: "body"},
		"module":         {query: url.Values{"__udone_prelude": {"/src/p.js"}}, want: `import "/src/p.js";body`},
		"scoped package": {query: url.Values{"__udone_prelude": {"/@udone/npm/@scope/pkg@1.0.0/src/p.js"}}, want: `import "/@udone/npm/@scope/pkg@1.0.0/src/p.js";body`},
		"classic":        {query: url.Values{"__udone_prelude": {"/src/p.js"}, "__udone_prelude_classic": {"1"}}, want: `importScripts("/src/p.js");body`},
		"mjs":            {query: url.Values{"__udone_prelude": {"/src/p.mjs"}}, want: `import "/src/p.mjs";body`},
		"ts":             {query: url.Values{"__udone_prelude": {"/src/p.ts"}}, want: `import "/src/p.ts";body`},
		"too long":       {query: url.Values{"__udone_prelude": {longPath}}, wantErr: true},
		"dotdot":         {query: url.Values{"__udone_prelude": {"/src/../a.js"}}, wantErr: true},
		"dot segment":    {query: url.Values{"__udone_prelude": {"/src/./a.js"}}, wantErr: true},
		"double slash":   {query: url.Values{"__udone_prelude": {"/src//a.js"}}, wantErr: true},
		"wrong prefix":   {query: url.Values{"__udone_prelude": {"/other/a.js"}}, wantErr: true},
		"missing ext":    {query: url.Values{"__udone_prelude": {"/src/a"}}, wantErr: true},
		"unsafe chars":   {query: url.Values{"__udone_prelude": {`/src/bad";alert(1).js`}}, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := wrapWorkerPrelude("body", tt.query)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestServe_Tests_WorkerPrelude(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	app := apptest.App(t, map[string]string{
		"index.html":    `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":   `export const main = 1;`,
		"src/worker.ts": `export const w = 1;`,
		"src/a_test.ts": `import { test } from "udone:test"; test("ok", () => {});`,
	})
	serve := func(t *testing.T, withTests bool) string {
		t.Helper()
		subCtx, subCancel := context.WithCancel(ctx)
		ready := make(chan struct{})
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		cache := t.TempDir()
		opts := Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		}
		if withTests {
			opts.Tests = &Tests{Files: []string{"src/a_test.ts"}, Report: func(string, testapi.Event) {}, Ready: func() { close(ready) }}
		} else {
			close(ready)
		}
		served := make(chan error, 1)
		go func() { served <- Serve(subCtx, ln, opts) }()
		t.Cleanup(func() {
			subCancel()
			assert.NoError(t, <-served)
		})
		select {
		case <-ready:
		case err := <-served:
			require.NoError(t, err)
		}
		return "http://" + ln.Addr().String()
	}

	t.Run("test mode", func(t *testing.T) {
		base := serve(t, true)

		// Request wrapped FIRST, then unwrapped SECOND, to prove compileOnce stays unpolluted.
		status, _, wrapped := testGet(t, ctx, base+"/src/worker.ts?__udone_prelude=/src/prelude.js")
		assert.Equal(t, 200, status)
		assert.True(t, strings.HasPrefix(wrapped, `import "/src/prelude.js";`))
		assert.NotContains(t, wrapped, "__udonePreludeReady")

		status, _, clean := testGet(t, ctx, base+"/src/worker.ts")
		assert.Equal(t, 200, status)
		assert.NotContains(t, clean, `import "/src/prelude.js";`, "compileOnce cache must stay clean for unwrapped requests")
		assert.Equal(t, strings.Count(clean, "\n"), strings.Count(wrapped, "\n"), "prelude preserves line numbers")

		status, _, pkgWrapped := testGet(t, ctx, base+"/src/worker.ts?__udone_prelude=/@udone/npm/synctest@0.2.0/src/worker_prelude.js")
		assert.Equal(t, 200, status)
		assert.True(t, strings.HasPrefix(pkgWrapped, `import "/@udone/npm/synctest@0.2.0/src/worker_prelude.js";`))

		status, _, classic := testGet(t, ctx, base+"/src/worker.ts?__udone_prelude=/src/prelude.js&__udone_prelude_classic=1")
		assert.Equal(t, 200, status)
		assert.True(t, strings.HasPrefix(classic, `importScripts("/src/prelude.js");`))

		status, _, _ = testGet(t, ctx, base+"/src/worker.ts?__udone_prelude="+url.QueryEscape("/src/../etc/passwd.js"))
		assert.Equal(t, 400, status)
	})

	t.Run("dev mode ignores __udone_prelude", func(t *testing.T) {
		base := serve(t, false)

		status, _, got := testGet(t, ctx, base+"/src/main.ts?__udone_prelude=/src/prelude.js")
		assert.Equal(t, 200, status)
		assert.NotContains(t, got, `import "/src/prelude.js";`)
	})
}
