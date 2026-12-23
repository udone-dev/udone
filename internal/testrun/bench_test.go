package testrun

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBenchtime_Set(t *testing.T) {
	tests := map[string]Benchtime{"1s": {D: time.Second}, "250ms": {D: 250 * time.Millisecond}, "100x": {N: 100}}
	for in, want := range tests {
		t.Run(in, func(t *testing.T) {
			var got Benchtime
			require.NoError(t, got.Set(in))
			assert.Equal(t, want, got)
			assert.Equal(t, in, got.String())
		})
	}
	for _, in := range []string{"0x", "-1x", "x", "0s", "1", "fast"} {
		t.Run(in, func(t *testing.T) {
			var got Benchtime
			assert.Error(t, got.Set(in))
		})
	}
}

func TestPredictN(t *testing.T) {
	ms := float64(time.Millisecond)
	tests := map[string]struct {
		last int
		ns   float64
		want int
	}{
		"at most 100 times the last":   {last: 1, ns: ms, want: 100},
		"1.2 times the estimate":       {last: 100, ns: 100 * ms, want: 1200},
		"at least one more":            {last: 10, ns: 2 * float64(time.Second), want: 11},
		"a run too quick to be timed":  {last: 1, ns: 0, want: 100},
		"no more than go test's limit": {last: maxN / 10, ns: 1, want: maxN},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, predictN(float64(time.Second), tt.last, tt.ns))
		})
	}
}

func TestBenchNames(t *testing.T) {
	got := benchNames([]benchDef{{Name: "parse a long message"}, {Name: "parse a long message"}, {Name: "tab\there"}, {Name: "bell\a"}})

	assert.Equal(t, []string{"Benchmarkparse_a_long_message", "Benchmarkparse_a_long_message#01", "Benchmarktab_here", `Benchmarkbell\a`}, got)
}

// benchLine is a result line as benchstat's parser, golang.org/x/perf/benchfmt,
// reads one: Benchmark, the rest of the name up to a space, the calls, then
// pairs of a number and a unit.
var benchLine = regexp.MustCompile(`^Benchmark(\S+)\s+(\d+)((?:\s+[-+.0-9eE]+\s+\S+)+)\s*$`)

// benchResults are the result lines of out, by name without Benchmark: the
// calls of each line, and its values by unit.
func benchResults(t *testing.T, out string) map[string][]parsedResult {
	t.Helper()
	results := map[string][]parsedResult{}
	for l := range strings.SplitSeq(out, "\n") {
		if !strings.HasPrefix(l, "Benchmark") {
			continue
		}
		m := benchLine.FindStringSubmatch(l)
		require.NotNil(t, m, "benchstat reads %q", l)
		n, err := strconv.Atoi(m[2])
		require.NoError(t, err)
		values := map[string]float64{}
		fields := strings.Fields(m[3])
		for i := 0; i < len(fields); i += 2 {
			v, err := strconv.ParseFloat(fields[i], 64)
			require.NoError(t, err)
			values[fields[i+1]] = v
		}
		results[m[1]] = append(results[m[1]], parsedResult{n: n, values: values})
	}
	return results
}

type parsedResult struct {
	n      int
	values map[string]float64
}

func TestBenchResult_Line(t *testing.T) {
	tests := map[string]struct {
		r    benchResult
		mem  bool
		want string
	}{
		"slow":       {r: benchResult{n: 1000, nsPerOp: 1234567}, want: "Benchmarka   \t    1000\t   1234567 ns/op"},
		"fast":       {r: benchResult{n: 100000000, nsPerOp: 3.2014}, want: "Benchmarka   \t100000000\t         3.201 ns/op"},
		"with bytes": {r: benchResult{n: 10, nsPerOp: 99.5, bytes: 8192.4}, mem: true, want: "Benchmarka   \t      10\t        99.50 ns/op\t    8192 B/op"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := tt.r.line("Benchmarka", 13, tt.mem)

			assert.Equal(t, tt.want, got)
			assert.Regexp(t, benchLine, got)
		})
	}
}

func TestSummaries(t *testing.T) {
	benches := []benchDef{
		{Name: "a", Group: "g"}, {Name: "b", Group: "g", Baseline: true}, {Name: "c", Group: "g"},
		{Name: "alone"},
		{Name: "x", Group: "h"}, {Name: "y", Group: "h"}, {Name: "failed", Group: "h"},
		{Name: "one", Group: "single"},
	}
	medians := []float64{100, 200, 500, 1, 30, 10, 0, 5}

	got := summaries(benches, medians)

	assert.Equal(t, `summary of group g
  b
     2.00x slower than a
     2.50x faster than c
summary of group h
  y
     3.00x faster than x`, got)
}

// runBench runs the test files of app with bench, and returns what it
// printed.
func runBench(t *testing.T, app map[string]string, files []string, run string, bench *Bench) (string, error) {
	t.Helper()
	return runBenchFor(t, 2*time.Minute, app, files, run, bench)
}

// runBenchFor is runBench with a timeout for each file.
func runBenchFor(t *testing.T, timeout time.Duration, app map[string]string, files []string, run string, bench *Bench) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	b := testBrowser(t)
	app["index.html"] = `<html><!-- importmap --><script type="module" src="/src/main.ts"></script></html>`
	app["src/main.ts"] = ``
	dir := apptest.App(t, app)
	cache := t.TempDir()
	var out bytes.Buffer
	err := Run(ctx, Options{
		Dev: dev.Options{
			Compiler: jsx.Compiler{}, Fetcher: npmtest.Client(t, ""), AppDir: dir, CacheDir: cache, PkgDir: filepath.Join(cache, "tree"),
			LockID: "lock-1", Packages: []npm.Package{}, Log: slog.New(slog.DiscardHandler),
		},
		Files: files, Run: run, Browser: b, Timeout: timeout, Bench: bench, Out: &out,
	})
	return out.String(), err
}

// TestRun_Bench runs benchmarks in chrome-headless-shell, in place of the
// tests of the same file, in go test's format.
func TestRun_Bench(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench, test } from "udone:test";
test("a test", () => { throw new Error("a test ran"); });
let kept: unknown;
bench({ name: "cross-origin isolated", fn: () => { if (!crossOriginIsolated) throw new Error("not isolated"); } });
bench("left out by -run", () => {});
bench({ name: "ignored", ignore: true, fn: () => { throw new Error("ran"); } });
bench("join", { group: "strings" }, () => { kept = Array.from({ length: 100 }, (_, i) => i).join(","); });
bench("concat", { group: "strings", baseline: true }, () => { let s = ""; for (let i = 0; i < 100; i++) s += i; kept = s; });
bench("setup not timed", (b) => { const a = Array.from({ length: 1000 }, (_, i) => i); b.start(); kept = a[500]; b.end(); });
`,
	}, []string{"src/a_test.ts"}, "^[^l]", &Bench{Time: Benchtime{N: 50}, Count: 2, Mem: true})

	require.NoError(t, err, out)
	assert.NotContains(t, out, "a test ran", "-bench runs no tests")
	assert.Contains(t, out, "goos: ")
	assert.Contains(t, out, "pkg: src/a_test.ts\nbrowser: HeadlessChrome/")
	results := benchResults(t, out)
	assert.NotContains(t, results, "left_out_by_-run")
	assert.NotContains(t, results, "ignored")
	assert.Len(t, results, 4, out)
	for name, runs := range results {
		require.Len(t, runs, 2, "-count=2: %s", name)
		for _, r := range runs {
			assert.Equal(t, 50, r.n, "-benchtime=50x: %s", name)
			assert.Contains(t, r.values, "ns/op")
			assert.Contains(t, r.values, "B/op")
		}
	}
	assert.Regexp(t, `summary of group strings\n  concat\n     \d+\.\d\dx (faster|slower) than join\n`, out)
	assert.Contains(t, out, "ok  \tsrc/a_test.ts\t")
}

// TestRun_BenchTimer times a call's part as Deno does: b.start() alone up to
// the call's end, and b.end() alone from its start.
func TestRun_BenchTimer(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench } from "udone:test";
const wait = (ms: number) => { const end = performance.now() + ms; while (performance.now() < end); };
bench("start alone", (b) => { wait(40); b.start(); wait(2); });
bench("end alone", (b) => { wait(2); b.end(); wait(40); });
bench("two parts", (b) => { b.start(); wait(1); b.end(); wait(40); b.start(); wait(1); b.end(); });
`,
	}, []string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{N: 10}})

	require.NoError(t, err, out)
	results := benchResults(t, out)
	for _, name := range []string{"start_alone", "end_alone", "two_parts"} {
		require.Len(t, results[name], 1, out)
		// Far from both, as a busy machine takes longer than it is asked to.
		assert.Less(t, results[name][0].values["ns/op"], 20e6, "%s: the 2 ms timed, not all 42", name)
		assert.Greater(t, results[name][0].values["ns/op"], 1.9e6, name)
	}
}

// TestRun_BenchWorker starts a worker in the isolated page, which takes only
// worker scripts that are isolated too.
func TestRun_BenchWorker(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/echo.ts": `onmessage = (e) => postMessage(e.data);`,
		"src/a_test.ts": `import { bench } from "udone:test";
const worker = new Worker(new URL("./echo.ts", import.meta.url), { type: "module" });
bench("round trip", () => new Promise<void>((resolve, reject) => {
  worker.onmessage = () => resolve();
  worker.onerror = () => reject(new Error("the worker did not load"));
  worker.postMessage(1);
}));
`,
	}, []string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{N: 5}})

	require.NoError(t, err, out)
	assert.Contains(t, benchResults(t, out), "round_trip")
}

// TestRun_BenchHelper runs the benchmarks a helper module registers for the
// test file that imports it, whose own code never names bench, and opens no
// page for a file that cannot have benchmarks.
func TestRun_BenchHelper(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/suite.ts":                  `import { bench } from "udone:test"; export function suite(name: string) { bench(name, () => {}); }`,
		"src/parse_test.ts":             `import { suite } from "./suite.ts"; suite("from a helper");`,
		"src/plain_test.ts":             `import { test } from "udone:test"; test("t", () => {}); throw new Error("a page loaded it");`,
		"src/my feature/パース_test.ts":    `import { suite } from "../suite.ts"; suite("名前 付き");`,
		"src/my feature/テスト だけ_test.ts": `import { test } from "udone:test"; test("t", () => {}); throw new Error("a page loaded it");`,
	}, []string{"src/my feature/テスト だけ_test.ts", "src/my feature/パース_test.ts", "src/parse_test.ts", "src/plain_test.ts"}, "", &Bench{Time: Benchtime{N: 10}})

	require.NoError(t, err, out)
	results := benchResults(t, out)
	assert.Contains(t, results, "from_a_helper", out)
	assert.Contains(t, results, "名前_付き", out)
	assert.Contains(t, out, "ok  \tsrc/parse_test.ts\t")
	assert.Contains(t, out, "pkg: src/my feature/パース_test.ts\n")
	assert.NotContains(t, out, "plain_test.ts", "no page loaded it")
	assert.NotContains(t, out, "テスト だけ", "no page loaded it")
}

// TestRun_BenchMem estimates the bytes a call allocates on the JavaScript
// heap.
func TestRun_BenchMem(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench } from "udone:test";
let kept: unknown;
bench("allocates 64 KiB", () => { kept = new Uint8Array(64 * 1024).buffer.byteLength; kept = new Array(8192).fill(0.5); });
bench("allocates nothing", () => { kept = 1; });
`,
	}, []string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{D: 200 * time.Millisecond}, Mem: true})

	require.NoError(t, err, out)
	results := benchResults(t, out)
	// 8192 doubles; the Uint8Array's bytes are off the JavaScript heap.
	allocated := results["allocates_64_KiB"][0].values["B/op"]
	assert.Greater(t, allocated, 0.9*8*8192, out)
	assert.Less(t, allocated, 1.2*8*8192, out)
	assert.Less(t, results["allocates_nothing"][0].values["B/op"], 8.0, out)
}

// TestRun_BenchFails runs a benchmark that throws, which fails the file and
// leaves the others to run.
func TestRun_BenchFails(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/my feature/パース_test.ts": `import { bench } from "udone:test";
bench("throws", () => { throw new Error("on purpose"); });
bench("runs", () => {});
`,
	}, []string{"src/my feature/パース_test.ts"}, "", &Bench{Time: Benchtime{N: 10}})

	assert.ErrorIs(t, err, ErrFailed)
	assert.Contains(t, out, "--- FAIL: Benchmarkthrows (")
	assert.Contains(t, out, "    Error: on purpose\n        at Object.fn (src/my%20feature/%E3%83%91%E3%83%BC%E3%82%B9_test.ts:3:", "as the browser writes the URL, as for a test")
	assert.NotContains(t, out, "<anonymous>", "nor the frame of udone's call")
	assert.Contains(t, benchResults(t, out), "runs")
	assert.Contains(t, out, "FAIL\tsrc/my feature/パース_test.ts\t")
}

// TestRun_BenchStopped runs files whose benchmarks do not run to their end:
// each fails its file, and says why.
func TestRun_BenchStopped(t *testing.T) {
	tests := map[string]struct {
		code string
		want string
	}{
		"one that never ends":     {code: `bench("hangs", () => new Promise(() => {}));`, want: "timed out after 3s"},
		"a file that throws":      {code: `bench("a", () => {}); throw new Error("not loaded");`, want: "Error: not loaded"},
		"b.end() with no start()": {code: `bench("ends", (b) => { b.end(); b.end(); });`, want: "b.end() twice without b.start() between"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := runBenchFor(t, 3*time.Second, map[string]string{"src/a_test.ts": `import { bench } from "udone:test"; ` + tt.code},
				[]string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{N: 2}})

			assert.ErrorIs(t, err, ErrFailed, out)
			assert.Contains(t, out, tt.want)
			assert.Contains(t, out, "FAIL\tsrc/a_test.ts\t")
		})
	}
}

// TestRun_BenchOnly runs the benchmark marked only, and fails for the mark,
// as a test's does, so that it is not left in.
func TestRun_BenchOnly(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench } from "udone:test"; bench("other", () => {}); bench({ name: "this", only: true, fn: () => {} });`,
	}, []string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{N: 2}})

	assert.ErrorIs(t, err, ErrFailed, out)
	assert.Contains(t, benchResults(t, out), "this")
	assert.NotContains(t, out, "Benchmarkother")
	assert.Contains(t, out, "only")
}

// TestRun_Benchtime grows the calls of a run until it lasts -benchtime.
func TestRun_Benchtime(t *testing.T) {
	const benchtime = 300 * time.Millisecond
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench } from "udone:test";
let kept = 0;
bench("sums", () => { for (let i = 0; i < 1000; i++) kept += i; });
`,
	}, []string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{D: benchtime}})

	require.NoError(t, err, out)
	r := benchResults(t, out)["sums"]
	require.Len(t, r, 1, out)
	took := time.Duration(float64(r[0].n) * r[0].values["ns/op"])
	assert.GreaterOrEqual(t, took, benchtime, out)
	assert.Less(t, took, 3*benchtime, out)
}

// TestRun_BenchCPUThrottle slows the CPU the benchmarks run on, by far more
// than is asserted: Chrome slows a page less while other programs keep the
// machine's cores busy.
func TestRun_BenchCPUThrottle(t *testing.T) {
	app := map[string]string{
		"src/a_test.ts": `import { bench } from "udone:test";
let kept = 0;
bench("sums", () => { for (let i = 0; i < 10000; i++) kept += i; });
`,
	}
	nsPerOp := func(throttle float64) float64 {
		out, err := runBench(t, app, []string{"src/a_test.ts"}, "", &Bench{Time: Benchtime{D: 200 * time.Millisecond}, CPUThrottle: throttle})
		require.NoError(t, err, out)
		if throttle > 1 {
			assert.Contains(t, out, "cpu-throttle: 20\n")
		}
		return benchResults(t, out)["sums"][0].values["ns/op"]
	}

	fast, slow := nsPerOp(1), nsPerOp(20)

	assert.Greater(t, slow, 2*fast)
}

// TestRun_BenchProfileTrace writes a CPU profile and a trace of the one
// file's benchmarks to the paths given, as DevTools reads them, the runs
// named spans in the trace. A file that cannot have benchmarks is not one.
func TestRun_BenchProfileTrace(t *testing.T) {
	dir := t.TempDir()
	profile, trace := filepath.Join(dir, "cpu.cpuprofile"), filepath.Join(dir, "trace.json")
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench } from "udone:test";
bench("spins", () => { const end = performance.now() + 1; while (performance.now() < end); });
`,
		"src/b_test.ts": `import { test } from "udone:test"; test("no benchmarks", () => {});`,
	}, []string{"src/a_test.ts", "src/b_test.ts"}, "", &Bench{Time: Benchtime{N: 50}, CPUProfile: profile, Trace: trace})

	require.NoError(t, err, out)
	assert.NotContains(t, out, "b_test.ts", "a file without benchmarks is not printed")
	var p struct {
		Nodes []struct {
			ID int `json:"id"`
		} `json:"nodes"`
		StartTime  float64 `json:"startTime"`
		EndTime    float64 `json:"endTime"`
		Samples    []int   `json:"samples"`
		TimeDeltas []int   `json:"timeDeltas"`
	}
	readJSON(t, profile, &p)
	assert.NotEmpty(t, p.Nodes)
	assert.NotEmpty(t, p.Samples)
	assert.Len(t, p.TimeDeltas, len(p.Samples))
	assert.Greater(t, p.EndTime, p.StartTime)
	var tr struct {
		TraceEvents []struct {
			Cat  string `json:"cat"`
			Name string `json:"name"`
			Ph   string `json:"ph"`
		} `json:"traceEvents"`
	}
	readJSON(t, trace, &tr)
	spans, started := 0, false
	for _, e := range tr.TraceEvents {
		if e.Cat == "blink.user_timing" && e.Name == "spins" && e.Ph == "b" {
			spans++
		}
		started = started || e.Name == "TracingStartedInBrowser"
	}
	assert.Equal(t, 2, spans, "a span for each run: of 1 call, then of 50")
	assert.True(t, started, "DevTools finds the page by it")
}

// TestRun_BenchProfileSeveral fails, before it measures anything, a profile
// or a trace of more than one file that may run benchmarks.
func TestRun_BenchProfileSeveral(t *testing.T) {
	for name, bench := range map[string]Bench{"-cpuprofile": {CPUProfile: "cpu.cpuprofile"}, "-trace": {Trace: "trace.json"}} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			bench.CPUProfile, bench.Trace = strings.ReplaceAll(bench.CPUProfile, "cpu", filepath.Join(dir, "cpu")), strings.ReplaceAll(bench.Trace, "trace", filepath.Join(dir, "trace"))
			bench.Time = Benchtime{N: 10}
			out, err := runBench(t, map[string]string{
				"src/my feature/a_test.ts": `import { bench } from "udone:test"; bench("a", () => {});`,
				"src/b_test.ts":            `import { suite } from "./suite.ts"; suite();`,
				"src/suite.ts":             `import { bench } from "udone:test"; export const suite = () => bench("b", () => {});`,
				"src/plain_test.ts":        `import { test } from "udone:test"; test("t", () => {});`,
			}, []string{"src/my feature/a_test.ts", "src/b_test.ts", "src/plain_test.ts"}, "", &bench)

			require.Error(t, err)
			assert.EqualError(t, err, "-cpuprofile and -trace take one test file, and these may run benchmarks: src/my feature/a_test.ts, src/b_test.ts; name one of them after the flags")
			assert.NotContains(t, out, "Benchmark", "nothing was measured")
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func readJSON(t *testing.T, name string, v any) {
	t.Helper()
	content, err := os.ReadFile(name)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(content, v))
}

// TestRun_BenchesNotRun runs the tests of files with benchmarks, which udone
// test without -bench registers but does not run.
func TestRun_BenchesNotRun(t *testing.T) {
	out, err := runBench(t, map[string]string{
		"src/a_test.ts": `import { bench, test } from "udone:test";
test("a test", () => {});
bench("a bench", () => { throw new Error("a bench ran"); });
`,
		"src/b_test.ts": `import { bench } from "udone:test"; bench("only a bench", () => { throw new Error("a bench ran"); });`,
		"src/c_test.ts": `import { test } from "udone:test";`,
	}, []string{"src/a_test.ts", "src/b_test.ts", "src/c_test.ts"}, "", nil)

	require.NoError(t, err, out)
	assert.NotContains(t, out, "a bench ran")
	assert.Contains(t, out, "ok  \tsrc/a_test.ts\t")
	assert.NotContains(t, out, "b_test.ts", "a file of benchmarks alone is not printed")
	assert.Contains(t, out, "ok  \tsrc/c_test.ts\t", "a file of neither is, as before")
}

// TestRun_NothingRan says so where no file has anything to print.
func TestRun_NothingRan(t *testing.T) {
	app := func() map[string]string {
		return map[string]string{"src/a_test.ts": `import { bench } from "udone:test"; bench("a", () => {});`}
	}

	out, err := runBench(t, app(), []string{"src/a_test.ts"}, "", nil)
	require.NoError(t, err)
	assert.Equal(t, "no tests, only benchmarks, which -bench runs\n", out)

	out, err = runBench(t, app(), []string{"src/a_test.ts"}, "other", &Bench{Time: Benchtime{N: 1}})
	require.NoError(t, err)
	assert.Equal(t, "no benchmarks to run\n", out)
}
