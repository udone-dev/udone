package npm_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/offline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_Fetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, downloads := npmtest.Package(t, "@scope/greet", "1.0.0", map[string]string{"lib/index.js": "export {};"})
	client := npmtest.Client(t, "")
	cache := t.TempDir()

	require.NoError(t, client.Fetch(ctx, cache, filepath.Join(cache, "a"), []npm.Package{p}))
	require.NoError(t, client.Fetch(ctx, cache, filepath.Join(cache, "b"), []npm.Package{p}))

	content, err := os.ReadFile(filepath.Join(cache, "b", "@scope", "greet", "lib", "index.js"))
	require.NoError(t, err)
	assert.Equal(t, "export {};", string(content))
	assert.EqualValues(t, 1, downloads.Load(), "the second tree must come from the cached archive")
}

// As udone -offline: a package in the cache unpacks, and one that is not
// fails at once, naming what it lacks, with no request and no retry.
func TestClient_Fetch_Offline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	cached, downloads := npmtest.Package(t, "cached", "1.0.0", map[string]string{"index.js": "export {};"})
	missing, missingDownloads := npmtest.Package(t, "missing", "1.0.0", map[string]string{"index.js": "export const missing = 1;"})
	client := npmtest.Client(t, "")
	cache := t.TempDir()
	require.NoError(t, client.Fetch(ctx, cache, filepath.Join(cache, "online"), []npm.Package{cached}))
	online := http.DefaultTransport
	http.DefaultTransport = offline.Transport{}
	t.Cleanup(func() { http.DefaultTransport = online })

	require.NoError(t, client.Fetch(ctx, cache, filepath.Join(cache, "a"), []npm.Package{cached}))
	start := time.Now()
	err := client.Fetch(ctx, cache, filepath.Join(cache, "b"), []npm.Package{missing})

	assert.FileExists(t, filepath.Join(cache, "a", "cached", "index.js"))
	assert.Equal(t, int32(1), downloads.Load())
	assert.ErrorIs(t, err, offline.Err)
	assert.ErrorContains(t, err, missing.Dist.Tarball)
	assert.Zero(t, missingDownloads.Load())
	assert.Less(t, time.Since(start), time.Second, "no retry")
}

func TestClient_Fetch_Types(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{"index.js": "export {};"})
	// Two versions of one name, which the tree cannot hold, but only types.
	unist2, downloads2 := npmtest.Package(t, "@types/unist", "2.0.11", map[string]string{"index.d.ts": "export {};"})
	unist3, downloads3 := npmtest.Package(t, "@types/unist", "3.0.3", map[string]string{"index.d.ts": "export {};"})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")

	err := npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{greet, unist2, unist3})

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(tree, "greet", "index.js"))
	assert.NoDirExists(t, filepath.Join(tree, "@types"), "the browser never loads types")
	assert.EqualValues(t, 0, downloads2.Load()+downloads3.Load())
}

func TestClient_FetchTypes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{"index.js": "export {};"})
	unist2, _ := npmtest.Package(t, "@types/unist", "2.0.11", map[string]string{"index.d.ts": "export type V2 = 2;"})
	unist3, _ := npmtest.Package(t, "@types/unist", "3.0.3", map[string]string{"index.d.ts": "export type V3 = 3;"})
	packages := []npm.Package{unist3, greet, unist2}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	client := npmtest.Client(t, "")
	require.NoError(t, client.Fetch(ctx, cache, tree, packages))

	require.NoError(t, client.FetchTypes(ctx, cache, tree, packages))
	require.NoError(t, client.FetchTypes(ctx, cache, tree, packages), "a second time does nothing")

	content, err := os.ReadFile(filepath.Join(tree, "@types", "unist", "index.d.ts"))
	require.NoError(t, err)
	assert.Equal(t, "export type V3 = 3;", string(content), "of two versions the newest is kept")
	assert.FileExists(t, filepath.Join(tree, "greet", "index.js"))
}

func TestClient_FetchTypes_RequiresFetchFirst(t *testing.T) {
	cache := t.TempDir()
	missingTree := filepath.Join(cache, "missing-tree")
	unist, _ := npmtest.Package(t, "@types/unist", "3.0.3", map[string]string{"index.d.ts": "export type V3 = 3;"})
	client := npm.NewClient(npm.Registries{}, 0, slog.New(slog.DiscardHandler))

	err := client.FetchTypes(t.Context(), cache, missingTree, []npm.Package{unist})

	assert.Error(t, err)
	assert.NoDirExists(t, missingTree, "FetchTypes must not create pkgDir before Fetch")
}

func TestClient_Fetch_Integrity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	other, _ := npmtest.Package(t, "other", "1.0.0", map[string]string{"index.js": "tampered"})

	tests := map[string]struct {
		integrity string
	}{
		"hash of other content": {integrity: other.Dist.Integrity},
		"weaker algorithm":      {integrity: "sha1-2jmj7l5rSw0yVb/vlWAYkK/YBwk="},
		"empty":                 {integrity: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{"index.js": "export {};"})
			p.Dist.Integrity = tt.integrity
			cache := t.TempDir()

			err := npmtest.Client(t, "").Fetch(ctx, cache, filepath.Join(cache, "tree"), []npm.Package{p})

			assert.Error(t, err)
			assert.NoDirExists(t, filepath.Join(cache, "tree"))
			entries, err := os.ReadDir(filepath.Join(cache, "tarballs"))
			require.NoError(t, err)
			assert.Empty(t, entries, "a rejected archive must not be cached")
		})
	}
}

// npm.jsr.io may build a version's tarball again; the error says how to lock
// the new one. A tarball of the npm registry does not change.
func TestClient_Fetch_RebuiltJSRTarball(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	gone := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(gone.Close)
	other, _ := npmtest.Package(t, "other", "1.0.0", map[string]string{"index.js": "rebuilt"})

	tests := map[string]struct {
		name     string
		edit     func(p *npm.Package)
		wantHint bool
	}{
		"JSR, other content":   {name: "@jsr/a__b", edit: func(p *npm.Package) { p.Dist.Integrity = other.Dist.Integrity }, wantHint: true},
		"JSR, no longer there": {name: "@jsr/a__b", edit: func(p *npm.Package) { p.Dist.Tarball = gone.URL }, wantHint: true},
		"npm, other content":   {name: "greet", edit: func(p *npm.Package) { p.Dist.Integrity = other.Dist.Integrity }},
		"npm, no longer there": {name: "greet", edit: func(p *npm.Package) { p.Dist.Tarball = gone.URL }},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, _ := npmtest.Package(t, tt.name, "1.0.0", map[string]string{"index.js": "export {};"})
			tt.edit(&p)
			cache := t.TempDir()

			err := npmtest.Client(t, "").Fetch(ctx, cache, filepath.Join(cache, "tree"), []npm.Package{p})

			require.Error(t, err)
			assert.Equal(t, tt.wantHint, strings.Contains(err.Error(), "run udone tidy -u"), err.Error())
		})
	}
}

func TestClient_Fetch_UnsafePaths(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	tests := map[string]struct {
		name string
		file string
	}{
		"file climbs out":  {name: "greet", file: "../../escaped.js"},
		"name climbs out":  {name: "../escaped", file: "index.js"},
		"name is absolute": {name: "/escaped", file: "index.js"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, _ := npmtest.Package(t, tt.name, "1.0.0", map[string]string{tt.file: "x"})
			cache := t.TempDir()

			err := npmtest.Client(t, "").Fetch(ctx, cache, filepath.Join(cache, "tree"), []npm.Package{p})

			assert.Error(t, err)
		})
	}
}

func TestFiles(t *testing.T) {
	tree := fstest.MapFS{"greet/index.js": {Data: []byte("export {};")}}
	handler := npm.Files(tree, []npm.Package{{Name: "greet", Version: "1.0.0"}})

	tests := map[string]struct {
		path string
		want int
	}{
		"locked version": {path: "greet@1.0.0/index.js", want: http.StatusOK},
		"other version":  {path: "greet@2.0.0/index.js", want: http.StatusNotFound},
		"no version":     {path: "greet/index.js", want: http.StatusNotFound},
		"missing file":   {path: "greet@1.0.0/nope.js", want: http.StatusNotFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://udone.test/", nil)
			r.URL.Path = tt.path // as left by http.StripPrefix
			w := httptest.NewRecorder()

			handler.ServeHTTP(w, r)

			assert.Equal(t, tt.want, w.Code)
		})
	}
}

func TestClient_Resolve(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, map[string][]string{"greet": {"1.0.0", "1.2.0"}}, nil)
	client := npmtest.Client(t, registry)

	packages, lock, err := client.Resolve(ctx, []string{"greet@^1.0.0"}, nil, false)
	require.NoError(t, err)
	require.Len(t, packages, 1)
	assert.Equal(t, "greet@1.2.0", packages[0].ID)

	again, sameLock, err := client.Resolve(ctx, []string{"greet@^1.0.0"}, lock, true)
	require.NoError(t, err)
	require.Len(t, again, 1)
	// The lock keeps no tarball URL: it names the default registry's.
	assert.Equal(t, packages[0].ID, again[0].ID, "a frozen resolve must reproduce the lock")
	assert.Equal(t, packages[0].Dist.Integrity, again[0].Dist.Integrity)
	assert.Equal(t, string(lock), string(sameLock))
}

// A JSR package is resolved against JSR's registry, by the name it publishes
// it under, and the lock keeps its tarball, which a frozen resolve gives back.
func TestClient_Resolve_JSR(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	npmRegistry := npmtest.Registry(t, map[string][]string{"zod": {"4.0.0"}}, nil)
	jsrRegistry := npmtest.Registry(t, map[string][]string{"@jsr/a__b": {"1.0.0"}, "@jsr/a__c": {"2.0.0"}},
		map[string]map[string]string{"@jsr/a__b@1.0.0": {"@jsr/a__c": "2.0.0", "zod": "^4.0.0"}})
	client := npm.NewClient(npm.Registries{NPM: npmRegistry, JSR: jsrRegistry}, 0, slog.New(slog.DiscardHandler))
	m, err := npm.ParseManifest([]byte(`{"dependencies":{"@a/b":"jsr:^1.0.0"}}`))
	require.NoError(t, err)

	packages, lock, err := client.Resolve(ctx, m.Reqs(), nil, false)
	require.NoError(t, err)
	again, sameLock, err := client.Resolve(ctx, m.Reqs(), lock, true)
	require.NoError(t, err)

	tarballs := map[string]string{}
	for _, p := range packages {
		tarballs[p.ID] = p.Dist.Tarball
	}
	assert.Equal(t, map[string]string{
		"@jsr/a__b@1.0.0": jsrRegistry + "@jsr/a__b.tgz",
		"@jsr/a__c@2.0.0": jsrRegistry + "@jsr/a__c.tgz",
		"zod@4.0.0":       npmRegistry + "zod.tgz",
	}, tarballs)
	assert.Contains(t, string(lock), jsrRegistry+"@jsr/a__b.tgz", "js.lock says where the package came from")
	assert.Equal(t, packages[:2], again[:2], "the frozen lock gives the same tarballs of JSR")
	assert.Equal(t, string(lock), string(sameLock))
}

func TestClient_Resolve_NotOnNPM(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, nil, nil)

	_, _, err := npmtest.Client(t, registry).Resolve(ctx, []string{"@a/b@1"}, nil, false)

	assert.ErrorContains(t, err, `404 Not Found (if @a/b is a package of JSR, declare it in package.json as "@a/b": "jsr:<range>")`)
}

// A lock edited to fetch a package from elsewhere, with an integrity that
// matches what is there, is refused, not fetched.
func TestClient_Resolve_FrozenTarballElsewhere(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	lock := `{
  "version": "5",
  "specifiers": {
    "npm:greet@1": "1.0.0"
  },
  "npm": {
    "greet@1.0.0": {
      "integrity": "sha512-z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg==",
      "tarball": "https://evil.example/greet.tgz"
    }
  }
}
`

	packages, _, err := npmtest.Client(t, npm.Public.NPM).Resolve(ctx, []string{"greet@^1.0.0"}, []byte(lock), true)

	assert.ErrorContains(t, err, "which is not the npm registry's")
	assert.Empty(t, packages)
}

func TestClient_Resolve_FrozenWithoutLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	_, _, err := npmtest.Client(t, npm.Public.NPM).Resolve(ctx, nil, nil, true)

	assert.ErrorContains(t, err, "js.lock is missing")
}

func TestClient_Resolve_UnknownPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, nil, nil)

	_, _, err := npmtest.Client(t, registry).Resolve(ctx, []string{"nope@1"}, nil, false)

	assert.ErrorContains(t, err, "404", "a client error must fail at once")
}

func TestClient_Resolve_Workspace(t *testing.T) {
	registry := npmtest.Registry(t, map[string][]string{"@me/ui": {"1.0.0"}}, nil)

	_, _, err := npmtest.Client(t, registry).Resolve(t.Context(), []string{"@me/ui@workspace:*"}, nil, false)

	assert.ErrorContains(t, err, `name the package's directory instead, as "@me/ui": "file:../ui"`)
}

const testManifest = `{"dependencies":{"b":"^1"},"devDependencies":{"a":"~2"}}`

const jsrManifest = `{"dependencies":{"b":"^1","@qumo/moq":"jsr:^0.31.0"},"devDependencies":{"@std/assert":"jsr:1","@x/y":"jsr:^1"}}`

// npmJSRManifest declares JSR packages as npx jsr add writes them.
const npmJSRManifest = `{"dependencies":{"b":"^1","@qumo/moq":"npm:@jsr/qumo__moq@^0.31.0"},"devDependencies":{"@std/assert":"npm:@jsr/std__assert@1"}}`

func TestManifest_Reqs(t *testing.T) {
	tests := map[string]struct {
		content string
		want    []string
	}{
		"both kinds, sorted": {content: testManifest, want: []string{"a@~2", "b@^1"}},
		"JSR, as its registry names it": {
			content: jsrManifest,
			want:    []string{"@jsr/qumo__moq@^0.31.0", "@jsr/std__assert@1", "@jsr/x__y@^1", "b@^1"},
		},
		"JSR as npx jsr add writes it": {
			content: npmJSRManifest,
			want:    []string{"@jsr/qumo__moq@^0.31.0", "@jsr/std__assert@1", "b@^1"},
		},
		"a local package": {content: `{"dependencies":{"b":"^1","@acme/client":"file:../client"}}`, want: []string{"b@^1"}},
		"no dependencies": {content: `{}`, want: nil},
		"without Vite's own": {
			content: `{"dependencies": {"react": "^19"}, "devDependencies": {"vite": "^8", "@vitejs/plugin-react": "^6"}}`,
			want:    []string{"react@^19"},
		},
		"only Vite's own": {content: `{"devDependencies": {"vite": "^8"}}`, want: nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := npm.ParseManifest([]byte(tt.content))
			require.NoError(t, err)

			assert.Equal(t, tt.want, m.Reqs())
		})
	}
}

func TestManifest_ViteTools(t *testing.T) {
	m, err := npm.ParseManifest([]byte(`{
		"dependencies": {"react": "^19", "vite": "^8", "invite": "^1", "vitest-like": "^1"},
		"devDependencies": {
			"vite": "^8", "@vitejs/plugin-react": "^6", "vite-plugin-solid": "^2",
			"vite-tsconfig-paths": "^5", "@tailwindcss/vite": "^4", "@preact/preset-vite": "^2",
			"tailwindcss": "^4", "@types/react": "^19", "vitest": "^3", "@acme/vitejs": "^1"
		}
	}`))
	require.NoError(t, err)

	assert.Equal(t, []string{"@preact/preset-vite", "@tailwindcss/vite", "@vitejs/plugin-react", "vite", "vite-plugin-solid", "vite-tsconfig-paths"}, m.ViteTools())
}

func TestManifest_SolidBeforeTwo(t *testing.T) {
	tests := map[string]struct {
		manifest string
		want     string
	}{
		"caret 1":            {manifest: `{"dependencies": {"solid-js": "^1.9.12"}}`, want: "^1.9.12"},
		"tilde 1":            {manifest: `{"dependencies": {"solid-js": "~1.9"}}`, want: "~1.9"},
		"x range":            {manifest: `{"dependencies": {"solid-js": "1.x"}}`, want: "1.x"},
		"exact":              {manifest: `{"dependencies": {"solid-js": "1.9.12"}}`, want: "1.9.12"},
		"lower bound only":   {manifest: `{"dependencies": {"solid-js": ">=1.8"}}`},
		"dev dependency":     {manifest: `{"devDependencies": {"solid-js": "^1"}}`, want: "^1"},
		"solid 2":            {manifest: `{"dependencies": {"solid-js": "^2.0.5"}}`},
		"10 is not 1":        {manifest: `{"dependencies": {"solid-js": "^10.0.0"}}`},
		"either major":       {manifest: `{"dependencies": {"solid-js": "^1 || ^2"}}`},
		"any":                {manifest: `{"dependencies": {"solid-js": "*"}}`},
		"not declared":       {manifest: `{"dependencies": {"react": "^19"}}`},
		"another package v1": {manifest: `{"dependencies": {"solid-js": "^2", "@solidjs/router": "^0.16.1"}}`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := npm.ParseManifest([]byte(tt.manifest))
			require.NoError(t, err)
			assert.Equal(t, tt.want, m.SolidBeforeTwo())
		})
	}
}

func TestManifest_Gone(t *testing.T) {
	tests := map[string]struct {
		content string
		want    []string
	}{
		"as 0.4.0 wrote it": {
			content: `{"udone": {"plugins": ["react"], "tsconfig": true, "compilerOptions": {"paths": {"@/*": ["./src/*"]}}}}`,
			want:    []string{"udone.compilerOptions", "udone.tsconfig"},
		},
		"tsconfig false": {content: `{"udone": {"tsconfig": false}}`, want: []string{"udone.tsconfig"}},
		"neither":        {content: `{"udone": {"plugins": ["react"]}}`},
		"no udone field": {content: `{}`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := npm.ParseManifest([]byte(tt.content))
			require.NoError(t, err)

			assert.Equal(t, tt.want, m.Gone())
		})
	}
}

func TestManifest_Declares(t *testing.T) {
	m, err := npm.ParseManifest([]byte(testManifest))
	require.NoError(t, err)

	tests := map[string]struct {
		name string
		want bool
	}{
		"dependency":    {name: "b", want: true},
		"devDependency": {name: "a", want: true},
		"not declared":  {name: "c", want: false},
		"empty name":    {name: "", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, m.Declares(tt.name))
		})
	}
}

func TestManifest_JSR(t *testing.T) {
	tests := map[string]struct {
		content string
		want    map[string]string
	}{
		"both kinds": {content: jsrManifest, want: map[string]string{
			"@qumo/moq": "@jsr/qumo__moq", "@std/assert": "@jsr/std__assert", "@x/y": "@jsr/x__y",
		}},
		"as npx jsr add writes it": {content: npmJSRManifest, want: map[string]string{
			"@qumo/moq": "@jsr/qumo__moq", "@std/assert": "@jsr/std__assert",
		}},
		"a dependency over a devDependency": {
			content: `{"dependencies":{"@x/y":"^2"},"devDependencies":{"@x/y":"jsr:^1"}}`,
		},
		"none": {content: testManifest},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := npm.ParseManifest([]byte(tt.content))
			require.NoError(t, err)

			assert.Equal(t, tt.want, m.JSR())
		})
	}
}

func TestParseManifest_Invalid(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string
	}{
		"not JSON":           {content: `{"dependencies":`, want: "package.json:1: unexpected end of JSON input"},
		"a comma missing":    {content: "{\n  \"private\": true\n  \"type\": \"module\"\n}", want: "package.json:3: invalid character"},
		"JSR without scope":  {content: `{"dependencies":{"moq":"jsr:^1"}}`, want: `"moq" is declared as a JSR package, whose names are @scope/name`},
		"JSR under an alias": {content: `{"devDependencies":{"moq":"jsr:@qumo/moq@^1"}}`, want: `"moq" is declared as a JSR package`},
		"JSR by another name": {
			content: `{"dependencies":{"@a/moq":"jsr:@qumo/moq@^1"}}`,
			want:    `declare a JSR package by its own name, as "@a/moq": "jsr:^1.0.0"`,
		},
		"npm alias of JSR by another name": {
			content: `{"dependencies":{"moq":"npm:@jsr/qumo__moq@^0.31.0"}}`,
			want:    `"moq": "npm:@jsr/qumo__moq@^0.31.0": declare a JSR package by its own name, as "@qumo/moq": "jsr:^0.31.0" or "@qumo/moq": "npm:@jsr/qumo__moq@^0.31.0"`,
		},
		"npm alias of JSR without a range": {
			content: `{"dependencies":{"@qumo/moq":"npm:@jsr/qumo__moq"}}`,
			want:    `"@qumo/moq": "npm:@jsr/qumo__moq": give the range, as "@qumo/moq": "npm:@jsr/qumo__moq@<range>"`,
		},
		"npm alias of another package": {
			content: `{"dependencies":{"react18":"npm:react@^18.3.0"}}`,
			want:    `"react18": "npm:react@^18.3.0": udone reads no npm aliases but those of JSR packages; declare react by its own name, as "react": "^18.3.0", and import it by that name`,
		},
		"npm alias of another package without a range": {
			content: `{"dependencies":{"react18":"npm:react"}}`,
			want:    `"react18": "npm:react": udone reads no npm aliases but those of JSR packages; declare react by its own name, as "react": "<range>"`,
		},
		"npm alias of JSR by another name without a range": {
			content: `{"dependencies":{"moq":"npm:@jsr/qumo__moq"}}`,
			want:    `as "@qumo/moq": "jsr:<range>" or "@qumo/moq": "npm:@jsr/qumo__moq@<range>"`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := npm.ParseManifest([]byte(tt.content))

			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestManifest_CheckAliases(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string // of the error; "" for none
	}{
		"a scoped package": {
			content: `{"devDependencies":{"@x/y":"npm:@other/y@2"}}`,
			want:    `package.json: "@x/y": "npm:@other/y@2": udone reads no npm aliases but those of JSR packages; declare @other/y by its own name, as "@other/y": "2", and import it by that name`,
		},
		"a package declared too": {
			content: `{"dependencies":{"react":"^19"},"devDependencies":{"react18":"npm:react@^18"}}`,
			want:    `package.json has react too: import that, and remove react18`,
		},
		"a package whose name is an alias too": {
			content: `{"devDependencies":{"@typescript/native":"npm:typescript@^7.0.2","typescript":"npm:@typescript/typescript6@^6.0.2"}}`,
			want:    `declare typescript by its own name, as "typescript": "^7.0.2"`,
		},
		"types": {
			content: `{"devDependencies":{"@types/react":"npm:types-react@rc"}}`,
			want:    `declare a version of its own, as "@types/react": "*"`,
		},
		"JSR as npx jsr add writes it": {content: npmJSRManifest},
		"Vite's":                       {content: `{"devDependencies":{"vite":"npm:rolldown-vite@latest"}}`},
		"a dependency wins":            {content: `{"dependencies":{"a":"1"},"devDependencies":{"a":"npm:b@1"}}`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := npm.ParseManifest([]byte(tt.content))
			require.NoError(t, err)

			err = m.CheckAliases()

			if tt.want == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestManifest_NPMAlias(t *testing.T) {
	m, err := npm.ParseManifest([]byte(`{"dependencies":{"b":"^1"},"devDependencies":{
		"alias":"npm:other@1","@std/assert":"npm:@jsr/std__assert@1","@std/path":"jsr:^1","plain":"^1","b":"npm:c@1"}}`))
	require.NoError(t, err)
	tests := map[string]bool{
		"alias":       true,
		"b":           true, // the devDependency's, not the dependency's
		"@std/assert": false,
		"@std/path":   false,
		"plain":       false,
		"undeclared":  false,
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, want, m.NPMAlias(name))
		})
	}
}

// TestParseManifest_Prerender reads udone.prerender in any form, which only
// a warning says is no longer needed.
func TestParseManifest_Prerender(t *testing.T) {
	tests := map[string]struct {
		udone string
		set   bool
	}{
		"absent":   {udone: `{}`},
		"false":    {udone: `{"prerender":false}`, set: true},
		"true":     {udone: `{"prerender":true}`, set: true},
		"a list":   {udone: `{"prerender":["/404"]}`, set: true},
		"a string": {udone: `{"prerender":"/404"}`, set: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := npm.ParseManifest([]byte(`{"udone":` + tt.udone + `}`))

			require.NoError(t, err)
			assert.Equal(t, tt.set, m.Udone.Prerender != nil)
		})
	}
}

func TestParseManifest_ProxyAsViteWritesIt(t *testing.T) {
	m, err := npm.ParseManifest([]byte(`{"udone":{"proxy":{"/api":{"target":"http://127.0.0.1:8080","changeOrigin":true},"/ws":"http://127.0.0.1:8081"}}}`))
	require.NoError(t, err, "dev reads each prefix's value, a string or Vite's object")

	assert.JSONEq(t, `{"target":"http://127.0.0.1:8080","changeOrigin":true}`, string(m.Udone.Proxy["/api"]))
	assert.JSONEq(t, `"http://127.0.0.1:8081"`, string(m.Udone.Proxy["/ws"]))
}
