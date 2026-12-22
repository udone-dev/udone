package compat

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSpecifiers(t *testing.T) {
	tests := map[string]struct {
		code string
		want []string // the specifiers, as written, quotes included
	}{
		"side effect":         {code: `import "./a";`, want: []string{`"./a"`}},
		"default":             {code: `import a from './a'`, want: []string{`'./a'`}},
		"names":               {code: `import a, { b as c, "d-e" as f } from "./a";`, want: []string{`"./a"`}},
		"namespace":           {code: `import * as a from "./a";`, want: []string{`"./a"`}},
		"names over lines":    {code: "import {\n  a,\n  b, // b\n} from \"./a\";", want: []string{`"./a"`}},
		"a name that is from": {code: `import from from "./a";`, want: []string{`"./a"`}},
		"export star":         {code: `export * from "./a"; export * as b from "./b"; export * as "c" from "./c";`, want: []string{`"./a"`, `"./b"`, `"./c"`}},
		"export names":        {code: `export { a, b as "c" } from "./a";`, want: []string{`"./a"`}},
		"export of its own":   {code: `const a = 1; export { a }; export default /x/;`},
		"import()":            {code: `const m = await import("./a");`, want: []string{`"./a"`}},
		"import() of a template without substitutions": {code: "import(`./a`);", want: []string{"`./a`"}},
		"import() of an expression":                    {code: `import(name); import(a + "./b");`},
		"import.meta":                                  {code: `import.meta.hot?.accept(); import.meta.url;`},
		"a property named import":                      {code: `a.import("./x"); a?.import("./y"); ({ import: "./z" });`},
		"in a string":                                  {code: `const a = 'import "./x"', b = "export * from './y'", c = "it's";`},
		"in an escaped string":                         {code: `const a = "\"import './x'", b = 'it\'s import("./y")';`},
		"in a comment":                                 {code: "// import \"./x\"\n/* import('./y') */ import \"./a\";", want: []string{`"./a"`}},
		"in a template":                                {code: "const a = `import \"./x\" ${b} export * from './y'`;"},
		"in a template's substitution":                 {code: "const a = `x${import(\"./a\")}y${{ b: `${c}` }.b}z`;", want: []string{`"./a"`}},
		"in a regular expression":                      {code: `const a = /import "x'/g; if (b) /"/.test(c); import "./a";`, want: []string{`"./a"`}},
		"a regular expression with a class":            {code: `const a = /[/"]/; import "./a";`, want: []string{`"./a"`}},
		"division, then a string":                      {code: `const a = b / 2, c = "/"; d = (e) / f / "g"; h = i++ / 2 / "j"; import "./a";`, want: []string{`"./a"`}},
		"a block, then a regular expression":           {code: "if (a) {}\n/\"/.test(b); import \"./a\";", want: []string{`"./a"`}},
		"an object, then division":                     {code: `a = { b: 1 } / 2 / "c"; import "./a";`, want: []string{`"./a"`}},
		"JSX the compiler left as a string":            {code: `var _tmpl$ = template("<a href=\"./x\">import \"./y\"</a>"); import "./a";`, want: []string{`"./a"`}},
		"attributes": {
			code: `import a from "./a.json" with { type: "json" }; import "./b";`,
			want: []string{`"./a.json"`, `"./b"`},
		},
		"a hashbang": {code: "#!/usr/bin/env node\nimport \"./a\";", want: []string{`"./a"`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			refs, ok := Specifiers(tt.code)

			assert.True(t, ok)
			var got []string
			for _, ref := range refs {
				got = append(got, tt.code[ref.Start:ref.End])
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSpecifiers_Attributes(t *testing.T) {
	refs, ok := Specifiers(`import a from "./a.json" with { type: "json" }; export * from "./b" assert {type: "json"}; import "./c";`)

	assert.True(t, ok)
	assert.Equal(t, []bool{true, true, false}, []bool{refs[0].attributes, refs[1].attributes, refs[2].attributes})
}

// What the lexer cannot be sure of, or esbuild makes more of than imports,
// is left to esbuild.
func TestSpecifiers_NotSure(t *testing.T) {
	tests := map[string]string{
		"require()":                     `const a = require("./a");`,
		"module.exports":                `module.exports = 1;`,
		"exports":                       `exports.a = 1;`,
		"import() with attributes":      `import("./a.json", { with: { type: "json" } });`,
		"an escape in a specifier":      `import "./\u0061";`,
		"a template with a $":           "import(`./${a}`);",
		"import() of a string and more": `import("./" + name);`,
		"an unterminated string":        `const a = "b`,
		"a string over lines":           "const a = \"b\nc\";",
		"an unterminated template":      "const a = `b",
		"an unterminated comment":       `/* a`,
		"an unclosed bracket":           `f(a`,
		"a bracket closed by another":   `f(a]`,
	}
	for name, code := range tests {
		t.Run(name, func(t *testing.T) {
			_, ok := Specifiers(code)

			assert.False(t, ok)
		})
	}
}
