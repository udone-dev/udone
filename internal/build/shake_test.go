package build

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImportsOf(t *testing.T) {
	tests := map[string]struct {
		code  string
		whole bool
		names map[string][]string // the members read of each name, or nil for its value
	}{
		"named imports": {
			code:  `import{a,b as c}from"m";console.log(a,c);`,
			names: map[string][]string{"a": nil, "b": nil},
		},
		"the members of a namespace that is a name": {
			code:  `import{z as o}from"m";export const s=o.string(),n=o?.number;`,
			names: map[string][]string{"z": {"number", "string"}},
		},
		"a name as a value and as members": {
			code:  `import{z as o}from"m";export const s=o.string(),t=o;`,
			names: map[string][]string{"z": nil},
		},
		"a local of the same name hides it": {
			code:  `import{z as o}from"m";function f(o){return o}export const s=o.string(),g=f;`,
			names: map[string][]string{"z": {"string"}},
		},
		"its name in a string or a regular expression": {
			code:  `import{z as p}from"m";export const s=p.string(),r=/\p{L}/u,q="p";`,
			names: map[string][]string{"z": {"string"}},
		},
		"the members of import * as": {
			code:  `import*as n from"m";export const a=n.a,b=n.b.c;`,
			names: map[string][]string{"a": nil, "b": {"c"}},
		},
		"import * as used as a value": {
			code:  `import*as n from"m";export const a=n.a,all=n;`,
			whole: true,
			names: map[string][]string{"a": nil},
		},
		"import * as, by a computed name": {
			code:  `import*as n from"m";export const a=k=>n[k];`,
			whole: true,
		},
		"an import()": {
			code:  `export const a=()=>import("m");`,
			whole: true,
		},
		"export * from": {
			code:  `export*from"m";`,
			whole: true,
		},
		"export * as": {
			code:  `export*as n from"m";`,
			whole: true,
		},
		"a re-export of a name": {
			code:  `export{a as b}from"m";`,
			names: map[string][]string{"a": nil},
		},
		"an import for its side effects alone": {
			code: `import"m";`,
		},
		"an unused import, which the module still needs to link": {
			code:  `import{a}from"m";export const b=1;`,
			names: map[string][]string{"a": {}},
		},
		"code that never runs": {
			code:  `import*as n from"m";function unused(){return n.b}export const c=n.a;`,
			names: map[string][]string{"a": nil},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			taken := importsOf([]byte(tt.code), func(specifier string) (string, bool) {
				return "m@1.0.0/index.js", specifier == "m"
			})

			require.Contains(t, taken, "m@1.0.0/index.js")
			u := taken["m@1.0.0/index.js"]
			assert.Equal(t, tt.whole, u.whole)
			got := map[string][]string{}
			for name, members := range u.names {
				got[name] = nil
				if members != nil {
					got[name] = append([]string{}, slices.Sorted(maps.Keys(members))...)
				}
			}
			if tt.names == nil {
				tt.names = map[string][]string{}
			}
			assert.Equal(t, tt.names, got)
		})
	}
}

func TestImportClauses(t *testing.T) {
	tests := map[string]struct {
		code string
		want []string
	}{
		"one a line": {
			code: "import { a } from \"x\";\nimport * as b from \"y\";\nconsole.log(a, b);\n",
			want: []string{"{ a }|\"x\"", "* as b|\"y\""},
		},
		"a clause across lines": {
			code: "import {\n  a,\n  b\n} from \"x\";\nlet c = 1;\n",
			want: []string{"{\n  a,\n  b\n}|\"x\""},
		},
		"no import statement": {
			code: "let a = 1; import(\"x\");\nimport(\"y\").then(f);\nconst s = \"import a from 'z'\";\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, m := range importClauses(tt.code) {
				got = append(got, tt.code[m[2]:m[3]]+"|"+tt.code[m[4]:m[5]])
			}

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReadSideEffects(t *testing.T) {
	tree := t.TempDir()
	apptest.Write(t, filepath.Join(tree, "none", "package.json"), `{"name":"none"}`)
	apptest.Write(t, filepath.Join(tree, "all", "package.json"), `{"sideEffects":false}`)
	apptest.Write(t, filepath.Join(tree, "some", "package.json"), `{"sideEffects":["./polyfill.js","*.css","./dist/**/setup-*.js","./src/{a,b}.js"]}`)
	apptest.Write(t, filepath.Join(tree, "every", "package.json"), `{"sideEffects":true}`)
	apptest.Write(t, filepath.Join(tree, "empty", "package.json"), `{"sideEffects":[]}`)
	apptest.Write(t, filepath.Join(tree, "@scope", "pkg", "package.json"), `{"sideEffects":["./setup.js"]}`)
	files := []string{"none@1.0.0/a.js", "all@1.0.0/a.js", "some@1.0.0/a.js", "every@1.0.0/a.js", "missing@1.0.0/a.js", "empty@1.0.0/a.js", "@scope/pkg@1.0.0/a.js"}

	effects, err := readSideEffects(tree, files)

	require.NoError(t, err)
	tests := map[string]struct {
		declared, free bool
	}{
		"none@1.0.0/a.js":                      {},
		"every@1.0.0/a.js":                     {},
		"missing@1.0.0/a.js":                   {},
		"all@1.0.0/a.js":                       {declared: true, free: true},
		"some@1.0.0/a.js":                      {declared: true, free: true},
		"some@1.0.0/polyfill.js":               {declared: true},
		"some@1.0.0/lib/polyfill.js":           {declared: true, free: true},
		"some@1.0.0/lib/style.css":             {declared: true},
		"some@1.0.0/dist/setup-a.js":           {declared: true},
		"some@1.0.0/dist/esm/deep/setup-b.js":  {declared: true},
		"some@1.0.0/dist/esm/deep/teardown.js": {declared: true, free: true},
		// esbuild reads braces as themselves, not as a list.
		"some@1.0.0/src/a.js":     {declared: true, free: true},
		"some@1.0.0/src/{a,b}.js": {declared: true},
	}
	for file, tt := range tests {
		t.Run(file, func(t *testing.T) {
			assert.Equal(t, tt.declared, effects.declared(file), "declared")
			assert.Equal(t, tt.free, effects.free(file), "free")
		})
	}
}

// A shaken module exports only what its importers take, and holds only the
// code that needs: for a namespace whose members they read, only those
// members.
func TestJoinESModules_Shaken(t *testing.T) {
	codes := map[string]string{
		"z@1.0.0/index.js":    `import*as z from"./classic.js";export*from"./classic.js";export{z};export const own="own-mark";`,
		"z@1.0.0/classic.js":  `export*from"./schemas.js";export*as locales from"./locales.js";`,
		"z@1.0.0/setup.js":    `globalThis.setup="setup-mark";`,
		"z@1.0.0/schemas.js":  `import"./setup.js";import{check}from"./core.js";export const string=/* @__PURE__ */check("string-mark");export const number=/* @__PURE__ */check("number-mark");`,
		"z@1.0.0/core.js":     `export function check(s){return()=>s}export function unused(){return"unused-mark"}`,
		"z@1.0.0/locales.js":  `globalThis.locale="locale-mark";export const en=1;`,
		"user@1.0.0/index.js": `import{z}from"z";export const s=z.string();`,
	}
	tests := map[string]struct {
		app     string
		effects sideEffects
		holds   []string
		lacks   []string
	}{
		"a namespace's members": {
			app:     `import{s}from"user";console.log(s);`,
			effects: sideEffects{"z@1.0.0": {all: true}},
			holds:   []string{"string-mark", "export{"},
			lacks:   []string{"number-mark", "unused-mark", "locale-mark", "own-mark", "setup-mark"},
		},
		"and a name of the app's": {
			app:     `import{own}from"z";import{s}from"user";console.log(own,s);`,
			effects: sideEffects{"z@1.0.0": {all: true}},
			holds:   []string{"string-mark", "own-mark"},
			lacks:   []string{"number-mark", "locale-mark"},
		},
		"the namespace as a value": {
			app:     `import{z}from"z";import{s}from"user";console.log(z,s);`,
			effects: sideEffects{"z@1.0.0": {all: true}},
			holds:   []string{"string-mark", "number-mark", "locale-mark"},
		},
		"a package that declares nothing": {
			app:   `import{s}from"user";console.log(s);`,
			holds: []string{"string-mark", "number-mark", "locale-mark", "own-mark"},
		},
		"a file the package says has side effects": {
			app:     `import{s}from"user";console.log(s);`,
			effects: sideEffects{"z@1.0.0": {patterns: []*regexp.Regexp{globRegexp("z/setup.js")}}},
			holds:   []string{"string-mark", "setup-mark"},
			lacks:   []string{"number-mark", "locale-mark"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string][]byte{}
			made := &importmap.Map{
				Imports:   map[string]string{"z": "z@1.0.0/index.js", "user": "user@1.0.0/index.js"},
				Integrity: map[string]string{},
			}
			for file, code := range codes {
				files[file] = []byte(code)
				made.Integrity[file] = ""
			}
			if tt.effects == nil {
				tt.effects = sideEffects{}
			}

			sh := &shaker{effects: tt.effects}
			_, err := joinESModules(t.Context(), files, made, sh)
			require.NoError(t, err)
			_, err = sh.run([][]byte{[]byte(tt.app)})

			require.NoError(t, err)
			module := string(files["z@1.0.0/index.js"])
			for _, want := range tt.holds {
				assert.Contains(t, module, want)
			}
			for _, unwanted := range tt.lacks {
				assert.NotContains(t, module, unwanted)
			}
		})
	}
}

// A file that several entries import keeps a module of its own, and that
// module keeps only what the entries take from it once they are shaken
// themselves: not one that only code left out of an entry used.
func TestJoinESModules_ShakenShared(t *testing.T) {
	codes := map[string]string{
		"p@1.0.0/a.js":      `import{x,unusedByA}from"./shared.js";export const a=x;export const a2=()=>unusedByA;`,
		"p@1.0.0/b.js":      `import{y}from"./shared.js";export const b=y;`,
		"p@1.0.0/shared.js": `export const x="x-mark",y="y-mark",unusedByA="a2-mark",z="z-mark";`,
	}
	files := map[string][]byte{}
	made := &importmap.Map{
		Imports:   map[string]string{"p/a": "p@1.0.0/a.js", "p/b": "p@1.0.0/b.js"},
		Integrity: map[string]string{},
	}
	for file, code := range codes {
		files[file] = []byte(code)
		made.Integrity[file] = ""
	}
	app := `import{a}from"p/a";import{b}from"p/b";console.log(a,b);`

	sh := &shaker{effects: sideEffects{"p@1.0.0": {all: true}}}
	_, err := joinESModules(t.Context(), files, made, sh)
	require.NoError(t, err)
	_, err = sh.run([][]byte{[]byte(app)})

	require.NoError(t, err)
	assert.NotContains(t, string(files["p@1.0.0/a.js"]), "a2", "the app does not import a2")
	shared := string(files["p@1.0.0/shared.js"])
	assert.Contains(t, shared, "x-mark")
	assert.Contains(t, shared, "y-mark")
	assert.NotContains(t, shared, "z-mark", "no entry imports z")
	assert.NotContains(t, shared, "a2-mark", "only a2, which a leaves out, used it")
	assert.NotContains(t, string(files["p@1.0.0/a.js"]), "unusedByA", "shared.js exports it no more, so importing it would not link")
}

func TestDropUnusedImports(t *testing.T) {
	tests := map[string]struct {
		code string
		want string
	}{
		"some of the names": {
			code: `import{a as x,b as y,c}from"m";use(y);`,
			want: `import{b as y}from"m";use(y);`,
		},
		"every name, which leaves the module loaded, in its place": {
			code: `import{a}from"m";import"n";import{b}from"o";use(b);`,
			want: `import"m";import"n";import{b}from"o";use(b);`,
		},
		"a default": {
			code: `import d,{a}from"m";use(a);`,
			want: `import{a as a}from"m";use(a);`,
		},
		"a default that is used": {
			code: `import d,{a}from"m";use(d);`,
			want: `import{default as d}from"m";use(d);`,
		},
		"none unused": {
			code: `import d,{a}from"m";use(a,d);`,
			want: `import d,{a}from"m";use(a,d);`,
		},
		"a name only exported": {
			code: `import{a as x,b}from"m";export{x as a};`,
			want: `import{a as x}from"m";export{x as a};`,
		},
		"a name only in a template": {
			code: "import{a as $x,b}from\"m\";f(`${$x}`);",
			want: "import{a as $x}from\"m\";f(`${$x}`);",
		},
		"a name beyond ASCII": {
			code: `import{a as é,b}from"m";use(é);`,
			want: `import{a as é}from"m";use(é);`,
		},
		"a whole module, and a name that is also a property's": {
			code: `import*as n from"m";import{a}from"o";use(n.a.b);`,
			want: `import*as n from"m";import{a}from"o";use(n.a.b);`,
		},
		"an import() and what a string holds stay": {
			code: "import{a}from\"m\";import(\"n\");s=`\nimport{b}from\"o\";`;",
			want: "import\"m\";import(\"n\");s=`\nimport{b}from\"o\";`;",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, string(dropUnusedImports([]byte(tt.code))))
		})
	}
}

// A file that several entries import is dropped once the shaken entries no
// longer import it, with nothing left to load it, and so is a file only
// such files imported, unless the import map names it, as the page may then
// import it by that name, whole. A file that nothing imported to begin with,
// as a worker, stays.
func TestJoinESModules_ShakenDropped(t *testing.T) {
	codes := map[string]string{
		"p@1.0.0/a.js":      `export{a,a2}from"./a-impl.js";`,
		"p@1.0.0/a-impl.js": `import{x}from"./shared.js";import{d}from"./deep.js";export const a="a-mark";export const a2=()=>[x,d];`,
		"p@1.0.0/b.js":      `import{x}from"./shared.js";export const b=()=>x;export const w=new URL("./worker.js",import.meta.url);`,
		"p@1.0.0/shared.js": `import{d}from"./deep.js";export const x=()=>d;`,
		"p@1.0.0/deep.js":   `export const d="d-mark";`,
		"p@1.0.0/worker.js": `export const work=()=>import.meta.url;`,
	}
	tests := map[string]struct {
		imports map[string]string
		dropped []string
	}{
		"imported by its package only": {
			imports: map[string]string{"p/a": "p@1.0.0/a.js", "p/b": "p@1.0.0/b.js"},
			dropped: []string{"p@1.0.0/deep.js", "p@1.0.0/shared.js"},
		},
		"named by the import map": {
			imports: map[string]string{"p/a": "p@1.0.0/a.js", "p/b": "p@1.0.0/b.js", "p/shared": "p@1.0.0/shared.js"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string][]byte{}
			made := &importmap.Map{Imports: tt.imports, Integrity: map[string]string{}}
			for file, code := range codes {
				files[file] = []byte(code)
				made.Integrity[file] = ""
			}
			app := `import{a}from"p/a";import{w}from"p/b";console.log(a,w);`
			sh := &shaker{effects: sideEffects{"p@1.0.0": {all: true}}}
			_, err := joinESModules(t.Context(), files, made, sh)
			require.NoError(t, err)

			dropped, err := sh.run([][]byte{[]byte(app)})

			require.NoError(t, err)
			assert.Equal(t, tt.dropped, dropped)
			assert.Contains(t, string(files["p@1.0.0/a.js"]), "a-mark")
			assert.NotContains(t, string(files["p@1.0.0/a.js"]), "shared", "the app reads no a2")
			for _, file := range []string{"p@1.0.0/a.js", "p@1.0.0/b.js", "p@1.0.0/shared.js", "p@1.0.0/deep.js", "p@1.0.0/worker.js"} {
				_, kept := files[file]
				assert.Equal(t, !slices.Contains(tt.dropped, file), kept, file)
			}
		})
	}
}

// A module that joins files imports another module to shake if one of
// them does: only then must it be joined before it is shaken, to read what
// it takes of that one.
func TestShaker_ImportsShaken(t *testing.T) {
	published := map[string][]byte{
		"p@1.0.0/index.js": []byte(`export*from"./a.js";`),
		"p@1.0.0/a.js":     []byte(`export const a=1;`),
		"p@1.0.0/b.js":     []byte(`import"q";export const b=1;`),
		"q@1.0.0/index.js": []byte(`export const q=1;`),
		"p@1.0.0/other.js": []byte(`export const o=1;`),
	}
	tests := map[string]struct {
		joined  []string
		imports map[string][]esImport
		files   map[string]string
		want    bool
	}{
		"files of its own only": {
			joined:  []string{"p@1.0.0/a.js"},
			imports: map[string][]esImport{"p@1.0.0/index.js": {{target: "p@1.0.0/a.js"}}},
		},
		"a relative import of another": {
			joined:  []string{"p@1.0.0/a.js"},
			imports: map[string][]esImport{"p@1.0.0/a.js": {{target: "p@1.0.0/other.js"}}},
			want:    true,
		},
		"a specifier of another": {
			joined: []string{"p@1.0.0/b.js"},
			want:   true,
		},
		"a wrapper's file outside it": {
			joined: []string{"p@1.0.0/a.js"},
			files:  map[string]string{"p/a": "p@1.0.0/a.js", "p/other": "p@1.0.0/other.js"},
			want:   true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := &shaker{
				published:  published,
				modules:    map[string]*shakeable{"p@1.0.0/index.js": {}, "p@1.0.0/other.js": {}, "q@1.0.0/index.js": {}},
				specifiers: map[string][]string{"q@1.0.0/index.js": {"q"}},
			}
			m := &shakeable{code: published["p@1.0.0/index.js"], joined: tt.joined, files: tt.files}

			got := s.importsShaken("p@1.0.0/index.js", m, tt.imports)

			assert.Equal(t, tt.want, got)
		})
	}
}

// A module that the module of a CommonJS file imports, or that the app
// imports by import(), keeps everything: either takes its namespace whole.
func TestJoinESModules_ShakenWhole(t *testing.T) {
	tests := map[string]struct {
		codes map[string]string
		app   string
	}{
		"imported by a CommonJS module": {
			codes: map[string]string{
				"cjs@1.0.0/index.js": `import*as e from"../../p/1.0.0/index.js";export const r=()=>e;`, // as commonJSModule writes it, between hostedPaths
			},
			app: `import{r}from"cjs";console.log(r);`,
		},
		"imported by import()": {
			app: `import("p").then(console.log);`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string][]byte{"p@1.0.0/index.js": []byte(`export const a="a-mark",b="b-mark";`)}
			made := &importmap.Map{
				Imports:   map[string]string{"p": "p@1.0.0/index.js", "cjs": "cjs@1.0.0/index.js"},
				Integrity: map[string]string{"p@1.0.0/index.js": ""},
			}
			for file, code := range tt.codes {
				files[file] = []byte(code)
			}

			shake := &shaker{effects: sideEffects{"p@1.0.0": {all: true}}}
			_, err := joinESModules(t.Context(), files, made, shake)
			require.NoError(t, err)
			_, err = shake.run([][]byte{[]byte(tt.app)})

			require.NoError(t, err)
			assert.Contains(t, string(files["p@1.0.0/index.js"]), "a-mark")
			assert.Contains(t, string(files["p@1.0.0/index.js"]), "b-mark")
			assert.Equal(t, shakeDecision{Everything: keptWhole}, shake.decided["p@1.0.0/index.js"])
		})
	}
}

// build writes a package that declares its side effects with only what the
// app takes, though it minified each file first: the marks of calls free of
// side effects survive that.
func TestBuild_TreeShaking(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	files := []string{"z@1.0.0/index.js", "z@1.0.0/schemas.js"}
	made := &importmap.Record{
		Lock: importmap.LockID([]byte(testLock)),
		Production: importmap.Map{
			Imports:   map[string]string{"z": "z@1.0.0/index.js"},
			Integrity: map[string]string{"z@1.0.0/index.js": "", "z@1.0.0/schemas.js": ""},
			Preload:   files,
		},
	}
	app := apptest.App(t, map[string]string{
		"index.html":   testPage,
		"src/main.tsx": `import { z } from "z"; console.log(z.string());`,
	})
	_, err := importmap.Write(filepath.Join(app, "js.importmap.json"), made)
	require.NoError(t, err)
	tree := packageTree(t, app, map[string]string{
		"z@1.0.0/index.js": `import * as z from "./schemas.js"; export { z };`,
		"z@1.0.0/schemas.js": `function make(name) { return () => name; }
export const string = /* @__PURE__ */ make("string-mark");
export const number = /* @__PURE__ */ make("number-mark");`,
	})
	apptest.Write(t, filepath.Join(tree, "z", "package.json"), `{"name":"z","sideEffects":false}`)
	out := filepath.Join(app, "dist")

	_, err = Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: tree, LockID: made.Lock, Plugins: made.Plugins, Base: "/"})

	require.NoError(t, err)
	found, err := filepath.Glob(filepath.Join(out, udone, "npm", "????????", "z", "1.0.0", "index.js"))
	require.NoError(t, err)
	require.Len(t, found, 1)
	module, err := os.ReadFile(found[0])
	require.NoError(t, err)
	assert.Contains(t, string(module), "string-mark")
	assert.NotContains(t, string(module), "number-mark", "the app reads no z.number")
	report, err := os.ReadFile(filepath.Join(out, udone, shakeReportPath))
	require.NoError(t, err)
	assert.JSONEq(t, `{"z@1.0.0/index.js": {"names": ["z"], "members": {"z": ["string"]}}}`, string(report))
}

// An inline module script that imports a package build shakes fails the
// build, which cannot read it.
func TestBuild_TreeShakingInlineScript(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	made := &importmap.Record{
		Lock: importmap.LockID([]byte(testLock)),
		Production: importmap.Map{
			Imports:   map[string]string{"z": "z@1.0.0/index.js"},
			Integrity: map[string]string{"z@1.0.0/index.js": ""},
		},
	}
	app := apptest.App(t, map[string]string{
		"index.html":   testPage + `<script type="module">import { z } from "z"; z.number();</script>`,
		"src/main.tsx": `import { z } from "z"; console.log(z.string());`,
	})
	_, err := importmap.Write(filepath.Join(app, "js.importmap.json"), made)
	require.NoError(t, err)
	tree := packageTree(t, app, map[string]string{"z@1.0.0/index.js": `export const z = { string() {}, number() {} };`})
	apptest.Write(t, filepath.Join(tree, "z", "package.json"), `{"name":"z","sideEffects":false}`)

	_, err = Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: filepath.Join(app, "dist"), PkgDir: tree, LockID: made.Lock, Plugins: made.Plugins, Base: "/"})

	assert.ErrorContains(t, err, `index.html imports "z" in a <script type="module"> of its own, which build does not read`)
}

// What build decides of each module it shakes is written beside the
// packages: the names a module kept and, of a namespace, the members.
func TestJoinESModules_ShakenDecided(t *testing.T) {
	files := map[string][]byte{
		"z@1.0.0/index.js":   []byte(`import*as z from"./schemas.js";export{z};export const own=1,other=2;`),
		"z@1.0.0/schemas.js": []byte(`export const string=()=>"s",number=()=>"n";`),
	}
	made := &importmap.Map{
		Imports:   map[string]string{"z": "z@1.0.0/index.js"},
		Integrity: map[string]string{"z@1.0.0/index.js": "", "z@1.0.0/schemas.js": ""},
	}
	shake := &shaker{effects: sideEffects{"z@1.0.0": {all: true}}}

	_, err := joinESModules(t.Context(), files, made, shake)
	require.NoError(t, err)
	_, err = shake.run([][]byte{[]byte(`import{z,own}from"z";console.log(z.string(),own);`)})

	require.NoError(t, err)
	assert.Equal(t, shakeReport{
		"z@1.0.0/index.js": {Names: []string{"own", "z"}, Members: map[string][]string{"z": {"string"}}},
	}, shake.decided)
}

func TestCheckInlineImports(t *testing.T) {
	made := &importmap.Map{
		Imports: map[string]string{"z": "z@1.0.0/index.js", "plain": "plain@1.0.0/index.js", "icons": "icons@1.0.0/index.js"},
		Barrels: map[string]importmap.Barrel{"icons": {Names: []string{"Star"}}},
	}
	effects := sideEffects{"z@1.0.0": {all: true}}
	tests := map[string]struct {
		page    string
		wantErr string
	}{
		"a declaring package": {
			page:    `<script type="module">import { z } from "z"; z.string();</script>`,
			wantErr: `index.html imports "z" in a <script type="module"> of its own`,
		},
		"a barrel": {
			page:    `<script type="module">import { Heart } from "icons";</script>`,
			wantErr: `index.html imports "icons"`,
		},
		"by import()": {
			page:    `<script type="module">import("z");</script>`,
			wantErr: `index.html imports "z"`,
		},
		"a package that declares nothing": {
			page: `<script type="module">import "plain";</script>`,
		},
		"a module script with a src": {
			page: `<script type="module" src="/src/main.tsx">import "z";</script>`,
		},
		"a classic script": {
			page: `<script>const s = 'import "z"';</script>`,
		},
		"a script in a comment": {
			page: `<!-- <script type="module">import "z";</script> -->`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := checkInlineImports([]byte(tt.page), made, effects)

			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// A module that no module imports, as a worker loaded by its URL, keeps
// everything: it runs whole, whatever its package declares.
func TestJoinESModules_ShakenByURL(t *testing.T) {
	tests := map[string]struct {
		entry string
		want  string
	}{
		"by new URL":       {entry: `export const start=()=>new Worker(new URL("./worker.js",import.meta.url),{type:"module"});`, want: keptWhole},
		"by single quotes": {entry: `export const start=()=>new Worker(new URL('./worker.js',import.meta.url));`, want: keptWhole},
		"by no import":     {entry: `export const start=()=>new Worker("w.js");`, want: keptUnimported},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string][]byte{
				"p@1.0.0/index.js":  []byte(tt.entry),
				"p@1.0.0/worker.js": []byte(`import{handle}from"./handle.js";self.onmessage=e=>handle(e);`),
				"p@1.0.0/handle.js": []byte(`export const handle=e=>console.log("handle-mark",e);`),
			}
			made := &importmap.Map{
				Imports:   map[string]string{"p": "p@1.0.0/index.js"},
				Integrity: map[string]string{"p@1.0.0/index.js": "", "p@1.0.0/worker.js": "", "p@1.0.0/handle.js": ""},
			}
			shake := &shaker{effects: sideEffects{"p@1.0.0": {all: true}}}

			_, err := joinESModules(t.Context(), files, made, shake)
			require.NoError(t, err)
			_, err = shake.run([][]byte{[]byte(`import{start}from"p";start();`)})

			require.NoError(t, err)
			worker := string(files["p@1.0.0/worker.js"])
			assert.Contains(t, worker, "onmessage")
			assert.Contains(t, string(files["p@1.0.0/handle.js"]), "handle-mark", "the worker imports it")
			assert.Equal(t, shakeDecision{Everything: tt.want}, shake.decided["p@1.0.0/worker.js"])
		})
	}
}

// A package that loads its files by a pattern may load any of them whole,
// which no importer's code says: none of its modules is shaken.
func TestJoinESModules_ShakenPatterned(t *testing.T) {
	files := map[string][]byte{
		"p@1.0.0/index.js":     []byte("export const a=\"a-mark\",b=\"b-mark\";export const load=l=>import(`./locale/${l}.js`);"),
		"p@1.0.0/locale/en.js": []byte(`export const a="en-a",b="en-b";`),
	}
	made := &importmap.Map{
		Imports:   map[string]string{"p": "p@1.0.0/index.js"},
		Integrity: map[string]string{"p@1.0.0/index.js": "", "p@1.0.0/locale/en.js": ""},
	}
	shake := &shaker{effects: sideEffects{"p@1.0.0": {all: true}}}
	_, err := joinESModules(t.Context(), files, made, shake)
	require.NoError(t, err)

	_, err = shake.run([][]byte{[]byte(`import{a}from"p";console.log(a);`)})

	require.NoError(t, err)
	assert.Contains(t, string(files["p@1.0.0/index.js"]), "b-mark")
	assert.Empty(t, shake.decided, "no module of the package was a candidate")
}
