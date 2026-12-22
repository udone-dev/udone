package compat

import (
	"strings"
)

// importKind is how a module imports a specifier, as esbuild tells its
// plugins.
type importKind int

const (
	staticImport  importKind = iota // import … from "x", import "x", export … from "x"
	dynamicImport                   // import("x")
)

// specifierRef is a specifier a module imports, where it is written.
type specifierRef struct {
	start, end int    // of the string literal, quotes included
	path       string // its value
	kind       importKind
	attributes bool // with { … } or assert { … } follows it
}

// scanImports finds the specifiers that code, a module a compiler wrote,
// imports and exports from, and import() with a string, as esbuild finds
// them, without parsing the module: it reads its tokens far enough to tell
// strings, template literals, comments and regular expressions apart. It
// reports false where it cannot be sure, or where esbuild would make more
// of the module than its imports, as of require() or module.exports, and
// the module is then left to esbuild.
func scanImports(code string) ([]specifierRef, bool) {
	l := lexer{code: code}
	if strings.HasPrefix(code, "#!") {
		l.skipLine()
	}
	if !l.run() {
		return nil, false
	}
	return l.refs, true
}

// Specifier is a specifier a module imports: Path, written in
// code[Start:End], quotes included.
type Specifier struct {
	Start, End int
	Path       string
}

// Specifiers is scanImports for other packages: the specifiers that code,
// a module esbuild wrote, imports, exports from and import()s with a
// string, read by its tokens, so text in a string is none. It reports
// false where it cannot be sure, as of a module that names require or
// module.
func Specifiers(code string) ([]Specifier, bool) {
	refs, ok := scanImports(code)
	if !ok {
		return nil, false
	}
	specs := make([]Specifier, len(refs))
	for i, ref := range refs {
		specs[i] = Specifier{Start: ref.start, End: ref.end, Path: ref.path}
	}
	return specs, true
}

// lexer reads a module's tokens for scanImports.
type lexer struct {
	code string
	i    int
	refs []specifierRef
	// regexOK says whether a / here starts a regular expression, by the
	// token before it.
	regexOK bool
	// lastDot says the token before is ., ?. or #, after which a word is a
	// property's name.
	lastDot bool
	// lastWord is the word before, when that is the token before.
	lastWord string
	// stack holds the brackets open, and the template literals whose ${ is.
	stack []opener
}

// opener is an open bracket, or a template literal's ${.
type opener struct {
	char byte // '(', '[', '{' or '$'
	// regexAfter says whether a / after its closing bracket starts a
	// regular expression: after the ) of if (…) and the } of a block.
	regexAfter bool
}

// keywordsBeforeExpression are the words after which a / starts a regular
// expression.
var keywordsBeforeExpression = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true, "delete": true,
	"void": true, "throw": true, "case": true, "do": true, "else": true, "yield": true, "await": true, "extends": true,
}

// keywordsBeforeCondition are the words whose (…) a regular expression may
// follow, as in if (a) /x/.test(b).
var keywordsBeforeCondition = map[string]bool{"if": true, "while": true, "for": true, "with": true}

func (l *lexer) run() bool {
	l.regexOK = true
	for l.i < len(l.code) {
		c := l.code[l.i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			l.i++
		case c == '/' && l.at("//"):
			l.skipLine()
		case c == '/' && l.at("/*"):
			if !l.skipBlockComment() {
				return false
			}
		case c == '/' && l.regexOK:
			if !l.skipRegex() {
				return false
			}
			l.value()
		case c == '"' || c == '\'':
			if _, _, ok := l.readString(); !ok {
				return false
			}
			l.value()
		case c == '`':
			l.i++
			if !l.template() {
				return false
			}
		case isWordByte(c) || c == '#':
			start := l.i
			l.i++
			for l.i < len(l.code) && isWordByte(l.code[l.i]) {
				l.i++
			}
			if !l.word(start, l.code[start:l.i]) {
				return false
			}
		default:
			if !l.punctuator(c) {
				return false
			}
		}
	}
	return len(l.stack) == 0
}

// value notes a token after which a / divides.
func (l *lexer) value() {
	l.regexOK, l.lastDot, l.lastWord = false, false, ""
}

// word reads the word code[start:l.i], which may be a number, and the
// import or export it starts.
func (l *lexer) word(start int, w string) bool {
	afterDot := l.lastDot
	l.value()
	if c := w[0]; c >= '0' && c <= '9' || c == '#' {
		return true
	}
	if afterDot {
		return true // a property, such as x.import
	}
	l.lastWord = w
	l.regexOK = keywordsBeforeExpression[w]
	switch w {
	case "import":
		return l.importAfter()
	case "export":
		return l.exportAfter()
	case "require", "module", "exports":
		// esbuild bundles what require() loads, and wraps a CommonJS
		// module; leave such a module to it.
		return false
	}
	return true
}

// importAfter reads what follows the word import.
func (l *lexer) importAfter() bool {
	j := l.skipSpace(l.i)
	if j >= len(l.code) {
		return false
	}
	switch l.code[j] {
	case '.', ':':
		return true // import.meta, or a property named import
	case '(':
		return l.dynamicImport(j)
	case '"', '\'':
		l.i = j
		return l.specifier(staticImport)
	}
	// The names it imports, then from and the specifier.
	for {
		if j = l.skipSpace(j); j >= len(l.code) {
			return false
		}
		switch c := l.code[j]; {
		case c == '{':
			end, ok := l.names(j)
			if !ok {
				return false
			}
			j = end
		case c == '*' || c == ',':
			j++
		case isWordByte(c):
			k := j
			for k < len(l.code) && isWordByte(l.code[k]) {
				k++
			}
			if l.code[j:k] == "from" {
				if k = l.skipSpace(k); k < len(l.code) && (l.code[k] == '"' || l.code[k] == '\'') {
					l.i = k
					return l.specifier(staticImport)
				}
			}
			j = k
		default:
			return false
		}
	}
}

// exportAfter reads what follows the word export: from and a specifier
// after * or the names it exports, or else the declaration it exports, read
// as the rest of the module.
func (l *lexer) exportAfter() bool {
	j := l.skipSpace(l.i)
	if j >= len(l.code) {
		return false
	}
	switch l.code[j] {
	case '*':
		j = l.skipSpace(j + 1)
		if l.wordAt(j, "as") {
			j = l.skipSpace(j + 2)
			if j < len(l.code) && (l.code[j] == '"' || l.code[j] == '\'') {
				l.i = j
				if _, _, ok := l.readString(); !ok {
					return false
				}
				j = l.i
			} else {
				for j < len(l.code) && isWordByte(l.code[j]) {
					j++
				}
			}
			j = l.skipSpace(j)
		}
	case '{':
		end, ok := l.names(j)
		if !ok {
			return false
		}
		l.i = end
		l.value() // what follows the names is a new statement or from
		j = l.skipSpace(end)
		if !l.wordAt(j, "from") {
			l.regexOK = true
			return true
		}
	default:
		return true
	}
	if !l.wordAt(j, "from") {
		return false
	}
	j = l.skipSpace(j + len("from"))
	if j >= len(l.code) || l.code[j] != '"' && l.code[j] != '\'' {
		return false
	}
	l.i = j
	return l.specifier(staticImport)
}

// dynamicImport reads import( at j: a string alone in it is a specifier;
// anything else is read as the rest of the module.
func (l *lexer) dynamicImport(j int) bool {
	k := l.skipSpace(j + 1)
	if k >= len(l.code) {
		return false
	}
	switch l.code[k] {
	case '"', '\'':
		l.i = k
		path, ok := l.readSpecifier()
		if !ok {
			return false
		}
		end := l.i
		after := l.skipSpace(end)
		if after >= len(l.code) || l.code[after] != ')' {
			return false // attributes, or more than a string
		}
		l.refs = append(l.refs, specifierRef{start: k, end: end, path: path, kind: dynamicImport})
		l.i = after + 1
		l.value()
		return true
	case '`':
		end := strings.IndexByte(l.code[k+1:], '`')
		if end < 0 {
			return false
		}
		literal := l.code[k+1 : k+1+end]
		if strings.ContainsAny(literal, "$\\") {
			return false // esbuild may read it as a string; leave it to esbuild
		}
		l.i = k + 1 + end + 1
		after := l.skipSpace(l.i)
		if after >= len(l.code) || l.code[after] != ')' {
			return false
		}
		l.refs = append(l.refs, specifierRef{start: k, end: l.i, path: literal, kind: dynamicImport})
		l.i = after + 1
		l.value()
		return true
	}
	// import(expression): esbuild leaves it as it is.
	l.i = j
	return true
}

// specifier reads the string at l.i, the specifier of an import or export
// declaration, and the attributes after it.
func (l *lexer) specifier(kind importKind) bool {
	start := l.i
	path, ok := l.readSpecifier()
	if !ok {
		return false
	}
	ref := specifierRef{start: start, end: l.i, path: path, kind: kind}
	j := l.skipSpace(l.i)
	if l.wordAt(j, "with") || l.wordAt(j, "assert") {
		if k := l.skipSpace(j + 4 + 2*boolInt(l.wordAt(j, "assert"))); k < len(l.code) && l.code[k] == '{' {
			ref.attributes = true
		}
	}
	l.refs = append(l.refs, ref)
	l.value()
	l.regexOK = true // a statement ends here
	return true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// names skips the braces of the names an import or export lists, which
// hold words, commas and strings, from the { at j, returning where they end.
func (l *lexer) names(j int) (int, bool) {
	for j++; ; {
		if j = l.skipSpace(j); j >= len(l.code) {
			return 0, false
		}
		switch c := l.code[j]; {
		case c == '}':
			return j + 1, true
		case c == ',':
			j++
		case c == '"' || c == '\'':
			l.i = j
			if _, _, ok := l.readString(); !ok {
				return 0, false
			}
			j = l.i
		case isWordByte(c):
			for j < len(l.code) && isWordByte(l.code[j]) {
				j++
			}
		default:
			return 0, false
		}
	}
}

// punctuator reads the punctuator that starts with c.
func (l *lexer) punctuator(c byte) bool {
	lastWord := l.lastWord
	l.lastDot, l.lastWord = false, ""
	switch c {
	case '(':
		l.stack = append(l.stack, opener{char: '(', regexAfter: keywordsBeforeCondition[lastWord]})
		l.regexOK = true
	case '[':
		l.stack = append(l.stack, opener{char: '['})
		l.regexOK = true
	case '{':
		l.stack = append(l.stack, opener{char: '{', regexAfter: l.blockAt(lastWord)})
		l.regexOK = true
	case ')', ']', '}':
		if len(l.stack) == 0 {
			return false
		}
		open := l.stack[len(l.stack)-1]
		l.stack = l.stack[:len(l.stack)-1]
		switch {
		case open.char == '$' && c == '}':
			l.i++
			return l.template()
		case open.char != map[byte]byte{')': '(', ']': '[', '}': '{'}[c]:
			return false
		}
		l.regexOK = open.regexAfter
	case '.':
		if l.i+1 < len(l.code) && l.code[l.i+1] >= '0' && l.code[l.i+1] <= '9' {
			for l.i++; l.i < len(l.code) && (isWordByte(l.code[l.i]) || l.code[l.i] == '.'); l.i++ {
			}
			l.value()
			return true
		}
		if l.at("...") {
			l.i += 3
			l.regexOK = true
			return true
		}
		l.lastDot = true
		l.regexOK = false
	case '?':
		// ?.5 is ? and .5.
		if l.at("?.") && (l.i+2 >= len(l.code) || l.code[l.i+2] < '0' || l.code[l.i+2] > '9') {
			l.i += 2
			l.lastDot = true
			l.regexOK = false
			return true
		}
		l.regexOK = true
	case '+', '-':
		if l.i+1 < len(l.code) && l.code[l.i+1] == c {
			// x++ / y divides; ++/re/ is not JavaScript.
			l.i += 2
			l.regexOK = false
			return true
		}
		l.regexOK = true
	default:
		l.regexOK = true
	}
	l.i++
	return true
}

// blockAt reports whether the { at l.i opens a block, or a class's or a
// function's body, after which a / starts a regular expression, and not an
// object literal, after which it divides. lastWord is the word before it.
// A block follows a statement, a word, a ) or =>; an object literal follows
// an operator, or a keyword that an expression follows.
func (l *lexer) blockAt(lastWord string) bool {
	if lastWord != "" {
		return !keywordsBeforeExpression[lastWord] || lastWord == "else" || lastWord == "do"
	}
	j := l.i - 1
	for j >= 0 && strings.IndexByte(" \t\n\r", l.code[j]) >= 0 {
		j--
	}
	if j < 0 {
		return true
	}
	switch c := l.code[j]; {
	case c == ')' || c == ';' || c == '{' || c == '}' || isWordByte(c):
		return true
	case c == '>':
		return j > 0 && l.code[j-1] == '='
	}
	return false
}

// template reads a template literal from after its ` or }, up to its end or
// its next ${.
func (l *lexer) template() bool {
	for l.i < len(l.code) {
		switch l.code[l.i] {
		case '\\':
			l.i += 2
		case '`':
			l.i++
			l.value()
			return true
		case '$':
			if l.at("${") {
				l.i += 2
				l.stack = append(l.stack, opener{char: '$'})
				l.regexOK, l.lastDot, l.lastWord = true, false, ""
				return true
			}
			l.i++
		default:
			l.i++
		}
	}
	return false
}

// readString reads the string literal at l.i. It returns its value, but
// not that of a string with an escape, which it does not unescape: escaped
// is then true.
func (l *lexer) readString() (value string, escaped, ok bool) {
	quote := l.code[l.i]
	for j := l.i + 1; j < len(l.code); j++ {
		switch l.code[j] {
		case quote:
			if !escaped {
				value = l.code[l.i+1 : j]
			}
			l.i = j + 1
			return value, escaped, true
		case '\\':
			escaped = true
			if j++; j+1 < len(l.code) && l.code[j] == '\r' && l.code[j+1] == '\n' {
				j++
			}
		case '\n', '\r':
			return "", false, false
		}
	}
	return "", false, false
}

// readSpecifier reads the string literal at l.i, a specifier: one with an
// escape is not read.
func (l *lexer) readSpecifier() (string, bool) {
	value, escaped, ok := l.readString()
	return value, ok && !escaped
}

// skipRegex reads the regular expression at l.i, with its flags.
func (l *lexer) skipRegex() bool {
	class := false
	for j := l.i + 1; j < len(l.code); j++ {
		switch l.code[j] {
		case '\\':
			j++
		case '[':
			class = true
		case ']':
			class = false
		case '\n', '\r':
			return false
		case '/':
			if class {
				continue
			}
			for j++; j < len(l.code) && isWordByte(l.code[j]); j++ {
			}
			l.i = j
			return true
		}
	}
	return false
}

func (l *lexer) skipLine() {
	if end := strings.IndexAny(l.code[l.i:], "\n\r"); end >= 0 {
		l.i += end
	} else {
		l.i = len(l.code)
	}
}

func (l *lexer) skipBlockComment() bool {
	end := strings.Index(l.code[l.i+2:], "*/")
	if end < 0 {
		return false
	}
	l.i += 2 + end + 2
	return true
}

// skipSpace returns where the first token from j starts, past spaces and
// comments.
func (l *lexer) skipSpace(j int) int {
	for j < len(l.code) {
		switch c := l.code[j]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			j++
		case strings.HasPrefix(l.code[j:], "//"):
			end := strings.IndexAny(l.code[j:], "\n\r")
			if end < 0 {
				return len(l.code)
			}
			j += end
		case strings.HasPrefix(l.code[j:], "/*"):
			end := strings.Index(l.code[j+2:], "*/")
			if end < 0 {
				return len(l.code)
			}
			j += 2 + end + 2
		default:
			return j
		}
	}
	return j
}

func (l *lexer) at(s string) bool {
	return strings.HasPrefix(l.code[l.i:], s)
}

// wordAt reports whether the word w is at j, and not the start of a longer
// one.
func (l *lexer) wordAt(j int, w string) bool {
	return strings.HasPrefix(l.code[j:], w) && (j+len(w) == len(l.code) || !isWordByte(l.code[j+len(w)]))
}

// isWordByte reports whether c may be in a word: a name, a keyword or a
// number. A byte of a character beyond ASCII is taken to be, as is the \ of
// an escape in a name.
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c == '\\' || c >= 0x80
}
