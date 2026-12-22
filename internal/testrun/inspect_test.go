package testrun

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lines sends each write to it, a line of Log, as a string.
type lines chan string

func (l lines) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

// TestRun_Inspect runs with -inspect in chrome-headless-shell, standing in
// for DevTools: each page waits before its tests, one at a time, past a
// timeout, until resumed at the URL udone prints.
func TestRun_Inspect(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html":                  `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":                 ``,
		"src/a_test.ts":               `import { test } from "udone:test"; test("a", () => {});`,
		"src/(app)/[id]/b 会話_test.ts": `import { test } from "udone:test"; test("b", () => {});`,
	})
	cache := t.TempDir()
	var out bytes.Buffer
	log := make(lines, 10)
	ran := make(chan error, 1)

	o := Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: []string{"src/a_test.ts", "src/(app)/[id]/b 会話_test.ts"}, Browser: b, Inspect: true,
		Timeout: time.Nanosecond, Parallel: 4, // both ignored
		Out: &out, Log: log,
	}

	go func() { ran <- Run(ctx, o) }()

	for _, file := range []string{"src/a_test.ts", "src/(app)/[id]/b 会話_test.ts"} {
		var line string
		select {
		case line = <-log:
		case err := <-ran:
			require.FailNow(t, "the run ended before "+file+" waited", "%v\n%s", err, out.String())
		}
		m := regexp.MustCompile(`^udone test: (.+) waits before its tests: resume it in DevTools, at devtools://devtools/bundled/inspector\.html\?ws=(\S+)\n$`).FindStringSubmatch(line)
		require.NotNil(t, m, line)
		assert.Equal(t, file, m[1])
		select {
		case line := <-log:
			require.FailNow(t, "another page waits at once", line)
		case <-time.After(500 * time.Millisecond):
		}
		resumePaused(t, ctx, "ws://"+m[2])
	}
	require.NoError(t, <-ran)
	assert.Contains(t, out.String(), "ok  \tsrc/a_test.ts\t")
	assert.Contains(t, out.String(), "ok  \tsrc/(app)/[id]/b 会話_test.ts\t")
}

// resumePaused waits until the page whose DevTools endpoint is ws is paused
// in the debugger, then resumes it, as DevTools does.
func resumePaused(t *testing.T, ctx context.Context, ws string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, ws, nil) //nolint:bodyclose // the library closes it
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(-1)
	require.NoError(t, wsjson.Write(ctx, conn, map[string]any{"id": 1, "method": "Debugger.enable"}))
	for {
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Error  json.RawMessage `json:"error"`
		}
		require.NoError(t, wsjson.Read(ctx, conn, &m), "the page did not pause")
		switch {
		case m.Method == "Debugger.paused":
			require.NoError(t, wsjson.Write(ctx, conn, map[string]any{"id": 2, "method": "Debugger.resume"}))
		case m.ID == 2:
			require.Nil(t, m.Error, "resumed")
			return
		}
	}
}
