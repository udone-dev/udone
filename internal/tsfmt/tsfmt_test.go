package tsfmt

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormat(t *testing.T) {
	tests := []struct {
		name, file, src, want string
	}{
		{
			name: "indents blocks and continuation lines",
			file: "a.ts",
			src:  "function f(a: number) {\nif (a) {\nreturn a\n.toString();\n}\n}\n",
			want: "function f(a: number) {\n  if (a) {\n    return a\n      .toString();\n  }\n}\n",
		},
		{
			name: "spaces operators, commas, braces and keywords",
			file: "a.ts",
			src:  "const x={a:1,b:[1,2]};\nif(x.a===1&&!x.b){f(x)}\n",
			want: "const x = { a: 1, b: [1, 2] };\nif (x.a === 1 && !x.b) { f(x) }\n",
		},
		{
			name: "a declaration after its decorators' lines continues none of them",
			file: "a.ts",
			src:  "@customElement(\"my-counter\")\nexport class C extends E {\n@property({ type: Number })\naccessor count = 0;\n@a @b\nm() {}\n}\n",
			want: "@customElement(\"my-counter\")\nexport class C extends E {\n  @property({ type: Number })\n  accessor count = 0;\n  @a @b\n  m() {}\n}\n",
		},
		{
			name: "optional methods, generators with a modifier, mapped-type modifiers",
			file: "a.ts",
			src:  "interface I {\nm? (): void;\nn? <T>(x: T): T;\n}\nclass A {\nstatic*m() {}\nasync*n() {}\n}\nfunction* g() { yield* h(); }\ntype S<T> = { - readonly [K in keyof T]-?: T[K] };\n",
			want: "interface I {\n  m?(): void;\n  n?<T>(x: T): T;\n}\nclass A {\n  static *m() {}\n  async *n() {}\n}\nfunction* g() { yield* h(); }\ntype S<T> = { -readonly [K in keyof T]-?: T[K] };\n",
		},
		{
			name: "tokens of a node with no children: {}, [], return;",
			file: "a.ts",
			src:  "class A {\nm() {\n      // todo\n    }\nn() {   }\n}\nconst o = {   }, a = [  ];\nfunction g(x: boolean) {\nif (x)return;\n}\n",
			want: "class A {\n  m() {\n    // todo\n  }\n  n() {}\n}\nconst o = {}, a = [];\nfunction g(x: boolean) {\n  if (x) return;\n}\n",
		},
		{
			name: "drops the blank lines a file starts with",
			file: "a.js",
			src:  "\n\nlet a = 1;\n",
			want: "let a = 1;\n",
		},
		{
			name: "U+FEFF within a file is whitespace",
			file: "a.ts",
			src:  "const a\uFEFF= 1;\n",
			want: "const a = 1;\n",
		},
		{
			name: "keeps one blank line, none after an opening brace",
			file: "a.ts",
			src:  "function f() {\n\n  a();\n\n\n\n  b();\n\n}\n",
			want: "function f() {\n  a();\n\n  b();\n}\n",
		},
		{
			name: "types: generics, unions, optional members",
			file: "a.ts",
			src:  "type A<T>=Array< T >|undefined;\ninterface B { a ?: string; b:A<number>[] }\nconst f = <T,>(x: T): T => x;\n",
			want: "type A<T> = Array<T> | undefined;\ninterface B { a?: string; b: A<number>[] }\nconst f = <T,>(x: T): T => x;\n",
		},
		{
			name: "a union across lines",
			file: "a.ts",
			src:  "type A =\n| \"a\"\n| \"b\";\n",
			want: "type A =\n  | \"a\"\n  | \"b\";\n",
		},
		{
			name: "conditionals across lines",
			file: "a.ts",
			src:  "const a = b\n? c\n: d\n? e\n: f;\n",
			want: "const a = b\n  ? c\n  : d\n  ? e\n  : f;\n",
		},
		{
			name: "JSX: tags, attributes, children",
			file: "a.tsx",
			src:  "const a = (\n<div\nclass = \"x\"\nonClick={ () => f() }\n>\n<Show when={ b }>\nhello   there\n</Show>\n<br/>\n</div>\n);\n",
			want: "const a = (\n  <div\n    class=\"x\"\n    onClick={() => f()}\n  >\n    <Show when={b}>\n      hello   there\n    </Show>\n    <br />\n  </div>\n);\n",
		},
		{
			name: "JSX fragments",
			file: "a.tsx",
			src:  "const a = (\n<>\n<b>x</b>\n</>\n);\n",
			want: "const a = (\n  <>\n    <b>x</b>\n  </>\n);\n",
		},
		{
			name: "a switch",
			file: "a.ts",
			src:  "switch (a) {\ncase 1:\nf();\nbreak;\ndefault:\ng();\n}\n",
			want: "switch (a) {\n  case 1:\n    f();\n    break;\n  default:\n    g();\n}\n",
		},
		{
			name: "a block comment moves with its line",
			file: "a.ts",
			src:  "class A {\n      /**\n       * Doc.\n       */\n      m() {}\n}\n",
			want: "class A {\n  /**\n   * Doc.\n   */\n  m() {}\n}\n",
		},
		{
			name: "generators",
			file: "a.ts",
			src:  "function * g() { yield * h(); }\n",
			want: "function* g() { yield* h(); }\n",
		},
		{
			name: "line endings and the final line break",
			file: "a.ts",
			src:  "a();\r\nb();",
			want: "a();\nb();\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Format(tt.file, tt.src)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			again, err := Format(tt.file, got)
			require.NoError(t, err)
			assert.Equal(t, got, again, "not stable")
		})
	}
}

// TestFormatKeepsWhatTheProgramReads covers whitespace that is part of the
// program: it stays as it is.
func TestFormatKeepsWhatTheProgramReads(t *testing.T) {
	tests := []struct {
		name, file, src string
	}{
		{"template literal text", "a.ts", "const a = `\n    two  spaces\n  ${b}  `;\n"},
		{"a line break automatic semicolon insertion reads", "a.ts", "function f() {\n  return\n  1;\n}\nlet a = b\n;(c)\n"},
		{"JSX text spaces within a line and at its ends", "a.tsx", "const a = <p> a  b <i>c</i> d</p>;\n"},
		{"a regular expression", "a.ts", "const a = / +/g.test(b);\n"},
		{"string text", "a.ts", "const a = \"  x  \" + 'y';\n"},
		{"signs that would join", "a.ts", "const a = b - -c + +d;\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Format(tt.file, tt.src)
			require.NoError(t, err)
			assert.Equal(t, tt.src, got)
		})
	}
}

func TestFormatRefusesASyntaxError(t *testing.T) {
	_, err := Format("a.ts", "const = ;\n")
	assert.True(t, errors.Is(err, ErrSyntax), "got %v", err)
}

func TestFormatRefusesAnotherLanguage(t *testing.T) {
	_, err := Format("a.css", "a {}\n")
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "not TypeScript or JavaScript"), "got %v", err)
}

// The guard tells apart two files with the same tokens and a line break that
// automatic semicolon insertion reads in one place only.
func TestCanonicalHasLineBreaks(t *testing.T) {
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
