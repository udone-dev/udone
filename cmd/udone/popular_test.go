package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// popularApps are the apps of testdata/popular, whose README.md says what
// each stands for, by the link that leads to an app's second page and what,
// in JavaScript, holds only there. Each has a button on both pages that
// counts its clicks. sources are what script-src needs besides the build's.
var popularApps = map[string]struct {
	link, shown string
	sources     []string
}{
	"react-router": {link: "/about", shown: `document.querySelector("h1")?.textContent === "About"`},
	// recharts' decimal.js-light is CommonJS that is not strict (#657).
	"shadcn":          {link: "/chart", shown: `document.querySelectorAll(".recharts-bar-rectangle path").length === 6`, sources: []string{"'unsafe-eval'"}},
	"solid":           {link: "/about", shown: `document.querySelector("h1")?.textContent === "About"`},
	"tanstack-router": {link: "/about", shown: `document.querySelector("h3")?.textContent === "About"`},
}

// TestPopular tidies, checks and builds apps written as popular templates and
// guides write them, with the packages of their js.lock, and uses each in a
// browser. So a failure is udone's: npm has not changed under it.
//
// It is skipped where TestReleased is.
func TestPopular(t *testing.T) {
	for name := range popularApps {
		t.Run(name, func(t *testing.T) {
			app := popularApp(t, name)
			lock, err := os.ReadFile(filepath.Join(app, "js.lock"))
			require.NoError(t, err)

			usePopular(t, name, app)

			got, err := os.ReadFile(filepath.Join(app, "js.lock"))
			require.NoError(t, err)
			assert.Equal(t, string(lock), string(got), "the app keeps the packages it was locked to")
		})
	}
}

// TestPopular_Smoke does the same with no js.lock, as in an app made today:
// with the newest packages that package.json allows. A release on npm can
// fail it with no change in udone, so it runs only with UDONE_SMOKE set:
// every night (.github/workflows/smoke.yml).
func TestPopular_Smoke(t *testing.T) {
	if os.Getenv("UDONE_SMOKE") == "" {
		t.Skip("set UDONE_SMOKE=1 to use npm's newest packages")
	}
	for name := range popularApps {
		t.Run(name, func(t *testing.T) {
			app := popularApp(t, name)
			require.NoError(t, os.Remove(filepath.Join(app, "js.lock")))

			usePopular(t, name, app)
		})
	}
}

// popularApp is a copy of the app name of testdata/popular.
func popularApp(t *testing.T, name string) string {
	t.Helper()
	app := t.TempDir()
	require.NoError(t, os.CopyFS(app, os.DirFS(filepath.Join("testdata", "popular", name))))
	return app
}

// usePopular tidies, checks and builds app, a copy of the popular app name,
// and uses what was built as a visitor does: it clicks the button, follows
// the link, and reloads the second page and clicks there. Prerendered pages
// show without their app, so what they show is no proof that it started.
func usePopular(t *testing.T, name, app string) {
	t.Helper()
	_, _, err := runUdone(t, "tidy", app)
	require.NoError(t, err)
	stdout, _, err := runUdone(t, "check", app)
	assert.NoError(t, err)
	assert.Empty(t, stdout)
	stdout, stderr, err := runUdone(t, "build", app)
	require.NoError(t, err)
	if slices.Contains(popularApps[name].sources, "'unsafe-eval'") {
		assert.Contains(t, stdout, "without it, the browser blocks decimal.js-light\n")
	} else {
		assert.NotContains(t, stdout, "'unsafe-eval'")
	}
	assert.NotContains(t, stderr, "warning: prerender")

	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	var (
		mu     sync.Mutex
		errors []string
	)
	p, err := b.Open(t.Context(), "about:blank", "", func(method string, params json.RawMessage) {
		kind, _ := browser.Console(params)
		var log struct {
			Entry struct{ Level string }
		}
		if method == "Runtime.exceptionThrown" || method == "Runtime.consoleAPICalled" && kind == "error" ||
			method == "Log.entryAdded" && json.Unmarshal(params, &log) == nil && log.Entry.Level == "error" {
			mu.Lock()
			defer mu.Unlock()
			errors = append(errors, string(params))
		}
	})
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, p.Close())
		mu.Lock()
		defer mu.Unlock()
		assert.Empty(t, errors, "what the page threw, or the console had as an error")
	}()
	require.NoError(t, p.Call(t.Context(), "Runtime.enable", nil, nil))
	require.NoError(t, p.Call(t.Context(), "Log.enable", nil, nil)) // requests that failed
	const button = `document.querySelector("button")?.textContent`
	link, shown := popularApps[name].link, popularApps[name].shown
	host := staticHost(t, filepath.Join(app, "dist"), "", popularApps[name].sources...)

	require.NoError(t, p.Navigate(t.Context(), host+"/"))
	// For a moment, as the app takes its element over, there is no button: the
	// text is read once, and none is not another.
	waitFor(t, p, "window.__unclicked = "+button)
	var unclicked string
	require.NoError(t, p.Eval(t.Context(), "window.__unclicked", &unclicked))
	clicked := button + "?.replace(" + strconvQuote(t, unclicked) + `, "")`
	// Clicked until it counts: the app may start after the page shows.
	click := clicked + ` || document.querySelector("button")?.click()`
	waitFor(t, p, click)

	require.NoError(t, p.Eval(t.Context(), `document.querySelector('a[href="`+link+`"]').click()`, nil))
	waitFor(t, p, "location.pathname === "+strconvQuote(t, link)+" && "+shown)
	waitFor(t, p, clicked) // the app moved there, and the browser loaded no page

	require.NoError(t, p.Call(t.Context(), "Page.reload", nil, nil))
	waitFor(t, p, "!("+clicked+") && "+shown)
	waitFor(t, p, click)
	waitFor(t, p, shown)
}
