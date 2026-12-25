package tsfmt

import (
	"errors"
	"testing"
)

// FuzzFormat holds Format to what it promises for any input: it does not
// panic, it fails only on a syntax error, and what it writes it leaves as it
// is when formatting it again. Its own guard, that the tokens stay the same,
// runs on each.
func FuzzFormat(f *testing.F) {
	for _, seed := range []string{
		"const x={a:1,b:[1,2]};\nif(x.a===1&&!x.b){f(x)}\n",
		"function f() {\n  return\n  1;\n}\nlet a = b\n;(c)\n",
		"type A =\n| \"a\"\n| \"b\";\nconst f = <T,>(x: T): T => x;\n",
		"const a = b\n? c\n: d\n? e\n: f;\n",
		"const a = `\n  ${b}\n`;\nconst r = / +/g;\n",
		"switch (a) {\ncase 1:\nf();\ndefault:\n}\n",
		"/** doc\n * more\n */\nclass A { *m() {} }\n",
		"(<??0>0)\n",
		"let a: ??string = null;\n",
		"(A):*=>0\n",
	} {
		f.Add("a.ts", seed)
	}
	for _, seed := range []string{
		"const a = (\n<div\nclass = \"x\"\n>\n<Show when={ b }>\nhello   there\n</Show>\n<br/>\n</div>\n);\n",
		"const a = <>\n<b>x</b> {y} <i>z</i>\n</>;\n",
		"const a = <p class:x={y} {...z}> a  b </p>;\n",
	} {
		f.Add("a.tsx", seed)
	}
	f.Fuzz(func(t *testing.T, name, src string) {
		if name != "a.ts" && name != "a.tsx" {
			return
		}
		out, err := Format(name, src)
		if errors.Is(err, errSyntax) {
			return
		}
		if err != nil {
			t.Fatalf("Format(%q): %v", src, err)
		}
		again, err := Format(name, out)
		if err != nil {
			t.Fatalf("Format of its own output %q: %v", out, err)
		}
		if again != out {
			t.Fatalf("not stable:\n%q\nthen\n%q", out, again)
		}
	})
}
