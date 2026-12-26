package dev

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testMapping is an app that declares one package, "greet", with main.tsx as
// given and no cache.
func testMapping(tb testing.TB, main string) (*mapping, *atomic.Int32) {
	tb.Helper()
	greet, downloads := npmtest.Package(tb, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","exports":{
			".":{"development":"./dev.js","default":"./index.js"},
			"./extra":"./extra.js"}}`,
		"index.js": `export const hello = () => "production";`,
		"dev.js":   `export { hello } from "./util.js";`,
		"util.js":  `export const hello = () => "development";`,
		"extra.js": `export const extra = 1;`,
	})
	return &mapping{
		c: wasmtest.Helper(tb), production: wasmtest.Helper(tb).Production(), fetcher: npmtest.Client(tb, ""), log: slog.New(slog.DiscardHandler),
		appDir: apptest.App(tb, map[string]string{"index.html": `<script type="module" src="/src/main.tsx"></script>`, "src/main.tsx": main}), lockID: "lock-1",
		packages: []npm.Package{greet}, declared: npm.Manifest{Dependencies: map[string]string{"greet": "^1.0.0"}},
	}, downloads
}

const importsGreet = `import { hello } from "greet"; document.title = hello();`

func testHash(content string) string {
	sum := sha512.Sum384([]byte(content))
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestMapping_Refresh(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, importsGreet)

	updated, err := m.refresh(ctx)

	require.NoError(t, err)
	assert.True(t, updated)
	assert.Equal(t, map[string]string{"greet": "greet@1.0.0/dev.js"}, m.made.Imports,
		"the development condition must win")
	assert.Equal(t, map[string]string{
		"greet@1.0.0/dev.js":  testHash(`export { hello } from "./util.js";`),
		"greet@1.0.0/util.js": testHash(`export const hello = () => "development";`),
	}, m.made.Integrity, "every reached file needs a hash, and only those")
	assert.FileExists(t, m.path())
}

func TestMapping_Refresh_Covered(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, downloads := testMapping(t, importsGreet)
	_, err := m.refresh(ctx)
	require.NoError(t, err)

	updated, err := m.refresh(ctx)

	require.NoError(t, err)
	assert.False(t, updated)
	assert.EqualValues(t, 1, downloads.Load(), "a covered app needs no packages")
}

// A record of udone 0.4.0 or older covers an app that has no runtime plugin,
// which tidy would refuse: dev says what it needs.
func TestMapping_Refresh_NoRuntime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, `import { useState } from "react"; console.log(useState);`)
	m.made.Imports = map[string]string{"react": "react@19.0.0/index.js"}
	var logged bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&logged, nil))

	updated, err := m.refresh(ctx)

	require.NoError(t, err)
	assert.False(t, updated)
	assert.Contains(t, logged.String(), "no runtime plugin on")

	_, err = m.refresh(ctx)

	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(logged.String(), "no runtime plugin on"), "it is said once, not at every edit")
}

func TestMapping_Refresh_NewImport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, importsGreet)
	_, err := m.refresh(ctx)
	require.NoError(t, err)
	apptest.Write(t, filepath.Join(m.appDir, "src", "main.tsx"),
		importsGreet+`import { extra } from "greet/extra"; console.log(extra);`)

	updated, err := m.refresh(ctx)

	require.NoError(t, err)
	assert.True(t, updated)
	assert.Equal(t, "greet@1.0.0/extra.js", m.made.Imports["greet/extra"])
}

func TestMapping_Edited(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	const main = importsGreet + `import { a } from "./a.tsx"; console.log(a);`
	tests := map[string]struct {
		files   map[string]string // written before the edit of main.tsx; "" removes
		slow    bool              // the record warns that main.tsx uses greet as a whole
		main    string
		walks   bool
		updated bool
		err     string
	}{
		"an edit that imports nothing new": {
			main: main + `console.log("edited");`,
		},
		"an import removed": {
			main: `import { a } from "./a.tsx"; console.log(a);`,
		},
		"a new package import": {
			main: main + `import { extra } from "greet/extra"; console.log(extra);`, walks: true, updated: true,
		},
		"an import of a package not in package.json": {
			main: main + `import "nope";`, walks: true, err: "nope is not in package.json",
		},
		"an import of a new file, which imports a package": {
			files: map[string]string{"src/b.tsx": `export { extra as b } from "greet/extra";`},
			main:  main + `import { b } from "./b.tsx"; console.log(b);`, walks: true, updated: true,
		},
		"a file it imports is gone": {
			files: map[string]string{"src/a.tsx": ""},
			main:  main + `console.log("edited");`, walks: true, err: "a.tsx",
		},
		"index.html loads another entry": {
			files: map[string]string{
				"index.html":    `<script type="module" src="/src/main.tsx"></script><script type="module" src="/src/other.tsx"></script>`,
				"src/other.tsx": `import { extra } from "greet/extra"; console.log(extra);`,
			},
			main: main + `console.log("edited");`, walks: true, updated: true,
		},
		"a slow import, which only a walk tells is mended": {
			slow: true, main: main + `console.log("edited");`, walks: true, updated: true,
		},
		"an import of a name a file does not export": {
			main: main + `import { nope } from "./a.tsx"; console.log(nope);`, err: `No matching export in "src/a.tsx" for import "nope"`,
		},
		"an import of a name a file re-exports": {
			files: map[string]string{"src/a.tsx": `export const a = 1; export * from "./c.tsx";`, "src/c.tsx": `export const c = 1;`},
			main:  main + `import { c } from "./a.tsx"; console.log(c);`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, _ := testMapping(t, main)
			apptest.Write(t, filepath.Join(m.appDir, "src", "a.tsx"), `export const a = 1;`)
			_, err := m.refresh(ctx)
			require.NoError(t, err)
			if tt.slow {
				m.made.Slow = []importmap.Slow{{Specifier: "greet", App: "src/main.tsx", Files: 100}}
			}
			for file, content := range tt.files {
				if content == "" {
					require.NoError(t, os.Remove(filepath.Join(m.appDir, filepath.FromSlash(file))))
				} else {
					apptest.Write(t, filepath.Join(m.appDir, filepath.FromSlash(file)), content)
				}
			}
			apptest.Write(t, filepath.Join(m.appDir, "src", "main.tsx"), tt.main)
			code, err := m.c.Compile(ctx, "main.tsx", []byte(tt.main))
			require.NoError(t, err)
			before := m.walked

			updated, err := m.edited(ctx, "src/main.tsx", code)

			if tt.err != "" {
				assert.ErrorContains(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.updated, updated)
			assert.Equal(t, tt.walks, m.walked != before, "whether the app was walked")
		})
	}
}

// An edit of a module that removes an export another module imports fails
// as the walk would, without one.
func TestMapping_Edited_ExportRemoved(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	tests := map[string]struct {
		a   string
		err string
	}{
		"the export stays":   {a: `export const a = 2;`},
		"the export is gone": {a: `export const b = 2;`, err: `No matching export in "src/a.tsx" for import "a"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, _ := testMapping(t, importsGreet+`import { a } from "./a.tsx"; console.log(a);`)
			apptest.Write(t, filepath.Join(m.appDir, "src", "a.tsx"), `export const a = 1;`)
			_, err := m.refresh(ctx)
			require.NoError(t, err)
			apptest.Write(t, filepath.Join(m.appDir, "src", "a.tsx"), tt.a)
			code, err := m.c.Compile(ctx, "a.tsx", []byte(tt.a))
			require.NoError(t, err)
			before := m.walked

			updated, err := m.edited(ctx, "src/a.tsx", code)

			if tt.err != "" {
				assert.ErrorContains(t, err, tt.err)
			} else {
				assert.NoError(t, err)
			}
			assert.False(t, updated)
			assert.Same(t, before, m.walked, "the app is not walked")
		})
	}
}

// A module that an edit makes import another, after the walk, is checked
// when the other loses an export it imports.
func TestMapping_Edited_NewImporter(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, importsGreet+`import { a } from "./a.tsx"; import { b } from "./b.tsx"; console.log(a, b);`)
	apptest.Write(t, filepath.Join(m.appDir, "src", "a.tsx"), `export const a = 1; export const x = 1;`)
	apptest.Write(t, filepath.Join(m.appDir, "src", "b.tsx"), `export const b = 1;`)
	_, err := m.refresh(ctx)
	require.NoError(t, err)
	edit := func(name, source string) error {
		t.Helper()
		apptest.Write(t, filepath.Join(m.appDir, filepath.FromSlash(name)), source)
		code, err := m.c.Compile(ctx, path.Base(name), []byte(source))
		require.NoError(t, err)
		_, err = m.edited(ctx, name, code)
		return err
	}
	before := m.walked
	require.NoError(t, edit("src/b.tsx", `import { x } from "./a.tsx"; export const b = x;`))

	err = edit("src/a.tsx", `export const a = 1;`)

	assert.ErrorContains(t, err, `No matching export in "src/a.tsx" for import "x"`)
	assert.Same(t, before, m.walked, "the app is not walked")
}

func TestMapping_Edited_AfterAFailedWalk(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, importsGreet)
	_, err := m.refresh(ctx)
	require.NoError(t, err)
	apptest.Write(t, filepath.Join(m.appDir, "src", "main.tsx"), importsGreet+`import "./gone.tsx";`)
	_, err = m.refresh(ctx)
	require.Error(t, err)
	code, err := m.c.Compile(ctx, "main.tsx", []byte(importsGreet))
	require.NoError(t, err)

	_, err = m.edited(ctx, "src/main.tsx", code)

	assert.Error(t, err, "the file on disk still imports what is gone, which only a walk sees")
}

func TestMapping_Refresh_Undeclared(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, downloads := testMapping(t, `import "nope";`)

	updated, err := m.refresh(ctx)

	assert.ErrorContains(t, err, `imports "nope", but nope is not in package.json; run udone tidy and start dev again`)
	assert.False(t, updated)
	assert.NoFileExists(t, m.path())
	assert.Zero(t, downloads.Load())
}

func TestMapping_Refresh_LeavesNoTemporaryFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, importsGreet)
	temp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}

	_, err := m.refresh(ctx)

	require.NoError(t, err)
	left, err := os.ReadDir(temp)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestMapping_Load(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	tests := map[string]struct {
		lockID string
		want   int
	}{
		"made from this lock":    {lockID: "lock-1", want: 1},
		"made from another lock": {lockID: "lock-2", want: 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m, _ := testMapping(t, importsGreet)
			_, err := m.refresh(ctx)
			require.NoError(t, err)
			reopened := &mapping{appDir: m.appDir, lockID: tt.lockID}

			require.NoError(t, reopened.load())

			assert.Len(t, reopened.made.Imports, tt.want)
		})
	}
}

func TestMapping_Load_BeforeProductionMap(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	m, _ := testMapping(t, importsGreet)
	_, err := m.refresh(ctx)
	require.NoError(t, err)
	record, err := importmap.Read(m.path())
	require.NoError(t, err)
	record.Production = importmap.Map{}
	_, err = importmap.Write(m.path(), &record)
	require.NoError(t, err)
	reopened := &mapping{appDir: m.appDir, lockID: "lock-1"}

	require.NoError(t, reopened.load())

	assert.Empty(t, reopened.made.Imports, "build would fail on it, so dev must make the record again")
}

func TestMapping_Refresh_CommonJS(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	old, _ := npmtest.Package(t, "old", "1.0.0", map[string]string{
		"package.json": `{"name":"old","version":"1.0.0","main":"index.js"}`,
		"index.js":     `exports.hello = () => "hi";`,
	})
	declared := npm.Manifest{Dependencies: map[string]string{"old": "^1.0.0"}}
	declared.Udone.Plugins = []string{importmap.CommonJSPlugin}
	m := &mapping{
		c: wasmtest.Helper(t), production: wasmtest.Helper(t).Production(), fetcher: npmtest.Client(t, ""), log: slog.New(slog.DiscardHandler),
		appDir:   apptest.App(t, map[string]string{"index.html": `<script type="module" src="/src/main.tsx"></script>`, "src/main.tsx": `import { hello } from "old"; document.title = hello();`}),
		lockID:   "lock-1",
		packages: []npm.Package{old}, declared: declared,
	}

	_, err := m.refresh(ctx)

	require.NoError(t, err)
	wrapper, ok, err := m.wrapper("old")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Contains(t, wrapper, `export { _0 as hello };`)
	loader, err := m.loader("/@udone/npm/")
	require.NoError(t, err)
	assert.Contains(t, loader, `"old@1.0.0/index.js":{}`)

	// Without the plugin the same record no longer holds.
	reopened := &mapping{appDir: m.appDir, lockID: m.lockID}
	require.NoError(t, reopened.load())
	assert.Empty(t, reopened.made.Imports)
}

// An edit that has a style sheet, plain or a CSS module, @import a package's
// sheet the record lacks makes the record again; one the record covers does
// not.
func TestMapping_SheetEdited(t *testing.T) {
	tests := map[string]struct {
		sheet string
		files map[string]string
	}{
		"a plain sheet": {sheet: "src/style.css", files: map[string]string{
			"index.html":    `<link rel="stylesheet" href="/src/style.css"><script type="module" src="/src/main.tsx"></script>`,
			"src/main.tsx":  `document.title = "app";`,
			"src/style.css": `p { color: red }`,
		}},
		"a CSS module": {sheet: "src/card.module.css", files: map[string]string{
			"index.html":          `<script type="module" src="/src/main.tsx"></script>`,
			"src/main.tsx":        `import card from "./card.module.css"; document.title = card.card;`,
			"src/card.module.css": `.card { color: red }`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
			defer cancel()
			greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
				"package.json": `{"name":"greet","version":"1.0.0"}`,
				"style.css":    `@font-face { font-family: Greet; src: url(./font.woff2) }`,
				"font.woff2":   "font",
			})
			m := &mapping{
				c: wasmtest.Helper(t), production: wasmtest.Helper(t).Production(), fetcher: npmtest.Client(t, ""), log: slog.New(slog.DiscardHandler),
				appDir: apptest.App(t, tt.files), lockID: "lock-1",
				packages: []npm.Package{greet}, declared: npm.Manifest{Dependencies: map[string]string{"greet": "^1.0.0"}},
			}
			_, err := m.refresh(ctx)
			require.NoError(t, err)
			app := os.DirFS(m.appDir)

			updated, err := m.sheetEdited(ctx, app, tt.sheet)
			require.NoError(t, err)
			assert.False(t, updated, "the sheet imports no package's sheet")

			apptest.Write(t, filepath.Join(m.appDir, filepath.FromSlash(tt.sheet)), `@import "greet/style.css"; .card { color: red }`)
			updated, err = m.sheetEdited(ctx, app, tt.sheet)
			require.NoError(t, err)
			assert.True(t, updated)
			assert.Equal(t, []string{"greet/style.css"}, m.made.Styles)
			assert.Contains(t, m.made.Integrity, "greet@1.0.0/font.woff2")

			updated, err = m.sheetEdited(ctx, app, tt.sheet)
			require.NoError(t, err)
			assert.False(t, updated, "the record has it now")
		})
	}
}

// testESMMapping is a mapping whose record has two CommonJS packages on
// disk: a, strict, and old, which is not.
func testESMMapping(tb testing.TB, local bool) *mapping {
	tb.Helper()
	sources := map[string]string{
		"a@1.0.0/index.js":   `"use strict"; exports.util = require("./util");`,
		"a@1.0.0/util.js":    `"use strict"; module.exports = 1;`,
		"old@1.0.0/index.js": `module.exports = require("a");`,
	}
	pkgDir := tb.TempDir()
	integrity := map[string]string{}
	for file, source := range sources {
		treePath, err := importmap.TreePath(file)
		require.NoError(tb, err)
		name := filepath.Join(pkgDir, filepath.FromSlash(treePath))
		require.NoError(tb, os.MkdirAll(filepath.Dir(name), 0o755))
		require.NoError(tb, os.WriteFile(name, []byte(source), 0o644))
		integrity[file] = testHash(source)
	}
	return &mapping{pkgDir: pkgDir, local: local, nonce: "n", made: importmap.Record{Map: importmap.Map{
		Imports:   map[string]string{"a": "a@1.0.0/index.js", "old": "old@1.0.0/index.js"},
		CommonJS:  []string{"a", "old"},
		Integrity: integrity,
		Requires: map[string]map[string]string{
			"a@1.0.0/index.js":   {"./util": "a@1.0.0/util.js"},
			"a@1.0.0/util.js":    {},
			"old@1.0.0/index.js": {"a": "a@1.0.0/index.js"},
		},
	}}}
}

func TestMapping_Module(t *testing.T) {
	m := testESMMapping(t, true)

	a, ok, err := m.wrapper("a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Contains(t, a, `import { r } from "/@udone/esm/n-0/a@1.0.0/index.js";`)
	old, ok, err := m.wrapper("old")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Contains(t, old, `await load("old@1.0.0/index.js")`, "a file that is not strict runs through the loader")
	loader, err := m.loader("/@udone/npm/")
	require.NoError(t, err)
	assert.Contains(t, loader, `"modules":{"a@1.0.0/index.js":"/@udone/esm/n-0/a@1.0.0/index.js","a@1.0.0/util.js":"/@udone/esm/n-0/a@1.0.0/util.js"}`,
		"what the loader runs gets the same a as the modules")

	tests := map[string]struct {
		rel        string
		wantCode   []string
		wantFile   string
		wantNoCode bool
	}{
		"a module": {rel: "esm/n-0/a@1.0.0/index.js", wantFile: "a@1.0.0/index.js", wantCode: []string{
			`function __udone_code(module, exports, require, process) {"use strict"; exports.util = require("./util");`,
			`import { r as __udone_import_0 } from "/@udone/esm/n-0/a@1.0.0/util.js";`,
		}},
		"a package file":     {rel: "esm/n-0/old@1.0.0/index.js", wantFile: "old@1.0.0/index.js", wantNoCode: true},
		"another run of dev": {rel: "esm/m-0/a@1.0.0/index.js", wantNoCode: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			code, file, err := m.module(tt.rel)

			require.NoError(t, err)
			assert.Equal(t, tt.wantFile, file)
			if tt.wantNoCode {
				assert.Empty(t, code)
			}
			for _, line := range tt.wantCode {
				assert.Contains(t, code, line)
			}
		})
	}
}

// With the packages on the CDN, which dev does not serve, everything runs
// through the loader.
func TestMapping_Module_NotLocal(t *testing.T) {
	m := testESMMapping(t, false)

	a, ok, err := m.wrapper("a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Contains(t, a, `await load("a@1.0.0/index.js")`)
	code, file, err := m.module("esm/n-0/a@1.0.0/index.js")
	require.NoError(t, err)
	assert.Empty(t, code)
	assert.Empty(t, file)
}

func TestMapping_Module_Tampered(t *testing.T) {
	m := testESMMapping(t, true)
	require.NoError(t, os.WriteFile(filepath.Join(m.pkgDir, "a", "util.js"), []byte(`"use strict"; module.exports = 2;`), 0o644))

	_, _, err := m.module("esm/n-0/a@1.0.0/util.js")

	assert.ErrorContains(t, err, "a@1.0.0/util.js in the cache does not match js.importmap.json")
}
