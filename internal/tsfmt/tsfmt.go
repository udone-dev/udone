// Package tsfmt formats TypeScript and JavaScript as gofmt formats Go: one
// format, no settings. It changes only whitespace between tokens. Each token
// stays on the line it is on; a line's indentation, and whether two tokens on
// a line have a space between them, are what it decides, with at most one
// blank line in a row. So the line breaks that automatic semicolon insertion
// reads, and the text of strings, templates, regular expressions and JSX, are
// never changed, and Format checks that: it fails, writing nothing, if the
// tokens it would write, or the line breaks before them, differ from the
// source's.
package tsfmt

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/tsgo/ast"
	"github.com/foalk-inc/udone/internal/tsgo/core"
	"github.com/foalk-inc/udone/internal/tsgo/parser"
)

// indent is one level of indentation.
const indent = "  "

// errSyntax is that a file does not parse, so it is not formatted.
var errSyntax = errors.New("syntax error")

// Format returns src, the file at name, formatted. name gives the language:
// .ts, .tsx, .mts, .cts, .js, .jsx, .mjs or .cjs.
func Format(name string, src string) (string, error) {
	src = Normalize(src)
	file, err := parse(name, src)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	items, err := tokenize(file)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	out := layout(items)
	// The guard: what is written reads as the same tokens. A syntax error
	// here is the formatter's, not the file's, so it is not errSyntax.
	again, err := parse(name, out)
	if err != nil {
		return "", fmt.Errorf("%s: udone's formatter broke the file: %v", name, err)
	}
	outItems, err := tokenize(again)
	if err != nil {
		return "", fmt.Errorf("%s: udone's formatter broke the file: %w", name, err)
	}
	if want, got := canonical(items), canonical(outItems); !slices.Equal(want, got) {
		return "", fmt.Errorf("%s: udone's formatter would change the file's tokens (%s), so it left the file as it is", name, firstDifference(want, got))
	}
	return out, nil
}

// Normalize is src as Format reads it: with no byte order mark, and LF for
// each CR LF and lone CR, which are each a line break, as LF is, everywhere
// JavaScript reads one (a template literal's text reads either as LF). Those
// are the file's encoding, not its format: Format writes them as LF, with no
// mark.
func Normalize(src string) string {
	src = strings.ReplaceAll(strings.TrimPrefix(src, "\uFEFF"), "\r\n", "\n")
	return strings.ReplaceAll(src, "\r", "\n")
}

// parse parses src, the file at name, failing with errSyntax if it does not
// parse.
func parse(name, src string) (*ast.SourceFile, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	fileName := filepath.ToSlash(abs)
	kind := core.GetScriptKindFromFileName(fileName)
	if kind == core.ScriptKindUnknown || kind == core.ScriptKindJSON {
		return nil, errors.New("not TypeScript or JavaScript")
	}
	file := parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: fileName}, src, kind)
	if diags := file.Diagnostics(); len(diags) > 0 {
		return nil, errSyntax
	}
	return file, nil
}

// firstDifference says where got first differs from want.
func firstDifference(want, got []string) string {
	at := 0
	for at < min(len(want), len(got)) && want[at] == got[at] {
		at++
	}
	item := func(s []string) string {
		if at < len(s) {
			return fmt.Sprintf("%q", s[at])
		}
		return "nothing"
	}
	return fmt.Sprintf("token %d: %s, not %s", at, item(got), item(want))
}
