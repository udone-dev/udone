package testrun

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/dev"
)

// coverageFile is where udone test -coverage writes its lcov, relative to
// the app.
const coverageFile = "coverage/lcov.info"

// scriptCoverage is what V8 says of a script it ran, as
// Profiler.takePreciseCoverage gives it.
type scriptCoverage struct {
	URL       string `json:"url"`
	Functions []struct {
		Ranges []coverageRange `json:"ranges"`
	} `json:"functions"`
}

// coverageRange is a range of a script that ran count times, in UTF-16
// units from its start, end excluded. Ranges nest: the innermost tells.
type coverageRange struct {
	StartOffset int `json:"startOffset"`
	EndOffset   int `json:"endOffset"`
	Count       int `json:"count"`
}

// startCoverage has V8 count, from now on, each block of the page's
// scripts that runs.
func startCoverage(ctx context.Context, pg *browser.Page) error {
	if err := pg.Call(ctx, "Profiler.enable", nil, nil); err != nil {
		return err
	}
	return pg.Call(ctx, "Profiler.startPreciseCoverage", map[string]any{"callCount": true, "detailed": true}, nil)
}

// takeCoverage is what V8 has counted of the page's scripts.
func takeCoverage(ctx context.Context, pg *browser.Page) ([]scriptCoverage, error) {
	var taken struct {
		Result []scriptCoverage `json:"result"`
	}
	err := pg.Call(ctx, "Profiler.takePreciseCoverage", nil, &taken)
	return taken.Result, err
}

// coverage is, by app file, relative to the app and slash-separated, how
// many times each of its lines ran, by line, counted from 1. A line that is
// code and never ran is there with 0.
type coverage map[string]map[int]int

// add adds what V8 counted of the scripts at origin of one page: those of
// the app's own src, not its tests, mapped to their files through sources.
// What sources cannot map is left out.
func (c coverage) add(ctx context.Context, sources *dev.Sources, origin string, scripts []scriptCoverage) {
	for _, script := range scripts {
		u, err := url.Parse(script.URL)
		if err != nil || u.Scheme+"://"+u.Host != origin {
			continue
		}
		name := strings.TrimPrefix(u.Path, "/")
		if !strings.HasPrefix(name, "src/") || compat.IsTest(name) {
			continue // udone's own modules, packages, and the tests
		}
		code, lineOf, ok := sources.Script(ctx, name, u.RawQuery)
		if !ok {
			continue
		}
		var ranges []coverageRange
		for _, f := range script.Functions {
			ranges = append(ranges, f.Ranges...)
		}
		lines := c[name]
		if lines == nil {
			lines = map[int]int{}
			c[name] = lines
		}
		for line, count := range lineCounts(code, ranges, lineOf) {
			lines[line] += count
		}
	}
}

// lineCounts is how many times each line of the source of code ran, as
// ranges count, where lineOf says which line of the source each line and
// column of code, counted from 1 in UTF-16 units, comes from. A line ran as
// many times as the part of it that ran most.
func lineCounts(code string, ranges []coverageRange, lineOf func(line, column int) (int, bool)) map[int]int {
	units := utf16.Encode([]rune(code))
	counts := make([]int, len(units))
	// Outer ranges first, so that those they hold count over them.
	ranges = slices.Clone(ranges)
	slices.SortStableFunc(ranges, func(a, b coverageRange) int {
		return cmp.Or(cmp.Compare(a.StartOffset, b.StartOffset), cmp.Compare(b.EndOffset, a.EndOffset))
	})
	for _, r := range ranges {
		for i := max(r.StartOffset, 0); i < min(r.EndOffset, len(units)); i++ {
			counts[i] = r.Count
		}
	}
	lines := map[int]int{}
	line, column := 1, 1
	for i, unit := range units {
		// A line's end is no part of it that runs.
		if from, ok := lineOf(line, column); ok && unit != '\n' && unit != '\r' {
			lines[from] = max(lines[from], counts[i])
		}
		column++
		if unit == '\n' {
			line, column = line+1, 1
		}
	}
	return lines
}

// write writes c as lcov to the file at name, making its directory.
func (c coverage) write(name string) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	if err := c.lcov(f); err != nil {
		_ = f.Close() // not actionable: the write failed already
		return err
	}
	return f.Close()
}

// lcov writes c in the lcov format, which Codecov, Coveralls and editors
// read: the lines of each file, in order.
func (c coverage) lcov(w io.Writer) error {
	var out strings.Builder
	for _, file := range slices.Sorted(maps.Keys(c)) {
		lines := c[file]
		hit := 0
		fmt.Fprintf(&out, "TN:\nSF:%s\n", file)
		for _, line := range slices.Sorted(maps.Keys(lines)) {
			fmt.Fprintf(&out, "DA:%d,%d\n", line, lines[line])
			if lines[line] > 0 {
				hit++
			}
		}
		fmt.Fprintf(&out, "LF:%d\nLH:%d\nend_of_record\n", len(lines), hit)
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// summary is, for each file of c and all together, the share of its lines
// of code that ran, saying where the lcov is.
func (c coverage) summary(written string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "coverage of lines, in %s:\n", written)
	total, totalHit := 0, 0
	for _, file := range slices.Sorted(maps.Keys(c)) {
		hit := 0
		for _, count := range c[file] {
			if count > 0 {
				hit++
			}
		}
		total, totalHit = total+len(c[file]), totalHit+hit
		fmt.Fprintf(&out, "  %s\t%s (%d/%d)\n", percent(hit, len(c[file])), file, hit, len(c[file]))
	}
	fmt.Fprintf(&out, "  %s\ttotal (%d/%d)\n", percent(totalHit, total), totalHit, total)
	return out.String()
}

// percent is hit of all as a percentage; that of no lines is 100%.
func percent(hit, all int) string {
	if all == 0 {
		return "100.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(hit)*100/float64(all))
}
