package testrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/testapi"
)

// Bench is how udone test -bench runs the benchmarks of the test files, in
// place of their tests.
type Bench struct {
	Time        Benchtime
	Count       int     // how many times each runs, each a line of its own; 0 is once
	Mem         bool    // also report bytes allocated per call
	CPUThrottle float64 // slow the CPU this many times, as for a slow phone; 0 or 1, not at all
	CPUProfile  string  // write a CPU profile of each file's benchmarks here, as DevTools reads it
	Trace       string  // write a trace of each file's benchmarks here, as DevTools and Perfetto read it
}

// Benchtime is how long each benchmark runs, as go test's -benchtime: for a
// time, as 1s, or a number of calls, as 100x.
type Benchtime struct {
	D time.Duration
	N int
}

func (t *Benchtime) String() string {
	if t.N > 0 {
		return strconv.Itoa(t.N) + "x"
	}
	return t.D.String()
}

// Set reads -benchtime.
func (t *Benchtime) Set(s string) error {
	if n, ok := strings.CutSuffix(s, "x"); ok {
		calls, err := strconv.Atoi(n)
		if err != nil || calls <= 0 {
			return fmt.Errorf("invalid count %q", s)
		}
		*t = Benchtime{N: calls}
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return fmt.Errorf("invalid duration %q", s)
	}
	*t = Benchtime{D: d}
	return nil
}

// mentionsBench matches a module that may register benchmarks.
var mentionsBench = regexp.MustCompile(`\bbench\b`)

// WithBenches lists those of the test files, of the app at appDir, that name
// bench, and so may have benchmarks: -bench opens a page for these alone.
func WithBenches(appDir string, files []string) ([]string, error) {
	var with []string
	for _, file := range files {
		content, err := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(file)))
		if err != nil {
			return nil, err
		}
		if mentionsBench.Match(content) {
			with = append(with, file)
		}
	}
	return with, nil
}

// benchModule is where the page has bench.js.
const benchModule = "/@udone/" + testapi.BenchPath

// maxN is the most calls a run takes, as in go test.
const maxN = 1_000_000_000

// heapSamplingInterval is the mean bytes between the allocations the heap
// profiler samples for -benchmem: V8's own default, which estimates the bytes
// of a run that allocates some megabytes to a percent or so, and slows it
// little. Smaller slowed the run many times over for no closer an estimate.
const heapSamplingInterval = 32 << 10

// traceCategories are those DevTools' Performance panel records.
var traceCategories = []string{
	"devtools.timeline", "disabled-by-default-devtools.timeline", "disabled-by-default-devtools.timeline.frame",
	"disabled-by-default-devtools.timeline.stack", "v8.execute", "disabled-by-default-v8.cpu_profiler",
	"blink.user_timing", "blink.console", "toplevel", "latencyInfo",
}

// benchDef is a benchmark as the page lists it.
type benchDef struct {
	Name     string `json:"name"`
	Group    string `json:"group"`
	Baseline bool   `json:"baseline"`
	Ignore   bool   `json:"ignore"`
}

// runBenches runs the benchmarks of file, loaded in pg, adding what they
// give to p as events, and returns why it stopped early, if it did.
func (o Options) runBenches(ctx context.Context, b *browser.Browser, pg *browser.Page, file string, p *page, trace *traceRecorder) string {
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	stopped := func() string {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Sprintf("timed out after %s", o.Timeout)
		}
		return "stopped"
	}
	select {
	case <-p.ended: // runFile has loaded the file
	case <-ctx.Done():
		return stopped()
	}
	events, _ := p.said()
	if slices.ContainsFunc(events, func(e testapi.Event) bool { return e.Type == "load" || e.Type == "run" || e.Type == "closed" }) {
		return "" // the report says why
	}
	s := &benchSession{Bench: *o.Bench, pg: pg, file: file, p: p}
	if err := s.run(ctx, b, o.Run, len(o.Files) > 1, trace); err != nil {
		if ctx.Err() != nil {
			return stopped()
		}
		return err.Error()
	}
	return ""
}

// benchSession runs the benchmarks of one page.
type benchSession struct {
	Bench
	pg   *browser.Page
	file string
	p    *page
}

// run runs the benchmarks of the page whose names match pattern. several
// says there are other files, whose profiles and traces need names of
// their own.
func (s *benchSession) run(ctx context.Context, b *browser.Browser, pattern string, several bool, trace *traceRecorder) error {
	var listed struct {
		Only    bool       `json:"only"`
		Benches []benchDef `json:"benches"`
	}
	if err := s.pg.Eval(ctx, fmt.Sprintf("import(%s).then((m) => m.list(%s))", jsString(benchModule), jsString(pattern)), &listed); err != nil {
		return err
	}
	if listed.Only {
		s.p.add(testapi.Event{Type: "only"})
	}
	names := benchNames(listed.Benches)
	width := 0
	for i, d := range listed.Benches {
		if d.Ignore {
			s.p.add(testapi.Event{Type: "ignore", Name: names[i]})
		} else {
			width = max(width, len(names[i]))
		}
	}
	if width == 0 {
		return nil // none to run
	}
	version, err := b.Version(ctx)
	if err != nil {
		return err
	}
	s.p.add(testapi.Event{Type: "bench", Text: s.header(version)})
	if s.CPUThrottle > 1 {
		if err := s.pg.Call(ctx, "Emulation.setCPUThrottlingRate", map[string]any{"rate": s.CPUThrottle}, nil); err != nil {
			return err
		}
	}
	if s.CPUProfile != "" {
		if err := s.pg.Call(ctx, "Profiler.enable", nil, nil); err != nil {
			return err
		}
		if err := s.pg.Call(ctx, "Profiler.start", nil, nil); err != nil {
			return err
		}
	}
	if s.Trace != "" {
		config := map[string]any{"recordMode": "recordAsMuchAsPossible", "includedCategories": traceCategories, "excludedCategories": []string{"*"}}
		if err := s.pg.Call(ctx, "Tracing.start", map[string]any{"transferMode": "ReportEvents", "traceConfig": config}, nil); err != nil {
			return err
		}
	}

	medians := make([]float64, len(listed.Benches)) // ns/op, 0 for one that did not run
	for i, d := range listed.Benches {
		if d.Ignore {
			continue
		}
		var nsPerOp []float64
		for range max(s.Count, 1) {
			r, err := s.measure(ctx, i)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				s.p.add(testapi.Event{Type: "fail", Name: names[i], Error: thrown(err)})
				nsPerOp = nil
				break
			}
			nsPerOp = append(nsPerOp, r.nsPerOp)
			s.p.add(testapi.Event{Type: "bench", Name: names[i], Text: r.line(names[i], width, s.Mem)})
		}
		medians[i] = median(nsPerOp)
	}
	if text := summaries(listed.Benches, medians); text != "" {
		s.p.add(testapi.Event{Type: "bench", Text: text})
	}

	if s.CPUProfile != "" {
		var stopped struct {
			Profile json.RawMessage `json:"profile"`
		}
		if err := s.pg.Call(ctx, "Profiler.stop", nil, &stopped); err != nil {
			return err
		}
		if err := os.WriteFile(outputName(s.CPUProfile, s.file, several), stopped.Profile, 0o644); err != nil {
			return err
		}
	}
	if s.Trace != "" {
		if err := s.pg.Call(ctx, "Tracing.end", nil, nil); err != nil {
			return err
		}
		select {
		case <-trace.complete:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := os.WriteFile(outputName(s.Trace, s.file, several), trace.json(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// header is what go test prints of a package before its benchmarks, as
// benchstat reads it: the machine, the file, and the browser in place of the
// CPU.
func (s *benchSession) header(browserVersion string) string {
	lines := []string{"goos: " + runtime.GOOS, "goarch: " + runtime.GOARCH, "pkg: " + s.file, "browser: " + browserVersion}
	if s.CPUThrottle > 1 {
		lines = append(lines, "cpu-throttle: "+strconv.FormatFloat(s.CPUThrottle, 'g', -1, 64))
	}
	return strings.Join(lines, "\n")
}

// benchResult is how one run of a benchmark went.
type benchResult struct {
	n       int
	nsPerOp float64
	bytes   float64 // per op, with -benchmem
}

// measure runs the benchmark at index i as go test runs one: once, then,
// for -benchtime=Nx, N times, or, for a time, more times at each run until
// a run takes that long. The runs before the last warm it up; the last is
// the result. A run's length is its wall time, so that a benchmark that times
// little of each call with b.start() and b.end() does not run for ever. With
// -benchmem, one more run of as many calls measures what they allocate.
func (s *benchSession) measure(ctx context.Context, i int) (benchResult, error) {
	n := 1
	took, err := s.runN(ctx, i, n)
	switch goal := float64(s.Time.D); {
	case err != nil:
	case s.Time.N > 0:
		if s.Time.N > 1 {
			n = s.Time.N
			took, err = s.runN(ctx, i, n)
		}
	default:
		if goal == 0 {
			goal = float64(time.Second)
		}
		for err == nil && took.wall < goal && n < maxN {
			n = predictN(goal, n, took.wall)
			took, err = s.runN(ctx, i, n)
		}
	}
	if err != nil {
		return benchResult{}, err
	}
	r := benchResult{n: n, nsPerOp: took.timed / float64(n)}
	if s.Mem {
		bytes, err := s.allocated(ctx, i, n)
		if err != nil {
			return benchResult{}, err
		}
		r.bytes = bytes / float64(n)
	}
	return r, nil
}

// predictN is how many calls the next run takes to last goal ns, given that
// the last took last calls in ns: as go test predicts it, 1.2 times the
// estimate, at most 100 times as many as before and at least one more.
func predictN(goal float64, last int, ns float64) int {
	ns = max(ns, 1)
	n := int(min(goal*float64(last)/ns, maxN))
	n += n / 5
	n = min(n, 100*last)
	n = max(n, last+1)
	return min(n, maxN)
}

// took is the ns a run took: wall, all of it, and timed, of the part timed.
type took struct {
	wall, timed float64
}

// runN collects garbage, then calls the benchmark at index i n times in the
// page.
func (s *benchSession) runN(ctx context.Context, i, n int) (took, error) {
	if err := s.pg.Call(ctx, "HeapProfiler.collectGarbage", nil, nil); err != nil {
		return took{}, err
	}
	var ms struct {
		Wall  float64 `json:"wall"`
		Timed float64 `json:"timed"`
	}
	if err := s.pg.Eval(ctx, s.runExpr(i, n), &ms); err != nil {
		return took{}, err
	}
	return took{wall: ms.Wall * float64(time.Millisecond), timed: ms.Timed * float64(time.Millisecond)}, nil
}

// runExpr is the expression that runs the benchmark at index i n times.
func (s *benchSession) runExpr(i, n int) string {
	return fmt.Sprintf("import(%s).then((m) => m.run(%d, %d))", jsString(benchModule), i, n)
}

// allocated is the bytes n calls of the benchmark at index i allocate on
// the JavaScript heap, as V8's sampling heap profiler estimates them,
// counting what was collected meanwhile.
func (s *benchSession) allocated(ctx context.Context, i, n int) (float64, error) {
	if err := s.pg.Call(ctx, "HeapProfiler.collectGarbage", nil, nil); err != nil {
		return 0, err
	}
	sampling := map[string]any{
		"samplingInterval":                 heapSamplingInterval,
		"includeObjectsCollectedByMajorGC": true,
		"includeObjectsCollectedByMinorGC": true,
	}
	if err := s.pg.Call(ctx, "HeapProfiler.startSampling", sampling, nil); err != nil {
		return 0, err
	}
	err := s.pg.Eval(ctx, s.runExpr(i, n), nil)
	var stopped struct {
		Profile struct {
			Head heapNode `json:"head"`
		} `json:"profile"`
	}
	if stop := s.pg.Call(ctx, "HeapProfiler.stopSampling", nil, &stopped); err == nil {
		err = stop
	}
	return stopped.Profile.Head.total(), err
}

// heapNode is a node of a sampling heap profile: the bytes allocated in a
// function, as estimated, and in what it called.
type heapNode struct {
	SelfSize float64    `json:"selfSize"`
	Children []heapNode `json:"children"`
}

func (n heapNode) total() float64 {
	sum := n.SelfSize
	for _, c := range n.Children {
		sum += c.total()
	}
	return sum
}

// line is r in go test's format: the name, padded to width, the calls of
// the run, and ns/op, with B/op for -benchmem.
func (r benchResult) line(name string, width int, mem bool) string {
	text := fmt.Sprintf("%-*s\t%8d\t%s", width, name, r.n, prettyPrint(r.nsPerOp, "ns/op"))
	if mem {
		text += fmt.Sprintf("\t%8d B/op", int64(math.Round(r.bytes)))
	}
	return text
}

// prettyPrint formats x with unit as go test does: more digits for smaller
// values, in columns.
func prettyPrint(x float64, unit string) string {
	var format string
	switch y := math.Abs(x); {
	case y == 0 || y >= 999.95:
		format = "%10.0f %s"
	case y >= 99.995:
		format = "%12.1f %s"
	case y >= 9.9995:
		format = "%13.2f %s"
	case y >= 0.99995:
		format = "%14.3f %s"
	case y >= 0.099995:
		format = "%15.4f %s"
	case y >= 0.0099995:
		format = "%16.5f %s"
	case y >= 0.00099995:
		format = "%17.6f %s"
	default:
		format = "%18.7f %s"
	}
	return fmt.Sprintf(format, x, unit)
}

// benchNames are the names of the benchmarks as go test writes them, which
// benchstat reads: Benchmark and the name, its spaces as underscores and
// what does not print escaped, with #01, #02 after a name that came before.
func benchNames(benches []benchDef) []string {
	names := make([]string, len(benches))
	seen := map[string]int{}
	for i, d := range benches {
		var b strings.Builder
		b.WriteString("Benchmark")
		for _, r := range d.Name {
			switch {
			case unicode.IsSpace(r):
				b.WriteByte('_')
			case !strconv.IsPrint(r):
				q := strconv.QuoteRune(r)
				b.WriteString(q[1 : len(q)-1])
			default:
				b.WriteRune(r)
			}
		}
		name := b.String()
		if k := seen[name]; k > 0 {
			seen[name]++
			name = fmt.Sprintf("%s#%02d", name, k)
		} else {
			seen[name] = 1
		}
		names[i] = name
	}
	return names
}

// summaries compares the benchmarks of each group, as deno bench does: how
// many times faster or slower than the group's baseline, or its fastest,
// each other one is, by the median ns/op. A group of fewer than two that
// ran has none.
func summaries(benches []benchDef, medians []float64) string {
	var groups []string
	for _, d := range benches {
		if d.Group != "" && !slices.Contains(groups, d.Group) {
			groups = append(groups, d.Group)
		}
	}
	var out strings.Builder
	for _, group := range groups {
		var ran []int
		for i, d := range benches {
			if d.Group == group && medians[i] > 0 {
				ran = append(ran, i)
			}
		}
		if len(ran) < 2 {
			continue
		}
		b := ran[0] // the baseline, or else the fastest
		for _, i := range ran {
			if benches[i].Baseline {
				b = i
				break
			}
			if medians[i] < medians[b] {
				b = i
			}
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, "summary of group %s\n  %s", group, benches[b].Name)
		for _, i := range ran {
			if i == b {
				continue
			}
			if medians[i] >= medians[b] {
				fmt.Fprintf(&out, "\n     %.2fx faster than %s", medians[i]/medians[b], benches[i].Name)
			} else {
				fmt.Fprintf(&out, "\n     %.2fx slower than %s", medians[b]/medians[i], benches[i].Name)
			}
		}
	}
	return out.String()
}

// median is that of values, 0 for none.
func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Sorted(slices.Values(values))
	if len(sorted)%2 == 1 {
		return sorted[len(sorted)/2]
	}
	return (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
}

// outputName is where -cpuprofile or -trace, name, puts the file of the
// test file named file: name, or, if several files have benchmarks, name
// with the file's path in it, as cpu.chat-parse_test.cpuprofile for
// src/chat/parse_test.ts.
func outputName(name, file string, several bool) string {
	if !several {
		return name
	}
	stem := strings.TrimSuffix(strings.TrimPrefix(file, "src/"), path.Ext(file))
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext) + "." + strings.ReplaceAll(stem, "/", "-") + ext
}

// jsString is s as a JavaScript string literal.
func jsString(s string) string {
	quoted, _ := json.Marshal(s) // not actionable: a string always marshals
	return string(quoted)
}

// thrown is the error a benchmark threw, as Eval gives it: the stack, as
// the browser wrote it, its first line the message, without the frame of
// the expression Eval evaluated.
func thrown(err error) *testapi.Error {
	var lines []string
	for l := range strings.SplitSeq(err.Error(), "\n") {
		if !strings.Contains(l, "at <anonymous>:") {
			lines = append(lines, l)
		}
	}
	return &testapi.Error{Message: lines[0], Stack: strings.Join(lines, "\n")}
}

// traceRecorder keeps the events of the trace a page records, which the
// browser sends once the trace ends, and hands the others on.
type traceRecorder struct {
	chunks   []json.RawMessage // JSON arrays of trace events
	complete chan struct{}     // closed once the browser has sent them all
}

func newTraceRecorder() *traceRecorder { return &traceRecorder{complete: make(chan struct{})} }

// listen is a listener of the page's events that keeps the trace's and
// hands the others to next.
func (t *traceRecorder) listen(next func(method string, params json.RawMessage)) func(method string, params json.RawMessage) {
	return func(method string, params json.RawMessage) {
		switch method {
		case "Tracing.dataCollected":
			var data struct {
				Value json.RawMessage `json:"value"`
			}
			if json.Unmarshal(params, &data) == nil {
				t.chunks = append(t.chunks, data.Value)
			}
		case "Tracing.tracingComplete":
			close(t.complete)
		default:
			next(method, params)
		}
	}
}

// json is the trace as a file DevTools and Perfetto open, once complete.
func (t *traceRecorder) json() []byte {
	out := []byte(`{"traceEvents":[`)
	first := true
	for _, chunk := range t.chunks {
		inner := strings.TrimSpace(string(chunk))
		inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(inner, "["), "]"))
		if inner == "" {
			continue
		}
		if !first {
			out = append(out, ',')
		}
		first = false
		out = append(out, inner...)
	}
	return append(out, "]}\n"...)
}
