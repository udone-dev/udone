package npm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// locked reads the lock of an app of this repository, and what it declares.
func locked(tb testing.TB, dir string) (reqs []string, lock string) {
	tb.Helper()
	manifest, err := os.ReadFile(filepath.Join("..", "..", dir, "package.json"))
	require.NoError(tb, err)
	declared, err := ParseManifest(manifest)
	require.NoError(tb, err)
	text, err := os.ReadFile(filepath.Join("..", "..", dir, "js.lock"))
	require.NoError(tb, err)
	return declared.Reqs(), strings.ReplaceAll(string(text), "\r\n", "\n")
}

// older is a lock that udone wrote before 0.8.0, with two versions of a name,
// an alias, a peer, an optional peer, an optional dependency, os and cpu, and
// the flags.
func older(tb testing.TB) (reqs []string, lock string) {
	tb.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", "older.lock"))
	require.NoError(tb, err)
	return []string{"a@^1.0.0", "b@^2.0.0"}, strings.ReplaceAll(string(text), "\r\n", "\n")
}

// A lock udone wrote comes back as it is, whatever its line endings: dev and
// build tell by its bytes whether js.importmap.json is made from it.
func TestReadLock_AsWritten(t *testing.T) {
	type app struct {
		reqs     []string
		lock     string
		packages int
	}
	apps := map[string]app{}
	for dir, packages := range map[string]int{"demos/preact": 1, "demos/react": 6, "demos/solid": 6, "examples/react": 7, "web": 31} {
		reqs, lock := locked(t, dir)
		apps[dir] = app{reqs, lock, packages}
	}
	reqs, lock := older(t)
	apps["an older lock"] = app{reqs, lock, 6}
	apps["JSR"] = app{[]string{"@jsr/a__b@1.0.0"}, oneLocked("@jsr/a__b", Public.JSR+"~/11/@jsr/a__b/1.0.0.tgz"), 1}
	for name, a := range apps {
		for ending, text := range map[string]string{"LF": a.lock, "CRLF": strings.ReplaceAll(a.lock, "\n", "\r\n"), "tabs": strings.ReplaceAll(a.lock, "  ", "\t")} {
			t.Run(name+" "+ending, func(t *testing.T) {
				packages, written, err := readLock(a.reqs, []byte(text), Public.JSR, true)

				require.NoError(t, err)
				assert.Equal(t, a.lock, string(written))
				assert.Len(t, packages, a.packages)
			})
		}
	}
}

func TestReadLock_Packages(t *testing.T) {
	reqs, lock := older(t)

	packages, _, err := readLock(reqs, []byte(lock), Public.JSR, true)

	require.NoError(t, err)
	var ids []string
	for _, p := range packages {
		ids = append(ids, p.Name+"@"+p.Version)
		assert.Equal(t, defaultTarball(p.Name, p.Version), p.Dist.Tarball)
		assert.Regexp(t, sha512Integrity, p.Dist.Integrity)
	}
	assert.Equal(t, []string{"a@1.2.0", "b@1.0.0", "b@2.1.0", "d@1.0.0", "e@1.0.0", "f@1.0.0"}, ids, "e and f without the versions of their peers")
}

// Every range is found in a lock an older udone wrote, by how that wrote it.
func TestReadLock_OlderRanges(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("testdata", "lock_ranges.json"))
	require.NoError(t, err)
	var ranges [][2]string // as package.json has it, and as the lock does
	require.NoError(t, json.Unmarshal(text, &ranges))
	require.NotEmpty(t, ranges)
	for _, r := range ranges {
		lock, err := json.Marshal(map[string]any{"version": "5", "specifiers": map[string]string{"npm:p@" + r[1]: "4.2.1"}, "npm": map[string]any{"p@4.2.1": map[string]any{}}})
		require.NoError(t, err)

		packages, _, err := readLock([]string{"p@" + r[0]}, lock, Public.JSR, true)

		if assert.NoError(t, err, "%q, written %q", r[0], r[1]) {
			assert.Len(t, packages, 1)
		}
	}
}

// Two ranges that differ in what they take are not taken for each other.
func TestMeaning_Differs(t *testing.T) {
	for _, r := range [][2]string{{"^4", "^5"}, {"^4", ">=4"}, {">4.1.0", ">=4.1.0"}, {"<5.0.0", "<=5.0.0"}, {"4.2.1", "^4.2.1"}, {"<5.0.0-beta.1", "<5"}, {"^3 || ^4", "^3"}, {"latest", "next"}, {"*", ">=1"}} {
		assert.NotEqual(t, meaning(r[0]), meaning(r[1]), "%s and %s", r[0], r[1])
	}
}

// Without frozen, what is no longer declared is dropped, and what only it
// reached.
func TestReadLock_Removed(t *testing.T) {
	_, lock := older(t)

	packages, written, err := readLock([]string{"b@^2.0.0"}, []byte(lock), Public.JSR, false)

	require.NoError(t, err)
	assert.Len(t, packages, 1)
	assert.NotContains(t, string(written), "a@1")
	assert.Contains(t, string(written), `"b@2.1.0"`)
}

func TestReadLock_Refused(t *testing.T) {
	reqs, text := locked(t, "examples/react")
	field := func(name, value string) string {
		return `{"version":"5","specifiers":{"npm:a@1":"1.0.0"},"npm":{"a@1.0.0":{` + `"` + name + `":` + value + `}}}`
	}
	a := []string{"a@^1.0.0"}
	tests := map[string]struct {
		reqs    []string
		lock    string
		wantErr string
	}{
		"a requirement not locked":          {reqs: append(reqs[:len(reqs):len(reqs)], "zod@^4.0.0"), lock: text, wantErr: `not locked: ["npm:zod@4"]`},
		"a requirement no longer declared":  {reqs: reqs[1:], lock: text, wantErr: "no longer declared"},
		"a requirement changed":             {reqs: append([]string{"react@^19.0.0"}, reqs[1:]...), lock: text, wantErr: "run udone tidy"},
		"another version":                   {reqs: reqs, lock: strings.Replace(text, `"version": "5"`, `"version": "4"`, 1), wantErr: `unsupported version "4"; run udone tidy -u`},
		"cut short":                         {reqs: reqs, lock: text[:len(text)/2], wantErr: "restore it from version control, or run udone tidy -u"},
		"a merge conflict":                  {reqs: reqs, lock: "<<<<<<< HEAD\n" + text, wantErr: "js.lock has the conflict of a merge in it: take the file of either side, then run udone tidy"},
		"not JSON":                          {reqs: reqs, lock: "{", wantErr: "js.lock"},
		"a tarball elsewhere":               {reqs: a, lock: field("tarball", `"https://example.com/a.tgz"`), wantErr: "not the npm registry's"},
		"a dependency not there":            {reqs: a, lock: field("dependencies", `["b"]`), wantErr: "a@1.0.0 depends on b"},
		"a weak hash":                       {reqs: a, lock: field("integrity", `"sha1-AAAA"`), wantErr: "unsupported integrity"},
		"a package not there":               {reqs: a, lock: `{"version":"5","specifiers":{"npm:a@1":"1.0.0"}}`, wantErr: "a@1.0.0 is asked for"},
		"a JSR package without its tarball": {reqs: []string{"@jsr/a__b@1.0.0"}, lock: oneLocked("@jsr/a__b", ""), wantErr: "run udone tidy -u"},
		"a JSR package's tarball elsewhere": {reqs: []string{"@jsr/a__b@1.0.0"}, lock: oneLocked("@jsr/a__b", "https://registry.npmjs.org/@jsr/a__b/-/a__b-1.0.0.tgz"), wantErr: "run udone tidy -u"},
		"a package locked for its sheets, whose modules the app loads now": {reqs: a, lock: field("sheetsOnly", "true"), wantErr: "a@1.0.0 for its style sheets only"},
		"a package locked for its sheets, that another depends on now": {
			reqs:    []string{"sheets:a@1", "b@1"},
			lock:    `{"version":"5","specifiers":{"npm:a@1":"1.0.0","npm:b@1":"1.0.0"},"npm":{"a@1.0.0":{"sheetsOnly":true},"b@1.0.0":{"dependencies":["a"]}}}`,
			wantErr: "a@1.0.0 for its style sheets only",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := readLock(tt.reqs, []byte(tt.lock), Public.JSR, true)

			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// What an older udone or an editor may have left is read.
func TestReadLock_Taken(t *testing.T) {
	variants := `{"version":"5","specifiers":{"npm:a@1.0.0":"1.0.0"},"npm":{"a@1.0.0":{"dependencies":["b@1.0.0_c@1.0.0","x@npm:b@1.0.0_d@1.0.0"]},"b@1.0.0_c@1.0.0":{},"b@1.0.0_d@1.0.0":{}}}`
	tests := map[string]struct {
		reqs     []string
		lock     string
		packages int
	}{
		"variants of one version by its peers": {reqs: []string{"a@1.0.0"}, lock: variants, packages: 2},
		"the npm registry's tarball":           {reqs: []string{"a@1"}, lock: `{"version":"5","specifiers":{"npm:a@1":"1.0.0"},"npm":{"a@1.0.0":{"tarball":"https://registry.npmjs.org/a/-/a-1.0.0.tgz"}}}`, packages: 1},
		"an optional peer not locked":          {reqs: []string{"a@1"}, lock: `{"version":"5","specifiers":{"npm:a@1":"1.0.0"},"npm":{"a@1.0.0":{"optionalPeers":["b"]}}}`, packages: 1},
		"one range declared twice":             {reqs: []string{"a@^1.0.0", "a@1"}, lock: `{"version":"5","specifiers":{"npm:a@1":"1.0.0"},"npm":{"a@1.0.0":{}}}`, packages: 1},
		"a package for its sheets":             {reqs: []string{"sheets:a@1"}, lock: `{"version":"5","specifiers":{"npm:a@1":"1.0.0"},"npm":{"a@1.0.0":{"sheetsOnly":true}}}`, packages: 1},
		"a package for its sheets, locked with its dependencies": {
			reqs: []string{"sheets:a@1"}, lock: `{"version":"5","specifiers":{"npm:a@1":"1.0.0"},"npm":{"a@1.0.0":{"dependencies":["b"]},"b@1.0.0":{}}}`, packages: 2,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			packages, written, err := readLock(tt.reqs, []byte(tt.lock), Public.JSR, true)

			require.NoError(t, err)
			assert.Len(t, packages, tt.packages)
			_, again, err := readLock(tt.reqs, written, Public.JSR, true)
			require.NoError(t, err, "what it writes is read")
			assert.Equal(t, string(written), string(again))
		})
	}
}

// FuzzReadLock checks that any lock is read or refused, and that what is
// written for one that is read gives the same again. reqs are separated by
// newlines. go test runs only the seeds; .github/workflows/fuzz.yml fuzzes.
func FuzzReadLock(f *testing.F) {
	for _, dir := range []string{"demos/react", "examples/preact", "examples/solid", "web"} {
		reqs, lock := locked(f, dir)
		f.Add(strings.Join(reqs, "\n"), lock)
	}
	reqs, lock := older(f)
	f.Add(strings.Join(reqs, "\n"), lock)
	f.Fuzz(func(t *testing.T, reqs, lock string) {
		list := strings.Split(reqs, "\n")
		packages, written, err := readLock(list, []byte(lock), Public.JSR, true)
		if err != nil {
			return
		}

		again, same, err := readLock(list, written, Public.JSR, true)

		require.NoError(t, err)
		assert.Equal(t, packages, again)
		assert.Equal(t, string(written), string(same))
	})
}

func TestNormalizeRange_Others(t *testing.T) {
	for _, r := range []string{">=1", "1 - 2", "^1 || ^2", "latest", "1.2.3-beta.1", "v1", "=1.2.3", "01.2.3", "1.x.3", "npm:a@1", "workspace:*", "^ 1"} {
		_, ok := normalizeRange(r)

		assert.False(t, ok, "%q is kept as written", r)
	}
}

// oneLocked is a lock of name@1.0.0 alone,
// with tarball unless it is empty.
func oneLocked(name, tarball string) string {
	field := ""
	if tarball != "" {
		field = ",\n      \"tarball\": \"" + tarball + "\""
	}
	return `{
  "version": "5",
  "specifiers": {
    "npm:` + name + `@1.0.0": "1.0.0"
  },
  "npm": {
    "` + name + `@1.0.0": {
      "integrity": "sha512-z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg=="` + field + `
    }
  }
}
`
}
