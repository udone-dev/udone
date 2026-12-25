package tsfmt

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormat(t *testing.T) {
	tests := map[string]struct {
		file, src, want string
	}{
		"indents blocks and continuation lines": {
			file: "a.ts",
			src:  "function f(a: number) {\nif (a) {\nreturn a\n.toString();\n}\n}\n",
			want: "function f(a: number) {\n  if (a) {\n    return a\n      .toString();\n  }\n}\n",
		},
		"spaces operators, commas, braces and keywords": {
			file: "a.ts",
			src:  "const x={a:1,b:[1,2]};\nif(x.a===1&&!x.b){f(x)}\n",
			want: "const x = { a: 1, b: [1, 2] };\nif (x.a === 1 && !x.b) { f(x) }\n",
		},
		"a declaration after its decorators' lines continues none of them": {
			file: "a.ts",
			src:  "@customElement(\"my-counter\")\nexport class C extends E {\n@property({ type: Number })\naccessor count = 0;\n@a @b\nm() {}\n}\n",
			want: "@customElement(\"my-counter\")\nexport class C extends E {\n  @property({ type: Number })\n  accessor count = 0;\n  @a @b\n  m() {}\n}\n",
		},
		"optional methods, generators with a modifier, mapped-type modifiers": {
			file: "a.ts",
			src:  "interface I {\nm? (): void;\nn? <T>(x: T): T;\n}\nclass A {\nstatic*m() {}\nasync*n() {}\n}\nfunction* g() { yield* h(); }\ntype S<T> = { - readonly [K in keyof T]-?: T[K] };\n",
			want: "interface I {\n  m?(): void;\n  n?<T>(x: T): T;\n}\nclass A {\n  static *m() {}\n  async *n() {}\n}\nfunction* g() { yield* h(); }\ntype S<T> = { -readonly [K in keyof T]-?: T[K] };\n",
		},
		"tokens of a node with no children: {}, [], return;": {
			file: "a.ts",
			src:  "class A {\nm() {\n      // todo\n    }\nn() {   }\n}\nconst o = {   }, a = [  ];\nfunction g(x: boolean) {\nif (x)return;\n}\n",
			want: "class A {\n  m() {\n    // todo\n  }\n  n() {}\n}\nconst o = {}, a = [];\nfunction g(x: boolean) {\n  if (x) return;\n}\n",
		},
		"a block comment indented by tabs": {
			file: "a.ts",
			src:  "class A {\n\tb = {\n\t\t/**\n\t\t * Doc.\n\t\t */\n\t\tc: 1,\n\t};\n}\n",
			want: "class A {\n  b = {\n    /**\n     * Doc.\n     */\n    c: 1,\n  };\n}\n",
		},
		"U+2028 breaks a line": {
			file: "a.ts",
			src:  "function f() {\u2028return a +\u2028b\u2028}\n",
			want: "function f() {\n  return a +\n    b\n}\n",
		},
		"drops the blank lines a file starts with": {
			file: "a.js",
			src:  "\n\nlet a = 1;\n",
			want: "let a = 1;\n",
		},
		"U+FEFF within a file is whitespace": {
			file: "a.ts",
			src:  "const a\uFEFF= 1;\n",
			want: "const a = 1;\n",
		},
		"keeps one blank line, none after an opening brace": {
			file: "a.ts",
			src:  "function f() {\n\n  a();\n\n\n\n  b();\n\n}\n",
			want: "function f() {\n  a();\n\n  b();\n}\n",
		},
		"types: generics, unions, optional members": {
			file: "a.ts",
			src:  "type A<T>=Array< T >|undefined;\ninterface B { a ?: string; b:A<number>[] }\nconst f = <T,>(x: T): T => x;\n",
			want: "type A<T> = Array<T> | undefined;\ninterface B { a?: string; b: A<number>[] }\nconst f = <T,>(x: T): T => x;\n",
		},
		"a union across lines": {
			file: "a.ts",
			src:  "type A =\n| \"a\"\n| \"b\";\n",
			want: "type A =\n  | \"a\"\n  | \"b\";\n",
		},
		"conditionals across lines": {
			file: "a.ts",
			src:  "const a = b\n? c\n: d\n? e\n: f;\n",
			want: "const a = b\n  ? c\n  : d\n  ? e\n  : f;\n",
		},
		"JSX: tags, attributes, children": {
			file: "a.tsx",
			src:  "const a = (\n<div\nclass = \"x\"\nonClick={ () => f() }\n>\n<Show when={ b }>\nhello   there\n</Show>\n<br/>\n</div>\n);\n",
			want: "const a = (\n  <div\n    class=\"x\"\n    onClick={() => f()}\n  >\n    <Show when={b}>\n      hello   there\n    </Show>\n    <br />\n  </div>\n);\n",
		},
		"JSX fragments": {
			file: "a.tsx",
			src:  "const a = (\n<>\n<b>x</b>\n</>\n);\n",
			want: "const a = (\n  <>\n    <b>x</b>\n  </>\n);\n",
		},
		"JSX: a self-closing element's type arguments": {
			file: "a.tsx",
			src:  "const x = (\n<Table<Row>\nrows={rows}\n/>\n);\nfunction next() {\nreturn 1;\n}\n",
			want: "const x = (\n  <Table<Row>\n    rows={rows}\n  />\n);\nfunction next() {\n  return 1;\n}\n",
		},
		"JSX: an element's type arguments": {
			file: "a.tsx",
			src:  "const x = (\n<Foo<string>>x</Foo>\n);\nfunction next() {\nreturn 1;\n}\n",
			want: "const x = (\n  <Foo<string>>x</Foo>\n);\nfunction next() {\n  return 1;\n}\n",
		},
		"a switch": {
			file: "a.ts",
			src:  "switch (a) {\ncase 1:\nf();\nbreak;\ndefault:\ng();\n}\n",
			want: "switch (a) {\n  case 1:\n    f();\n    break;\n  default:\n    g();\n}\n",
		},
		"a block comment moves with its line": {
			file: "a.ts",
			src:  "class A {\n      /**\n       * Doc.\n       */\n      m() {}\n}\n",
			want: "class A {\n  /**\n   * Doc.\n   */\n  m() {}\n}\n",
		},
		"generators": {
			file: "a.ts",
			src:  "function * g() { yield * h(); }\n",
			want: "function* g() { yield* h(); }\n",
		},
		"line endings and the final line break": {
			file: "a.ts",
			src:  "a();\r\nb();",
			want: "a();\nb();\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Format(tt.file, tt.src)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			again, err := Format(tt.file, got)
			require.NoError(t, err)
			assert.Equal(t, got, again, "not stable")
		})
	}
}

// TestFormat_KeepsWhatTheProgramReads covers whitespace that is part of the
// program: it stays as it is.
func TestFormat_KeepsWhatTheProgramReads(t *testing.T) {
	tests := map[string]struct {
		file, src string
	}{
		"template literal text":                            {"a.ts", "const a = `\n    two  spaces\n  ${b}  `;\n"},
		"a line break automatic semicolon insertion reads": {"a.ts", "function f() {\n  return\n  1;\n}\nlet a = b\n;(c)\n"},
		"JSX text spaces within a line and at its ends":    {"a.tsx", "const a = <p> a  b <i>c</i> d</p>;\n"},
		"a regular expression":                             {"a.ts", "const a = / +/g.test(b);\n"},
		"string text":                                      {"a.ts", "const a = \"  x  \" + 'y';\n"},
		"a call on the line a template ends on":            {"a.ts", "{\n  const q = sql`\n    x\n  `.then((r) => {\n    r();\n  });\n}\n"},
		"a type argument that starts with <":               {"a.ts", "f<<T>(x: T) => T>(y);\n"},
		"type parameters after a keyword":                  {"a.ts", "const f = async <T>(x: T) => <U>(y: U) => { return <V>(z: V) => z; };\ntype A<T> = T extends <U>() => U ? new <V>(x: V) => V : never;\ninterface I {\n  new <T>(x: T): I;\n}\nconst c = class<T> {}, g = function<T>() {};\n"},
		"after type arguments":                             {"a.ts", "const a = styled.div<P>`x`, b = tag<P>`x${1}`, c = <T>x, d = x as A<B> > e;\ntype A<T> = [B<T>?, B<T>[], B<T> | C];\n"},
		"export default (x) =>":                            {"a.ts", "export default (a) => a;\n"},
		"a number's member":                                {"a.ts", "const a = [1 .x, 1.5.x, 1..x, 1e3.x, 0xff.x];\n"},
		"signs that would join":                            {"a.ts", "const a = b - -c + +d;\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Format(tt.file, tt.src)
			require.NoError(t, err)
			assert.Equal(t, tt.src, got)
		})
	}
}

func TestFormat_RefusesASyntaxError(t *testing.T) {
	_, err := Format("a.ts", "const = ;\n")
	assert.ErrorIs(t, err, errSyntax)
}

func TestFormat_RefusesAnotherLanguage(t *testing.T) {
	for name, src := range map[string]string{"a.css": "a {}\n", "package.json": "{\"a\":1}\n"} {
		_, err := Format(name, src)
		assert.ErrorContains(t, err, "not TypeScript or JavaScript", name)
	}
}

// The guard tells apart two files with the same tokens and a line break that
// automatic semicolon insertion reads in one place only.
func TestCanonical_HasLineBreaks(t *testing.T) {
	read := func(src string) []string {
		file, err := parse("a.ts", src)
		require.NoError(t, err)
		items, err := tokenize(file)
		require.NoError(t, err)
		return canonical(items)
	}

	assert.NotEqual(t, read("function f() {\n  return\n  1;\n}\n"), read("function f() {\n  return 1;\n}\n"))
	assert.Equal(t, read("function f() {\n  return 1;\n}\n"), read("function f()  {\n\n\n  return   1;\n}\n"))
}
