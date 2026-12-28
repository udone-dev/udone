package importmap_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mainPage loads src/main.tsx, the entry the walks start from.
const mainPage = `<script type="module" src="/src/main.tsx"></script>`

// below gives the URLs of the files at dir, as Head takes them.
func below(dir string) func(string) string {
	return func(path string) string { return dir + path }
}

func TestMap_Head(t *testing.T) {
	made := importmap.Map{
		Imports: map[string]string{
			"greet":      "greet@1.0.0/index.js",
			"old":        "old@1.0.0/index.js",
			"old/client": "old@1.0.0/client.js",
		},
		Integrity: map[string]string{
			"greet@1.0.0/index.js":    "sha384-x",
			"greet@1.0.0/font.woff2":  "sha384-f",
			"greet@1.0.0/style.css":   "sha384-s",
			"greet@1.0.0/data.json":   "sha384-d",
			"greet@1.0.0/icons/a.SVG": "sha384-a",
		},
		CommonJS: []string{"old", "old/client"},
	}

	got, err := made.Head(below("https://cdn.test/npm/"), below("/@udone/"))

	require.NoError(t, err)
	mapJSON, ok := strings.CutPrefix(got, `<script type="importmap">`)
	require.True(t, ok, got)
	mapJSON, ok = strings.CutSuffix(mapJSON, `</script>`)
	require.True(t, ok, got)
	assert.JSONEq(t, `{
		"imports": {
			"greet": "https://cdn.test/npm/greet@1.0.0/index.js",
			"old": "/@udone/cjs/old.js",
			"old/client": "/@udone/cjs/old/client.js"
		},
		"integrity": {
			"https://cdn.test/npm/greet@1.0.0/index.js": "sha384-x",
			"https://cdn.test/npm/greet@1.0.0/style.css": "sha384-s",
			"https://cdn.test/npm/greet@1.0.0/data.json": "sha384-d"
		}
	}`, mapJSON, "an asset, which loads as no module, has no integrity in the map")
	assert.NotContains(t, got, "process", "no package needs the shim")
}

func TestMap_Head_Process(t *testing.T) {
	made := importmap.Map{Imports: map[string]string{}, Process: true}

	got, err := made.Head(below("https://cdn.test/npm/"), below("/@udone/"))

	require.NoError(t, err)
	assert.Equal(t, `<script type="importmap">{"imports":{}}</script>`+
		`<script src="/@udone/process.js"></script>`, got, "a file, which a Content Security Policy of 'self' allows, after the map")
}

func TestWrite(t *testing.T) {
	name := filepath.Join(t.TempDir(), "js.importmap.json")
	made := &importmap.Record{
		Lock: "lock-1", Map: importmap.Map{Imports: map[string]string{"greet": "greet@1.0.0/index.js"}},
	}

	first, err := importmap.Write(name, made)
	require.NoError(t, err)
	second, err := importmap.Write(name, made)
	require.NoError(t, err)
	got, err := importmap.Read(name)
	require.NoError(t, err)

	assert.True(t, first)
	assert.False(t, second, "the same record must leave the file alone")
	assert.Equal(t, *made, got)
}

// Bundlers try extensions and index files, browsers do not: what a package
// writes is redirected to the file esbuild found.
func TestMake_RelativeImportAsABundlerReadsIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, _ := npmtest.Package(t, "bare", "1.0.0", map[string]string{
		"package.json": `{"name":"bare","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export * from "./util"; export * from "./lib"; export * from "./same.js";`,
		"util.js":      `export const x = 1;`,
		"lib/index.js": `export const y = 2;`,
		"same.js":      `export const z = 3;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { x } from "bare"; console.log(x);`})

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, nil)

	require.NoError(t, err)
	want := map[string]string{"bare@1.0.0/util": "bare@1.0.0/util.js", "bare@1.0.0/lib": "bare@1.0.0/lib/index.js"}
	assert.Equal(t, want, made.Redirects, "only what a browser would not find")
	assert.Equal(t, want, made.Production.Redirects)
	assert.Contains(t, made.Integrity, "bare@1.0.0/util.js", "the hash is the real file's")
}

// The app imports a JSR package by its own name, which the record keeps, and
// the package imports another by the name JSR's registry gives it.
func TestMake_JSR(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	moq, _ := npmtest.Package(t, "@jsr/qumo__moq", "0.31.0", map[string]string{
		"package.json":   `{"name":"@jsr/qumo__moq","type":"module","exports":{".":"./src/mod.js","./msf":"./src/msf/mod.js"}}`,
		"src/mod.js":     `export { Context } from "@jsr/okdaichi__golikejs/context";`,
		"src/msf/mod.js": `export const msf = 1;`,
	})
	golikejs, _ := npmtest.Package(t, "@jsr/okdaichi__golikejs", "0.10.0", map[string]string{
		"package.json": `{"name":"@jsr/okdaichi__golikejs","type":"module","exports":{"./context":"./context.js"}}`,
		"context.js":   `export class Context {}`,
	})
	packages := []npm.Package{moq, golikejs}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{
		"index.html":   mainPage,
		"src/main.tsx": `import { Context } from "@qumo/moq"; import { msf } from "@qumo/moq/msf"; console.log(Context, msf);`,
	})
	jsr := map[string]string{"@qumo/moq": "@jsr/qumo__moq"}

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, jsr, nil)

	require.NoError(t, err)
	want := map[string]string{
		"@qumo/moq":                       "@jsr/qumo__moq@0.31.0/src/mod.js",
		"@qumo/moq/msf":                   "@jsr/qumo__moq@0.31.0/src/msf/mod.js",
		"@jsr/okdaichi__golikejs/context": "@jsr/okdaichi__golikejs@0.10.0/context.js",
	}
	assert.Equal(t, want, made.Imports)
	assert.Equal(t, want, made.Production.Imports)
	assert.Contains(t, made.Integrity, "@jsr/okdaichi__golikejs@0.10.0/context.js")
}

// udone test's map imports a JSR package by its own name too.
func TestMakeTests_JSR(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	moq, _ := npmtest.Package(t, "@jsr/qumo__moq", "0.31.0", map[string]string{
		"package.json": `{"name":"@jsr/qumo__moq","type":"module","exports":"./mod.js"}`,
		"mod.js":       `export const version = 31;`,
	})
	packages := []npm.Package{moq}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{
		"index.html":       mainPage,
		"src/main.tsx":     `console.log(1);`,
		"src/main_test.ts": `import { version } from "@qumo/moq"; console.log(version);`,
	})

	made, skipped, err := importmap.MakeTests(ctx, wasmtest.Helper(t), app, tree, packages, map[string]string{"@qumo/moq": "@jsr/qumo__moq"}, nil, []string{"src/main_test.ts"})

	require.NoError(t, err)
	assert.Empty(t, skipped)
	assert.Equal(t, "@jsr/qumo__moq@0.31.0/mod.js", made.Imports["@qumo/moq"])
}

// The import map has one entry for @qumo/moq, which the npm package that
// depends on npm's @qumo/moq would share with the app.
func TestMake_JSRNameOfAnNPMPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	jsrMoq, _ := npmtest.Package(t, "@jsr/qumo__moq", "0.31.0", map[string]string{
		"package.json": `{"name":"@jsr/qumo__moq","type":"module","exports":"./mod.js"}`,
		"mod.js":       `export const version = 31;`,
	})
	npmMoq, _ := npmtest.Package(t, "@qumo/moq", "0.20.0", map[string]string{
		"package.json": `{"name":"@qumo/moq","type":"module","exports":"./index.js"}`,
		"index.js":     `export const version = 20;`,
	})
	player, _ := npmtest.Package(t, "player", "1.0.0", map[string]string{
		"package.json": `{"name":"player","type":"module","exports":"./index.js"}`,
		"index.js":     `export { version } from "@qumo/moq";`,
	})
	packages := []npm.Package{jsrMoq, npmMoq, player}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{
		"index.html":   mainPage,
		"src/main.tsx": `import { version } from "@qumo/moq"; import { version as v } from "player"; console.log(version, v);`,
	})
	jsr := map[string]string{"@qumo/moq": "@jsr/qumo__moq"}

	_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, jsr, nil)

	assert.ErrorContains(t, err, "@qumo/moq: one name, two packages")
	assert.ErrorContains(t, err, "@qumo/moq@0.20.0")
}

func TestMap_Head_Redirects(t *testing.T) {
	made := importmap.Map{
		Imports:   map[string]string{"bare": "bare@1.0.0/index.js"},
		Integrity: map[string]string{"bare@1.0.0/util.js": "sha384-u"},
		Redirects: map[string]string{"bare@1.0.0/util": "bare@1.0.0/util.js"},
	}

	got, err := made.Head(below("https://cdn.test/npm/"), below("/@udone/"))

	require.NoError(t, err)
	assert.Contains(t, got, `"https://cdn.test/npm/bare@1.0.0/util":"https://cdn.test/npm/bare@1.0.0/util.js"`)
	assert.Contains(t, got, `"https://cdn.test/npm/bare@1.0.0/util.js":"sha384-u"`)
}

func TestMake_Entry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{greet}))
	tests := map[string]string{
		"src/main.ts":  `import { hello } from "greet"; const n: number = hello; console.log(n);`,
		"src/main.jsx": `import { hello } from "greet"; console.log(hello);`,
		"src/main.js":  `import { hello } from "greet"; console.log(hello);`,
	}
	for file, source := range tests {
		t.Run(file, func(t *testing.T) {
			page := `<script type="module" src="/` + file + `"></script>`
			app := apptest.App(t, map[string]string{"index.html": page, file: source})

			made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{greet}, nil, nil)

			require.NoError(t, err)
			assert.Equal(t, "greet@1.0.0/index.js", made.Production.Imports["greet"])
		})
	}
}

func TestMake_Unresolved(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, _ := npmtest.Package(t, "kit", "1.0.0", map[string]string{
		"package.json": `{"name":"kit","version":"1.0.0","type":"module","exports":{"./button":"./button.js"}}`,
		"button.js":    `export const Button = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
	// The root of kit is not exported. esbuild only warns about an import()
	// that handles its own failure, but the browser would fail all the same.
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import("kit").then(console.log, console.error);`})

	_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, nil)

	assert.EqualError(t, err, `src/main.tsx imports "kit", which no locked package provides`)
}

func TestMake_OptionalImportInPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, _ := npmtest.Package(t, "lib", "1.0.0", map[string]string{
		"package.json": `{"name":"lib","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const load = () => import("optional-peer").catch(() => null);`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { load } from "lib"; load();`})

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, nil)

	require.NoError(t, err, "the package handles the failure, and so does the browser")
	assert.Equal(t, map[string]string{"lib": "lib@1.0.0/index.js"}, made.Imports)
}

func TestMake_Process(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	tests := map[string]struct {
		index string
		want  bool
	}{
		"reads process.env": {index: `export const dev = process.env.NODE_ENV !== "production";`, want: true},
		"does not":          {index: `export const dev = true;`, want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, _ := npmtest.Package(t, "lib", "1.0.0", map[string]string{
				"package.json": `{"name":"lib","version":"1.0.0","type":"module","main":"index.js"}`,
				"index.js":     tt.index,
			})
			cache := t.TempDir()
			tree := filepath.Join(cache, "tree")
			require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
			app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { dev } from "lib"; console.log(dev);`})

			made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.want, made.Process)
		})
	}
}

func TestMake_CommonJS(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	old, _ := npmtest.Package(t, "old", "1.0.0", map[string]string{
		"package.json": `{"name":"old","version":"1.0.0","main":"index.js"}`,
		"index.js":     `module.exports = require("./impl.js");`,
		"impl.js":      `exports.x = 1; Object.defineProperty(exports, "y", { value: 2 }); exports.default = 3; try { require("missing"); } catch {}`,
	})
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `import { x } from "old"; export const hello = x;`,
	})
	packages := []npm.Package{old, greet}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { hello } from "greet"; console.log(hello);`})

	t.Run("without the plugin", func(t *testing.T) {
		_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, nil)

		assert.ErrorContains(t, err, `commonjs       greet/index.js imports "old", to run CommonJS packages`)
	})

	t.Run("imported by the app without the plugin", func(t *testing.T) {
		app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { x } from "old"; console.log(x);`})

		_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, nil)

		assert.ErrorContains(t, err, `commonjs       src/main.tsx imports "old", to run CommonJS packages`)
	})

	t.Run("unknown plugin", func(t *testing.T) {
		_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, []string{"comonjs"})

		assert.ErrorContains(t, err, `unknown plugin "comonjs"`)
	})

	t.Run("a plugin of 0.4.0 that udone has built in", func(t *testing.T) {
		_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, []string{importmap.CommonJSPlugin, "css-import"})

		assert.EqualError(t, err, `package.json: udone does what the css-import plugin did with no plugin since 0.5.0 (a module imports a style sheet); take "css-import" out of udone.plugins`)
	})

	t.Run("with the plugin", func(t *testing.T) {
		made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, []string{importmap.CommonJSPlugin})

		require.NoError(t, err)
		assert.Equal(t, []string{"old"}, made.CommonJS, "a package reaching CommonJS needs the loader too")
		assert.Equal(t, []string{importmap.CommonJSPlugin}, made.Plugins)
		assert.Equal(t, map[string]string{"greet": "greet@1.0.0/index.js", "old": "old@1.0.0/index.js"}, made.Imports)
		assert.ElementsMatch(t, []string{"greet@1.0.0/index.js", "old@1.0.0/index.js", "old@1.0.0/impl.js"},
			slices.Collect(maps.Keys(made.Integrity)), "the loader fetches the CommonJS files with their hash")
		assert.Equal(t, map[string]map[string]string{
			"old@1.0.0/index.js": {"./impl.js": "old@1.0.0/impl.js"},
			"old@1.0.0/impl.js":  {}, // the missing optional require throws in the browser too
		}, made.Requires)
		assert.Equal(t, map[string][]string{"old@1.0.0/index.js": {"x", "y"}}, made.Exports,
			"a file that replaces its exports with another's has that file's names")
	})
}

// A package's browser field may map a module to false, as typescript does
// for fs: the browser has no such module, and the package requires it only
// where it runs on Node.
func TestMake_BrowserFalse(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	tests := map[string]struct {
		files   map[string]string
		want    map[string]map[string]string
		wantErr string
	}{
		"a require": {
			files: map[string]string{
				"package.json": `{"name":"nodeish","version":"1.0.0","main":"index.js","browser":{"fs":false}}`,
				"index.js":     `var fs; try { fs = require("fs"); } catch {} exports.x = 1;`,
			},
			want: map[string]map[string]string{"nodeish@1.0.0/index.js": {}}, // it throws in the browser, where the package catches it
		},
		"an import": {
			files: map[string]string{
				"package.json": `{"name":"nodeish","version":"1.0.0","type":"module","main":"index.js","browser":{"fs":false}}`,
				"index.js":     `import fs from "fs"; export const x = typeof fs;`,
			},
			wantErr: `nodeish/index.js imports "fs", which its package's browser field maps to false: udone has no empty module to give it`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, _ := npmtest.Package(t, "nodeish", "1.0.0", tt.files)
			cache := t.TempDir()
			tree := filepath.Join(cache, "tree")
			require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
			app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { x } from "nodeish"; console.log(x);`})

			made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, []string{importmap.CommonJSPlugin})

			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, made.Requires)
		})
	}
}

// An ES module of a package may import a CommonJS file of its own by a
// relative path, as eventemitter3's index.mjs imports "./index.js".
func TestMake_CommonJSRelative(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	ee, _ := npmtest.Package(t, "ee", "1.0.0", map[string]string{
		"package.json": `{"name":"ee","version":"1.0.0","main":"index.js","exports":{".":{"import":"./index.mjs","require":"./index.js"}}}`,
		"index.js":     `function EventEmitter() {} EventEmitter.prototype.on = function () {}; module.exports = EventEmitter; module.exports.EventEmitter = EventEmitter;`,
		"index.mjs":    `import EventEmitter from "./index.js"; export { EventEmitter }; export default EventEmitter;`,
	})
	packages := []npm.Package{ee}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import EventEmitter from "ee"; console.log(new EventEmitter());`})

	t.Run("without the plugin", func(t *testing.T) {
		_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, nil)

		assert.ErrorContains(t, err, `commonjs       ee/index.mjs imports "./index.js", to run CommonJS packages`)
	})

	t.Run("with the plugin", func(t *testing.T) {
		made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, []string{importmap.CommonJSPlugin})

		require.NoError(t, err)
		assert.Equal(t, []string{"ee@1.0.0/index.js"}, made.Relative)
		assert.Empty(t, made.CommonJS, "the app imports an ES module")
		assert.Equal(t, []string{"EventEmitter"}, made.Exports["ee@1.0.0/index.js"])
		assert.Equal(t, []string{"ee@1.0.0/index.js"}, made.Production.Relative)
		assert.Contains(t, made.Production.Fetch, "ee@1.0.0/index.js", "the page needs it from the start")

		head, err := made.Head(below("/npm/"), below("/@udone/"))
		require.NoError(t, err)
		assert.Contains(t, head, `"/npm/ee@1.0.0/index.js":"/@udone/cjs/ee@1.0.0/index.js.js"`, "the file's URL goes to its wrapper")

		wrapper, ok := made.Wrapper("ee@1.0.0/index.js")
		require.True(t, ok)
		assert.Contains(t, wrapper, `import { load } from "../../cjs.js";`)
		assert.Contains(t, wrapper, `const m = await load("ee@1.0.0/index.js");`)
		assert.Contains(t, wrapper, `export { _0 as EventEmitter };`)
	})
}

func TestMake_PreactCompat(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	preact, _ := npmtest.Package(t, "preact", "11.0.0", map[string]string{
		"package.json": `{"name":"preact","version":"11.0.0","type":"module","exports":{
			".":"./index.js","./compat":"./compat/index.js","./compat/client":"./compat/client.js",
			"./compat/jsx-runtime":"./compat/jsx-runtime.js"}}`,
		"index.js":              `export const h = 1;`,
		"compat/index.js":       `import { h } from "preact"; export const useState = h; export const useSyncExternalStore = h;`,
		"compat/client.js":      `export const createRoot = 1;`,
		"compat/jsx-runtime.js": `export const jsx = 1;`,
	})
	store, _ := npmtest.Package(t, "store", "1.0.0", map[string]string{
		"package.json": `{"name":"store","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `import { useSyncExternalStore } from "use-sync-external-store/shim/index.js"; import { useState } from "react"; export const use = [useSyncExternalStore, useState];`,
	})
	packages := []npm.Package{preact, store}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { createRoot } from "react-dom/client"; import { jsx } from "react/jsx-runtime"; import { use } from "store"; console.log(createRoot, jsx, use);`})

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, []string{importmap.PreactPlugin, importmap.PreactCompatPlugin})

	require.NoError(t, err, "react need not be locked: preact/compat stands in for it")
	assert.Equal(t, map[string]string{
		"react":                                 "preact@11.0.0/compat/index.js",
		"react-dom/client":                      "preact@11.0.0/compat/client.js",
		"react/jsx-runtime":                     "preact@11.0.0/compat/jsx-runtime.js",
		"use-sync-external-store/shim/index.js": "preact@11.0.0/compat/index.js",
		"preact":                                "preact@11.0.0/index.js",
		"store":                                 "store@1.0.0/index.js",
	}, made.Imports)
}

func TestMake_PreactCompat_MissingSubpath(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	preact, _ := npmtest.Package(t, "preact", "11.0.0", map[string]string{
		"package.json":    `{"name":"preact","version":"11.0.0","type":"module","exports":{".":"./index.js","./compat":"./compat/index.js"}}`,
		"index.js":        `export const h = 1;`,
		"compat/index.js": `export const h = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{preact}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import "react-dom/profiling";`})

	_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{preact}, nil, []string{importmap.PreactCompatPlugin})

	assert.ErrorContains(t, err, `"react-dom/profiling": with the preact-compat plugin it is "preact/compat/profiling"`,
		"the error names what the app wrote")
}

func TestMake_NeedsRuntime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	preact, _ := npmtest.Package(t, "preact", "11.0.0", map[string]string{
		"package.json": `{"name":"preact","version":"11.0.0","type":"module","exports":{".":"./index.js"}}`,
		"index.js":     `export const render = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{preact}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { render } from "preact"; console.log(render);`})

	_, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{preact}, nil, nil)

	assert.ErrorContains(t, err, `preact         src/main.tsx imports "preact", to compile JSX for Preact`)
	assert.ErrorContains(t, err, `"udone": { "plugins": ["preact"] }`)
}

func TestMake_RuntimeImports(t *testing.T) {
	ctx := t.Context()
	preact, _ := npmtest.Package(t, "preact", "11.0.0", map[string]string{
		"package.json": `{"name":"preact","version":"11.0.0","type":"module","exports":{".":"./index.js"}}`,
		"index.js":     `export const render = 1;`,
	})
	hono, _ := npmtest.Package(t, "hono", "4.0.0", map[string]string{
		"package.json": `{"name":"hono","version":"4.0.0","type":"module","exports":{
			"./jsx/dom":"./jsx/dom/index.js","./jsx/dom/jsx-runtime":"./jsx/dom/jsx-runtime.js",
			"./jsx/dom/jsx-dev-runtime":"./jsx/dom/jsx-runtime.js","./client":"./client.js"}}`,
		"jsx/dom/index.js":       `export const render = 1;`,
		"jsx/dom/jsx-runtime.js": `export const jsx = 1, jsxDEV = 1, Fragment = 1;`,
		"client.js":              `export const hc = 1;`,
	})
	packages := []npm.Package{preact, hono}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	tests := map[string]struct {
		main    string
		plugins []string
		jsx     string // the runtime's jsx-runtime, for the development compiler
		wantErr string
	}{
		"hono's JSX with its plugin": {
			main:    `import { render } from "hono/jsx/dom"; render(<div />);`,
			plugins: []string{importmap.HonoPlugin}, jsx: "hono/jsx/dom",
		},
		"hono's client alone needs no runtime": {main: `import { hc } from "hono/client"; console.log(hc);`},
		"hono's JSX without its plugin": {
			main:    `import { render } from "hono/jsx/dom"; console.log(render);`,
			wantErr: `"udone": { "plugins": ["hono"] }`,
		},
		"another framework than the runtime": {
			main:    `import { render } from "preact"; console.log(render);`,
			plugins: []string{importmap.HonoPlugin}, jsx: "hono/jsx/dom",
			wantErr: `src/main.tsx imports "preact", which is for preact, but the app's runtime plugin is hono`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": tt.main})
			development, production := jsx.Compiler{ImportSource: tt.jsx}, jsx.Compiler{ImportSource: tt.jsx, Production: true}

			record, err := importmap.Make(ctx, development, production, app, tree, packages, nil, tt.plugins)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			if tt.jsx != "" {
				assert.Contains(t, record.Imports, tt.jsx+"/jsx-dev-runtime", "dev compiles JSX for the runtime's jsx-runtime")
			}
		})
	}
}

func TestProvided(t *testing.T) {
	compat := []string{importmap.PreactCompatPlugin}
	tests := map[string]struct {
		plugins   []string
		specifier string
		want      bool
	}{
		"react":                    {plugins: compat, specifier: "react", want: true},
		"react-dom subpath":        {plugins: compat, specifier: "react-dom/client", want: true},
		"the shim":                 {plugins: compat, specifier: "use-sync-external-store/shim", want: true},
		"with-selector is not":     {plugins: compat, specifier: "use-sync-external-store/shim/with-selector"},
		"a name that starts alike": {plugins: compat, specifier: "react-router"},
		"without the plugin":       {plugins: []string{importmap.CommonJSPlugin}, specifier: "react"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, importmap.Provided(tt.plugins, tt.specifier))
		})
	}
}

func TestMap_Wrapper(t *testing.T) {
	made := importmap.Map{
		Imports:  map[string]string{"old": "old@1.0.0/index.js", "@scope/old/client": "@scope/old@1.0.0/client.js"},
		CommonJS: []string{"@scope/old/client", "old"},
		Exports:  map[string][]string{"old@1.0.0/index.js": {"x", "y"}},
	}
	tests := map[string]struct {
		specifier string
		want      []string
	}{
		"with names": {specifier: "old", want: []string{
			`import { load } from "../cjs.js";`,
			`const m = await load("old@1.0.0/index.js");`,
			`const _0 = m.x;`, `const _1 = m.y;`, `export { _0 as x, _1 as y };`,
		}},
		"deeper, without names": {specifier: "@scope/old/client", want: []string{
			`import { load } from "../../../cjs.js";`,
			`const m = await load("@scope/old@1.0.0/client.js");`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := made.Wrapper(tt.specifier)

			require.True(t, ok)
			for _, line := range tt.want {
				assert.Contains(t, got, line)
			}
			assert.Contains(t, got, "export default ")
		})
	}

	_, ok := made.Wrapper("greet")
	assert.False(t, ok, "only CommonJS specifiers have a wrapper")
}

func TestMap_Loader(t *testing.T) {
	made := importmap.Map{
		Integrity: map[string]string{
			"old@1.0.0/index.js":   "sha384-a",
			"greet@1.0.0/index.js": "sha384-b",
			"old@1.0.0/data.json":  "sha384-j",
		},
		Requires: map[string]map[string]string{
			"old@1.0.0/index.js": {
				"greet":       "greet@1.0.0/index.js",
				"./data.json": "old@1.0.0/data.json",
			},
		},
	}

	got, err := made.Loader("https://cdn.test/npm/", "development", nil)

	require.NoError(t, err)
	config, _, ok := strings.Cut(got, "\n")
	require.True(t, ok)
	assert.Equal(t, `const config = {"integrity":{"old@1.0.0/data.json":"sha384-j","old@1.0.0/index.js":"sha384-a"},"modules":{},"nodeEnv":"development","prefix":"https://cdn.test/npm/",`+
		`"requires":{"old@1.0.0/index.js":{"./data.json":"old@1.0.0/data.json","greet":"greet@1.0.0/index.js"}}};`, config,
		"ES modules load through the import map, while required .json files need their hash in the loader")
	assert.Contains(t, got, "export async function load(")
}

func TestMake_Production(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, _ := npmtest.Package(t, "dual", "1.0.0", map[string]string{
		"package.json": `{"name":"dual","version":"1.0.0","type":"module","exports":{".":{"development":"./dev.js","default":"./prod.js"}}}`,
		"dev.js":       `export const mode = "development";`,
		"prod.js":      `export const mode = "production";`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { mode } from "dual"; console.log(mode);`})

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"dual": "dual@1.0.0/dev.js"}, made.Imports)
	assert.Equal(t, []string{"dual@1.0.0/dev.js"}, slices.Collect(maps.Keys(made.Integrity)))
	assert.Equal(t, map[string]string{"dual": "dual@1.0.0/prod.js"}, made.Production.Imports)
	assert.Equal(t, []string{"dual@1.0.0/prod.js"}, slices.Collect(maps.Keys(made.Production.Integrity)),
		"the browser loads only the production file, and checks it")
}

// fakeCompiler returns the same code for every file.
type fakeCompiler struct{ code string }

func (f fakeCompiler) Compile(context.Context, string, []byte) (string, error) { return f.code, nil }

func TestMake_CompilesForEachBuild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, _ := npmtest.Package(t, "tool", "1.0.0", map[string]string{
		"package.json":   `{"name":"tool","version":"1.0.0","type":"module","exports":{"./dev-runtime":"./dev-runtime.js","./runtime":"./runtime.js"}}`,
		"dev-runtime.js": `export const run = 1;`,
		"runtime.js":     `export const run = 2;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `export {};`})
	development := fakeCompiler{code: `import "tool/dev-runtime";`}
	production := fakeCompiler{code: `import "tool/runtime";`}

	made, err := importmap.Make(ctx, development, production, app, tree, []npm.Package{p}, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"tool/dev-runtime": "tool@1.0.0/dev-runtime.js"}, made.Imports)
	assert.Equal(t, map[string]string{"tool/runtime": "tool@1.0.0/runtime.js"}, made.Production.Imports,
		"a production build imports what its own compiler emits")
}

func TestPackageName(t *testing.T) {
	tests := map[string]struct {
		specifier string
		want      string
	}{
		"plain":           {specifier: "greet", want: "greet"},
		"subpath":         {specifier: "greet/a/b", want: "greet"},
		"scoped":          {specifier: "@scope/greet", want: "@scope/greet"},
		"scoped, subpath": {specifier: "@scope/greet/a", want: "@scope/greet"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, importmap.PackageName(tt.specifier))
		})
	}
}

func TestMake_CommonJSProduction(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	p, _ := npmtest.Package(t, "picky", "1.0.0", map[string]string{
		"package.json": `{"name":"picky","version":"1.0.0","main":"index.js"}`,
		"index.js":     `if (process.env.NODE_ENV === "production") { module.exports = require("./prod.js"); } else { module.exports = require("./dev.js"); }`,
		"prod.js":      `exports.mode = "production";`,
		"dev.js":       `exports.mode = "development";`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{p}))
	app := apptest.App(t, map[string]string{"index.html": mainPage, "src/main.tsx": `import { mode } from "picky"; console.log(mode);`})

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{p}, nil, []string{importmap.CommonJSPlugin})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"./prod.js": "picky@1.0.0/prod.js"}, made.Production.Requires["picky@1.0.0/index.js"],
		"build loads the production file only")
	assert.NotContains(t, made.Production.Integrity, "picky@1.0.0/dev.js")
	assert.Contains(t, made.Production.Integrity, "picky@1.0.0/prod.js")
}

func TestProcessShim(t *testing.T) {
	assert.Equal(t, `globalThis.process = { env: { NODE_ENV: "production" } };`+"\n", importmap.ProcessShim("production"))
}

func TestMake_Preload(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	eager, _ := npmtest.Package(t, "eager", "1.0.0", map[string]string{
		"package.json": `{"name":"eager","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `import "./inner.js"; export const a = 1;`,
		"inner.js":     `export const b = 1;`,
		"unused.js":    `export const c = 1;`,
	})
	lazy, _ := npmtest.Package(t, "lazy", "1.0.0", map[string]string{
		"package.json": `{"name":"lazy","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `import "./deep.js"; export const l = 1;`,
		"deep.js":      `export const d = 1;`,
	})
	old, _ := npmtest.Package(t, "old", "1.0.0", map[string]string{
		"package.json": `{"name":"old","version":"1.0.0","main":"index.js"}`,
		"index.js":     `exports.x = require("./lib.js").y + require("eager").a;`,
		"lib.js":       `exports.y = 1;`,
	})
	later, _ := npmtest.Package(t, "later", "1.0.0", map[string]string{
		"package.json": `{"name":"later","version":"1.0.0","main":"index.js"}`,
		"index.js":     `exports.z = 1;`,
	})
	packages := []npm.Package{eager, lazy, old, later}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, packages))
	app := apptest.App(t, map[string]string{
		"index.html":   mainPage,
		"src/main.tsx": `import "eager"; import "old"; import("lazy"); import("later");`,
	})

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, packages, nil, []string{importmap.CommonJSPlugin})

	require.NoError(t, err)
	assert.Equal(t, []string{"eager@1.0.0/index.js", "eager@1.0.0/inner.js"}, made.Production.Preload,
		"the files static imports reach, not what only an import() or nobody reaches, and not CommonJS")
	assert.Empty(t, made.Preload, "only build declares preloads, so the development map has none")
	assert.Equal(t, []string{"old@1.0.0/index.js", "old@1.0.0/lib.js"}, made.Production.Fetch,
		"the CommonJS files the loader fetches for what static imports reach, not the ES module it imports or what only an import() reaches")
	assert.Empty(t, made.Fetch, "only build declares preloads")
	assert.Contains(t, made.Production.Integrity, "lazy@1.0.0/deep.js", "the page may still load it, so it has its hash")
}

func TestWalkApp_Static(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"index.html":      mainPage,
		"src/main.tsx":    `import "./a.ts"; import "./plain.js"; import "pkg"; import("./Lazy.tsx");`,
		"src/a.ts":        `import "./deep/b.jsx"; export const a = 1;`,
		"src/deep/b.jsx":  `export const b = 1;`,
		"src/plain.js":    `export const plain = 1;`,
		"src/Lazy.tsx":    `import "./onlyLazy.ts"; export const lazy = 1;`,
		"src/onlyLazy.ts": `export const x = 1;`,
	})
	entries, err := importmap.Entries(app)
	require.NoError(t, err)

	walked, err := importmap.WalkApp(t.Context(), wasmtest.Helper(t), compat.NewResolver(app), entries)

	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"pkg": true}, walked.Imports)
	assert.Equal(t, map[string]bool{
		"src/main.tsx": true, "src/a.ts": true, "src/deep/b.jsx": true, "src/plain.js": true,
		"src/Lazy.tsx": true, "src/onlyLazy.ts": true,
	}, walked.Files, "every module read, the entry and what only an import() reaches included")
}

// compileOnly hides jsx.Compiler's Walk, so that WalkApp compiles each file
// first, as it does for any other compiler.
type compileOnly struct{ c jsx.Compiler }

func (c compileOnly) Compile(ctx context.Context, name string, source []byte) (string, error) {
	return c.c.Compile(ctx, name, source)
}

func TestWalkApp_ESBuildCompiler(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"index.html": mainPage,
		"src/main.tsx": `import { createRoot } from "react-dom/client";
import type { ReactNode } from "react";
import { unused } from "pkg-unused";
import * as all from "pkg-all";
import App from "./App.tsx";
import "./style.css";
import("./Lazy.jsx");
const n: ReactNode = null;
createRoot(document.body).render(<><App />{n}{all.x}</>);`,
		"src/App.tsx":   `import { useState } from "react"; export default function App() { const [c] = useState(0); return <p>{c}</p>; }`,
		"src/Lazy.jsx":  `export function Lazy() { return <div />; }`,
		"src/util.ts":   `export const u = 1;`,
		"src/style.css": `p {}`,
	})
	entries, err := importmap.Entries(app)
	require.NoError(t, err)
	compilers := map[string]jsx.Compiler{
		"react":         {ImportSource: "react"},
		"react refresh": {ImportSource: "react", Refresh: true},
		"production":    {ImportSource: "react", Production: true},
		"classic":       {},
	}
	for name, c := range compilers {
		t.Run(name, func(t *testing.T) {
			want, err := importmap.WalkApp(t.Context(), compileOnly{c}, compat.NewResolver(app), entries)
			require.NoError(t, err)

			got, err := importmap.WalkApp(t.Context(), c, compat.NewResolver(app), entries)

			require.NoError(t, err)
			// NamedIn names a module that imports each name, any one; the two
			// walks may meet the modules in another order.
			want.NamedIn, got.NamedIn = nil, nil
			assert.Equal(t, want, got, "the bundler reads the files as the compiler compiles them")
		})
	}
}

func TestCheckEdit(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"index.html":   mainPage,
		"src/main.tsx": `import App, { title } from "./App.tsx"; import { u } from "./util.ts"; console.log(<App />, title, u);`,
		"src/util.ts":  `export const u = 1; export * from "./more.ts";`,
		"src/more.ts":  `export const more = 1;`,
	})
	compilers := map[string]interface {
		Compile(ctx context.Context, name string, source []byte) (string, error)
	}{
		"compiled": compileOnly{jsx.Compiler{ImportSource: "react"}},
		"native":   jsx.Compiler{ImportSource: "react"},
	}
	tests := map[string]struct {
		source string // of src/App.tsx
		err    string
	}{
		"the names main.tsx imports stay": {source: `export default function App() { return <p />; } export const title = "t";`},
		"one is gone":                     {source: `export default function App() { return <p />; }`, err: `No matching export in "src/App.tsx" for import "title"`},
		"it imports a missing name":       {source: `import { nope } from "./more.ts"; export default function App() { return <p>{nope}</p>; } export const title = "t";`, err: `No matching export in "src/more.ts" for import "nope"`},
		"it imports a name re-exported":   {source: `import { more } from "./util.ts"; export default function App() { return <p>{more}</p>; } export const title = "t";`},
	}
	for cname, c := range compilers {
		for name, tt := range tests {
			t.Run(cname+"/"+name, func(t *testing.T) {
				apptest.Write(t, filepath.Join(app, "src", "App.tsx"), tt.source)
				code, err := c.Compile(t.Context(), "App.tsx", []byte(tt.source))
				require.NoError(t, err)

				err = importmap.CheckEdit(t.Context(), c, compat.NewResolver(app), "src/App.tsx", code, []string{"src/main.tsx"})

				if tt.err != "" {
					assert.ErrorContains(t, err, tt.err)
				} else {
					assert.NoError(t, err)
				}
			})
		}
	}
}

func TestReadModule(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"src/main.tsx":    ``,
		"src/a.ts":        ``,
		"src/deep/b.ts":   ``,
		"src/style.css":   ``,
		"src/Lazy.tsx":    ``,
		"src/notread.tsx": ``,
	})
	code := `import { a } from "./a.ts";
import { b } from "/src/deep/b.ts";
import "./style.css";
import { hello, other as o } from "pkg";
import * as all from "whole";
import "side";
console.log(a, b, hello, o, all);
export const lazy = () => import("./Lazy.tsx");`

	got, err := importmap.ReadModule(compat.NewResolver(app), "src/main.tsx", code)

	require.NoError(t, err)
	assert.Equal(t, []string{"src/Lazy.tsx", "src/a.ts", "src/deep/b.ts", "src/style.css"}, got.Files,
		"the files it imports, one from the root resolved, and nothing they import")
	assert.Equal(t, map[string][]string{"pkg": {"hello", "other"}, "whole": {"*"}, "side": nil}, got.Names)
}

// A package's name as a string is not an import of it.
func TestReadModule_String(t *testing.T) {
	app := apptest.App(t, map[string]string{"src/main.tsx": ``})
	code := `import { hello } from "pkg";
import { other } from "whole";
console.log(hello, "pkg", "whole", import("whole"));`

	got, err := importmap.ReadModule(compat.NewResolver(app), "src/main.tsx", code)

	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"pkg": {"hello"}, "whole": {"*", "other"}}, got.Names)
}

// esbuild keeps a comment in import() or require(), before the name.
func TestReadModule_Comment(t *testing.T) {
	app := apptest.App(t, map[string]string{"src/main.tsx": ``})
	code := `import { hello } from "pkg";
import { other } from "whole";
console.log(hello, other, import(/* @vite-ignore */ "whole"), require(/* x */ "pkg"));`

	got, err := importmap.ReadModule(compat.NewResolver(app), "src/main.tsx", code)

	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"pkg": {"*", "hello"}, "whole": {"*", "other"}}, got.Names)
}

func TestReadModule_Unresolved(t *testing.T) {
	tests := map[string]string{
		"a file that is not there": `import "./gone.ts";`,
		"a file outside the app":   `import "../../outside.ts";`,
		"a URL":                    `import "https://example.com/x.js";`,
	}
	for name, code := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{"src/main.tsx": ``})

			_, err := importmap.ReadModule(compat.NewResolver(app), "src/main.tsx", code)

			assert.Error(t, err)
		})
	}
}

func TestMap_Covers(t *testing.T) {
	made := importmap.Map{
		Imports: map[string]string{"pkg": "pkg@1.0.0/index.js", "icons": "icons@1.0.0/index.js"},
		Barrels: map[string]importmap.Barrel{"icons": {Names: []string{"A", "B"}}},
	}
	tests := map[string]struct {
		names map[string][]string
		want  bool
	}{
		"nothing":                       {names: nil, want: true},
		"what the record has":           {names: map[string][]string{"pkg": {"*"}, "icons": {"A"}}, want: true},
		"a new specifier":               {names: map[string][]string{"pkg/sub": {"x"}}, want: false},
		"a name the wrapper lacks":      {names: map[string][]string{"icons": {"A", "C"}}, want: false},
		"a barrel used as a whole":      {names: map[string][]string{"icons": {"*"}}, want: false},
		"a specifier imported for side": {names: map[string][]string{"pkg": nil}, want: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, made.Covers(&importmap.Module{Names: tt.names}))
		})
	}
}

func TestTreePath_Validation(t *testing.T) {
	p, err := importmap.TreePath("@scope/pkg@1.2.3/dist/index.js")
	require.NoError(t, err)
	assert.Equal(t, "@scope/pkg/dist/index.js", p)

	for _, bad := range []string{"", "@", "pkg/index.js", "pkg@1.0.0", "pkg@1.0.0/../../etc/passwd"} {
		_, err := importmap.TreePath(bad)
		assert.Error(t, err, bad)
	}
}

func TestRecord_RequiresJSON(t *testing.T) {
	tests := map[string]struct {
		record importmap.Record
		want   bool
	}{
		"no CommonJS": {},
		"CommonJS that requires scripts only": {
			record: importmap.Record{Map: importmap.Map{Requires: map[string]map[string]string{"a@1.0.0/index.js": {"./b": "a@1.0.0/b.js"}}}},
		},
		"CommonJS that requires a .json file, in dev": {
			record: importmap.Record{Map: importmap.Map{Requires: map[string]map[string]string{"a@1.0.0/index.js": {"./data.json": "a@1.0.0/data.json"}}}},
			want:   true,
		},
		"CommonJS that requires a .json file, in the build": {
			record: importmap.Record{Production: importmap.Map{Requires: map[string]map[string]string{"a@1.0.0/index.js": {"./data": "a@1.0.0/data.json"}}}},
			want:   true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.record.RequiresJSON())
		})
	}
}

// A local package's modules are the app's: the record maps the packages they
// import, through relative imports and other local packages, and nothing of
// their own.
func TestMake_LocalPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{greet}))
	repo := apptest.App(t, map[string]string{
		"app/index.html":      mainPage,
		"app/package.json":    `{"dependencies": {"greet": "^1.0.0", "@acme/client": "file:../client"}}`,
		"app/src/main.tsx":    `import { n } from "@acme/client"; console.log(n);`,
		"client/package.json": `{"exports": "./mod.ts", "dependencies": {"@acme/api": "file:../api"}}`,
		"client/mod.ts":       `export { n } from "./n.ts";`,
		"client/n.ts":         `import { hello } from "greet"; import { one } from "@acme/api"; export const n = hello + one;`,
		"api/package.json":    `{"exports": {".": {"types": "./mod.ts"}}}`,
		"api/mod.ts":          `export const one = 1;`,
	})
	app := filepath.Join(repo, "app")

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), app, tree, []npm.Package{greet}, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"greet": "greet@1.0.0/index.js"}, made.Imports)
	assert.Equal(t, map[string]string{"greet": "greet@1.0.0/index.js"}, made.Production.Imports)
}

// A package that a module of the app or of a local package imports is the
// locked one of the tree, never a copy in a node_modules beside the module,
// such as a local package's own as npm or pnpm install it, or the repo's.
func TestMake_NodeModulesBeside(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{greet}))
	stale := map[string]string{
		"package.json": `{"name":"greet","version":"0.9.0","type":"module","main":"index.js"}`,
		"index.js":     `export const hello = 0;`,
	}

	tests := map[string]struct {
		dir  string // of the stale copy, in the repo
		main string
	}{
		"a local package's own":           {dir: "client/node_modules/greet", main: `import { n } from "@acme/client"; console.log(n);`},
		"the repo's, for a local package": {dir: "node_modules/greet", main: `import { n } from "@acme/client"; console.log(n);`},
		"the repo's, for the app":         {dir: "node_modules/greet", main: `import { hello } from "greet"; console.log(hello);`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"app/index.html":      mainPage,
				"app/package.json":    `{"dependencies": {"greet": "^1.0.0", "@acme/client": "file:../client"}}`,
				"app/src/main.tsx":    tt.main,
				"client/package.json": `{"exports": "./mod.ts", "dependencies": {"greet": "^1.0.0"}}`,
				"client/mod.ts":       `import { hello } from "greet"; export const n = hello;`,
			}
			for file, content := range stale {
				files[tt.dir+"/"+file] = content
			}
			repo := apptest.App(t, files)

			made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), filepath.Join(repo, "app"), tree, []npm.Package{greet}, nil, nil)

			require.NoError(t, err)
			assert.Equal(t, map[string]string{"greet": "greet@1.0.0/index.js"}, made.Imports)
			assert.Equal(t, map[string]string{"greet": "greet@1.0.0/index.js"}, made.Production.Imports)
		})
	}
}

func TestMap_Head_Tests(t *testing.T) {
	made := importmap.Map{Imports: map[string]string{}, Tests: true}

	got, err := made.Head(below("https://cdn.test/npm/"), below("/@udone/"))

	require.NoError(t, err)
	assert.Contains(t, got, `"udone:test":"/@udone/test.js"`)
}

type fakeSourceCompiler struct{}

func (fakeSourceCompiler) Compile(_ context.Context, _ string, source []byte) (string, error) {
	return string(source), nil
}

func TestMake_MultiSegmentGitPackage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tree := t.TempDir()
	pkgDir := filepath.Join(tree, "github.com", "acme", "greet")
	require.NoError(t, os.MkdirAll(filepath.Join(pkgDir, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{
  "name": "github.com/acme/greet",
  "version": "1.0.0",
  "type": "module",
  "sideEffects": false,
  "exports": {
    ".": "./src/index.js",
    "./format": "./src/format.js"
  }
}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "src", "index.js"), []byte(`export { greet } from "./greet.js";`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "src", "greet.js"), []byte(`export const greet = (s) => "hi " + s;`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "src", "format.js"), []byte(`export const shout = (s) => s.toUpperCase();`), 0o644))

	app := apptest.App(t, map[string]string{
		"index.html": mainPage,
		"src/main.tsx": `import { greet } from "github.com/acme/greet";
import { shout } from "github.com/acme/greet/format";
console.log(greet("a"), shout("b"));
`,
	})
	gitPkg := npm.Package{
		ID:      "github.com/acme/greet@1.0.0",
		Name:    "github.com/acme/greet",
		Version: "1.0.0",
	}
	gitPkg.Dist.Integrity = "h1:test"
	pkgs := []npm.Package{gitPkg}

	made, err := importmap.Make(ctx, fakeSourceCompiler{}, fakeSourceCompiler{}, app, tree, pkgs, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, "github.com/acme/greet@1.0.0/src/index.js", made.Imports["github.com/acme/greet"])
	assert.Equal(t, "github.com/acme/greet@1.0.0/src/format.js", made.Imports["github.com/acme/greet/format"])
	assert.Contains(t, made.Barrels, "github.com/acme/greet")
	assert.Contains(t, made.Integrity, "github.com/acme/greet@1.0.0/src/greet.js")
	assert.Contains(t, made.Integrity, "github.com/acme/greet@1.0.0/src/format.js")
}

// A local package's module imports a JSR package by its own name, which the
// app's package.json declares, as the app's own modules do.
func TestMake_LocalPackage_JSR(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	moq, _ := npmtest.Package(t, "@jsr/qumo__moq", "0.31.0", map[string]string{
		"package.json": `{"name":"@jsr/qumo__moq","type":"module","exports":{".":"./src/mod.js"}}`,
		"src/mod.js":   `export const connect = 1;`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(ctx, cache, tree, []npm.Package{moq}))
	repo := apptest.App(t, map[string]string{
		"app/index.html":      mainPage,
		"app/package.json":    `{"dependencies": {"@qumo/moq": "jsr:^0.31.0", "@acme/client": "file:../client"}}`,
		"app/src/main.tsx":    `import { client } from "@acme/client"; console.log(client);`,
		"client/package.json": `{"exports": "./mod.ts", "dependencies": {"@qumo/moq": "jsr:^0.31.0"}}`,
		"client/mod.ts":       `import { connect } from "@qumo/moq"; export const client = connect;`,
	})
	jsr := map[string]string{"@qumo/moq": "@jsr/qumo__moq"}

	made, err := importmap.Make(ctx, wasmtest.Helper(t), wasmtest.Helper(t).Production(), filepath.Join(repo, "app"), tree, []npm.Package{moq}, jsr, nil)

	require.NoError(t, err)
	want := map[string]string{"@qumo/moq": "@jsr/qumo__moq@0.31.0/src/mod.js"}
	assert.Equal(t, want, made.Imports)
	assert.Equal(t, want, made.Production.Imports)
}

// What a local package's module imports, read as dev reads an edit of it.
func TestReadModule_LocalPackage(t *testing.T) {
	repo := apptest.App(t, map[string]string{
		"app/package.json":    `{"dependencies": {"@acme/client": "file:../client", "@acme/api": "file:../api"}}`,
		"client/package.json": `{"exports": "./mod.ts"}`,
		"client/mod.ts":       ``,
		"client/n.ts":         ``,
		"api/package.json":    `{"exports": "./mod.ts"}`,
		"api/mod.ts":          ``,
	})

	got, err := importmap.ReadModule(compat.NewResolver(filepath.Join(repo, "app")), "@udone/local/@acme/client/mod.ts",
		`import { n } from "./n.ts"; import { one } from "@acme/api"; import { hello } from "greet"; console.log(n, one, hello);`)

	require.NoError(t, err)
	assert.Equal(t, []string{"@udone/local/@acme/api/mod.ts", "@udone/local/@acme/client/n.ts"}, got.Files)
	assert.Equal(t, map[string][]string{"greet": {"hello"}}, got.Names)
}

// What fails is named where it is: the module that does not compile, not the
// one that imports it, and a local package's module, which is not the app's.
func TestWalkApp_ErrorIn(t *testing.T) {
	tests := map[string]struct {
		broken string // src/broken.tsx
		local  string // the local package's module
		want   string
	}{
		"a module that does not compile":           {broken: "export const = ;", want: "src/broken.tsx: "},
		"a local package's import from the app":    {local: `import "@/util";`, want: `mod.ts:1: imports "@/util", which starts at the app's root`},
		"a local package's import of no file":      {local: `import "#/util.ts";`, want: `mod.ts:1: imports "#/util.ts", which names no file`},
		"a local package's import, as an app's is": {local: `import "#/Util.ts";`, want: `mod.ts:1: imports "#/Util.ts", which names no file`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			app := filepath.Join(root, "app")
			for file, content := range map[string]string{
				"app/package.json":   `{"dependencies": {"@acme/ui": "file:../ui"}, "imports": {"#/*": "./src/*"}}`,
				"app/src/util.ts":    "export {};",
				"app/src/broken.tsx": tt.broken,
				"app/src/main.ts":    `import "./broken.tsx"; import "@acme/ui";`,
				"ui/package.json":    `{"name": "@acme/ui", "exports": "./mod.ts", "imports": {"#/*": "./*"}}`,
				"ui/mod.ts":          tt.local,
			} {
				path := filepath.Join(root, filepath.FromSlash(file))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
			}

			_, err := importmap.WalkApp(t.Context(), wasmtest.Helper(t), compat.NewResolver(app), []string{filepath.Join(app, "src", "main.ts")})

			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), "main.ts", "the importer is not where it fails")
		})
	}
}

func TestEntries_NoSuchFile(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, "index.html"), []byte(`<script type="module" src="/src/main.tsx"></script>`), 0o644))

	_, err := importmap.Entries(app)

	assert.EqualError(t, err, "the page loads /src/main.tsx, which the app does not have: add the file, or fix the src of the script in index.html")
}

// esbuild reads the files itself for jsx.Compiler, so it knows the line.
func TestWalkApp_SyntaxErrorLine(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, "main.tsx"), []byte("type A = 1;\r\n\r\nconst a = ;\r\n"), 0o644))

	_, err := importmap.WalkApp(t.Context(), jsx.Compiler{}, compat.NewResolver(app), []string{filepath.Join(app, "main.tsx")})

	assert.EqualError(t, err, `main.tsx:3: Unexpected ";"`)
}

func TestApp_ImportOf(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.ts"), []byte("\nimport \"clsx\";"), 0o644))
	app := &importmap.App{Files: map[string]bool{"a.ts": true, "gone.ts": true}}

	assert.Equal(t, `a.ts:2 imports "clsx"`, app.ImportOf(dir, nil, "clsx"))
	assert.Equal(t, `the app imports "react"`, app.ImportOf(dir, nil, "react"))
}

func TestWalkApp_NoSuchFile(t *testing.T) {
	const imports = `{"imports": {"#/*": "./src/*"}}`
	tests := map[string]struct {
		specifier string
		manifest  string
		want      string
	}{
		"relative":             {specifier: "./utli.ts", manifest: imports, want: `src/main.ts:2: Could not resolve "./utli.ts"`},
		"of Node.js":           {specifier: "node:fs", manifest: imports, want: `src/main.ts:2: imports "node:fs", a module of Node.js, which a browser does not have`},
		"a Sass sheet":         {specifier: "./a.scss", manifest: imports, want: `src/main.ts:2: imports "./a.scss", but udone does not compile .scss files: write it as .css`},
		"a Vue component":      {specifier: "./a.vue", manifest: imports, want: `src/main.ts:2: imports "./a.vue", but udone does not compile .vue files`},
		"by @/":                {specifier: "@/utli", manifest: imports, want: `src/main.ts:2: imports "@/utli", which is not a file of the app`},
		"by #/":                {specifier: "#/utli.ts", manifest: imports, want: `src/main.ts:2: imports "#/utli.ts", which names no file: write its extension`},
		"by #/, no extension":  {specifier: "#/util", manifest: imports, want: `src/main.ts:2: imports "#/util", which names no file: write its extension`},
		"by #/, not declared":  {specifier: "#/util.ts", manifest: `{}`, want: `have "imports" in package.json map it, as "#/*": "./src/*"`},
		"by #/, in other case": {specifier: "#/Util.ts", manifest: imports, want: `src/main.ts:2: imports "#/Util.ts", but the file is util.ts: write it in the same case`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(app, "src"), 0o755))
			for file, content := range map[string]string{
				"package.json": tt.manifest,
				"src/util.ts":  "export const a = 1;",
				"src/a.scss":   "",
				"src/a.vue":    "",
				"src/main.ts":  "// the app\nimport { a } from \"" + tt.specifier + "\"; console.log(a);",
			} {
				require.NoError(t, os.WriteFile(filepath.Join(app, file), []byte(content), 0o644))
			}

			_, err := importmap.WalkApp(t.Context(), wasmtest.Helper(t), compat.NewResolver(app), []string{filepath.Join(app, "src", "main.ts")})

			assert.ErrorContains(t, err, tt.want)
		})
	}
}
