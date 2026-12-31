package testrun

import (
	"fmt"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/testapi"
)

// fileResult is how the tests of one file went.
type fileResult struct {
	file    string
	events  []testapi.Event // as the page sent them
	elapsed time.Duration
	// ended says why the page stopped, if not by itself: it timed out, or the
	// browser failed to open it.
	ended     string
	notLoaded bool // the browser could not load the page at all
	// requests are those of the page that failed in the browser, as
	// "url: net::ERR_…".
	requests []string
	// quiet says to print nothing of the file if it passed and nothing ran:
	// it has benchmarks, which udone test without -bench does not run, or,
	// with -bench, none of its benchmarks ran.
	quiet bool
	// coverage is what V8 counted of the page's scripts, with
	// Options.Coverage, and coverErr why it could not say.
	coverage []scriptCoverage
	coverErr error
}

// report prints r as go test prints a package: in verbose, each test as
// it runs and ends, otherwise only the tests that failed, with what they
// logged; then ok or FAIL with the file. origin, the server's URL, is cut
// from the stacks, which leaves the file's path. It reports whether the
// file passed, or nothing, if r.quiet says to.
func report(r fileResult, origin string, verbose bool) (string, bool) {
	var out strings.Builder
	failed := r.ended != ""
	ran := 0
	done := false
	timers := 0                   // the timers the page waits for after the tests
	var running []string          // the tests and steps begun and not ended, innermost last
	logs := map[string][]string{} // what each test logged, by name
	depth := map[string]int{}     // how deep in steps each test is
	line := func(indent int, format string, args ...any) {
		fmt.Fprintf(&out, "%s"+format+"\n", append([]any{strings.Repeat("    ", indent)}, args...)...)
	}
	for _, e := range r.events {
		switch e.Type {
		case "start":
			depth[e.Name] = len(running)
			running = append(running, e.Name)
			if verbose {
				line(0, "=== RUN   %s", e.Name)
			}
		case "console":
			text := clean(e.Text, origin)
			if e.Level == "error" || e.Level == "warn" {
				text = "console." + e.Level + ": " + text
			}
			switch {
			case verbose:
				line(0, "%s", text)
			case len(running) > 0:
				name := running[len(running)-1]
				logs[name] = append(logs[name], text)
			case e.Level == "error":
				line(0, "%s", text) // no test to show it with
			}
		case "pass", "fail", "ignore":
			d, ok := depth[e.Name]
			if !ok {
				d = len(running) // ignored: never begun
			}
			if n := len(running); n > 0 && running[n-1] == e.Name {
				running = running[:n-1]
			}
			if d == 0 && e.Type != "ignore" {
				ran++
			}
			status := map[string]string{"pass": "PASS", "fail": "FAIL", "ignore": "SKIP"}[e.Type]
			if e.Type == "fail" {
				failed = true
			} else if !verbose {
				continue
			}
			line(d, "--- %s: %s (%.2fs)", status, e.Name, e.Ms/1000)
			for _, l := range logs[e.Name] {
				indented(&out, d+1, l)
			}
			if e.Error != nil {
				indented(&out, d+1, errorText(*e.Error, origin))
			}
		case "uncaught":
			failed = true
			line(0, "uncaught error, outside any test:")
			indented(&out, 1, errorText(*e.Error, origin))
		case "load":
			failed = true
			line(0, "the file did not load:")
			indented(&out, 1, errorText(*e.Error, origin))
		case "run":
			failed = true
			line(0, "-run: the browser does not read the pattern; use the syntax Go and JavaScript share:")
			indented(&out, 1, errorText(*e.Error, origin))
		case "timers":
			timers = e.Count
		case "only":
			failed = true
			line(0, `a test has "only", so the others did not run; remove it before committing`)
		case "bench":
			if e.Name != "" {
				ran++
			}
			line(0, "%s", e.Text)
		case "done":
			done = true
		case "closed":
			if !done && r.ended == "" { // a page udone closed closes its socket too
				failed = true
				line(0, "the page closed before its tests ended")
			}
		}
	}
	switch {
	case r.ended != "":
		line(0, "%s", r.ended)
		switch {
		case len(running) > 0:
			line(1, "running %s", running[len(running)-1])
		case timers > 0 && !done:
			line(1, "waiting for %d timers the tests started; clear them, or give the test sanitizeOps: false", timers)
		}
	case !done && !failed:
		failed = true
		line(0, "the page ended before its tests did")
	}
	if failed && len(r.requests) > 0 {
		line(0, "requests that failed in the browser:")
		for _, request := range r.requests {
			line(1, "%s", strings.ReplaceAll(request, origin+"/", ""))
		}
	}
	if !failed && ran == 0 && r.quiet {
		return "", true
	}
	status, note := "ok  ", ""
	if failed {
		status = "FAIL"
	} else if ran == 0 {
		note = " [no tests to run]"
	}
	line(0, "%s\t%s\t%.3fs%s", status, r.file, r.elapsed.Seconds(), note)
	return out.String(), !failed
}

// errorText is the error's stack as the browser wrote it, with origin cut
// from its URLs and udone's own frames left out, after its message if the
// stack does not begin with it.
func errorText(e testapi.Error, origin string) string {
	switch {
	case e.Stack == "":
		return e.Message
	case strings.HasPrefix(e.Stack, e.Message):
		return clean(e.Stack, origin)
	}
	return e.Message + "\n" + clean(e.Stack, origin)
}

func clean(stack, origin string) string {
	var lines []string
	for l := range strings.SplitSeq(stack, "\n") {
		if strings.Contains(l, origin+"/@udone/"+testapi.Path) || strings.Contains(l, origin+"/@udone/"+testapi.BenchPath) {
			continue
		}
		lines = append(lines, strings.ReplaceAll(l, origin+"/", ""))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// indented writes text with each line indented.
func indented(out *strings.Builder, indent int, text string) {
	for l := range strings.SplitSeq(text, "\n") {
		out.WriteString(strings.Repeat("    ", indent) + l + "\n")
	}
}
