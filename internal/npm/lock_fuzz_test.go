package npm

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fuzz targets hold the Go answers to the resolver's on inputs no one
// wrote down. go test runs only their seeds; .github/workflows/fuzz.yml
// fuzzes them.

// FuzzNormalizeRange_AsResolver checks each range normalizeRange takes
// against how the resolver writes it in the lock it makes.
func FuzzNormalizeRange_AsResolver(f *testing.F) {
	for _, r := range []string{
		"", "*", "x", "1", "^1", "~1", "1.x", "1.2", "^1.2", "~1.2", "1.2.x", "^1.x", "~1.x", "1.2.*",
		"1.2.3", "^1.2.3", "~1.2.3", "^1.0.0", "~1.0.0", "^1.2.0", "~1.2.0", "1.0.0", "^10.4.0", "~10.4.2",
		"0", "^0", "~0", "0.2", "^0.2", "~0.2", "^0.2.0", "^0.2.5", "~0.2.5", "0.2.5",
		"0.0", "^0.0", "~0.0", "^0.0.3", "~0.0.3", "^0.0.0", "~0.0.0", "0.0.0", "2.x.x", "^2.x",
	} {
		f.Add(r)
	}
	f.Fuzz(func(t *testing.T, r string) {
		normalized, ok := normalizeRange(r)
		if !ok {
			return // the resolver answers
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first call may compile the WASM
		defer cancel()
		// The registry has one version, the lowest the range takes.
		registry := map[string]any{"p": packument("p", map[string]map[string]any{lowest(r): {}})}

		made := ask(t, ctx, map[string]any{"reqs": []string{"p@" + r}, "packuments": registry})

		var lock lockFile
		require.NoError(t, json.Unmarshal([]byte(made.Lock), &lock))
		require.Len(t, lock.Specifiers, 1)
		for key := range lock.Specifiers {
			assert.Equal(t, key, "npm:p@"+normalized)
		}
	})
}

// lowest is the lowest version a range rangeForm takes allows: its numbers,
// with 0 for those missing or x.
func lowest(r string) string {
	parts := strings.Split(strings.TrimLeft(r, "^~"), ".")
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	for i, p := range parts {
		if !number.MatchString(p) {
			parts[i] = "0"
		}
	}
	return strings.Join(parts, ".")
}

var number = regexp.MustCompile(`^[0-9]+$`)

// FuzzLockAnswer_AsResolver checks that a lock lockAnswer answers is one the
// resolver answers the same way. reqs are separated by newlines.
func FuzzLockAnswer_AsResolver(f *testing.F) {
	for _, dir := range []string{"demos/react", "examples/preact", "examples/solid", "web"} {
		manifest, err := os.ReadFile(filepath.Join("..", "..", dir, "package.json"))
		require.NoError(f, err)
		declared, err := ParseManifest(manifest)
		require.NoError(f, err)
		lock, err := os.ReadFile(filepath.Join("..", "..", dir, "js.lock"))
		require.NoError(f, err)
		text := strings.ReplaceAll(string(lock), "\r\n", "\n")
		f.Add(strings.Join(declared.Reqs(), "\n"), text)
		// A tarball, where the resolver prints one: the registry's, and
		// another origin's.
		for _, url := range []string{Public.NPM + "x/-/x-1.0.0.tgz", "https://evil.example/x.tgz"} {
			f.Add(strings.Join(declared.Reqs(), "\n"), withTarball(text, url))
		}
	}
	// An optional peer: among the dependencies, as the resolver writes one,
	// not locked, and locked but not a dependency.
	both := "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"dependencies\": [\n        \"b\"\n      ],\n      \"optionalPeers\": [\n        \"b\"\n      ]\n    },\n    \"b@1.0.0\": {}\n  }\n}\n"
	unlocked := "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"optionalPeers\": [\n        \"b\"\n      ]\n    }\n  }\n}\n"
	notDependency := "{\n  \"version\": \"5\",\n  \"specifiers\": {\n    \"npm:a@1\": \"1.0.0\",\n    \"npm:b@1\": \"1.0.0\"\n  },\n  \"npm\": {\n    \"a@1.0.0\": {\n      \"optionalPeers\": [\n        \"b\"\n      ]\n    },\n    \"b@1.0.0\": {}\n  }\n}\n"
	f.Add("a@^1.0.0", both)
	f.Add("a@^1.0.0", unlocked)
	f.Add("a@^1.0.0\nb@^1.0.0", notDependency)
	f.Fuzz(func(t *testing.T, reqs, lock string) {
		list := strings.Split(reqs, "\n")
		packages, written, ok := lockAnswer(list, []byte(lock), Public.JSR, true)
		if !ok {
			return // the resolver answers
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()

		want := frozen(t, ctx, list, lock)

		assert.Equal(t, want.Packages, packages)
		assert.Equal(t, want.Lock, string(written))
	})
}

// withTarball is lock with url as the tarball of its first package with
// fields, written last, as the resolver writes one.
func withTarball(lock, url string) string {
	start := strings.Index(lock, `"npm": {`)
	if start < 0 {
		return lock
	}
	end := strings.Index(lock[start:], "\n    }")
	if end < 0 {
		return lock
	}
	at := start + end
	return lock[:at] + ",\n      \"tarball\": \"" + url + "\"" + lock[at:]
}
