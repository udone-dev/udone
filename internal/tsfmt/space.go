package tsfmt

import (
	"strings"

	"github.com/foalk-inc/udone/internal/tsgo/ast"
)

// spaced is whether a space goes between a and b, on one line in region top.
// Where no rule decides, the source's choice stays.
func spaced(a, b *item, top frame) bool {
	switch {
	case a.kind == ast.KindJsxText || b.kind == ast.KindJsxText || top.kind == frameJSXChildren:
		return b.space // whitespace here is JSX text, which is the program's
	case a.isComment() || b.isComment():
		return b.space
	}
	space, decided := rule(a, b)
	if !decided {
		space = b.space
	}
	return space || mustSeparate(a, b)
}

// rule is the space between a and b, when a rule decides it.
func rule(a, b *item) (space, decided bool) {
	ak, bk := a.kind, b.kind
	// Template literals: nothing inside ${ }.
	if ak == ast.KindTemplateHead || ak == ast.KindTemplateMiddle || bk == ast.KindTemplateMiddle || bk == ast.KindTemplateTail {
		return false, true
	}
	// JSX tags: <a b="c" d={e} />, </a>, {...f}.
	if s, ok := jsxRule(a, b); ok {
		return s, true
	}
	if ak == ast.KindCommaToken && bk == ast.KindCommaToken {
		return true, true // an array hole: [a, , b]
	}
	switch bk {
	case ast.KindCommaToken, ast.KindSemicolonToken, ast.KindCloseParenToken, ast.KindCloseBracketToken,
		ast.KindDotToken, ast.KindQuestionDotToken:
		return false, true
	}
	switch ak {
	case ast.KindOpenParenToken, ast.KindOpenBracketToken, ast.KindDotToken, ast.KindQuestionDotToken,
		ast.KindDotDotDotToken, ast.KindAtToken:
		return false, true
	case ast.KindCommaToken:
		return !isAngle(b), true // <T,>(x) => x
	case ast.KindSemicolonToken:
		if a.owner.Kind == ast.KindForStatement {
			return true, true // for (;;)
		}
	}
	if isPrefixOperator(a) {
		return false, true
	}
	if isPostfixOperator(b) || (bk == ast.KindExclamationToken && b.owner.Kind == ast.KindNonNullExpression) {
		return false, true
	}
	// Angle brackets of types: Array<string>, f<T>(x).
	if isAngle(a) && ak == ast.KindLessThanToken || isAngle(b) && bk == ast.KindGreaterThanToken {
		return false, true
	}
	if isAngle(b) && (isWord(a) && (!isKeyword(a) || ak == ast.KindFunctionKeyword || ak == ast.KindClassKeyword) || ak == ast.KindCloseParenToken || ak == ast.KindCloseBracketToken || isAngle(a)) {
		return false, true // f<T>, but = <T>(x) => x and return <T>(x) => x
	}
	if isAngle(a) && ak == ast.KindGreaterThanToken {
		switch bk {
		case ast.KindOpenParenToken, ast.KindOpenBracketToken,
			ast.KindNoSubstitutionTemplateLiteral, ast.KindTemplateHead: // tag<T>`x`
			return false, true
		}
		// Neither the value of <T>x, nor the ? of [A<T>?].
		return a.owner.Kind != ast.KindTypeAssertionExpression && b.owner.Kind != ast.KindOptionalType, true
	}
	// Generators: function* f(), yield* g(), *m() {}, but static *m() {}.
	if bk == ast.KindAsteriskToken && (ak == ast.KindFunctionKeyword || ak == ast.KindYieldKeyword) &&
		(ast.IsFunctionLike(b.owner) || b.owner.Kind == ast.KindYieldExpression) {
		return false, true
	}
	if ak == ast.KindAsteriskToken && (ast.IsFunctionLike(a.owner) || a.owner.Kind == ast.KindYieldExpression) {
		return a.owner.Kind != ast.KindMethodDeclaration, true
	}
	// Braces: { a }, {}.
	if ak == ast.KindOpenBraceToken {
		return bk != ast.KindCloseBraceToken, true
	}
	if bk == ast.KindCloseBraceToken {
		return true, true
	}
	if bk == ast.KindOpenBraceToken {
		return true, true
	}
	// Calls and declarations: f(x), function(x), but if (x), async (x) =>.
	if bk == ast.KindOpenParenToken {
		if isWord(a) {
			switch ak {
			case ast.KindIfKeyword, ast.KindForKeyword, ast.KindWhileKeyword, ast.KindSwitchKeyword,
				ast.KindCatchKeyword, ast.KindWithKeyword, ast.KindReturnKeyword, ast.KindTypeOfKeyword,
				ast.KindAwaitKeyword, ast.KindYieldKeyword, ast.KindVoidKeyword, ast.KindDeleteKeyword,
				ast.KindInKeyword, ast.KindOfKeyword, ast.KindInstanceOfKeyword, ast.KindCaseKeyword,
				ast.KindNewKeyword, ast.KindThrowKeyword, ast.KindAsKeyword, ast.KindElseKeyword,
				ast.KindExtendsKeyword, ast.KindKeyOfKeyword, ast.KindSatisfiesKeyword, ast.KindDefaultKeyword:
				return true, true
			case ast.KindAsyncKeyword:
				return b.owner.Kind == ast.KindArrowFunction, true
			}
			if ak == ast.KindFunctionKeyword {
				return true, true // function (x) {}
			}
			if takesArguments(b.owner) {
				return false, true
			}
		}
		switch ak {
		case ast.KindCloseParenToken, ast.KindCloseBracketToken:
			if takesArguments(b.owner) {
				return false, true
			}
		}
	}
	if bk == ast.KindOpenBracketToken {
		switch b.owner.Kind {
		case ast.KindElementAccessExpression, ast.KindArrayType, ast.KindIndexedAccessType:
			return false, true
		}
	}
	// Colons and question marks.
	if isConditional(a) || isConditional(b) {
		return true, true
	}
	if bk == ast.KindColonToken {
		return false, true
	}
	if ak == ast.KindColonToken {
		return true, true
	}
	if bk == ast.KindQuestionToken || bk == ast.KindExclamationToken && !isPrefixOperator(b) {
		return false, true // optional and definite markers: a?: T, a!: T
	}
	if ak == ast.KindQuestionToken {
		// a?: T, m?(): void, m?<T>(x: T): T
		return bk != ast.KindColonToken && bk != ast.KindOpenParenToken && !isAngle(b), true
	}
	// Mapped types' modifiers: -readonly, +readonly, -?.
	if (ak == ast.KindMinusToken || ak == ast.KindPlusToken) && a.owner.Kind == ast.KindMappedType {
		return false, true
	}
	// Operators: a + b, x = 1, (a) => b, A | B.
	if isBinary(a) || isBinary(b) {
		return true, true
	}
	// Words: return x, } else {, x as T.
	if isKeyword(a) || isKeyword(b) {
		return true, true
	}
	return false, false
}

func jsxRule(a, b *item) (space, decided bool) {
	ak, bk := a.kind, b.kind
	switch {
	case (ak == ast.KindLessThanToken || ak == ast.KindLessThanSlashToken) && a.leaf == nil && isJSXTag(a.owner):
		return false, true // <a, </
	case ak == ast.KindSlashToken && a.leaf == nil && isJSXTag(a.owner):
		return false, true // </a, />
	case bk == ast.KindSlashToken && b.leaf == nil && b.owner.Kind == ast.KindJsxSelfClosingElement:
		return true, true // <br />
	case bk == ast.KindSlashToken && b.leaf == nil && isJSXTag(b.owner):
		return false, true // </
	case bk == ast.KindGreaterThanToken && b.leaf == nil && isJSXTag(b.owner):
		return false, true
	case ak == ast.KindColonToken && a.owner.Kind == ast.KindJsxNamespacedName,
		bk == ast.KindColonToken && b.owner.Kind == ast.KindJsxNamespacedName:
		return false, true // class:name
	case ak == ast.KindEqualsToken && a.owner.Kind == ast.KindJsxAttribute,
		bk == ast.KindEqualsToken && b.owner.Kind == ast.KindJsxAttribute:
		return false, true
	case ak == ast.KindOpenBraceToken && isJSXBraces(a.owner),
		bk == ast.KindCloseBraceToken && isJSXBraces(b.owner):
		return false, true
	case bk == ast.KindOpenBraceToken && isJSXBraces(b.owner) && ak == ast.KindEqualsToken:
		return false, true
	}
	return false, false
}

func isJSXBraces(n *ast.Node) bool {
	return n.Kind == ast.KindJsxExpression || n.Kind == ast.KindJsxSpreadAttribute
}

// isAngle is whether it is < or > of type parameters or arguments.
func isAngle(it *item) bool {
	if it.leaf != nil || (it.kind != ast.KindLessThanToken && it.kind != ast.KindGreaterThanToken) {
		return false
	}
	return !isJSXTag(it.owner)
}

func isPrefixOperator(it *item) bool {
	if it.owner.Kind != ast.KindPrefixUnaryExpression || it.leaf != nil {
		return false
	}
	switch it.kind {
	case ast.KindPlusToken, ast.KindMinusToken, ast.KindTildeToken, ast.KindExclamationToken,
		ast.KindPlusPlusToken, ast.KindMinusMinusToken:
		return true
	}
	return false
}

func isPostfixOperator(it *item) bool {
	return it.owner.Kind == ast.KindPostfixUnaryExpression && it.leaf == nil &&
		(it.kind == ast.KindPlusPlusToken || it.kind == ast.KindMinusMinusToken)
}

func isConditional(it *item) bool {
	if it.kind != ast.KindQuestionToken && it.kind != ast.KindColonToken {
		return false
	}
	return it.owner.Kind == ast.KindConditionalExpression || it.owner.Kind == ast.KindConditionalType
}

// isBinary is whether it is a binary operator, an assignment's =, an arrow,
// or | and & of types.
func isBinary(it *item) bool {
	switch it.kind {
	case ast.KindEqualsGreaterThanToken:
		return true
	case ast.KindEqualsToken:
		return it.owner.Kind != ast.KindJsxAttribute
	case ast.KindBarToken, ast.KindAmpersandToken:
		if it.owner.Kind == ast.KindUnionType || it.owner.Kind == ast.KindIntersectionType {
			return true
		}
	}
	if it.leaf == nil || it.owner.Kind != ast.KindBinaryExpression {
		return false
	}
	// The operator of a binary expression: a token, or the keyword in or
	// instanceof, but not an operand that is a keyword, as this.
	return it.kind == ast.KindInKeyword || it.kind == ast.KindInstanceOfKeyword ||
		ast.IsTokenKind(it.kind) && !ast.IsKeywordKind(it.kind)
}

// takesArguments is whether ( of n opens arguments or parameters.
func takesArguments(n *ast.Node) bool {
	switch n.Kind {
	case ast.KindCallExpression, ast.KindNewExpression, ast.KindDecorator,
		ast.KindFunctionDeclaration, ast.KindFunctionExpression, ast.KindMethodDeclaration,
		ast.KindConstructor, ast.KindGetAccessor, ast.KindSetAccessor, ast.KindMethodSignature,
		ast.KindCallSignature, ast.KindConstructSignature, ast.KindFunctionType, ast.KindConstructorType,
		ast.KindArrowFunction, ast.KindImportType:
		return true
	}
	return false
}

func isKeyword(it *item) bool {
	if !ast.IsKeywordKind(it.kind) {
		return false
	}
	switch it.kind {
	case ast.KindThisKeyword, ast.KindSuperKeyword, ast.KindTrueKeyword, ast.KindFalseKeyword,
		ast.KindNullKeyword, ast.KindImportKeyword:
		return false // values, spaced as names are
	}
	return true
}

// isWord is whether it is a name or keyword.
func isWord(it *item) bool {
	return it.kind == ast.KindIdentifier || ast.IsKeywordKind(it.kind)
}

// mustSeparate is whether a and b would read as other tokens without a space.
func mustSeparate(a, b *item) bool {
	x, y := a.text[len(a.text)-1], b.text[0]
	switch {
	case isWordByte(x) && isWordByte(y):
		return true
	case (x == '+' || x == '-') && y == x:
		return true
	case x == '/' && (y == '/' || y == '*'):
		return true
	case x == '<' && y == '!':
		return true
	case a.kind == ast.KindNumericLiteral && y == '.':
		// 1 .x, as 1.x reads the dot as the number's; 1.5.x and 0xf.x do not.
		return !strings.ContainsAny(a.text, ".eExXoObB")
	}
	return false
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c == '#' || c >= 0x80 ||
		'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}
