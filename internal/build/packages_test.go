package build

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJoinedFiles(t *testing.T) {
	tests := map[string]struct {
		made importmap.Map
		want map[string][]string
	}{
		"what only the entry reaches joins it": {
			made: importmap.Map{
				Imports:  map[string]string{"a": "a@1.0.0/index.js"},
				CommonJS: []string{"a"},
				Requires: map[string]map[string]string{
					"a@1.0.0/index.js": {"./x.js": "a@1.0.0/x.js", "./y.js": "a@1.0.0/y.js"},
					"a@1.0.0/x.js":     {"./y.js": "a@1.0.0/y.js"},
					"a@1.0.0/y.js":     {"./data.json": "a@1.0.0/data.json"},
				},
			},
			want: map[string][]string{"a@1.0.0/index.js": {"a@1.0.0/x.js", "a@1.0.0/y.js"}},
		},
		"what two entries reach keeps its own": {
			made: importmap.Map{
				Imports:  map[string]string{"a": "a@1.0.0/index.js", "a/b": "a@1.0.0/b.js"},
				CommonJS: []string{"a", "a/b"},
				Requires: map[string]map[string]string{
					"a@1.0.0/index.js":  {"./shared.js": "a@1.0.0/shared.js"},
					"a@1.0.0/b.js":      {"./shared.js": "a@1.0.0/shared.js"},
					"a@1.0.0/shared.js": {"./deep.js": "a@1.0.0/deep.js"},
					"a@1.0.0/deep.js":   {},
				},
			},
			want: map[string][]string{
				"a@1.0.0/index.js":  nil,
				"a@1.0.0/b.js":      nil,
				"a@1.0.0/shared.js": {"a@1.0.0/deep.js"},
			},
		},
		"a file another package requires keeps its own": {
			made: importmap.Map{
				Imports:  map[string]string{"@s/a": "@s/a@1.0.0/index.js"},
				CommonJS: []string{"@s/a"},
				Requires: map[string]map[string]string{
					"@s/a@1.0.0/index.js": {"b": "b@2.0.0/index.js", "./x.js": "@s/a@1.0.0/x.js"},
					"@s/a@1.0.0/x.js":     {},
					"b@2.0.0/index.js":    {"./y.js": "b@2.0.0/y.js"},
					"b@2.0.0/y.js":        {},
				},
			},
			want: map[string][]string{
				"@s/a@1.0.0/index.js": {"@s/a@1.0.0/x.js"},
				"b@2.0.0/index.js":    {"b@2.0.0/y.js"},
			},
		},
		"a file an ES module imports keeps its own": {
			made: importmap.Map{
				Imports:  map[string]string{"ee": "ee@1.0.0/index.mjs"},
				Relative: []string{"ee@1.0.0/index.js"},
				Requires: map[string]map[string]string{
					"ee@1.0.0/index.js": {"./impl.js": "ee@1.0.0/impl.js"},
					"ee@1.0.0/impl.js":  {},
				},
			},
			want: map[string][]string{"ee@1.0.0/index.js": {"ee@1.0.0/impl.js"}},
		},
		"a file nothing reaches keeps its own": {
			made: importmap.Map{
				Requires: map[string]map[string]string{"a@1.0.0/lone.js": {}},
			},
			want: map[string][]string{"a@1.0.0/lone.js": nil},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, joinedFiles(&tt.made))
		})
	}
}

func TestJoinESModules(t *testing.T) {
	tests := map[string]struct {
		codes   map[string]string
		imports map[string]string
		want    []string // the files joined to another's module
		entry   string   // what the module of a's entry holds
	}{
		"what only the entry imports joins it": {
			codes: map[string]string{
				"a@1.0.0/index.js": `import{x}from"./x.js";export const a=x;`,
				"a@1.0.0/x.js":     `export const x=1;`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js"},
			want:    []string{"a@1.0.0/x.js"},
			entry:   "export",
		},
		"an import of a file outside the module is relative to the module": {
			codes: map[string]string{
				"a@1.0.0/index.js":  `import{x}from"./lib/x.js";export const a=x;`,
				"a@1.0.0/lib/x.js":  `import d from"../data.json"with{type:"json"};export const x=d;`,
				"a@1.0.0/data.json": `{}`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js"},
			want:    []string{"a@1.0.0/lib/x.js"},
			entry:   `from"./data.json"with{type:"json"}`,
		},
		"a module in a cycle with another keeps its files apart": {
			codes: map[string]string{
				"a@1.0.0/index.js": `import{x}from"./x.js";export const a=x;`,
				"a@1.0.0/x.js":     `import{b}from"./b.js";export const x=b;`,
				"a@1.0.0/b.js":     `import{a}from"./index.js";export const b=1;export const c=()=>a;`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js", "a/b": "a@1.0.0/b.js"},
		},
		"a file that reads import.meta keeps its own": {
			codes: map[string]string{
				"a@1.0.0/index.js":  `import{w}from"./wasm.js";export const a=w;`,
				"a@1.0.0/wasm.js":   `export const w=new URL("./a.wasm",import.meta.url);`,
				"a@1.0.0/other.js":  `export const o=1;`,
				"a@1.0.0/entry2.js": `import{o}from"./other.js";export const e=o;`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js", "a/2": "a@1.0.0/entry2.js"},
			want:    []string{"a@1.0.0/other.js"},
		},
		"a file with an import of no known file keeps its own": {
			codes: map[string]string{
				"a@1.0.0/index.js":     `import{x}from"./lib/x.js";export const a=x;`,
				"a@1.0.0/lib/x.js":     `import"./missing.js";export const x=1;`,
				"a@1.0.0/lib/other.js": `export const y=1;`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js"},
		},
		"a package that imports files by a pattern keeps all its files apart": {
			codes: map[string]string{
				"a@1.0.0/index.js":         `import{f}from"./sub/f.js";export const a=f;`,
				"a@1.0.0/sub/f.js":         "export const f=l=>import(`./locale/${l}.js`);",
				"a@1.0.0/sub/locale/en.js": `export default"en";`,
				"b@1.0.0/index.js":         `import{x}from"./x.js";export const b=x;`,
				"b@1.0.0/x.js":             `export const x=1;`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js", "b": "b@1.0.0/index.js"},
			want:    []string{"b@1.0.0/x.js"},
			entry:   `from"./sub/f.js"`,
		},
		"a pattern of concatenated strings is one too": {
			codes: map[string]string{
				"a@1.0.0/index.js":     `import{f}from"./f.js";export const a=f;`,
				"a@1.0.0/f.js":         `export const f=l=>import("./locale/"+l+".js");`,
				"a@1.0.0/locale/en.js": `export default"en";`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js"},
			entry:   `from"./f.js"`,
		},
		"an index.js and index.mjs side by side": {
			codes: map[string]string{
				"a@1.0.0/index.js":  `import{x}from"./x.js";export const a=x;`,
				"a@1.0.0/index.mjs": `export const m=1;`,
				"a@1.0.0/x.js":      `export const x=1;`,
			},
			imports: map[string]string{"a": "a@1.0.0/index.js", "a/mjs": "a@1.0.0/index.mjs"},
			want:    []string{"a@1.0.0/x.js"},
			entry:   "export",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			codes := map[string][]byte{}
			made := &importmap.Map{Imports: tt.imports, Integrity: map[string]string{}}
			for file, code := range tt.codes {
				codes[file] = []byte(code)
				made.Integrity[file] = ""
			}

			removed, err := joinESModules(t.Context(), codes, map[string][]string{}, made, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.want, removed)
			for _, f := range removed {
				assert.NotContains(t, codes, f)
			}
			assert.Contains(t, string(codes["a@1.0.0/index.js"]), tt.entry)
		})
	}
}

// A barrel's wrapper holds the files only it reaches, so the page loads one
// module for the names it imports. The entry it replaces is not loaded.
func TestJoinESModules_Barrel(t *testing.T) {
	codes := map[string]string{
		"icons@1.0.0/a.js":      `import{make}from"./make.js";export default make("a");`,
		"icons@1.0.0/b.js":      `import{make}from"./make.js";export default make("b");`,
		"icons@1.0.0/make.js":   `import{shared}from"./shared.js";export const make=n=>n+shared;`,
		"icons@1.0.0/shared.js": `export const shared=1;`,
		"icons@1.0.0/other.js":  `import{shared}from"./shared.js";export const other=shared;`,
	}
	tests := map[string]struct {
		module  string
		imports map[string]string
		want    []string // the files joined to the wrapper
		holds   []string // what the wrapper holds
		names   map[string]string
	}{
		"the files only it reaches": {
			module:  `export{default as A}from"udone:icons/a.js";`,
			imports: map[string]string{"icons": "icons@1.0.0/index.js", "udone:icons/a.js": "icons@1.0.0/a.js"},
			want:    []string{"icons@1.0.0/a.js", "icons@1.0.0/make.js", "icons@1.0.0/shared.js"},
			holds:   []string{`"a"`},
			names:   map[string]string{"icons": "icons@1.0.0/index.js"},
		},
		"a file another module reaches by a specifier": {
			module: `export{default as A}from"udone:icons/a.js";`,
			imports: map[string]string{
				"icons": "icons@1.0.0/index.js", "udone:icons/a.js": "icons@1.0.0/a.js", "icons/other": "icons@1.0.0/other.js",
			},
			want:  []string{"icons@1.0.0/a.js", "icons@1.0.0/make.js"},
			holds: []string{`"a"`, `from"udone:icons/shared.js"`},
			names: map[string]string{
				"icons": "icons@1.0.0/index.js", "icons/other": "icons@1.0.0/other.js", "udone:icons/shared.js": "icons@1.0.0/shared.js",
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string][]byte{}
			made := &importmap.Map{
				Imports:   maps.Clone(tt.imports),
				Integrity: map[string]string{},
				Barrels:   map[string]importmap.Barrel{"icons": {Names: []string{"A"}, Module: tt.module}},
			}
			for file, code := range codes {
				files[file] = []byte(code)
				made.Integrity[file] = ""
			}

			removed, err := joinESModules(t.Context(), files, map[string][]string{}, made, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.want, removed)
			for _, want := range tt.holds {
				assert.Contains(t, made.Barrels["icons"].Module, want)
			}
			assert.NotContains(t, made.Barrels["icons"].Module, `"b"`, "the app does not import B")
			assert.Equal(t, tt.names, made.Imports)
		})
	}
}

// The wrapper of a package that declares its side effects is joined once,
// shaken, after the map names its joined files no more: it still finds them.
func TestJoinESModules_ShakenBarrel(t *testing.T) {
	codes := map[string]string{
		"icons@1.0.0/a.js":    `import{make}from"./make.js";export default make("a");`,
		"icons@1.0.0/b.js":    `import{make}from"./make.js";export default make("b");`,
		"icons@1.0.0/make.js": `export const make=n=>n+"-mark";`,
	}
	files := map[string][]byte{}
	made := &importmap.Map{
		Imports:   map[string]string{"icons": "icons@1.0.0/index.js", "udone:icons/a.js": "icons@1.0.0/a.js"},
		Integrity: map[string]string{},
		Barrels:   map[string]importmap.Barrel{"icons": {Names: []string{"A"}, Module: `export{default as A}from"udone:icons/a.js";`}},
	}
	for file, code := range codes {
		files[file] = []byte(code)
		made.Integrity[file] = ""
	}
	sh := &shaker{effects: sideEffects{"icons@1.0.0": {all: true}}}
	held := map[string][]string{}
	removed, err := joinESModules(t.Context(), files, held, made, sh)
	require.NoError(t, err)

	_, err = sh.run([][]byte{[]byte(`import{A}from"icons";console.log(A);`)})

	require.NoError(t, err)
	assert.Equal(t, []string{"icons@1.0.0/a.js", "icons@1.0.0/make.js"}, removed)
	assert.Equal(t, []string{importmap.BarrelPath("icons"), "icons@1.0.0/a.js", "icons@1.0.0/make.js"}, held[importmap.BarrelPath("icons")],
		"the wrapper holds the code of the files joined to it")
	assert.Contains(t, made.Barrels["icons"].Module, `"a"`)
	assert.Contains(t, made.Barrels["icons"].Module, `-mark`)
	assert.NotContains(t, made.Barrels["icons"].Module, "udone:", "it imports no file by a specifier")
}

// hostPackages minifies the files at once, and fails as it would one at a
// time: with the error of the first file, in the files' order, that has one.
func TestHostPackages_FirstError(t *testing.T) {
	tree := t.TempDir()
	made := &importmap.Map{Imports: map[string]string{}, Integrity: map[string]string{}}
	for _, name := range []string{"a", "b", "c", "d"} {
		code := []byte("export const " + name + " = 1;")
		require.NoError(t, os.MkdirAll(filepath.Join(tree, name), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(tree, name, "index.js"), code, 0o644))
		made.Imports[name] = name + "@1.0.0/index.js"
		made.Integrity[name+"@1.0.0/index.js"] = importmap.Integrity(code)
	}
	made.Integrity["b@1.0.0/index.js"] = "sha384-other"
	made.Integrity["d@1.0.0/index.js"] = "sha384-other"

	_, err := hostPackages(t.Context(), tree, &minifier{}, made, nil)

	assert.EqualError(t, err, "b@1.0.0/index.js in the cache does not match js.importmap.json; delete "+tree+" and build again")
}

// A module that no shaken module imports any more is no file of the
// output: the record neither preloads, maps, redirects nor hashes it.
func TestHostedPackages_Shake_Dropped(t *testing.T) {
	codes := map[string]string{
		"a.js":      `import{x}from"./shared.js";export const a="a-mark";export const a2=()=>x;`,
		"b.js":      `import{x}from"./shared.js";export const b=()=>x,b2="b2-mark";`,
		"shared.js": `export const x="x-mark";`,
	}
	tree := t.TempDir()
	made := &importmap.Map{
		Imports:   map[string]string{"p/a": "p@1.0.0/a.js", "p/b": "p@1.0.0/b.js"},
		Integrity: map[string]string{},
		Redirects: map[string]string{"p@1.0.0/shared": "p@1.0.0/shared.js"},
		Preload:   []string{"p@1.0.0/a.js", "p@1.0.0/b.js", "p@1.0.0/shared.js"},
	}
	require.NoError(t, os.MkdirAll(filepath.Join(tree, "p"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tree, "p", "package.json"), []byte(`{"name":"p","sideEffects":false}`), 0o644))
	for name, code := range codes {
		require.NoError(t, os.WriteFile(filepath.Join(tree, "p", name), []byte(code), 0o644))
		made.Integrity["p@1.0.0/"+name] = importmap.Integrity([]byte(code))
	}
	hosted, err := hostPackages(t.Context(), tree, &minifier{}, made, nil)
	require.NoError(t, err)

	err = hosted.shake([][]byte{[]byte(`import{a}from"p/a";import{b2}from"p/b";console.log(a,b2);`)})

	require.NoError(t, err)
	assert.NotContains(t, hosted.codes, "p/1.0.0/shared.js")
	assert.NotContains(t, hosted.made.Integrity, "p/1.0.0/shared.js")
	assert.Equal(t, []string{"p/1.0.0/a.js", "p/1.0.0/b.js"}, hosted.made.Preload)
	assert.Empty(t, hosted.made.Redirects)
	assert.Equal(t, map[string]string{"p/a": "p/1.0.0/a.js", "p/b": "p/1.0.0/b.js"}, hosted.made.Imports)
}

// The file of licenses holds the legal comments of the package files whose
// code the output holds once shaken: not those of a module dropped, nor of a
// file joined to a module that shaking left out of it.
func TestHostedPackages_Shake_Licenses(t *testing.T) {
	codes := map[string]string{
		"a.js":      `/*! a */ import{x}from"./shared.js";import{j}from"./joined.js";import{g}from"./gone.js";export const a="a-mark"+j;export const a2=()=>x;export const a3=()=>g;`,
		"joined.js": `/*! joined */ export const j="j-mark";`,
		"gone.js":   `/*! gone */ export const g="g-mark";`,
		"b.js":      `/*! b */ import{x}from"./shared.js";export const b=()=>x,b2="b2-mark";`,
		"shared.js": `/*! shared */ export const x="x-mark";`,
	}
	tree := t.TempDir()
	made := &importmap.Map{
		Imports:   map[string]string{"p/a": "p@1.0.0/a.js", "p/b": "p@1.0.0/b.js"},
		Integrity: map[string]string{},
	}
	require.NoError(t, os.MkdirAll(filepath.Join(tree, "p"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tree, "p", "package.json"), []byte(`{"name":"p","sideEffects":false}`), 0o644))
	for name, code := range codes {
		require.NoError(t, os.WriteFile(filepath.Join(tree, "p", name), []byte(code), 0o644))
		made.Integrity["p@1.0.0/"+name] = importmap.Integrity([]byte(code))
	}
	hosted, err := hostPackages(t.Context(), tree, &minifier{}, made, nil)
	require.NoError(t, err)

	err = hosted.shake([][]byte{[]byte(`import{a}from"p/a";import{b2}from"p/b";console.log(a,b2);`)})

	require.NoError(t, err)
	require.NotContains(t, hosted.codes, "p/1.0.0/shared.js", "shared.js is dropped")
	require.NotContains(t, string(hosted.codes["p/1.0.0/a.js"]), "g-mark", "gone.js is shaken out of a.js")
	require.Contains(t, string(hosted.codes["p/1.0.0/a.js"]), "j-mark", "joined.js stays in a.js")
	assert.Equal(t, "p@1.0.0:\n\n/*! a */\n\n/*! b */\n\n/*! joined */\n", string(hosted.licenses))
}

// The files whose legal comments the output gathers are those of each
// module written, as held says, or the module itself, and those of each
// wrapper.
func TestHostedPackages_LegalOfOutput(t *testing.T) {
	h := &hostedPackages{
		codes: map[string][]byte{"p@1.0.0/a.js": nil, "p@1.0.0/own.js": nil},
		made:  &importmap.Map{Barrels: map[string]importmap.Barrel{"icons": {}}},
		held: map[string][]string{
			"p@1.0.0/a.js":                {"p@1.0.0/a.js", "p@1.0.0/joined.js"},
			importmap.BarrelPath("icons"): {"icons@1.0.0/a.js"},
		},
		legal: map[string][]string{
			"p@1.0.0/a.js":      {"/*! a */"},
			"p@1.0.0/joined.js": {"/*! joined */"},
			"p@1.0.0/own.js":    {"/*! own */"},
			"p@1.0.0/gone.js":   {"/*! gone */"},
			"icons@1.0.0/a.js":  {"/*! icons */"},
		},
	}

	got := h.legalOfOutput()

	assert.Equal(t, map[string][]string{
		"icons@1.0.0": {"/*! icons */"},
		"p@1.0.0":     {"/*! a */", "/*! joined */", "/*! own */"},
	}, got)
}

func TestPackageDir(t *testing.T) {
	tests := map[string]struct {
		file string
		want string
	}{
		"plain":  {file: "react@19.0.0/cjs/react.js", want: "react@19.0.0"},
		"scoped": {file: "@s/a@1.0.0/index.js", want: "@s/a@1.0.0"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, packageDir(tt.file))
		})
	}
}

func TestLegalComments(t *testing.T) {
	tests := map[string]struct {
		text string
		want []string
	}{
		"none":            {text: "", want: nil},
		"a block":         {text: "/*! a */\n", want: []string{"/*! a */"}},
		"a line":          {text: "//! a\n", want: []string{"//! a"}},
		"lines in blocks": {text: "/**\n * @license a\n * // b\n */\n//! c\n/*! d */\n", want: []string{"/**\n * @license a\n * // b\n */", "//! c", "/*! d */"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, legalComments([]byte(tt.text)))
		})
	}
}

func TestLicenses(t *testing.T) {
	tests := map[string]struct {
		legal map[string][]string
		want  string
	}{
		"none": {legal: map[string][]string{"a@1.0.0": nil}, want: ""},
		"by package, in order, each once": {
			legal: map[string][]string{
				"b@2.0.0":    {"/*! b */"},
				"a@1.0.0":    {"/*! a2 */", "/*! a1 */", "/*! a2 */"},
				"@s/c@3.0.0": {"//! c"},
				"d@1.0.0":    nil,
			},
			want: "@s/c@3.0.0:\n\n//! c\n\na@1.0.0:\n\n/*! a2 */\n\n/*! a1 */\n\nb@2.0.0:\n\n/*! b */\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, string(licenses(tt.legal)))
		})
	}
}

func TestHostedPath(t *testing.T) {
	tests := map[string]struct {
		file, want string
	}{
		"a package":             {file: "react@19.3.1/cjs/react.production.js", want: "react/19.3.1/cjs/react.production.js"},
		"a scoped package":      {file: "@radix-ui/react-dialog@1.1.0/dist/index.mjs", want: "radix-ui/react-dialog/1.1.0/dist/index.mjs"},
		"an @ in a file's name": {file: "icons@2.0.0/logo@2x.png", want: "icons/2.0.0/logo@2x.png"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, hostedPath(tt.file))
		})
	}
}

// Two package files that one path would hold are an error, not one lost.
func TestHostFiles_Clash(t *testing.T) {
	codes := map[string][]byte{"@a/1.0.0@2.0.0/x.js": nil, "a@1.0.0/2.0.0/x.js": nil}

	err := hostFiles(&importmap.Map{}, codes)

	assert.ErrorContains(t, err, "would both be written as a/1.0.0/2.0.0/x.js")
}

// A build that returns early cancels the hosting of its packages, which
// stops before the work that is left.
func TestHostPackages_Canceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	made := &importmap.Map{
		Imports:   map[string]string{"a": "a@1.0.0/index.js"},
		Integrity: map[string]string{"a@1.0.0/index.js": "sha384-x"},
	}

	_, err := hostPackages(ctx, t.TempDir(), &minifier{}, made, nil)

	assert.ErrorIs(t, err, context.Canceled)
}

func TestJoinESModules_Canceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	codes := map[string][]byte{
		"a@1.0.0/index.js": []byte(`import{x}from"./x.js";export const a=x;`),
		"a@1.0.0/x.js":     []byte(`export const x=1;`),
	}
	made := &importmap.Map{
		Imports:   map[string]string{"a": "a@1.0.0/index.js"},
		Integrity: map[string]string{"a@1.0.0/index.js": "", "a@1.0.0/x.js": ""},
	}

	_, err := joinESModules(ctx, codes, map[string][]string{}, made, nil)

	assert.ErrorIs(t, err, context.Canceled)
}
