package npm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ranges and versions are read as npm's own node-semver reads them, by its
// test data.
func TestInRange_AsNodeSemver(t *testing.T) {
	data := nodeSemver(t)
	for _, row := range data.Include {
		in, ok := InRange(row[0], row[1])
		assert.True(t, ok && in, "%q has %s (read: %v)", row[0], row[1], ok)
	}
	for _, row := range data.Exclude {
		in, _ := InRange(row[0], row[1])
		assert.False(t, in, "%q does not have %s", row[0], row[1])
	}
}

func TestRelease_compare_AsNodeSemver(t *testing.T) {
	for _, row := range nodeSemver(t).Greater {
		later, ok := parseRelease(row[0])
		require.True(t, ok, row[0])
		earlier, ok := parseRelease(row[1])
		require.True(t, ok, row[1])

		assert.Equal(t, 1, later.compare(earlier), "%s is after %s", row[0], row[1])
		assert.Equal(t, -1, earlier.compare(later), "%s is before %s", row[1], row[0])
		assert.Zero(t, later.compare(later), row[0])
	}
}

type semverData struct {
	Include, Exclude, Greater [][2]string
}

func nodeSemver(tb testing.TB) semverData {
	tb.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", "semver.json"))
	require.NoError(tb, err)
	var data semverData
	require.NoError(tb, json.Unmarshal(text, &data))
	require.NotEmpty(tb, data.Include)
	require.NotEmpty(tb, data.Exclude)
	require.NotEmpty(tb, data.Greater)
	return data
}

// What its test data leaves out, as node-semver answers it.
func TestInRange(t *testing.T) {
	tests := map[string]struct {
		text, version string
		want          bool
	}{
		"a prerelease of the end":     {text: ">=2.0.0-alpha <2", version: "2.0.0-beta", want: false},
		"a caret on 0.0":              {text: "^0.0", version: "0.0.5", want: true},
		"the end of a caret on 0.0":   {text: "^0.0", version: "0.1.0", want: false},
		"a later prerelease of it":    {text: "^1.2.3-beta.2", version: "1.2.3-beta.10", want: true},
		"a prerelease of a later one": {text: "^1.2.3-beta.2", version: "1.3.0-beta.1", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in, ok := InRange(tt.text, tt.version)

			assert.True(t, ok)
			assert.Equal(t, tt.want, in)
		})
	}
}

// The loose forms npm takes, of which old packages have some.
func TestReadRange_Loose(t *testing.T) {
	tests := map[string]string{
		">=1.0.0 && <2.0.0": ">=1.0.0 <2.0.0",
		">=1.0.0, <2.0.0":   "<2.0.0",
		">=1 && <2.0.0-0":   ">=1 <2.0.0-0",
		"^1.00.0":           "^1.0.0",
		"^01.0.10":          "^1.0.10",
		"^1.0.0beta":        "^1.0.0-beta",
		">=1.0.0beta1":      ">=1.0.0-beta1",
		"1.x.0":             "1.x",
		"latest || ^1":      "^1",
	}
	for loose, strict := range tests {
		t.Run(loose, func(t *testing.T) {
			got, ok := readRange(loose)
			want, _ := parseRange(strict)

			require.True(t, ok)
			assert.Equal(t, want, got)
			assert.Equal(t, meaning(strict), meaning(loose))
		})
	}
	for _, tag := range []string{"next", "beta-1", "https://example.com/a.tgz"} {
		_, ok := readRange(tag)
		assert.False(t, ok, tag)
	}
}

// What is no range or no version is told apart from a version out of range.
func TestInRange_NotRead(t *testing.T) {
	tests := map[string]struct{ text, version string }{
		"a tag":                     {text: "next", version: "1.0.0"},
		"a URL":                     {text: "https://example.com/a.tgz", version: "1.0.0"},
		"a git requirement":         {text: "git:v1.2.0", version: "1.2.0"},
		"one part that is no range": {text: "^1.0.0 || next", version: "1.0.0"},
		"a number too large":        {text: "9007199254740992", version: "1.0.0"},
		"a partial version":         {text: "^1.0.0", version: "1.0"},
		"a number after an x":       {text: "1.x.3", version: "1.0.3"},
		"a leading zero":            {text: "^1.0.0", version: "1.02.0"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in, ok := InRange(tt.text, tt.version)

			assert.False(t, ok)
			assert.False(t, in)
		})
	}
}
