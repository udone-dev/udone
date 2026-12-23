package prerender

import (
	"errors"
	"fmt"
	"html"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/tdewolff/parse/v2"
	htmllex "github.com/tdewolff/parse/v2/html"
)

// pageLink is the path of the page a link of the app at the URL at, an
// origin and the path the app is served at, if any, points at, as the
// browser resolved it, such as "/about", relative to the app's path: a link
// to another origin or out of that path, or to a file of a kind that is not
// a page, such as /logo.svg, is none. The path is escaped as in a URL; its
// query and fragment are left out, so a link to a part of a page is a link
// to the page.
func pageLink(href, at string) (string, bool) {
	u, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	p, ok := within(u.Scheme+"://"+u.Host+u.EscapedPath(), at)
	if !ok {
		return "", false
	}
	return pagePath(p)
}

// within is the path of the URL or path s below root, from "/": "/a" of
// "/app/a" below "/app", and "/" of "/app" itself. A path that root is only
// the start of, as "/apple", is not within it.
func within(s, root string) (string, bool) {
	p, ok := strings.CutPrefix(s, root)
	if !ok || (p != "" && p[0] != '/') {
		return "", false
	}
	if p == "" {
		p = "/"
	}
	return p, true
}

// pagePath is p as udone renders it: absolute, cleaned, without a trailing
// slash or index.html. A path whose last part has an extension other than
// .html is a file's, not a page's.
func pagePath(p string) (string, bool) {
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	p = path.Clean(p)
	if path.Base(p) == "index.html" {
		p = path.Dir(p)
	}
	if ext := path.Ext(p); ext != "" && ext != ".html" {
		return "", false
	}
	return p, true
}

// outputFile is the file, relative to the output and slash-separated, that
// holds the page at p, as pagePath gives it, where a static host looks for
// it: index.html for /, about/index.html for /about, 404.html for /404, which
// a host answers a path that has no file with, and the file itself for a path
// that ends in .html. Only the /404 at the top is that page: /posts/404 may
// be a post. depth is how many directories below the output the file is.
func outputFile(p string) (file string, depth int, err error) {
	if p == "/" {
		return "index.html", 0, nil
	}
	if p == "/404" {
		return "404.html", 0, nil
	}
	decoded, err := url.PathUnescape(p)
	if err != nil {
		return "", 0, err
	}
	segments := strings.Split(strings.TrimPrefix(decoded, "/"), "/")
	for _, s := range segments {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `<>:"\|?*`) || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' }) {
			return "", 0, fmt.Errorf("%s cannot be a file's path", p)
		}
	}
	if path.Ext(decoded) == ".html" {
		return strings.TrimPrefix(decoded, "/"), len(segments) - 1, nil
	}
	return strings.TrimPrefix(decoded, "/") + "/index.html", len(segments), nil
}

// shell is the built index.html, which every page starts as.
type shell struct {
	page   string
	mounts []string // the ids of the elements the app renders into
	// inPlace says that the app draws in place of what those elements hold
	// (see Options.RendersInPlace).
	inPlace bool
}

// A URL with a scheme, or one that a page anywhere resolves alike.
var absoluteURL = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|/|#|\?|$)`)

// errNoMount is the error of an index.html with no element to render into.
var errNoMount = errors.New(`index.html has no empty element with an id for the app to render into, as <div id="root"></div>`)

// mountSpan is an empty element inside <body> with an id, as <div id="root"></div>.
type mountSpan struct {
	id         string
	openEnd    int // byte offset right after the opening tag's ">"
	closeStart int // byte offset of the closing tag's "<"
}

// findMounts finds the empty elements with an id inside page's <body>,
// skipping comments, script, template, textarea and style. hasBody is false
// when page has no <body> start tag.
func findMounts(page string) (found []mountSpan, hasBody bool) {
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	var tag, id string
	var skipDepth int
	var pending *mountSpan
	var pendingTag string
	for {
		tt, data := l.Next()
		end := in.Offset()
		start := end - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return found, hasBody
		case htmllex.StartTagToken:
			name := strings.ToLower(string(l.Text()))
			if !hasBody {
				if name == "body" {
					hasBody = true
				}
				tag, id = "", ""
				continue
			}
			pending, pendingTag = nil, ""
			if name == "script" || name == "template" || name == "textarea" || name == "style" {
				if name == "template" {
					skipDepth++
				}
				tag, id = "", ""
				continue
			}
			if skipDepth > 0 {
				tag, id = "", ""
				continue
			}
			tag, id = name, ""
		case htmllex.AttributeToken:
			if hasBody && skipDepth == 0 && tag != "" && strings.ToLower(string(l.AttrKey())) == "id" {
				id = unquoteAttr(string(l.AttrVal()))
			}
		case htmllex.StartTagCloseToken:
			if hasBody && skipDepth == 0 && tag != "" && id != "" {
				pending = &mountSpan{id: id, openEnd: end}
				pendingTag = tag
			}
			tag, id = "", ""
		case htmllex.StartTagVoidToken:
			tag, id = "", ""
		case htmllex.TextToken:
			if pending != nil && len(strings.TrimSpace(string(data))) > 0 {
				pending, pendingTag = nil, ""
			}
		case htmllex.EndTagToken:
			name := strings.ToLower(string(l.Text()))
			if name == "template" && skipDepth > 0 {
				skipDepth--
				continue
			}
			if pending != nil && name == pendingTag {
				pending.closeStart = start
				found = append(found, *pending)
			}
			pending, pendingTag = nil, ""
		}
	}
}

// unquoteAttr removes matching surrounding quotes from a raw HTML attribute value.
func unquoteAttr(raw string) string {
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
		return raw[1 : len(raw)-1]
	}
	return raw
}

// newShell reads the built index.html.
func newShell(page string) (shell, error) {
	mounts, hasBody := findMounts(page)
	if !hasBody || len(mounts) == 0 {
		return shell{}, errNoMount
	}
	s := shell{page: page, mounts: make([]string, len(mounts))}
	for i, m := range mounts {
		s.mounts[i] = m.id
	}
	return s, nil
}

// rendered is what a page showed once it was rendered.
type rendered struct {
	Mounts map[string]string `json:"mounts"` // the HTML in each element the app renders into, by its id
	Title  string            `json:"title"`
	// The language and direction the app gave the page, nil for those it left
	// as they were built.
	Lang *string `json:"lang"`
	Dir  *string `json:"dir"`
	// The meta and link elements of the head: how many were built, those of
	// them the app changed, by their index, "" for one it removed, and those
	// it added, with its structured data.
	Tags    int            `json:"tags"`
	Changed map[int]string `json:"changed"`
	Added   []string       `json:"added"`
}

// dropLocal leaves out the head elements that name host, where the page was
// rendered, and returns them: published, a canonical link to it would send
// search engines to nowhere.
func (r *rendered) dropLocal(host string) []string {
	var dropped []string
	local := func(element string) bool {
		if !strings.Contains(element, host) {
			return false
		}
		dropped = append(dropped, element)
		return true
	}
	r.Added = slices.DeleteFunc(r.Added, local)
	for _, i := range slices.Sorted(maps.Keys(r.Changed)) {
		if local(r.Changed[i]) {
			delete(r.Changed, i)
		}
	}
	return dropped
}

// write is the HTML of the page depth directories below the output: the
// shell, with its own URLs pointed at the same files from there, and with
// r's content in its elements and r's head. takeOver, unless it is "", is the
// URL of the script, from the output or from the root of the host, that
// removes what was written once the app adds its own: the content, for
// frameworks that add to what an element holds, and the head's elements.
func (s shell) write(depth int, r rendered, takeOver string) string {
	page := relocate(s.page, depth)
	marked := takeOver != "" && !s.inPlace && len(r.Mounts) > 0
	for _, id := range s.mounts {
		content, ok := r.Mounts[id]
		if !ok {
			continue
		}
		page = fill(page, id, content, marked)
	}
	if marked || (takeOver != "" && len(r.Added) > 0) {
		if i := firstModuleScript(page); i >= 0 {
			page = page[:i] + `<script type="module" src="` + html.EscapeString(fromPage(depth, takeOver)) + `"></script>` + page[i:]
		}
	}
	if titles := titleSpans(page); len(titles) == 1 && r.Title != "" {
		page = page[:titles[0][0]] + html.EscapeString(r.Title) + page[titles[0][1]:]
	}
	page = changeHead(page, r.Tags, r.Changed)
	page = addToHead(page, r.Added, takeOver != "")
	page = setRootAttr(page, "lang", r.Lang)
	return setRootAttr(page, "dir", r.Dir)
}

// firstModuleScript returns the byte offset of the first <script type="module">
// start tag in page, or -1 if none exists.
func firstModuleScript(page string) int {
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	var tagStart int
	var inScript, isModule bool
	for {
		tt, data := l.Next()
		end := in.Offset()
		start := end - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return -1
		case htmllex.StartTagToken:
			inScript = strings.ToLower(string(l.Text())) == "script"
			isModule = false
			tagStart = start
		case htmllex.AttributeToken:
			if inScript && strings.ToLower(string(l.AttrKey())) == "type" && strings.ToLower(unquoteAttr(string(l.AttrVal()))) == "module" {
				isModule = true
			}
		case htmllex.StartTagCloseToken, htmllex.StartTagVoidToken:
			if inScript && isModule {
				return tagStart
			}
			inScript = false
		}
	}
}

// titleSpans returns the [openEnd, closeStart] byte spans of <title> elements in page.
func titleSpans(page string) [][2]int {
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	var spans [][2]int
	var inTitle, open bool
	var openEnd int
	for {
		tt, data := l.Next()
		end := in.Offset()
		start := end - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return spans
		case htmllex.StartTagToken:
			inTitle = strings.ToLower(string(l.Text())) == "title"
			open = false
		case htmllex.StartTagCloseToken:
			if inTitle {
				open = true
				openEnd = end
			}
		case htmllex.StartTagVoidToken:
			inTitle, open = false, false
		case htmllex.EndTagToken:
			if open && strings.ToLower(string(l.Text())) == "title" {
				spans = append(spans, [2]int{openEnd, start})
			}
			inTitle, open = false, false
		}
	}
}

// headElements are where the meta and link elements of page's head are,
// skipping comments, script, style, noscript and template.
func headElements(page string) [][]int {
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	var elements [][]int
	var tagStart int
	var inHeadTag bool
	var skipDepth int
	for {
		tt, data := l.Next()
		end := in.Offset()
		start := end - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return elements
		case htmllex.StartTagToken:
			name := strings.ToLower(string(l.Text()))
			if name == "body" {
				return elements
			}
			if name == "noscript" || name == "template" {
				skipDepth++
				inHeadTag = false
				continue
			}
			if skipDepth == 0 && (name == "meta" || name == "link") {
				inHeadTag = true
				tagStart = start
			} else {
				inHeadTag = false
			}
		case htmllex.EndTagToken:
			name := strings.ToLower(string(l.Text()))
			if (name == "noscript" || name == "template") && skipDepth > 0 {
				skipDepth--
			}
		case htmllex.StartTagCloseToken, htmllex.StartTagVoidToken:
			if inHeadTag {
				elements = append(elements, []int{tagStart, end})
				inHeadTag = false
			}
		}
	}
}

// headInsertAt returns the byte offset of </head>, or <body> if there is no
// </head>, or -1 if neither exists.
func headInsertAt(page string) int {
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	for {
		tt, data := l.Next()
		start := in.Offset() - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return -1
		case htmllex.EndTagToken:
			if strings.ToLower(string(l.Text())) == "head" {
				return start
			}
		case htmllex.StartTagToken:
			if strings.ToLower(string(l.Text())) == "body" {
				return start
			}
		}
	}
}

// changeHead puts what the app made of the built head elements in their
// places. built is how many there were when the app started: if a script had
// added to them by then, their indexes name others, and the page keeps its own.
func changeHead(page string, built int, changed map[int]string) string {
	elements := headElements(page)
	if len(elements) != built {
		return page
	}
	for i, m := range slices.Backward(elements) {
		if element, ok := changed[i]; ok {
			page = page[:m[0]] + element + page[m[1]:]
		}
	}
	return page
}

// addToHead puts the elements at the end of page's head, marking them as
// prerendered if marked.
func addToHead(page string, elements []string, marked bool) string {
	at := headInsertAt(page)
	if at < 0 || len(elements) == 0 {
		return page
	}
	var b strings.Builder
	for _, element := range elements {
		if marked {
			name := strings.IndexAny(element, " >") // where the tag's name ends
			element = element[:name] + " data-udone-prerendered" + element[name:]
		}
		b.WriteString(element)
	}
	return page[:at] + b.String() + page[at:]
}

// setRootAttr gives page's <html> the attribute name with the value, or takes
// it away for "". A nil value leaves it.
func setRootAttr(page, name string, value *string) string {
	if value == nil {
		return page
	}
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	var inHTML bool
	var nameEnd int
	var remove [][2]int
	for {
		tt, data := l.Next()
		end := in.Offset()
		start := end - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return page
		case htmllex.StartTagToken:
			if strings.ToLower(string(l.Text())) == "html" {
				inHTML = true
				nameEnd = end
			}
		case htmllex.AttributeToken:
			if inHTML && strings.ToLower(string(l.AttrKey())) == strings.ToLower(name) {
				remove = append(remove, [2]int{start, end})
			}
		case htmllex.StartTagCloseToken, htmllex.StartTagVoidToken:
			if !inHTML {
				continue
			}
			var edits []byteEdit
			for _, span := range remove {
				edits = append(edits, byteEdit{start: span[0], end: span[1]})
			}
			if *value != "" {
				edits = append(edits, byteEdit{start: nameEnd, end: nameEnd, replace: " " + name + `="` + html.EscapeString(*value) + `"`})
			}
			return applyEdits(page, edits)
		}
	}
}

// fill puts content into the empty element with the id, marking it as
// prerendered if marked.
func fill(page, id, content string, marked bool) string {
	mounts, _ := findMounts(page)
	for _, m := range mounts {
		if m.id != id {
			continue
		}
		open := page[:m.openEnd]
		if marked {
			open = page[:m.openEnd-1] + " data-udone-prerendered>"
		}
		return open + content + page[m.closeStart:]
	}
	return page
}

type byteEdit struct {
	start, end int
	replace    string
}

func applyEdits(s string, edits []byteEdit) string {
	if len(edits) == 0 {
		return s
	}
	slices.SortFunc(edits, func(a, b byteEdit) int {
		if a.start != b.start {
			return b.start - a.start
		}
		return b.end - a.end
	})
	for _, e := range edits {
		s = s[:e.start] + e.replace + s[e.end:]
	}
	return s
}

// relocate points the relative URLs of page, those of its src and href
// attributes and of its import map, at the same files from depth
// directories below: ./src/main.js becomes ../src/main.js one directory
// down, as build writes them with -base ./. A page with a <base> keeps its
// URLs, which resolve against that, and a URL from the root of the host, as
// build writes them by default, needs no change.
func relocate(page string, depth int) string {
	if depth == 0 {
		return page
	}
	in := parse.NewInputString(page)
	l := htmllex.NewLexer(in)
	var edits []byteEdit
	var inScript, isImportMap, importMapText bool
	for {
		tt, data := l.Next()
		end := in.Offset()
		start := end - len(data)
		switch tt {
		case htmllex.ErrorToken:
			return applyEdits(page, edits)
		case htmllex.StartTagToken:
			name := strings.ToLower(string(l.Text()))
			if name == "base" {
				return page
			}
			inScript = name == "script"
			isImportMap, importMapText = false, false
		case htmllex.AttributeToken:
			key := strings.ToLower(string(l.AttrKey()))
			raw := string(l.AttrVal())
			if inScript && key == "type" && strings.ToLower(unquoteAttr(raw)) == "importmap" {
				isImportMap = true
			}
			if (key == "src" || key == "href") && len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
				unquoted := raw[1 : len(raw)-1]
				if !absoluteURL.MatchString(unquoted) {
					valStart := end - len(raw)
					edits = append(edits, byteEdit{
						start:   valStart + 1,
						end:     end - 1,
						replace: relativeTo(depth, unquoted),
					})
				}
			}
		case htmllex.StartTagCloseToken:
			if inScript && isImportMap {
				importMapText = true
			}
			inScript = false
		case htmllex.StartTagVoidToken:
			inScript, isImportMap, importMapText = false, false, false
		case htmllex.TextToken:
			if importMapText {
				text := string(data)
				if replaced := strings.ReplaceAll(text, `"./`, `"`+strings.Repeat("../", depth)); replaced != text {
					edits = append(edits, byteEdit{start: start, end: end, replace: replaced})
				}
			}
		case htmllex.EndTagToken:
			importMapText, isImportMap = false, false
		}
	}
}

// fromPage is the URL, from depth directories below the output, of the file
// at u: a path from the root of the host as it is, else relative to the
// output.
func fromPage(depth int, u string) string {
	if strings.HasPrefix(u, "/") {
		return u
	}
	return relativeTo(depth, u)
}

// relativeTo is the URL, from depth directories below, of the file at the
// URL u, relative to the output.
func relativeTo(depth int, u string) string {
	u = strings.TrimPrefix(u, "./")
	if depth == 0 {
		return "./" + u
	}
	return strings.Repeat("../", depth) + u
}
