package tidy

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testApp(tb testing.TB, files map[string]string) string {
	tb.Helper()
	inSrc := map[string]string{}
	for name, content := range files {
		inSrc["src/"+name] = content
	}
	return apptest.App(tb, inSrc)
}

func TestTidy_Add(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	deps := map[string]map[string]string{"parent@1.0.0": {"held": "^1.0.0"}}
	before := npmtest.Registry(t, map[string][]string{"parent": {"1.0.0"}, "held": {"1.0.0"}}, deps)
	_, lock, err := npmtest.Client(t, before).Resolve(ctx, []string{"parent@^1.0.0"}, nil, false)
	require.NoError(t, err)
	// A newer "held" appears after the lock was written.
	after := npmtest.Registry(t, map[string][]string{
		"parent": {"1.0.0"}, "held": {"1.0.0", "1.5.0"}, "fresh": {"2.0.0", "2.3.0"},
	}, deps)
	app := testApp(t, map[string]string{
		"main.tsx": `import "parent"; import "held"; import "fresh/sub";`,
	})
	content := []byte(`{"name":"app","dependencies":{"parent":"^1.0.0"},"private":true}`)

	client := npmtest.Client(t, after)
	got, err := Tidy(ctx, wasmtest.Helper(t), client, app, content, lock, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"fresh@^2.3.0", "held@^1.0.0"}, got.Added)
	assert.Empty(t, got.Removed)
	m, err := npm.ParseManifest(got.Manifest)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"parent": "^1.0.0", "held": "^1.0.0", "fresh": "^2.3.0"}, m.Dependencies,
		"a locked package keeps its version; another one takes the newest")
	packages, _, err := client.Resolve(ctx, m.Reqs(), got.Lock, false)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"parent": "1.0.0", "held": "1.0.0", "fresh": "2.3.0"}, versionsByName(packages),
		"installing the result must give the declared versions")
}

// A JSR package keeps its declaration, as pnpm and Deno or npx jsr add write
// it, and a package added beside it resolves with it from JSR's registry, by
// the name it publishes it under.
func TestTidy_JSR(t *testing.T) {
	tests := map[string]string{ // the declaration of @qumo/moq
		"jsr:":           "jsr:^0.31.0",
		"npm:@jsr alias": "npm:@jsr/qumo__moq@^0.31.0",
	}
	for name, declared := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
			defer cancel()
			registry := npmtest.Registry(t, map[string][]string{"@jsr/qumo__moq": {"0.31.0"}, "fresh": {"1.0.0"}}, nil)
			app := testApp(t, map[string]string{"main.tsx": `import "@qumo/moq"; import "fresh";`})
			content := []byte(`{"dependencies":{"@qumo/moq":"` + declared + `"}}`)
			client := npmtest.Client(t, registry)

			got, err := Tidy(ctx, wasmtest.Helper(t), client, app, content, nil, nil)

			require.NoError(t, err)
			assert.Equal(t, []string{"fresh@^1.0.0"}, got.Added)
			assert.Empty(t, got.Removed)
			m, err := npm.ParseManifest(got.Manifest)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"@qumo/moq": declared, "fresh": "^1.0.0"}, m.Dependencies)
			packages, _, err := client.Resolve(ctx, m.Reqs(), got.Lock, false)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"@jsr/qumo__moq": "0.31.0", "fresh": "1.0.0"}, versionsByName(packages))
		})
	}
}

func TestTidy_PreactCompat(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{"main.tsx": `import "preact"; import { useState } from "react"; import "react-dom/client"; console.log(useState);`})
	content := []byte(`{"dependencies":{"preact":"1"},"udone":{"plugins":["preact-compat"]}}`)

	got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, content, nil, nil)

	require.NoError(t, err)
	assert.Empty(t, got.Added, "preact/compat provides react and react-dom")
	assert.Empty(t, got.Removed)
}

func TestTidy_Remove(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{
		"main.tsx":  `import "used";`,
		"other.ts":  `import "elsewhere"; export const a = 1;`, // not reached from main.tsx
		"types.ts":  `import type { T } from "typed-only"; export type U = T;`,
		"style.css": `@import "styles/base.css";`, // relative in CSS, but named
	})
	content := []byte(`{"dependencies":{"used":"1","elsewhere":"1","typed-only":"1","styles":"1","unused":"1"},
		"devDependencies":{"tool":"1"}}`)

	got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, content, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"unused"}, got.Removed)
	m, err := npm.ParseManifest(got.Manifest)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"used": "1", "elsewhere": "1", "typed-only": "1", "styles": "1"}, m.Dependencies)
	assert.Equal(t, map[string]string{"tool": "1"}, m.DevDependencies)
}

// What runs in Node, such as a linter, is not locked: only what the app, its
// tests or a plugin uses is, and types.
func TestTidy_LeftOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, map[string][]string{
		"used": {"1.0.0"}, "fresh": {"1.0.0"}, "in-test": {"1.0.0"}, "@types/node": {"1.0.0"}, "preact": {"1.0.0"},
		"linter": {"1.0.0"}, "a": {"1.0.0"}, "c": {"1.0.0", "2.0.0"},
	}, map[string]map[string]string{"linter@1.0.0": {"a": "1", "c": "1"}, "a@1.0.0": {"c": "2"}})
	app := testApp(t, map[string]string{
		"main.tsx":  `import "used"; import "fresh";`,
		"a_test.ts": `import "in-test";`,
	})
	content := []byte(`{"devDependencies":{"used":"1","in-test":"1","@types/node":"1","preact":"1","linter":"1","vite":"8"},
		"udone":{"plugins":["preact-compat"]}}`)
	client := npmtest.Client(t, registry)

	tools := []string{"@types/node", "in-test", "linter", "preact", "used"}

	got, err := Tidy(ctx, wasmtest.Helper(t), client, app, content, nil, tools)

	require.NoError(t, err, "the versions a linter needs are no conflict")
	assert.Equal(t, []string{"linter"}, got.LeftOut)
	m, err := npm.ParseManifest(got.Manifest)
	require.NoError(t, err)
	assert.Contains(t, m.DevDependencies, "linter", "package.json keeps it")
	notLocked, err := m.NotLocked(got.Lock)
	require.NoError(t, err)
	unused, err := Unused(app, m, notLocked)
	require.NoError(t, err)
	assert.Equal(t, []string{"linter"}, unused, "dev and build know it from the lock")
	unused, err = Unused(app, m, []string{"in-test", "linter"})
	require.NoError(t, err)
	assert.Equal(t, []string{"linter"}, unused, "one used since is still to be locked")
	_, _, err = client.Resolve(ctx, m.Without(notLocked).Reqs(), got.Lock, false)
	assert.NoError(t, err)
}

// An npm alias that nothing in src uses is left out as any tool, also when
// js.lock has the package of its name. One in use is an error, as npm may have
// someone else's package under its name.
func TestTidy_LeftOut_Alias(t *testing.T) {
	tests := map[string]struct {
		main    string
		wantErr string
	}{
		"unused":                     {main: `import "used";`},
		"a string equal to its name": {main: `import "used"; export const lang = "alias";`},
		"used":                       {main: `import "used"; import "alias/sub";`, wantErr: `declare real by its own name, as "real": "^1", and import it by that name`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
			defer cancel()
			app := testApp(t, map[string]string{"main.tsx": tt.main})
			content := []byte(`{"dependencies":{"used":"1"},"devDependencies":{"alias":"npm:real@^1"}}`)
			lock := []byte(`{"version":"5","specifiers":{"npm:used@1":"1.0.0","npm:alias@1":"1.0.0"},"npm":{"used@1.0.0":{},"alias@1.0.0":{}}}`)
			m, err := npm.ParseManifest(content)
			require.NoError(t, err)
			tools, err := m.NotLocked(lock)
			require.NoError(t, err)

			got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, content, lock, tools)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, []string{"alias"}, got.LeftOut)
			assert.Equal(t, string(content), string(got.Manifest), "package.json keeps it")
		})
	}
}

// Tests are run by another tool, from packages it may find elsewhere, as Deno
// finds @std/assert on JSR: what only they import is not added, but what they
// mention is kept, as for the app.
func TestTidy_Tests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{
		"main.tsx":          `import "solid-js";`,
		"a_test.ts":         `import "@std/assert"; import "solid-js"; import "@solidjs/testing-library";`,
		"ui/b.test.tsx":     `import "vitest"; import "./c.spec.ts";`,
		"ui/c.spec.ts":      `import "only-here";`,
		"ui/test.ts":        `import "not-a-test";`, // only the suffixes name a test
		"ui/latest.ts":      ``,
		"ui/b.test.d.ts":    ``,
		"ui/snap.test.json": `{}`,
	})
	content := []byte(`{"dependencies":{"solid-js":"1","@solidjs/testing-library":"1","not-a-test":"1","unused":"1"},
		"devDependencies":{"vitest":"2"}}`)

	got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, content, nil, nil)

	require.NoError(t, err, "nothing a test imports is resolved")
	assert.Empty(t, got.Added)
	assert.Equal(t, []string{"unused"}, got.Removed)
	m, err := npm.ParseManifest(got.Manifest)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"solid-js": "1", "@solidjs/testing-library": "1", "not-a-test": "1"}, m.Dependencies,
		"a dependency only a test mentions is kept")
	assert.Equal(t, map[string]string{"vitest": "2"}, m.DevDependencies)
}

// A declaration file is not a module of the app, but what it names is used:
// check finds the types there.
func TestTidy_DeclarationFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{
		"main.tsx":   `export const a = 1;`,
		"env.d.ts":   `import type { Session } from "typed-in-dts"; declare global { var session: Session; }`,
		"svg.d.ts":   `/// <reference types="referenced-in-dts/client" />`,
		"other.d.ts": `declare module "*.svg";`,
	})
	content := []byte(`{"dependencies":{"typed-in-dts":"1","referenced-in-dts":"1","unused":"1"}}`)

	got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, content, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"unused"}, got.Removed, "what a declaration file names is kept")
}

func TestTidy_AppImportsTest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{
		"main.tsx":  `import { a } from "./a_test.ts"; console.log(a);`,
		"a_test.ts": `export const a = 1;`,
	})

	_, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, []byte(`{}`), nil, nil)

	assert.ErrorContains(t, err, `src/main.tsx imports "./a_test.ts", which is a test: tests are not part of the app`)
}

func TestTidy_NothingToDo(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	// URLs and paths in CSS are not packages.
	app := testApp(t, map[string]string{
		"main.tsx": `import "used"; import "https://example.test/x.js"; import "./a.css";`,
		"a.css":    `@import "b.css"; p { background: url(c.png) }`,
		"b.css":    ``,
		"c.png":    ``,
	})
	content := []byte(`{ "dependencies": { "used": "1" } }`)

	got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, npmtest.Registry(t, nil, nil)), app, content, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, string(content), string(got.Manifest), "an unchanged file must not be reformatted")
}

func TestTidy_UnknownPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	client := npmtest.Client(t, npmtest.Registry(t, nil, nil))
	tests := map[string]struct {
		files map[string]string
		want  []string
	}{
		"nothing known of it": {
			files: map[string]string{"src/main.tsx": "// first\nimport 'nope/sub';"},
			want:  []string{`src/main.tsx:2 imports "nope/sub": npm has no package nope: `, "404 Not Found"},
		},
		"may be an alias of Vite": {
			files: map[string]string{"src/main.tsx": `import "@lib/a";`, "vite.config.ts": ""},
			want:  []string{`src/main.tsx:1 imports "@lib/a": npm has no package @lib/a: `, `if it is an alias of vite.config.ts, which udone does not read, import what is in src as "#/..."`},
		},
		"alias": {
			files: map[string]string{
				"src/main.tsx": `import "./other"; import "@brand/catalog/catalog.json";`,
				"src/other.ts": `import "@brand/logo";`,
				"deno.json":    `{"imports": {"@brand/": "../"}}`,
			},
			want: []string{
				`src/main.tsx:1 imports "@brand/catalog/catalog.json"`, `src/other.ts:1 imports "@brand/logo"`,
				`deno.json maps "@brand/" to "../", which udone does not read; import what is in src as "#/..."`,
			},
		},
		"of JSR": {
			files: map[string]string{
				"src/main.tsx": `import "@std/async/delay";`,
				"deno.json":    `{"imports": {"@std/async": "jsr:@std/async@^1.0.10"}}`,
			},
			want: []string{`src/main.tsx:1 imports "@std/async/delay"`, `declare it in package.json as "@std/async": "jsr:^1.0.10"`},
		},
		"only mentioned before": {
			files: map[string]string{
				"src/a.ts":     `export const label = "nope";`,
				"src/main.tsx": "import { label } from './a';\nconst b = await import('nope');\nimport \"nope\"; console.log(label, b);",
			},
			want: []string{`src/main.tsx:2 imports "nope"`},
		},
		"an alias of another import of the name": {
			files: map[string]string{
				"src/main.tsx": `import "@lib/a"; import "@lib/a/b";`,
				"deno.json":    `{"imports": {"@lib/a/": "./a/"}}`,
			},
			want: []string{`src/main.tsx:1 imports "@lib/a/b"`, `deno.json maps "@lib/a/" to "./a/"`},
		},
		"another name for a package": {
			files: map[string]string{
				"src/main.tsx": `import "short";`,
				"deno.json":    `{"imports": {"short": "npm:long-name@^1"}}`,
			},
			want: []string{`deno.json maps "short" to "npm:long-name@^1"`, "import it by its own name"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Tidy(ctx, wasmtest.Helper(t), client, apptest.App(t, tt.files), []byte(`{}`), nil, nil)

			for _, want := range tt.want {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

// TestTidy_RegistryImport follows what the error for an import that names
// its registry says to do, and tidy then does the rest.
func TestTidy_RegistryImport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	client := npmtest.Client(t, npmtest.Registry(t, map[string][]string{"@jsr/qumo__moq": {"0.31.0"}, "fresh": {"1.0.0"}}, nil))
	tests := map[string]struct {
		specifier string
		wantErr   string
		// what the error says to do: the import in its place, and package.json
		instead, declared string
	}{
		"npm": {
			specifier: "npm:fresh",
			wantErr:   `src/main.tsx:1: imports "npm:fresh", which udone cannot resolve: import "fresh", and run udone tidy, which declares it`,
			instead:   "fresh", declared: `{}`,
		},
		"npm, with a version and a subpath": {
			specifier: "npm:fresh@1/sub",
			wantErr:   `src/main.tsx:1: imports "npm:fresh@1/sub", which udone cannot resolve: import "fresh/sub", and run udone tidy, which declares fresh at a version it picks`,
			instead:   "fresh/sub", declared: `{}`,
		},
		"JSR, with a range": {
			specifier: "jsr:@qumo/moq@^0.31.0",
			wantErr:   `src/main.tsx:1: imports "jsr:@qumo/moq@^0.31.0", which udone cannot resolve: declare it in package.json as "@qumo/moq": "jsr:^0.31.0" and import it as "@qumo/moq", and run udone tidy`,
			instead:   "@qumo/moq", declared: `{"dependencies":{"@qumo/moq":"jsr:^0.31.0"}}`,
		},
		"JSR": {
			specifier: "jsr:@qumo/moq",
			wantErr:   `src/main.tsx:1: imports "jsr:@qumo/moq", which udone cannot resolve: declare it in package.json as "@qumo/moq": "jsr:*" and import it as "@qumo/moq", and run udone tidy`,
			instead:   "@qumo/moq", declared: `{"dependencies":{"@qumo/moq":"jsr:*"}}`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Tidy(ctx, wasmtest.Helper(t), client, testApp(t, map[string]string{"main.tsx": `import "` + tt.specifier + `";`}), []byte(`{}`), nil, nil)

			assert.EqualError(t, err, tt.wantErr)
			got, err := Tidy(ctx, wasmtest.Helper(t), client, testApp(t, map[string]string{"main.tsx": `import "` + tt.instead + `";`}), []byte(tt.declared), nil, nil)
			require.NoError(t, err)
			m, err := npm.ParseManifest(got.Manifest)
			require.NoError(t, err)
			assert.Contains(t, m.Dependencies, importmap.PackageName(tt.instead))
		})
	}
}

func TestTidy_ViteTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{"main.tsx": `import { ViteSSG } from "vite-ssg"; console.log(ViteSSG);`})
	client := npmtest.Client(t, npmtest.Registry(t, nil, nil))

	_, err := Tidy(ctx, wasmtest.Helper(t), client, app, []byte(`{ "dependencies": { "vite-ssg": "^28" } }`), nil, nil)

	assert.ErrorContains(t, err, `the app imports "vite-ssg", a Vite package udone does not run`)
}

func TestTidy_Alias(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{"main.tsx": `import { cn } from "@/lib/utils"; import { x } from "~/x"; console.log(cn, x);`, "lib/utils.ts": `export const cn = 1;`})
	client := npmtest.Client(t, npmtest.Registry(t, nil, nil))

	_, err := Tidy(ctx, wasmtest.Helper(t), client, app, []byte(`{}`), nil, nil)

	assert.ErrorContains(t, err, `the app imports "~/x", an alias: udone has none; import what is in src as "#/...", with "imports": { "#/*": "./src/*" } in package.json`)
}

// An import from src through @/ is the app's own file, not a package.
func TestTidy_FromSrc(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testApp(t, map[string]string{"main.tsx": `import { cn } from "@/lib/utils"; console.log(cn);`, "lib/utils.ts": `export const cn = 1;`})
	client := npmtest.Client(t, npmtest.Registry(t, nil, nil))

	got, err := Tidy(ctx, wasmtest.Helper(t), client, app, []byte(`{}`), nil, nil)

	require.NoError(t, err)
	assert.Empty(t, got.Added)
}

func TestWithDependencies(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string
	}{
		"keeps order": {
			content: "{\"name\":\"a\",\"dependencies\":{},\"private\":true}",
			want:    "{\n  \"name\": \"a\",\n  \"dependencies\": {\n    \"b\": \">=1 <2\"\n  },\n  \"private\": true\n}\n",
		},
		"adds the field": {
			content: "{}",
			want:    "{\n  \"dependencies\": {\n    \"b\": \">=1 <2\"\n  }\n}\n",
		},
		"keeps CRLF": {
			content: "{\r\n}\r\n",
			want:    "{\r\n  \"dependencies\": {\r\n    \"b\": \">=1 <2\"\r\n  }\r\n}\r\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := withFields([]byte(tt.content), map[string]string{"b": ">=1 <2"}, nil, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

type fakeCompiler struct{}

func (fakeCompiler) Compile(_ context.Context, _ string, source []byte) (string, error) {
	return string(source), nil
}

type fakeResolver struct{}

func (fakeResolver) Resolve(_ context.Context, _ []string, lock []byte, _ bool) ([]npm.Package, []byte, error) {
	return nil, lock, nil
}

func TestTidy_GitPackages(t *testing.T) {
	tests := map[string]struct {
		manifest string
		mainTS   string
		wantDeps string
		wantRem  []string
	}{
		"keeps declared git package and subpath without adding host": {
			manifest: "{\n  \"dependencies\": {\n    \"github.com/acme/greet\": \"git:^1.0.0\"\n  }\n}\n",
			mainTS:   "import { greet } from \"github.com/acme/greet\";\nimport { shout } from \"github.com/acme/greet/format\";\nconsole.log(greet, shout);\n",
			wantDeps: `"github.com/acme/greet": "git:^1.0.0"`,
		},
		"removes unused git package": {
			manifest: "{\n  \"dependencies\": {\n    \"github.com/acme/greet\": \"git:^1.0.0\"\n  }\n}\n",
			mainTS:   "console.log(1);\n",
			wantRem:  []string{"github.com/acme/greet"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := testApp(t, map[string]string{"main.ts": tt.mainTS})

			res, err := Tidy(t.Context(), fakeCompiler{}, fakeResolver{}, app, []byte(tt.manifest), nil, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.wantRem, res.Removed)
			assert.Empty(t, res.Added)
			if tt.wantDeps != "" {
				assert.Contains(t, string(res.Manifest), tt.wantDeps)
			}
			assert.NotContains(t, string(res.Manifest), `"github.com":`)
		})
	}
}

// A local package is the app's own: its name asks nothing of npm, and what
// it imports is added at the newest version in the range it gives. Its
// declaration is the author's, kept though nothing imports it any more.
func TestTidy_LocalPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, map[string][]string{"solid-js": {"2.0.4", "2.1.0", "3.0.0"}}, nil)
	content := `{"dependencies":{"@acme/client":"file:../packages/client","@acme/old":"file:../packages/old"}}`
	repo := apptest.App(t, map[string]string{
		"app/package.json":             content,
		"app/src/main.tsx":             `import { client } from "@acme/client"; console.log(client);`,
		"packages/client/package.json": `{"exports": {".": "./mod.ts"}, "dependencies": {"@acme/api": "file:../api"}, "peerDependencies": {"solid-js": "^2.0.4"}}`,
		"packages/client/mod.ts":       `import { createSignal } from "solid-js"; import type { Id } from "@acme/api"; export const client = createSignal<Id>("");`,
		"packages/api/package.json":    `{"exports": {".": {"types": "./mod.ts"}}}`,
		"packages/api/mod.ts":          `export type Id = string;`,
		"packages/old/package.json":    `{"main": "mod.js"}`,
	})

	got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, registry), filepath.Join(repo, "app"), []byte(content), nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"solid-js@^2.1.0"}, got.Added)
	assert.Empty(t, got.Removed)
	m, err := npm.ParseManifest(got.Manifest)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"@acme/client": "file:../packages/client", "@acme/old": "file:../packages/old", "solid-js": "^2.1.0"}, m.Dependencies)
}

// A JSR package a local package declares, and imports, becomes one of the
// app's: added with "jsr:", resolved from JSR's registry within the local
// package's range.
func TestTidy_LocalPackage_JSR(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, map[string][]string{"@jsr/qumo__moq": {"0.30.0", "0.31.0", "0.31.2", "0.32.0"}}, nil)
	content := `{"dependencies":{"@acme/client":"file:../packages/client"}}`
	repo := apptest.App(t, map[string]string{
		"app/package.json":             content,
		"app/src/main.tsx":             `import { client } from "@acme/client"; console.log(client);`,
		"packages/client/package.json": `{"exports": {".": "./mod.ts"}, "dependencies": {"@qumo/moq": "jsr:^0.31.0"}}`,
		"packages/client/mod.ts":       `import { connect } from "@qumo/moq"; export const client = connect;`,
	})
	client := npmtest.Client(t, registry)

	got, err := Tidy(ctx, wasmtest.Helper(t), client, filepath.Join(repo, "app"), []byte(content), nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"@qumo/moq@jsr:^0.31.2"}, got.Added)
	m, err := npm.ParseManifest(got.Manifest)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"@acme/client": "file:../packages/client", "@qumo/moq": "jsr:^0.31.2"}, m.Dependencies)
	packages, _, err := client.Resolve(ctx, m.Reqs(), got.Lock, false)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"@jsr/qumo__moq": "0.31.2"}, versionsByName(packages),
		"installing the result must give the declared version, from JSR's registry")
}

// A range of a workspace in a local package's package.json means the
// version the app resolves; another that npm alone reads is an error that
// names that package.json.
func TestTidy_LocalPackageRanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	registry := npmtest.Registry(t, map[string][]string{"solid-js": {"2.0.4", "2.1.0"}}, nil)
	content := `{"dependencies":{"@acme/client":"file:../packages/client"}}`

	tests := map[string]struct {
		declared string // in the local package's dependencies
		want     string // added, or an error that names the local package.json
	}{
		"workspace":           {declared: "workspace:^", want: "solid-js@^2.1.0"},
		"catalog":             {declared: "catalog:", want: "solid-js@^2.1.0"},
		"link":                {declared: "link:../solid", want: "solid-js@^2.1.0"},
		"an npm alias":        {declared: "npm:solid-js@^2.0.0", want: `packages/client/package.json: "solid-js": "npm:solid-js@^2.0.0": udone reads a range of npm or "jsr:" here`},
		"JSR without a scope": {declared: "jsr:^2.0.0", want: `packages/client/package.json: "solid-js" is declared as a JSR package, whose names are @scope/name`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			repo := apptest.App(t, map[string]string{
				"app/package.json":             content,
				"app/src/main.tsx":             `import { client } from "@acme/client"; console.log(client);`,
				"packages/client/package.json": `{"exports": "./mod.ts", "dependencies": {"solid-js": "` + tt.declared + `"}}`,
				"packages/client/mod.ts":       `import { createSignal } from "solid-js"; export const client = createSignal;`,
			})

			got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, registry), filepath.Join(repo, "app"), []byte(content), nil, nil)

			if strings.HasPrefix(tt.want, "solid-js@") {
				require.NoError(t, err)
				assert.Equal(t, []string{tt.want}, got.Added)
				return
			}
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestOutsideRanges(t *testing.T) {
	client := localpkg.Package{Name: "@acme/client", Dir: filepath.Join("repo", "client"), Ranges: map[string]string{
		"solid-js":  "^2.0.4",
		"@qumo/moq": "jsr:^0.31.0",
		"greet":     "workspace:^",
		"absent":    "^1.0.0",
	}}
	jsr := map[string]string{"@qumo/moq": "@jsr/qumo__moq"}
	tests := map[string]struct {
		packages []npm.Package
		want     []string
	}{
		"inside": {packages: []npm.Package{
			{Name: "solid-js", Version: "2.1.0"}, {Name: "@jsr/qumo__moq", Version: "0.31.2"}, {Name: "greet", Version: "9.0.0"},
		}},
		"outside": {
			packages: []npm.Package{{Name: "solid-js", Version: "3.0.0"}, {Name: "@jsr/qumo__moq", Version: "0.32.0"}},
			want: []string{
				`repo/client/package.json gives @qumo/moq "jsr:^0.31.0", but the app has @qumo/moq 0.32.0, which its modules get too`,
				`repo/client/package.json gives solid-js "^2.0.4", but the app has solid-js 3.0.0, which its modules get too`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, OutsideRanges([]localpkg.Package{client}, tt.packages, jsr))
		})
	}
}

// A style sheet that uses Tailwind turns the plugin on, after the ones
// package.json names, and adds tailwindcss 4 to devDependencies, unless it is
// declared.
func TestTidy_Tailwind(t *testing.T) {
	tests := map[string]struct {
		content     string
		wantOn      []string
		wantAdded   []string
		wantPlugins string
		wantDev     map[string]string
	}{
		"neither": {
			content: `{"udone":{"plugins":["react"]},"devDependencies":{"@types/react":"^19"}}`,
			wantOn:  []string{"tailwind"}, wantAdded: []string{"tailwindcss@^4.1.0"},
			wantPlugins: `["react","tailwind"]`, wantDev: map[string]string{"@types/react": "^19", "tailwindcss": "^4.1.0"},
		},
		"no udone field": {
			content: `{"name":"app"}`,
			wantOn:  []string{"tailwind"}, wantAdded: []string{"tailwindcss@^4.1.0"},
			wantPlugins: `["tailwind"]`, wantDev: map[string]string{"tailwindcss": "^4.1.0"},
		},
		"declared already": {
			content:     `{"udone":{"plugins":["tailwind"]},"devDependencies":{"tailwindcss":"^4.0.0"}}`,
			wantPlugins: `["tailwind"]`, wantDev: map[string]string{"tailwindcss": "^4.0.0"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
			defer cancel()
			registry := npmtest.Registry(t, map[string][]string{"tailwindcss": {"3.4.0", "4.0.0", "4.1.0"}, "@types/react": {"19.0.0"}}, nil)
			app := apptest.App(t, map[string]string{
				"src/main.ts":   `import "./style.css";`,
				"src/style.css": `@import "tailwindcss";`,
			})

			got, err := Tidy(ctx, wasmtest.Helper(t), npmtest.Client(t, registry), app, []byte(tt.content), nil, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.wantOn, got.TurnedOn)
			assert.Equal(t, tt.wantAdded, got.Added)
			var m struct {
				Udone struct {
					Plugins json.RawMessage `json:"plugins"`
				} `json:"udone"`
				DevDependencies map[string]string `json:"devDependencies"`
			}
			require.NoError(t, json.Unmarshal(got.Manifest, &m))
			var compact bytes.Buffer
			require.NoError(t, json.Compact(&compact, m.Udone.Plugins))
			assert.Equal(t, tt.wantPlugins, compact.String())
			assert.Equal(t, tt.wantDev, m.DevDependencies)
		})
	}
}

func TestImports(t *testing.T) {
	tests := map[string]bool{
		`import "a";`:                    true,
		`import x from 'a';`:             true,
		`import { b } from "a/sub";`:     true,
		`export * from "a";`:             true,
		`await import( "a" );`:           true,
		`const x = require('a');`:        true,
		`@import "a";`:                   true,
		`const lang = "a";`:              false,
		`<Code lang="a" />`:              false,
		`import "ab";`:                   false,
		`import "@x/a";`:                 false,
		`import "./a";`:                  false,
		`// from a`:                      false,
		`import x from "a" + something;`: true,
	}
	for text, want := range tests {
		t.Run(text, func(t *testing.T) {
			assert.Equal(t, want, imports(text, "a"))
		})
	}
}

func TestSheetsOnly(t *testing.T) {
	const manifest = `{"udone":{"plugins":["tailwind"]},"dependencies":{"shadcn":"^4","tw-animate-css":"^1","react":"^19"},"devDependencies":{"tailwindcss":"^4"}}`
	tests := map[string]struct {
		files map[string]string
		want  []string
	}{
		"what only a style sheet imports": {
			files: map[string]string{
				"index.css": `@import "tailwindcss"; @import "tw-animate-css"; @import "shadcn/tailwind.css";`,
				"main.tsx":  `import { createRoot } from "react-dom/client"; import "./index.css";`,
			},
			want: []string{"shadcn", "tw-animate-css"},
		},
		"what a module imports too": {
			files: map[string]string{
				"index.css": `@import "shadcn/tailwind.css";`,
				"main.ts":   `import { registry } from "shadcn/registry";`,
			},
		},
		"what a style sheet imports, not declared": {
			files: map[string]string{"index.css": `@import "other/x.css";`},
		},
		"a file beside the sheet": {
			files: map[string]string{"index.css": `@import "shadcn/tailwind.css";`, "shadcn/tailwind.css": ``},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"package.json": manifest}
			for name, content := range tt.files {
				files["src/"+name] = content
			}
			app := apptest.App(t, files)
			m, err := npm.ParseManifest([]byte(manifest))
			require.NoError(t, err)

			got, err := SheetsOnly(app, m)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
