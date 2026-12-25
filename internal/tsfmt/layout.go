package tsfmt

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/foalk-inc/udone/internal/tsgo/ast"
	"github.com/foalk-inc/udone/internal/tsgo/scanner"
)

// frameKind is what opened an indented region.
type frameKind int

const (
	frameFile        frameKind = iota
	frameParen                 // ( )
	frameBracket               // [ ]
	frameBrace                 // { }
	frameAngle                 // < > of type parameters and arguments
	frameTemplate              // ${ }
	frameJSXTag                // the attributes of <tag ...>
	frameJSXChildren           // between <tag> and </tag>
	frameCase                  // the statements of case x:
)

// frame is an indented region: what is in it is at level.
type frame struct {
	kind  frameKind
	level int
	owner *ast.Node // the node whose items are the region's elements
	end   int       // for frameCase: where the clause ends
}

// layout writes the items, deciding each line's indentation and the spaces
// between the tokens on a line. Each item stays on its source line, so a
// line of the output is a line of the source.
func layout(items []item) string {
	if len(items) == 0 {
		return ""
	}
	l := &layouter{
		items:  items,
		frames: []frame{{kind: frameFile, owner: root(items[0].owner)}},
		levels: map[int]int{},
		firsts: map[int]int{},
	}
	return l.run()
}

type layouter struct {
	items  []item
	frames []frame
	levels map[int]int // the indentation of each source line written
	firsts map[int]int // where each source line's first item starts
	lines  []int       // where each source line starts
}

func (l *layouter) run() string {
	text := fileText(l.frames[0].owner)
	l.lines = []int{0}
	for i, r := range text {
		if r == '\n' || r == '\u2028' || r == '\u2029' {
			l.lines = append(l.lines, i+utf8.RuneLen(r))
		}
	}
	var b strings.Builder
	lineLevel, col := 0, 0
	opened := false // the item before opened a region
	for i := range l.items {
		it := &l.items[i]
		for len(l.frames) > 1 && l.top().kind == frameCase && it.start >= l.top().end {
			l.frames = l.frames[:len(l.frames)-1]
		}
		top := l.top()
		closes := closesFrame(it, top)
		switch {
		case i == 0 || it.nl > 0:
			lineLevel = 0
			if i > 0 {
				breaks := min(it.nl, 2)
				if opened || closes {
					breaks = 1
				}
				lineLevel = l.levelOf(i, top, closes)
				b.WriteString(strings.Repeat("\n", breaks))
				b.WriteString(strings.Repeat(indent, lineLevel))
			}
			l.levels[l.lineOf(it.start)] = lineLevel
			l.firsts[l.lineOf(it.start)] = it.start
			col = lineLevel * len(indent)
		case spaced(&l.items[i-1], it, top):
			b.WriteByte(' ')
			col++
		}
		text := textOf(it, col)
		b.WriteString(text)
		if last := l.lineOf(it.end); last != l.lineOf(it.start) {
			l.levels[last] = lineLevel // the line a template ends on, which no item starts
		}
		if k := strings.LastIndexByte(text, '\n'); k >= 0 {
			col = len(text) - k - 1
		} else {
			col += len(text)
		}
		if closes {
			l.frames = l.frames[:len(l.frames)-1]
		}
		opened = false
		if f, ok := opensFrame(it); ok {
			f.level = lineLevel + 1
			if a := bodyOf(it); a != nil {
				// A body is one level in from its declaration, wherever its
				// signature ends: function f(): | A | B {
				f.level = min(lineLevel, l.levelAt(a)) + 1
			}
			l.frames = append(l.frames, f)
			opened = true
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func (l *layouter) top() frame { return l.frames[len(l.frames)-1] }

// lineOf is the source line that pos is on.
func (l *layouter) lineOf(pos int) int {
	return sort.Search(len(l.lines), func(i int) bool { return l.lines[i] > pos }) - 1
}

// textOf is the item's text as written at column newCol: a comment loses
// its trailing whitespace, and a block comment's later lines move with its
// first, whose indentation, be it of tabs, they lose for the new one.
func textOf(it *item, newCol int) string {
	if it.kind == ast.KindSingleLineCommentTrivia {
		return strings.TrimRight(it.text, " \t")
	}
	if it.kind != ast.KindMultiLineCommentTrivia || !strings.Contains(it.text, "\n") {
		return it.text
	}
	oldCol := it.col
	delta := newCol - oldCol
	lines := strings.Split(it.text, "\n")
	for j := 1; j < len(lines); j++ {
		line := strings.TrimRight(lines[j], " \t")
		rest, indented := strings.CutPrefix(line, it.lead)
		switch {
		case it.lead != "" && indented:
			line = strings.Repeat(" ", newCol) + rest
		case delta > 0 && line != "":
			line = strings.Repeat(" ", delta) + line
		case delta < 0:
			cut := 0
			for cut < -delta && cut < len(line) && (line[cut] == ' ' || line[cut] == '\t') {
				cut++
			}
			line = line[cut:]
		}
		lines[j] = line
	}
	return strings.Join(lines, "\n")
}

// opensFrame is the region the item opens, if it opens one.
func opensFrame(it *item) (frame, bool) {
	switch it.kind {
	case ast.KindJsxOpeningFragment: // <>, one token
		return frame{kind: frameJSXChildren, owner: it.owner}, true
	case ast.KindOpenParenToken:
		return frame{kind: frameParen, owner: it.owner}, true
	case ast.KindOpenBracketToken:
		return frame{kind: frameBracket, owner: it.owner}, true
	case ast.KindOpenBraceToken:
		return frame{kind: frameBrace, owner: it.owner}, true
	case ast.KindTemplateHead, ast.KindTemplateMiddle:
		return frame{kind: frameTemplate, owner: it.owner}, true
	case ast.KindLessThanToken:
		if it.leaf != nil {
			return frame{}, false // a comparison
		}
		if isJSXTagToken(it) {
			if it.owner.Kind == ast.KindJsxClosingElement {
				return frame{}, false
			}
			return frame{kind: frameJSXTag, owner: it.owner}, true
		}
		return frame{kind: frameAngle, owner: it.owner}, true
	case ast.KindGreaterThanToken:
		if isJSXTagToken(it) && it.owner.Kind == ast.KindJsxOpeningElement {
			return frame{kind: frameJSXChildren, owner: it.owner.Parent}, true
		}
	case ast.KindColonToken:
		if it.leaf == nil && (it.owner.Kind == ast.KindCaseClause || it.owner.Kind == ast.KindDefaultClause) {
			return frame{kind: frameCase, owner: it.owner, end: it.owner.End()}, true
		}
	}
	return frame{}, false
}

// closesFrame is whether the item ends the region top.
func closesFrame(it *item, top frame) bool {
	switch it.kind {
	case ast.KindJsxClosingFragment: // </>, one token
		return top.kind == frameJSXChildren
	case ast.KindCloseParenToken:
		return top.kind == frameParen
	case ast.KindCloseBracketToken:
		return top.kind == frameBracket
	case ast.KindCloseBraceToken:
		return top.kind == frameBrace
	case ast.KindTemplateMiddle, ast.KindTemplateTail:
		return top.kind == frameTemplate
	case ast.KindGreaterThanToken:
		if it.leaf != nil {
			return false
		}
		if isJSXTagToken(it) {
			return top.kind == frameJSXTag && it.owner.Kind != ast.KindJsxSelfClosingElement && it.owner.Kind != ast.KindJsxClosingElement
		}
		return top.kind == frameAngle
	case ast.KindSlashToken:
		return it.leaf == nil && it.owner.Kind == ast.KindJsxSelfClosingElement && top.kind == frameJSXTag
	case ast.KindLessThanToken, ast.KindLessThanSlashToken:
		return it.leaf == nil && it.owner.Kind == ast.KindJsxClosingElement && top.kind == frameJSXChildren
	}
	return false
}

func isJSXTag(n *ast.Node) bool {
	switch n.Kind {
	case ast.KindJsxOpeningElement, ast.KindJsxSelfClosingElement, ast.KindJsxClosingElement:
		return true
	}
	return false
}

// isJSXTagToken is whether it, a token with no node of its own, is one of a
// JSX tag's own: not the < > of the tag's type arguments, <Table<Row> />,
// which lie between its name and its attributes.
func isJSXTagToken(it *item) bool {
	if it.leaf != nil || !isJSXTag(it.owner) {
		return false
	}
	var name, attributes *ast.Node
	switch it.owner.Kind {
	case ast.KindJsxOpeningElement:
		e := it.owner.AsJsxOpeningElement()
		name, attributes = e.TagName, e.Attributes
	case ast.KindJsxSelfClosingElement:
		e := it.owner.AsJsxSelfClosingElement()
		name, attributes = e.TagName, e.Attributes
	default:
		return true
	}
	return it.start < name.End() || it.start >= attributes.Pos()
}

// levelOf is the indentation of a line that starts with item i, in region
// top.
func (l *layouter) levelOf(i int, top frame, closes bool) int {
	it := &l.items[i]
	switch {
	case closes:
		return top.level - 1
	case it.isComment():
		// As the line it comments on.
		for j := i + 1; j < len(l.items); j++ {
			next := &l.items[j]
			if next.isComment() {
				continue
			}
			if closesFrame(next, top) {
				return top.level
			}
			return l.levelOf(j, top, false)
		}
		return top.level
	case startsElement(it, top):
		return top.level
	}
	switch it.kind {
	case ast.KindElseKeyword, ast.KindFinallyKeyword:
		return l.levelAt(it.owner)
	case ast.KindCatchKeyword:
		return l.levelAt(it.owner.Parent)
	case ast.KindSemicolonToken:
		if it.owner.Kind != ast.KindForStatement {
			return l.levelAt(it.owner) // ends a statement begun above
		}
	case ast.KindWhileKeyword:
		if it.owner.Kind == ast.KindDoStatement {
			return l.levelAt(it.owner)
		}
	}
	return max(l.continued(it), top.level)
}

// levelAt is the indentation of the line n starts on.
func (l *layouter) levelAt(n *ast.Node) int { return l.levels[l.lineOf(tokenStart(n))] }

// continued is the indentation of a line that continues an element: one
// more than the line where the innermost node it is part of starts. A chain
// of &&, || or ??, of union or intersection members, or of any operator in
// a value given a name (const x =), that starts a line keeps that line's
// indentation, and a chain of conditionals
// (a ? b : c ? d : e) continues the first.
func (l *layouter) continued(it *item) int {
	line := l.lineOf(it.start)
	n := it.leaf
	if n == nil {
		n = it.owner
	}
	for n != nil && l.lineOf(afterDecorators(n)) >= line {
		n = n.Parent
	}
	if n == nil {
		return 0
	}
	for n.Kind == ast.KindConditionalExpression && n.Parent != nil && n.Parent.Kind == ast.KindConditionalExpression &&
		n.Parent.AsConditionalExpression().WhenFalse == n {
		n = n.Parent
	}
	start := tokenStart(n)
	base := l.levels[l.lineOf(start)]
	if isChain(n) && l.firsts[l.lineOf(start)] == start {
		return base
	}
	if isCondition(n) {
		return base + 2 // deeper than the branches: a &&\n    b\n  ? c\n  : d
	}
	return base + 1
}

// afterDecorators is where n starts but for the decorators that begin it:
// a declaration on the line after its @decorator lines continues none of
// them.
func afterDecorators(n *ast.Node) int {
	end := -1
	if mods := n.Modifiers(); mods != nil {
		for _, m := range mods.Nodes {
			if m.Kind != ast.KindDecorator {
				break
			}
			end = m.End()
		}
	}
	if end < 0 {
		return tokenStart(n)
	}
	return scanner.SkipTrivia(fileText(n), end)
}

// isCondition is whether n is the condition of a conditional expression, or
// in parentheses that are.
func isCondition(n *ast.Node) bool {
	for n.Parent != nil && n.Parent.Kind == ast.KindParenthesizedExpression {
		n = n.Parent
	}
	p := n.Parent
	return p != nil && p.Kind == ast.KindConditionalExpression && p.AsConditionalExpression().Condition == n
}

// bodyOf is the declaration whose body the item opens, if it is the { of a
// function's or a class's body.
func bodyOf(it *item) *ast.Node {
	if it.kind != ast.KindOpenBraceToken || it.leaf != nil {
		return nil
	}
	switch it.owner.Kind {
	case ast.KindClassDeclaration, ast.KindClassExpression, ast.KindInterfaceDeclaration, ast.KindEnumDeclaration:
		return it.owner
	case ast.KindBlock:
		if p := it.owner.Parent; p != nil && ast.IsFunctionLike(p) {
			return p
		}
	}
	return nil
}

// isChain is whether n is a chain of logical operators, or of union or
// intersection members.
func isChain(n *ast.Node) bool {
	switch n.Kind {
	case ast.KindUnionType, ast.KindIntersectionType:
		return true
	case ast.KindBinaryExpression:
		switch n.AsBinaryExpression().OperatorToken.Kind {
		case ast.KindAmpersandAmpersandToken, ast.KindBarBarToken, ast.KindQuestionQuestionToken:
			return true
		}
		// Any chain that is the value given a name: const x =
		switch p := n.Parent; p.Kind {
		case ast.KindVariableDeclaration, ast.KindPropertyDeclaration, ast.KindPropertyAssignment:
			return true
		case ast.KindBinaryExpression:
			return ast.IsAssignmentOperator(p.AsBinaryExpression().OperatorToken.Kind) && p.AsBinaryExpression().Right == n
		}
	}
	return false
}

// startsElement is whether it is the first token of one of the region's
// elements: a statement, member, property, argument, attribute, child.
func startsElement(it *item, top frame) bool {
	n := it.leaf
	if n == nil {
		if tokenStart(it.owner) != it.start {
			return false
		}
		n = it.owner
	}
	// A declaration starts at its first decorator, and again at the token
	// after its decorators' lines.
	for n.Parent != nil && n.Parent != top.owner && (tokenStart(n.Parent) == it.start || afterDecorators(n.Parent) == it.start) {
		n = n.Parent
	}
	p := n.Parent
	switch {
	case p == nil:
		return top.kind == frameFile
	case p == top.owner:
		return true
	case p.Kind == ast.KindJsxAttributes && p.Parent == top.owner:
		return true
	case top.kind == frameTemplate && p.Kind == ast.KindTemplateSpan:
		return true
	}
	return false
}

func tokenStart(n *ast.Node) int {
	if n.Kind == ast.KindJsxText {
		return n.Pos()
	}
	return scanner.SkipTrivia(fileText(n), n.Pos())
}

// fileText is the text of the file n is in.
func fileText(n *ast.Node) string { return root(n).AsSourceFile().Text() }

// root is the source file n is in.
func root(n *ast.Node) *ast.Node {
	for n.Parent != nil {
		n = n.Parent
	}
	return n
}
