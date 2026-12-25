package tsfmt

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/foalk-inc/udone/internal/tsgo/ast"
	"github.com/foalk-inc/udone/internal/tsgo/scanner"
)

// item is one token of the source, a comment, or a line of JSX text, as the
// formatter lays it out. Everything between two items is whitespace.
type item struct {
	kind       ast.Kind
	start, end int    // in the source
	text       string // source[start:end]
	// owner is the node the token is syntax of: for a token between a node's
	// children, that node; for a node with no children (an identifier, a
	// literal, an operator token), its parent.
	owner *ast.Node
	leaf  *ast.Node // the node with no children it is, if it is one: for a line of JSX text, that text
	nl    int       // line breaks before it in the source
	space bool      // whitespace before it on its line in the source
	col   int       // its column in the source
	lead  string    // the whitespace before it, if it starts its line
}

func (it *item) isComment() bool {
	return it.kind == ast.KindSingleLineCommentTrivia || it.kind == ast.KindMultiLineCommentTrivia
}

// tokenize lists the items of file: the tokens of each node, found in the
// gaps between its children, the nodes with no children, and the comments.
// Each token is scanned within its own node, so a parser decision (a
// regular expression, a template, JSX) is never made again by a scanner.
func tokenize(file *ast.SourceFile) ([]item, error) {
	text := file.Text()
	t := &tokenizer{text: text, sc: scanner.NewScanner()}
	t.sc.SetText(text)
	t.sc.SetSkipTrivia(false)
	t.sc.SetLanguageVariant(file.LanguageVariant)
	if strings.HasPrefix(text, "#!") {
		end := strings.IndexByte(text, '\n')
		if end < 0 {
			end = len(text)
		}
		t.add(item{kind: ast.KindSingleLineCommentTrivia, start: 0, end: end, owner: file.AsNode()})
		t.from = end
	}
	t.visit(file.AsNode())
	if t.err != nil {
		return nil, t.err
	}
	return t.items, t.spaced()
}

type tokenizer struct {
	text  string
	sc    *scanner.Scanner
	items []item
	from  int // where nothing before has been read
	err   error
}

func (t *tokenizer) add(it item) {
	it.text = t.text[it.start:it.end]
	t.items = append(t.items, it)
}

func (t *tokenizer) visit(n *ast.Node) {
	if t.err != nil {
		return
	}
	if n.Kind == ast.KindJsxText {
		t.jsxText(n)
		return
	}
	var children []*ast.Node
	n.ForEachChild(func(c *ast.Node) bool {
		// Not what JSDoc in a JavaScript file says, which tsgo makes nodes
		// of too: it is a comment, written as one.
		if c.Flags&(ast.NodeFlagsReparsed|ast.NodeFlagsJSDoc) == 0 {
			children = append(children, c)
		}
		return false
	})
	// A node that is one token is an item. One of more tokens with no
	// children (an empty block, {}, [], return;) has its tokens scanned, as
	// the gaps of a node with children are.
	if len(children) == 0 && isOneToken(n) {
		start := scanner.SkipTrivia(t.text, max(n.Pos(), t.from))
		t.gap(max(n.Pos(), t.from), start, n.Parent)
		if start < n.End() {
			t.add(item{kind: n.Kind, start: start, end: n.End(), owner: n.Parent, leaf: n})
			t.from = n.End()
		}
		return
	}
	cursor := max(n.Pos(), t.from)
	for _, c := range children {
		t.gap(cursor, c.Pos(), n)
		t.visit(c)
		cursor = max(cursor, c.End(), t.from)
	}
	t.gap(cursor, n.End(), n)
}

// isOneToken is whether n, a node with no children, is a single token: a
// name, a literal, a keyword, or a JSX fragment's <> or </>, which the
// scanner would read as more than one.
func isOneToken(n *ast.Node) bool {
	return ast.IsTokenKind(n.Kind) || n.Kind == ast.KindJsxOpeningFragment || n.Kind == ast.KindJsxClosingFragment
}

// gap adds the tokens and comments in [from, to), which belong to owner.
func (t *tokenizer) gap(from, to int, owner *ast.Node) {
	from = max(from, t.from)
	if from >= to || t.err != nil {
		return
	}
	t.sc.ResetPos(from)
	for {
		kind := t.sc.Scan()
		start, end := t.sc.TokenStart(), t.sc.TokenEnd()
		if end > to {
			// Where the parser read the token's first character alone.
			switch kind {
			case ast.KindLessThanLessThanToken:
				kind = t.sc.ReScanLessThanToken() // f<<T>(x: T) => T>()
			case ast.KindQuestionQuestionToken:
				kind = t.sc.ReScanQuestionToken() // the JSDoc ??string, a nullable ?string
			case ast.KindAsteriskEqualsToken:
				kind = ast.KindAsteriskToken // the JSDoc * before =>, (a):*=>0
				t.sc.ResetPos(start + 1)
			}
			end = t.sc.TokenEnd()
		}
		if kind == ast.KindEndOfFile || start >= to {
			break
		}
		if end > to {
			t.err = fmt.Errorf("%s at %d runs past its node, at %d", kind, start, to)
			return
		}
		switch kind {
		case ast.KindWhitespaceTrivia, ast.KindNewLineTrivia:
			continue
		case ast.KindConflictMarkerTrivia:
			t.err = errors.New("a merge conflict marker")
			return
		}
		t.add(item{kind: kind, start: start, end: end, owner: owner})
		t.from = end
	}
	t.from = max(t.from, to)
}

// jsxText adds JSX text as the lines JSX keeps: a line break and the
// whitespace around it are not text, so each line is trimmed where it meets
// one. Whitespace within a line, and at the ends of the text where no line
// break is, is text, and stays in the line it is in.
func (t *tokenizer) jsxText(n *ast.Node) {
	start, end := max(n.Pos(), t.from), n.End()
	raw := t.text[start:end]
	lines := strings.Split(raw, "\n")
	at := start
	for i, line := range lines {
		s, e := at, at+len(line)
		at = e + 1
		if len(lines) > 1 {
			if i > 0 {
				for s < e && isSpace(t.text[s]) {
					s++
				}
			}
			if i < len(lines)-1 {
				for e > s && isSpace(t.text[e-1]) {
					e--
				}
			}
		}
		if s < e {
			t.add(item{kind: ast.KindJsxText, start: s, end: e, owner: n.Parent, leaf: n})
		}
	}
	t.from = end
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\f' || c == '\v' }

// spaced sets each item's line breaks and spaces before it, and fails if
// anything but whitespace lies outside the items: what the formatter does not
// see, it would drop.
func (t *tokenizer) spaced() error {
	prev, lineStart := 0, 0
	for i := range t.items {
		it := &t.items[i]
		if it.start < prev {
			return fmt.Errorf("tokens out of order at %d", it.start)
		}
		between := t.text[prev:it.start]
		if !isWhitespace(between) {
			return fmt.Errorf("unread text at %d: %q", prev, between)
		}
		// U+2028 and U+2029 break lines too, outside strings.
		it.nl = strings.Count(between, "\n") + strings.Count(between, "\u2028") + strings.Count(between, "\u2029")
		it.space = between != ""
		if k := strings.LastIndexByte(between, '\n'); k >= 0 {
			lineStart = prev + k + 1
		}
		it.col = it.start - lineStart
		if lead := t.text[lineStart:it.start]; isWhitespace(lead) {
			it.lead = lead
		}
		if k := strings.LastIndexByte(it.text, '\n'); k >= 0 {
			lineStart = it.start + k + 1 // a comment, template or JSX text of more lines
		}
		prev = it.end
	}
	if !isWhitespace(t.text[prev:]) {
		return fmt.Errorf("unread text at %d", prev)
	}
	return nil
}

// isWhitespace is whether s is only what JavaScript reads as whitespace and
// line breaks, U+FEFF among them.
func isWhitespace(s string) bool {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' }) == ""
}

// canonical is what formatting must keep of the items: every token as it is,
// each JSX text as JSX reads it, each comment's lines, and whether a line
// break comes before each token or comment, which automatic semicolon
// insertion reads.
func canonical(items []item) []string {
	var out []string
	for i := 0; i < len(items); i++ {
		it := items[i]
		brk := ""
		if it.nl > 0 && i > 0 { // the blank lines a file starts with, it drops
			brk = "\n"
		}
		switch {
		case it.kind == ast.KindJsxText:
			parts := []string{it.text}
			for i+1 < len(items) && items[i+1].kind == ast.KindJsxText && items[i+1].leaf == it.leaf {
				i++
				parts = append(parts, items[i].text)
			}
			out = append(out, "jsx:"+strings.Join(parts, " "))
		case it.isComment():
			var lines []string
			for line := range strings.Lines(it.text) {
				lines = append(lines, strings.TrimSpace(line))
			}
			out = append(out, brk+"comment:"+strings.Join(lines, "\n"))
		default:
			out = append(out, brk+it.kind.String()+":"+it.text)
		}
	}
	return out
}
