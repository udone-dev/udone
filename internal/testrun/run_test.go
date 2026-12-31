package testrun

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFind(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"src/a_test.ts":         "",
		"src/ui/b.test.tsx":     "",
		"src/c.spec.js":         "",
		"src/main.ts":           "",
		"src/a.test.d.ts":       "",
		"src/.hidden/d_test.ts": "",
		"scripts/e_test.ts":     "",
	})

	got, err := Find(app)

	require.NoError(t, err)
	assert.Equal(t, []string{"src/a_test.ts", "src/c.spec.js", "src/ui/b.test.tsx"}, got)
}

func TestNamed(t *testing.T) {
	app := t.TempDir()
	found := []string{"src/a_test.ts", "src/c.spec.js", "src/ui/b.test.tsx"}
	t.Chdir(app)

	got, err := Named(app, found, []string{filepath.Join("src", "ui", "b.test.tsx"), filepath.Join(app, "src", "a_test.ts"), "src/ui/b.test.tsx"})

	require.NoError(t, err)
	assert.Equal(t, []string{"src/ui/b.test.tsx", "src/a_test.ts"}, got, "in the order named, each once")
}

// TestNamed_Forms takes the names a shell gives: with spaces and letters
// beyond ASCII, either separator on Windows, absolute, and a drive letter
// in another case.
func TestNamed_Forms(t *testing.T) {
	app := t.TempDir()
	found := []string{"src/my feature/パース_test.ts"}
	t.Chdir(app)
	abs := filepath.Join(app, "src", "my feature", "パース_test.ts")
	names := []string{"src/my feature/パース_test.ts", abs}
	if runtime.GOOS == "windows" {
		names = append(names, `src\my feature\パース_test.ts`, strings.ToLower(abs[:1])+abs[1:], strings.ToUpper(abs[:1])+abs[1:])
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			got, err := Named(app, found, []string{name})

			require.NoError(t, err)
			assert.Equal(t, found, got)
		})
	}
}

func TestNamed_NotATestOfTheApp(t *testing.T) {
	app := t.TempDir()
	found := []string{"src/a_test.ts"}
	t.Chdir(app)
	tests := map[string]string{
		"missing":         "src/b_test.ts",
		"outside src":     "scripts/a_test.ts",
		"outside the app": filepath.Join("..", "a_test.ts"),
	}
	for name, arg := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Named(app, found, []string{"src/a_test.ts", arg})

			assert.ErrorContains(t, err, arg)
			assert.ErrorContains(t, err, "is not a test file of the app")
		})
	}
}

func TestFind_NoSrc(t *testing.T) {
	got, err := Find(t.TempDir())

	require.NoError(t, err)
	assert.Empty(t, got)
}

// testBrowser is chrome-headless-shell as udone test starts it, kept in
// udone's cache. The test is skipped if it cannot be fetched.
func testBrowser(t *testing.T) browser.Options {
	t.Helper()
	require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without a browser
	return browser.Options{CacheDir: browsertest.Cache(t)}
}

// TestRun runs tests in chrome-headless-shell.
func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html":  `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts": `export const add = (a: number, b: number): number => a + b;`,
		"src/a_test.ts": `import { test } from "udone:test";
import { add } from "./main.ts";
test("adds", () => { if (add(1, 2) !== 3) throw new Error("no"); });
test("fails", () => { throw new Error("on purpose"); });
test({ name: "ignored", ignore: true, fn: () => { throw new Error("ran"); } });
test("steps", async (t) => { await t.step("one", async () => { await new Promise((r) => setTimeout(r, 5)); }); });
`,
		"src/net_test.ts": `import { test } from "udone:test";
const gone = ["http://127.0.0.1:1", "gone.js"].join("/");
test("imports from where nothing answers", async () => { await import(gone); });
`,
		"src/dom_test.ts": `import { test } from "udone:test";
test("a real DOM and AudioContext", async () => {
	document.body.append(document.createElement("p"));
	if (document.querySelectorAll("p").length !== 1) throw new Error("no DOM");
	const buffer = await new OfflineAudioContext(1, 128, 48000).startRendering();
	if (buffer.length !== 128) throw new Error("no audio");
});
`,
	})
	cache := t.TempDir()
	var out bytes.Buffer

	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: []string{"src/a_test.ts", "src/dom_test.ts", "src/net_test.ts"}, Browser: b, Timeout: time.Minute, Out: &out,
	})

	assert.ErrorIs(t, err, ErrFailed)
	got := out.String()
	assert.Contains(t, got, "--- FAIL: fails (")
	assert.Contains(t, got, "Error: on purpose\n        at Object.fn (src/a_test.ts:")
	assert.NotContains(t, got, "adds", "a test that passes is not printed")
	assert.NotContains(t, got, "ran")
	assert.Contains(t, got, "FAIL\tsrc/a_test.ts\t")
	assert.Contains(t, got, "ok  \tsrc/dom_test.ts\t")
	assert.Contains(t, got, "requests that failed in the browser:\n    http://127.0.0.1:1/gone.js: net::ERR_UNSAFE_PORT\nFAIL\tsrc/net_test.ts\t",
		"why a module did not load, as the browser says")
}

// TestRun_Named runs only the files named, and walks no other: one that does
// not load is not seen.
func TestRun_Named(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html":                 `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":                ``,
		"src/a_test.ts":              `import { test } from "udone:test"; test("a", () => {});`,
		"src/broken_test.ts":         `import "./missing.ts"; throw new Error("loaded");`,
		"src/my feature/パース_test.ts": `import { test } from "udone:test"; test("名前", () => {});`,
	})
	cache := t.TempDir()
	var out bytes.Buffer

	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: []string{"src/a_test.ts", "src/my feature/パース_test.ts"}, Browser: b, Timeout: time.Minute, Verbose: true, Out: &out,
	})

	require.NoError(t, err, out.String())
	assert.Contains(t, out.String(), "ok  \tsrc/a_test.ts\t")
	assert.Contains(t, out.String(), "--- PASS: 名前 (")
	assert.Contains(t, out.String(), "ok  \tsrc/my feature/パース_test.ts\t")
	assert.NotContains(t, out.String(), "broken")
}

// TestRun_Failures runs tests that fail in ways a harness can miss, with no
// timeout.
func TestRun_Failures(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html":       `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":      ``,
		"src/null_test.ts": `import { test } from "udone:test"; test("throws null", () => { throw null; });`,
		"src/reject_test.ts": `import { test } from "udone:test";
test("rejects with null", async () => { await Promise.reject(null); });`,
		"src/step_test.ts": `import { test } from "udone:test";
test("a step fails", async (t) => { await t.step("inner", () => { throw new Error("inner"); }); });
test({ name: "steps", sanitizeOps: false, fn: (t) => {
	t.step("late", async () => { await new Promise((r) => setTimeout(r, 50)); throw new Error("late step"); });
} });`,
		"src/timer_test.ts": `import { test } from "udone:test";
test("leaves a timer", () => { setTimeout(() => { throw new Error("after the last test"); }, 50); });`,
		"src/ok_test.ts": `import { test } from "udone:test";
test("clears its timer", () => { clearTimeout(setTimeout(() => { throw new Error("cleared"); }, 50)); });
test({ name: "lets a timer be", sanitizeOps: false, fn: () => { setTimeout(() => {}, 60_000); } });`,
	})
	cache := t.TempDir()
	var out bytes.Buffer

	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files:   []string{"src/null_test.ts", "src/ok_test.ts", "src/reject_test.ts", "src/step_test.ts", "src/timer_test.ts"},
		Browser: b, Out: &out,
	})

	assert.ErrorIs(t, err, ErrFailed)
	got := out.String()
	assert.Contains(t, got, "--- FAIL: throws null (")
	assert.Contains(t, got, "--- FAIL: rejects with null (")
	assert.Contains(t, got, "--- FAIL: steps (")
	assert.Contains(t, got, "a step had not ended when the test did")
	assert.Contains(t, got, "--- FAIL: steps/late (")
	assert.Contains(t, got, "--- FAIL: a step fails (")
	assert.Contains(t, got, "--- FAIL: a step fails/inner (")
	assert.Contains(t, got, "a step failed\n", "an awaited step that fails fails its test")
	assert.Contains(t, got, "uncaught error, outside any test:\n    Error: after the last test")
	for _, file := range []string{"null", "reject", "step", "timer"} {
		assert.Contains(t, got, "FAIL\tsrc/"+file+"_test.ts\t")
	}
	assert.Contains(t, got, "ok  \tsrc/ok_test.ts\t", "no timeout is no timeout, and a timer of a test without sanitizeOps is not waited for")
}

// TestRun_RunJSCannotRead runs with a pattern RE2 reads and JavaScript does
// not: the file fails at once, not when it times out.
func TestRun_RunJSCannotRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html":    `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts":   ``,
		"src/a_test.ts": `import { test } from "udone:test"; test("throws", () => { throw new Error("ran"); });`,
	})
	cache := t.TempDir()
	var out bytes.Buffer

	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: []string{"src/a_test.ts"}, Run: "(?i)THROWS", Browser: b, Timeout: time.Minute, Out: &out,
	})

	assert.ErrorIs(t, err, ErrFailed)
	got := out.String()
	assert.Contains(t, got, "-run: the browser does not read the pattern")
	assert.Contains(t, got, "SyntaxError: Invalid regular expression")
	assert.NotContains(t, got, "timed out")
	assert.NotContains(t, got, "ran")
}

func TestRun_WorkerPrelude(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)

	app := apptest.App(t, map[string]string{
		"index.html":  `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts": `export const ok = true;`,
		"src/prelude.js": `
globalThis.__order = ["prelude"];
`,
		"src/module_worker.ts": `globalThis.__order?.push("body");
const err = new Error("line check");
self.postMessage({ order: globalThis.__order, stack: err.stack ?? "", hasOrder: "__order" in globalThis });
`,
		"src/classic_worker.js": `
globalThis.__order.push("classic");
self.postMessage({ order: globalThis.__order });
`,
		"src/prelude_test.ts": `import { test } from "udone:test";

interface WorkerMsg {
	readonly order?: string[];
	readonly stack?: string;
	readonly hasOrder?: boolean;
}

test("module worker runs prelude before body and preserves line numbers", async () => {
	const url = new URL("./module_worker.ts", import.meta.url);
	url.searchParams.set("__udone_prelude", "/src/prelude.js");
	const w = new Worker(url, { type: "module" });
	const msg = await new Promise<WorkerMsg>((resolve, reject) => {
		w.onmessage = (e: MessageEvent<WorkerMsg>) => resolve(e.data);
		w.onerror = (e: ErrorEvent) => reject(new Error(e.message));
	});
	w.terminate();
	if (JSON.stringify(msg.order) !== JSON.stringify(["prelude", "body"])) {
		throw new Error("unexpected order: " + JSON.stringify(msg.order));
	}
	const plain = new Worker(new URL("./module_worker.ts", import.meta.url), { type: "module" });
	const without = await new Promise<WorkerMsg>((resolve) => (plain.onmessage = (e: MessageEvent<WorkerMsg>) => resolve(e.data)));
	plain.terminate();
	const line = (m: WorkerMsg) => /:(\d+):\d+/.exec(String(m.stack))?.[1];
	if (line(msg) === undefined || line(msg) !== line(without)) {
		throw new Error("expected the line without a prelude, " + without.stack + ", got: " + msg.stack);
	}
});

test("unwrapped worker runs without prelude", async () => {
	const w = new Worker(new URL("./module_worker.ts", import.meta.url), { type: "module" });
	const msg = await new Promise<WorkerMsg>((resolve, reject) => {
		w.onmessage = (e: MessageEvent<WorkerMsg>) => resolve(e.data);
		w.onerror = (e: ErrorEvent) => reject(new Error(e.message));
	});
	w.terminate();
	if (msg.hasOrder !== false) {
		throw new Error("expected __order to be absent without __udone_prelude");
	}
});

test("classic worker runs prelude via importScripts", async () => {
	const url = new URL("./classic_worker.js", import.meta.url);
	url.searchParams.set("__udone_prelude", "/src/prelude.js");
	url.searchParams.set("__udone_prelude_classic", "1");
	const w = new Worker(url);
	const msg = await new Promise<WorkerMsg>((resolve, reject) => {
		w.onmessage = (e: MessageEvent<WorkerMsg>) => resolve(e.data);
		w.onerror = (e: ErrorEvent) => reject(new Error(e.message));
	});
	w.terminate();
	if (JSON.stringify(msg.order) !== JSON.stringify(["prelude", "classic"])) {
		throw new Error("unexpected classic order: " + JSON.stringify(msg.order));
	}
});

test("patching performance.now does not corrupt test duration", () => {
	const orig = performance.now;
	performance.now = () => 9999999;
	try {
		if (performance.now() !== 9999999) throw new Error("not patched");
	} finally {
		performance.now = orig;
	}
});
`,
	})
	cache := t.TempDir()
	var out bytes.Buffer
	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: []string{"src/prelude_test.ts"}, Browser: b, Timeout: 30 * time.Second, Verbose: true, Out: &out,
	})
	require.NoError(t, err, out.String())
	assert.Contains(t, out.String(), "--- PASS: module worker runs prelude before body and preserves line numbers")
	assert.Contains(t, out.String(), "--- PASS: unwrapped worker runs without prelude")
	assert.Contains(t, out.String(), "--- PASS: classic worker runs prelude via importScripts")
	assert.Contains(t, out.String(), "--- PASS: patching performance.now does not corrupt test duration (0.")
}

// TestRun_Coverage counts the lines of the app's src that the tests run,
// and none of the tests' own or udone's.
func TestRun_Coverage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app := apptest.App(t, map[string]string{
		"index.html": `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts": `type N = number;

export const add = (a: N, b: N): N => a + b;

function unused(): N {
  return 0;
}
`,
		"src/a_test.ts": `import { test } from "udone:test";
import { add } from "./main.ts";
test("adds", () => { if (add(1, 2) !== 3) throw new Error("no"); });
`,
	})
	cache := t.TempDir()
	profile := filepath.Join(t.TempDir(), "out", "lcov.info")
	var out bytes.Buffer

	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: []string{"src/a_test.ts"}, Browser: b, Timeout: time.Minute, Coverage: profile, Out: &out,
	})

	require.NoError(t, err, out.String())
	lcov, err := os.ReadFile(profile)
	require.NoError(t, err, "written where asked, its directory made")
	assert.Equal(t, "TN:\nSF:src/main.ts\nDA:3,1\nDA:5,0\nDA:6,0\nDA:7,0\nLF:4\nLH:1\nend_of_record\n", string(lcov))
	assert.Contains(t, out.String(), "coverage of lines, in "+profile+":\n  25.0%\tsrc/main.ts (1/4)\n")
}
