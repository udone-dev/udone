package srcmap

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testMap maps "ab cd\nef" to a.ts: ab to 3:1, cd to 3:9, a later line of
// nothing to nothing, and ef to 1:5.
var testMap = Map{sources: []string{"a.ts"}, lines: [][]segment{
	{{column: 0, fromLine: 2, fromColumn: 0}, {column: 3, fromLine: 2, fromColumn: 8}},
	{{column: 0, source: -1}, {column: 1, fromLine: 0, fromColumn: 4}},
}}

func TestMap_Source(t *testing.T) {
	tests := map[string]struct {
		line, column         int
		wantLine, wantColumn int // 0: unknown
	}{
		"a segment's start":  {line: 1, column: 1, wantLine: 3, wantColumn: 1},
		"within a segment":   {line: 1, column: 3, wantLine: 3, wantColumn: 1},
		"the next segment":   {line: 1, column: 4, wantLine: 3, wantColumn: 9},
		"past the line":      {line: 1, column: 400, wantLine: 3, wantColumn: 9},
		"back in the source": {line: 2, column: 2, wantLine: 1, wantColumn: 5},
		"from no source":     {line: 2, column: 1},
		"past the code":      {line: 3, column: 1},
		"line 0":             {line: 0, column: 1},
		"column 0":           {line: 1, column: 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := Parse(testMap.JSON())
			require.NoError(t, err)

			source, line, column, ok := m.Source(tt.line, tt.column)

			assert.Equal(t, tt.wantLine > 0, ok)
			assert.Equal(t, []int{tt.wantLine, tt.wantColumn}, []int{line, column})
			if ok {
				assert.Equal(t, "a.ts", source)
			}
		})
	}
}

func TestMap_Through(t *testing.T) {
	// Code whose first line is the second of testMap's code, and the reverse.
	outer := Map{sources: []string{"a.js"}, lines: [][]segment{
		{{column: 0, fromLine: 1, fromColumn: 1}},
		{{column: 2, fromLine: 0, fromColumn: 4}, {column: 5, fromLine: 9}},
	}}

	m := outer.Through(testMap)

	source, line, column, ok := m.Source(1, 1)
	assert.True(t, ok)
	assert.Equal(t, "a.ts", source)
	assert.Equal(t, []int{1, 5}, []int{line, column})
	_, line, column, ok = m.Source(2, 3)
	assert.True(t, ok)
	assert.Equal(t, []int{3, 9}, []int{line, column})
	_, _, _, ok = m.Source(2, 6)
	assert.False(t, ok, "a place inner does not have")
}

func TestSame(t *testing.T) {
	code := "const s = \"日本😀\"; f();\n\n  g();"

	m, err := Parse(Same("a.js", code).JSON())

	require.NoError(t, err)
	for _, at := range [][]int{{1, 1}, {1, 18}, {3, 3}} {
		source, line, column, ok := m.Source(at[0], at[1])
		assert.True(t, ok)
		assert.Equal(t, "a.js", source)
		assert.Equal(t, at, []int{line, column})
	}
}

func TestDetach(t *testing.T) {
	for _, code := range []string{"", "a();", "a();\n"} {
		attached := Attach(code, testMap.JSON())
		assert.True(t, Attached(attached))

		got, m, err := Detach(attached)

		require.NoError(t, err)
		assert.Equal(t, code, got)
		assert.Equal(t, testMap.sources, m.sources)
	}
}

func TestDetach_Unreadable(t *testing.T) {
	tests := map[string]string{
		"none":             "a();",
		"not base64":       "a();" + comment + "%",
		"not JSON":         "a();" + comment + base64.StdEncoding.EncodeToString([]byte("{")),
		"a bad digit":      Attach("a();", []byte(`{"sources":["a.ts"],"mappings":"A!AA"}`)),
		"a number cut off": Attach("a();", []byte(`{"sources":["a.ts"],"mappings":"AAAg"}`)),
		"two numbers":      Attach("a();", []byte(`{"sources":["a.ts"],"mappings":"AA"}`)),
		"no such source":   Attach("a();", []byte(`{"sources":[],"mappings":"AAAA"}`)),
	}
	for name, code := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := Detach(code)

			assert.Error(t, err)
		})
	}
}
