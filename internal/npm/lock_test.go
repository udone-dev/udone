package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ask runs the resolver on a request and reads its answer.
func ask(tb testing.TB, ctx context.Context, request map[string]any) resolution {
	tb.Helper()
	body, err := json.Marshal(request)
	require.NoError(tb, err)
	answer, err := wasmtest.Helper(tb).Resolve(ctx, body, false)
	require.NoError(tb, err)
	var result resolution
	require.NoError(tb, json.Unmarshal(answer, &result))
	require.Empty(tb, result.Missing)
	return result
}

// frozen asks the resolver for a frozen resolve of reqs with lock.
func frozen(tb testing.TB, ctx context.Context, reqs []string, lock string) resolution {
	tb.Helper()
	return ask(tb, ctx, map[string]any{
		"reqs": reqs, "frozen": true, "lock": lock, "packuments": map[string]any{},
		"registries": map[string]string{"@jsr": Public.JSR}, // as the client sends them
	})
}

// packument is a registry document of name with these versions, each with
// its fields beside its dist.
func packument(name string, versions map[string]map[string]any) map[string]any {
	all := map[string]any{}
	times := map[string]any{}
	latest := ""
	for v, fields := range versions {
		info := map[string]any{
			"version": v,
			"dist": map[string]any{
				"tarball":   fmt.Sprintf("https://registry.npmjs.org/%s/-/%s-%s.tgz", name, name, v),
				"integrity": "sha512-z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg==",
			},
		}
		for k, value := range fields {
			info[k] = value
		}
		all[v] = info
		times[v] = "2020-01-01T00:00:00.000Z"
		if latest == "" || v > latest {
			latest = v
		}
	}
	return map[string]any{"name": name, "dist-tags": map[string]any{"latest": latest}, "versions": all, "time": times}
}

// TestLockAnswer_AsResolver holds lockAnswer to the resolver's answers, for
// the repository's apps and for a lock with what an app's seldom has.
func TestLockAnswer_AsResolver(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	type app struct {
		reqs []string
		lock string
	}
	apps := map[string]app{}
	for _, dir := range []string{"demos/preact", "demos/react", "demos/solid", "examples/preact", "examples/react", "examples/solid", "web"} {
		manifest, err := os.ReadFile(filepath.Join("..", "..", dir, "package.json"))
		require.NoError(t, err)
		declared, err := ParseManifest(manifest)
		require.NoError(t, err)
		lock, err := os.ReadFile(filepath.Join("..", "..", dir, "js.lock"))
		require.NoError(t, err)
		apps[dir] = app{declared.Reqs(), strings.ReplaceAll(string(lock), "\r\n", "\n")}
	}
	// Two versions of one name, an alias, a peer, an optional peer, an
	// optional dependency,
	// os and cpu, and the flags, in a lock the resolver writes.
	reqs := []string{"a@^1.0.0", "b@^2.0.0"}
	made := ask(t, ctx, map[string]any{"reqs": reqs, "packuments": map[string]any{
		"a": packument("a", map[string]map[string]any{"1.2.0": {
			"dependencies":         map[string]string{"b": "^1.0.0", "alias": "npm:d@^1.0.0", "e": "^1.0.0", "f": "^1.0.0"},
			"optionalDependencies": map[string]string{"d": "^1.0.0"},
			"os":                   []string{"darwin", "linux"}, "cpu": []string{"x64", "arm64"},
			"deprecated": "use b", "scripts": map[string]string{"postinstall": "x"}, "bin": map[string]string{"a": "a.js"},
		}}),
		"b": packument("b", map[string]map[string]any{"1.0.0": {}, "2.1.0": {}}),
		"d": packument("d", map[string]map[string]any{"1.0.0": {}}),
		"e": packument("e", map[string]map[string]any{"1.0.0": {"peerDependencies": map[string]string{"b": "^1.0.0"}}}),
		"f": packument("f", map[string]map[string]any{"1.0.0": {
			"peerDependencies":     map[string]string{"b": "^1.0.0"},
			"peerDependenciesMeta": map[string]any{"b": map[string]bool{"optional": true}},
		}}),
	}})
	apps["made"] = app{reqs, made.Lock}
	// A package of JSR's registry, with its tarball there.
	apps["JSR"] = app{[]string{"@jsr/a__b@1.0.0"}, oneLocked("@jsr/a__b", Public.JSR+"~/11/@jsr/a__b/1.0.0.tgz")}
	require.Contains(t, made.Lock, `"os": ["darwin", "linux"]`, "the made lock has what the test is for")
	require.Contains(t, made.Lock, `"alias@npm:d@1.0.0"`)
	require.Contains(t, made.Lock, `"b@1.0.0"`)
	require.Contains(t, made.Lock, `_b@1.0.0`)
	require.Contains(t, made.Lock, `"optionalPeers"`)

	for name, a := range apps {
		for ending, lock := range map[string]string{"LF": a.lock, "CRLF": strings.ReplaceAll(a.lock, "\n", "\r\n")} {
			t.Run(name+" "+ending, func(t *testing.T) {
				want := frozen(t, ctx, a.reqs, lock)

				packages, written, ok := lockAnswer(a.reqs, []byte(lock), Public.JSR)

				require.True(t, ok, "a lock the resolver wrote is answered in Go")
				assert.Equal(t, want.Packages, packages)
				assert.Equal(t, want.Lock, string(written))
			})
		}
	}
}

func TestLockAnswer_GivesUp(t *testing.T) {
	lock, err := os.ReadFile(filepath.Join("..", "..", "examples", "react", "js.lock"))
	require.NoError(t, err)
	manifest, err := os.ReadFile(filepath.Join("..", "..", "examples", "react", "package.json"))
	require.NoError(t, err)
	declared, err := ParseManifest(manifest)
	require.NoError(t, err)
	text := strings.ReplaceAll(string(lock), "\r\n", "\n")
	reqs := declared.Reqs()
	// Printed as the resolver prints it, but with two variants of b@1.0.0.
	variants := `{
  "version": "5",
  "specifiers": {
    "npm:a@1.0.0": "1.0.0"
  },
  "npm": {
    "a@1.0.0": {
      "dependencies": [
        "b@1.0.0_c@1.0.0",
        "x@npm:b@1.0.0_c@1.0.0_c@1.0.0"
      ]
    },
    "b@1.0.0_c@1.0.0": {},
    "b@1.0.0_c@1.0.0_c@1.0.0": {}
  }
}
`

	tests := map[string]struct {
		reqs []string
		lock string
	}{
		"a requirement not locked":          {reqs: append(reqs[:len(reqs):len(reqs)], "zod@^4.0.0"), lock: text},
		"a requirement changed":             {reqs: append([]string{"react@^19.0.0"}, reqs[1:]...), lock: text},
		"a range the resolver writes":       {reqs: append([]string{"react@>=19.3.1 <20"}, reqs[1:]...), lock: text},
		"a package not reached":             {reqs: reqs, lock: strings.Replace(text, `  "npm": {`, `  "npm": {`+"\n    \"x@1.0.0\": {},", 1)},
		"variants of one version":           {reqs: []string{"a@1.0.0"}, lock: variants},
		"printed differently":               {reqs: reqs, lock: strings.ReplaceAll(text, "  ", "\t")},
		"another version":                   {reqs: reqs, lock: strings.Replace(text, `"version": "5"`, `"version": "4"`, 1)},
		"not JSON":                          {reqs: reqs, lock: "{"},
		"explicit tarball":                  {reqs: []string{"a@^1.0.0"}, lock: "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"tarball\": \"https://example.com/a.tgz\"\n    }\n  }\n}\n"},
		"the registry's tarball":            {reqs: []string{"a@^1.0.0"}, lock: "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"tarball\": \"https://registry.npmjs.org/a/-/a-1.0.0.tgz\"\n    }\n  }\n}\n"},
		"an optional peer not locked":       {reqs: []string{"a@^1.0.0"}, lock: "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"optionalPeers\": [\n        \"b\"\n      ]\n    }\n  }\n}\n"},
		"an optional peer not a dep":        {reqs: []string{"a@^1.0.0", "b@^1.0.0"}, lock: "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\",\n    \"npm:b@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"optionalPeers\": [\n        \"b\"\n      ]\n    },\n    \"b@1.0.0\": {}\n  }\n}\n"},
		"a JSR package without its tarball": {reqs: []string{"@jsr/a__b@1.0.0"}, lock: oneLocked("@jsr/a__b", "")},
		"a JSR package's tarball elsewhere": {reqs: []string{"@jsr/a__b@1.0.0"}, lock: oneLocked("@jsr/a__b", "https://registry.npmjs.org/@jsr/a__b/-/a__b-1.0.0.tgz")},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, ok := lockAnswer(tt.reqs, []byte(tt.lock), Public.JSR)

			assert.False(t, ok, "the resolver answers")
		})
	}

	t.Run("duplicate normalized requirements", func(t *testing.T) {
		lock := "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {}\n  }\n}\n"
		pkgs, _, ok := lockAnswer([]string{"a@^1.0.0", "a@1"}, []byte(lock), Public.JSR)
		assert.True(t, ok)
		assert.Len(t, pkgs, 1)
	})
}

func TestNormalizeRange_Others(t *testing.T) {
	for _, r := range []string{">=1", "1 - 2", "^1 || ^2", "latest", "1.2.3-beta.1", "v1", "=1.2.3", "01.2.3", "1.x.3", "npm:a@1", "workspace:*", "^ 1"} {
		_, ok := normalizeRange(r)

		assert.False(t, ok, "%q is left to the resolver", r)
	}
}

// oneLocked is a lock, as the resolver prints it, of name@1.0.0 alone,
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

func TestInRange(t *testing.T) {
	tests := map[string]struct {
		text, version string
		in, ok        bool
	}{
		"in a caret range":          {text: "^2.0.4", version: "2.1.0", in: true, ok: true},
		"below it":                  {text: "^2.0.4", version: "2.0.3", ok: true},
		"at its end":                {text: "^2.0.4", version: "3.0.0", ok: true},
		"a caret range below 1":     {text: "^0.31.0", version: "0.32.0", ok: true},
		"a tilde range":             {text: "~1.2.3", version: "1.2.9", in: true, ok: true},
		"an exact version":          {text: "1.2.3", version: "1.2.3", in: true, ok: true},
		"another exact version":     {text: "1.2.3", version: "1.2.4", ok: true},
		"any":                       {text: "*", version: "9.9.9", in: true, ok: true},
		"a major alone":             {text: "2", version: "2.9.0", in: true, ok: true},
		"a range udone cannot read": {text: ">=1 <2", version: "1.5.0"},
		"a prerelease":              {text: "^1.0.0", version: "1.1.0-beta.1"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in, ok := InRange(tt.text, tt.version)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.in, in)
		})
	}
}
