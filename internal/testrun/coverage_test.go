package testrun

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/foalk-inc/udone/internal/srcmap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLineCounts maps the ranges V8 counts in served code, through its
// source map, to the lines of the source, and writes them as lcov.
func TestLineCounts(t *testing.T) {
	// span is the range of code from the first from to the end of the
	// first to after it, in UTF-16 units, counted count times.
	span := func(code, from, to string, count int) coverageRange {
		start := strings.Index(code, from)
		end := start + strings.Index(code[start:], to) + len(to)
		units := func(s string) int { return len(utf16.Encode([]rune(s))) }
		return coverageRange{StartOffset: units(code[:start]), EndOffset: units(code[:end]), Count: count}
	}
	const branch = "export function f(a) {\n  if (a) {\n    return 1;\n  }\n  return 2;\n}\nf(true);\n"
	const loop = "for (let i = 0; i < 3; i++) {\n  g();\n}\n"
	const shifted = "helper();\nrun();\nskip();\n"
	const wide = "const s = \"😀\";\nnever();\n"
	tests := map[string]struct {
		code     string
		mappings string // "": the code is its own source
		ranges   []coverageRange
		want     string
	}{
		"a branch not taken": {
			code: branch,
			ranges: []coverageRange{
				{StartOffset: 0, EndOffset: len(branch), Count: 1},
				span(branch, "function f", "\n}", 1),
				span(branch, "  return 2;", ";", 0),
			},
			want: "DA:1,1\nDA:2,1\nDA:3,1\nDA:4,1\nDA:5,0\nDA:6,1\nDA:7,1\nLF:7\nLH:6\n",
		},
		"a function never called": {
			code: branch,
			ranges: []coverageRange{
				{StartOffset: 0, EndOffset: len(branch), Count: 1},
				span(branch, "export function f", "\n}", 0),
			},
			want: "DA:1,0\nDA:2,0\nDA:3,0\nDA:4,0\nDA:5,0\nDA:6,0\nDA:7,1\nLF:7\nLH:1\n",
		},
		"the innermost range counts": {
			code: loop,
			ranges: []coverageRange{
				{StartOffset: 0, EndOffset: len(loop), Count: 1},
				span(loop, "{\n  g();", "}", 3),
			},
			want: "DA:1,3\nDA:2,3\nDA:3,3\nLF:3\nLH:3\n",
		},
		"code the source has not": {
			code:     shifted,
			mappings: ";AAAA;AACA",
			ranges: []coverageRange{
				{StartOffset: 0, EndOffset: len(shifted), Count: 1},
				span(shifted, "skip", ";", 0),
			},
			want: "DA:1,1\nDA:2,0\nLF:2\nLH:1\n",
		},
		"offsets in UTF-16 units": {
			code: wide,
			ranges: []coverageRange{
				{StartOffset: 0, EndOffset: len(utf16.Encode([]rune(wide))), Count: 1},
				span(wide, "never", ";", 0),
			},
			want: "DA:1,1\nDA:2,0\nLF:2\nLH:1\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m := srcmap.Same("a.js", tt.code)
			if tt.mappings != "" {
				var err error
				m, err = srcmap.Parse([]byte(`{"sources":["a.js"],"mappings":"` + tt.mappings + `"}`))
				require.NoError(t, err)
			}
			lineOf := func(line, column int) (int, bool) {
				_, from, _, ok := m.Source(line, column)
				return from, ok
			}
			var out bytes.Buffer

			err := coverage{"src/a.js": lineCounts(tt.code, tt.ranges, lineOf)}.lcov(&out)

			require.NoError(t, err)
			assert.Equal(t, "TN:\nSF:src/a.js\n"+tt.want+"end_of_record\n", out.String())
		})
	}
}

func TestCoverage_Summary(t *testing.T) {
	c := coverage{"src/b.ts": {1: 1, 2: 0, 3: 2, 4: 0}, "src/a.ts": {1: 1}}

	got := c.summary("coverage/lcov.info")

	assert.Equal(t, "coverage of lines, in coverage/lcov.info:\n  100.0%\tsrc/a.ts (1/1)\n  50.0%\tsrc/b.ts (2/4)\n  60.0%\ttotal (3/5)\n", got)
}
