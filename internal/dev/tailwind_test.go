package dev

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/fstest"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_Source_Tailwind(t *testing.T) {
	app := fstest.MapFS{
		"index.html":    {Data: []byte(`<link rel="stylesheet" href="/src/index.css"><link rel="stylesheet" href="/src/plain.css">`)},
		"src/app.css":   {Data: []byte(`@import "tailwindcss";`)},
		"src/index.css": {Data: []byte(`@import "./app.css";`)},
		"src/plain.css": {Data: []byte(`p { color: red }`)},
	}
	tests := map[string]struct {
		plugin bool
		path   string
		status int
		body   string
	}{
		"compiled":           {plugin: true, path: "/src/app.css", status: http.StatusOK, body: "/* tailwind of src/app.css */"},
		"through an @import": {plugin: true, path: "/src/index.css", status: http.StatusOK, body: "/* tailwind of src/index.css */"},
		"plain CSS as it is": {plugin: true, path: "/src/plain.css", status: http.StatusOK, body: "p { color: red }"},
		"without the plugin": {path: "/src/app.css", status: http.StatusInternalServerError, body: `run udone tidy, which turns on the "tailwind" plugin`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := &server{app: app, imports: &mapping{}, log: slog.New(slog.DiscardHandler)}
			if tt.plugin {
				ctx, cancel := context.WithCancel(t.Context())
				s.sheets = testSheets(ctx, &fakeStyles{}, nil)
				defer func() { cancel(); s.sheets.wait() }()
			}
			w := httptest.NewRecorder()

			s.source(w, httptest.NewRequest(http.MethodGet, tt.path, nil))

			assert.Equal(t, tt.status, w.Code)
			assert.Contains(t, w.Body.String(), tt.body)
		})
	}
}

// A font of a package's sheet that Tailwind inlined is pointed at where dev
// serves the package's files (#499).
func TestServer_Source_TailwindPackageURLs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := fstest.MapFS{
			"index.html":    {Data: []byte(`<link rel="stylesheet" href="/src/index.css">`)},
			"src/index.css": {Data: []byte(`@import "greet"; @import "tailwindcss";`)},
		}
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{steps: make(chan step, 1)}
		styles.steps <- step{css: `@font-face{src:url("udone-package:greet@1.0.0/files/font.woff2")}`}
		s := &server{app: app, imports: &mapping{}, prefix: "/@udone/npm/", log: slog.New(slog.DiscardHandler), sheets: testSheets(ctx, styles, nil)}
		defer func() { cancel(); s.sheets.wait() }()
		w := httptest.NewRecorder()

		s.source(w, httptest.NewRequest(http.MethodGet, "/src/index.css", nil))

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, `@font-face{src:url("/@udone/npm/greet@1.0.0/files/font.woff2")}`, w.Body.String())
	})
}

func TestSheets_CSS(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{steps: make(chan step)}
		changed := &recorded{}
		ss := testSheets(ctx, styles, changed)
		defer func() { cancel(); ss.wait() }()

		go func() { styles.steps <- step{css: "a"} }()
		css, err := ss.css(ctx, "src/app.css")
		require.NoError(t, err)
		assert.Equal(t, "a", string(css), "the first build")
		assert.Empty(t, changed.names(), "the page waits for the first build, so it is not told of it")

		styles.steps <- step{css: "a"}
		synctest.Wait()
		assert.Empty(t, changed.names(), "a build with the same classes")

		styles.steps <- step{css: "b"}
		synctest.Wait()
		assert.Equal(t, []string{"src/app.css"}, changed.names(), "a build with new classes")

		styles.steps <- step{err: errors.New("broken")}
		synctest.Wait()
		css, err = ss.css(ctx, "src/app.css")
		require.NoError(t, err)
		assert.Equal(t, "b", string(css), "a failed build leaves the last CSS")
		assert.Equal(t, []bool{false}, styles.watched(), "one Tailwind for the sheet")
	})
}

func TestSheets_CSS_FirstBuildFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{steps: make(chan step)}
		changed := &recorded{}
		ss := testSheets(ctx, styles, changed)
		defer func() { cancel(); ss.wait() }()

		go func() { styles.steps <- step{err: errors.New("broken")} }()
		_, err := ss.css(ctx, "src/app.css")
		assert.EqualError(t, err, "broken")

		styles.steps <- step{css: "fixed"}
		synctest.Wait()
		css, err := ss.css(ctx, "src/app.css")
		require.NoError(t, err)
		assert.Equal(t, "fixed", string(css))
		assert.Equal(t, []string{"src/app.css"}, changed.names(), "the page had the error, so it is told")
	})
}

func TestSheets_CSS_TailwindDoesNotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{err: errors.New("no Tailwind")}
		ss := testSheets(ctx, styles, nil)
		defer func() { cancel(); ss.wait() }()

		_, err := ss.css(ctx, "src/app.css")
		assert.EqualError(t, err, "no Tailwind")
		synctest.Wait()
		_, err = ss.css(ctx, "src/app.css")
		assert.EqualError(t, err, "no Tailwind")

		assert.Equal(t, []bool{false, false}, styles.watched(), "each request tries again")
	})
}

func TestSheets_UsePolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{}
		ss := testSheets(ctx, styles, nil)
		defer func() { cancel(); ss.wait() }()
		_, err := ss.css(ctx, "src/app.css")
		require.NoError(t, err)

		ss.usePolling()
		ss.usePolling()
		synctest.Wait()
		_, err = ss.css(ctx, "src/other.css")
		require.NoError(t, err)

		assert.Equal(t, []bool{false, true, true}, styles.watched(), "started again once with polling, and the next with it")
	})
}

func TestSheets_Keep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{}
		ss := testSheets(ctx, styles, nil)
		defer func() { cancel(); ss.wait() }()
		for _, name := range []string{"src/app.css", "src/gone.css"} {
			_, err := ss.css(ctx, name)
			require.NoError(t, err)
		}

		ss.keep(func(name string) bool { return name == "src/app.css" })
		synctest.Wait()

		assert.Equal(t, []string{"src/app.css"}, keys(ss))
	})
}

// A request that waits for a sheet's first build gets it from the Tailwind
// that polls, which starts in place of the one it waited for.
func TestSheets_UsePolling_BeforeFirstBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{steps: make(chan step)}
		ss := testSheets(ctx, styles, nil)
		defer func() { cancel(); ss.wait() }()
		var css []byte
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			css, err = ss.css(ctx, "src/app.css")
		}()
		synctest.Wait()

		ss.usePolling()
		synctest.Wait()
		styles.steps <- step{css: "polled"}
		<-done

		require.NoError(t, err)
		assert.Equal(t, "polled", string(css))
		assert.Equal(t, []bool{false, true}, styles.watched())
	})
}

// A request that waits for a sheet's first build is not left waiting when
// the sheet is no longer used.
func TestSheets_Keep_BeforeFirstBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{steps: make(chan step)}
		ss := testSheets(ctx, styles, nil)
		defer func() { cancel(); ss.wait() }()
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, err = ss.css(ctx, "src/app.css")
		}()
		synctest.Wait()

		ss.keep(func(string) bool { return false })
		<-done

		assert.EqualError(t, err, "tailwindcss src/app.css stopped")
	})
}

// What a Tailwind that was stopped builds still, before it ends, is not the
// sheet's: the page is not told of it.
func TestSheets_Built_StaleWatcherIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		styles := &fakeStyles{steps: make(chan step)}
		changed := &recorded{}
		ss := testSheets(ctx, styles, changed)
		defer func() { cancel(); ss.wait() }()
		go func() { styles.steps <- step{css: "first"} }()
		_, err := ss.css(ctx, "src/app.css")
		require.NoError(t, err)
		ss.mu.Lock()
		stale := ss.running["src/app.css"]
		ss.mu.Unlock()

		ss.usePolling()
		ss.built("src/app.css", stale, []byte("late"))

		assert.Empty(t, changed.names())
	})
}

// testSheets runs Tailwind by styles until ctx is done, telling changed, if
// not nil, of the sheets whose CSS changed.
func testSheets(ctx context.Context, styles styleWatcher, changed *recorded) *sheets {
	ss := &sheets{ctx: ctx, watcher: styles, log: slog.New(slog.DiscardHandler), running: map[string]*sheet{}, changed: func(string) {}}
	if changed != nil {
		ss.changed = changed.add
	}
	return ss
}

// recorded keeps the names it is given, from any goroutine.
type recorded struct {
	mu   sync.Mutex
	list []string
}

func (r *recorded) add(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, name)
}

func (r *recorded) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.list...)
}

func keys(ss *sheets) []string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var names []string
	for name := range ss.running {
		names = append(names, name)
	}
	return names
}
