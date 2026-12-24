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

// tagAttrs matches the rest of a tag, whose quoted attributes may have a ">".
const tagAttrs = `(?:"[^"]*"|'[^']*'|[^"'>])*`

var (
	// An element of the body with an id and nothing in it, as
	// <div id="root"></div>: where an app renders.
	emptyElement = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\b[^>]*?\sid\s*=\s*["']([^"']+)["'][^>]*>\s*</([a-z][a-z0-9-]*)\s*>`)
	bodyTag      = regexp.MustCompile(`(?i)<body\b`)
	titleElement = regexp.MustCompile(`(?is)<title\b[^>]*>.*?</title\s*>`)
	htmlTag      = regexp.MustCompile(`(?i)<html\b` + tagAttrs + `>`)
	headEnd      = regexp.MustCompile(`(?i)</head\s*>`)
	// The meta and link elements of a head, and before them what may hold
	// text that only looks like one.
	headElement  = regexp.MustCompile(`(?is)<!--.*?-->|<(?:script|style|noscript|template)\b.*?</(?:script|style|noscript|template)\s*>|<(?:meta|link)\b` + tagAttrs + `>`)
	baseTag      = regexp.MustCompile(`(?i)<base\b`)
	importMap    = regexp.MustCompile(`(?is)(<script\b[^>]*\btype\s*=\s*["']?importmap["']?[^>]*>)(.*?)(</script\s*>)`)
	urlAttr      = regexp.MustCompile(`(?i)(\s(?:src|href)\s*=\s*)(["'])([^"']*)(["'])`)
	moduleScript = regexp.MustCompile(`(?i)<script\b[^>]*\btype\s*=\s*["']?module["']?`)
	// A tag, and one cut off in the value of an attribute, as the browser
	// writes them.
	openTag  = regexp.MustCompile(`^</?[a-zA-Z]` + tagAttrs + `>`)
	openAttr = regexp.MustCompile(`^<([a-zA-Z][^\s>]*)(?:\s[^\s"=]+="[^"]*")*\s([^\s"=]+)="([^"]*)$`)
	// A URL with a scheme, or one that a page anywhere resolves alike.
	absoluteURL = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|/|#|\?|$)`)
)

// errNoMount is the error of an index.html with no element to render into.
var errNoMount = errors.New(`index.html has no empty element with an id for the app to render into, as <div id="root"></div>`)

// newShell reads the built index.html.
func newShell(page string) (shell, error) {
	body := bodyTag.FindStringIndex(page)
	if body == nil {
		return shell{}, errNoMount
	}
	s := shell{page: page}
	for _, m := range emptyElement.FindAllStringSubmatchIndex(page[body[0]:], -1) {
		tag, closing := strings.ToLower(page[body[0]+m[2]:body[0]+m[3]]), strings.ToLower(page[body[0]+m[6]:body[0]+m[7]])
		if tag != closing || tag == "script" || tag == "template" || tag == "textarea" || tag == "style" {
			continue
		}
		s.mounts = append(s.mounts, page[body[0]+m[4]:body[0]+m[5]])
	}
	if len(s.mounts) == 0 {
		return shell{}, errNoMount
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

// localAddress matches host, an address with its port where the pages are
// rendered, as a URL has it and as a URL in another's query does, with its
// ":" as %3A. The rest of the URL may be escaped in any way, as in JSON.
func localAddress(host string) *regexp.Regexp {
	return regexp.MustCompile(`(` + strings.Replace(regexp.QuoteMeta(host), ":", "(?::|%3[Aa])", 1) + `)(?:\D|$)`)
}

// dropLocal leaves out the head elements that have address, where the page
// was rendered, and returns them: published, a canonical link to it would
// send search engines to nowhere.
func (r *rendered) dropLocal(address *regexp.Regexp) []string {
	var dropped []string
	local := func(element string) bool {
		if !address.MatchString(element) {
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

// localPlace is where a page's content has the address it was rendered at.
type localPlace struct {
	// kind is alike for the same place of another page, as a share link in
	// the footer, whose URL and text name that page.
	kind string
	html string // the attribute in its element, or the text and the tag before it
}

// local finds where the title and the content have address, where the page
// was rendered: one place of each kind.
func (r rendered) local(address *regexp.Regexp) []localPlace {
	contents := []string{"<title>" + html.EscapeString(r.Title) + "</title>"}
	for _, id := range slices.Sorted(maps.Keys(r.Mounts)) {
		contents = append(contents, r.Mounts[id])
	}
	var places []localPlace
	for _, content := range contents {
		for _, m := range address.FindAllStringSubmatchIndex(content, -1) {
			p := placeOf(content, m[2], m[3])
			if !slices.ContainsFunc(places, func(q localPlace) bool { return q.kind == p.kind }) {
				places = append(places, p)
			}
		}
	}
	return places
}

// placeOf is the place of content[start:end], in HTML as the browser writes
// it: attributes in double quotes.
func placeOf(content string, start, end int) localPlace {
	before, after := content[max(0, strings.LastIndex(content[:start], "<")):start], content[end:]
	address := content[start:end]
	if m := openAttr.FindStringSubmatch(before); m != nil {
		open := "<" + m[1] + " " + m[2] + `="`
		value, _, _ := strings.Cut(after, `"`)
		// The query of a share link may have the page's title before its URL.
		target, _, _ := strings.Cut(m[3], "?")
		return localPlace{kind: open + target, html: open + around(m[3], address, value) + `">`}
	}
	text, _, _ := strings.Cut(after, "<")
	tag := openTag.FindString(before)
	return localPlace{kind: tag, html: tag + around(before[len(tag):], address, text)}
}

// around is address with some of what is before and after it, on one line.
func around(before, address, after string) string {
	const most = 60 // bytes on each side
	if len(before) > most {
		before = "…" + strings.ToValidUTF8(before[len(before)-most:], "")
	}
	if len(after) > most {
		after = strings.ToValidUTF8(after[:most], "") + "…"
	}
	return strings.Join(strings.Fields(before+address+after), " ")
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
		if i := moduleScript.FindStringIndex(page); i != nil {
			page = page[:i[0]] + `<script type="module" src="` + html.EscapeString(fromPage(depth, takeOver)) + `"></script>` + page[i[0]:]
		}
	}
	if titles := titleElement.FindAllStringIndex(page, -1); len(titles) == 1 && r.Title != "" {
		t := page[titles[0][0]:titles[0][1]]
		open := t[:strings.Index(t, ">")+1]
		page = page[:titles[0][0]] + open + html.EscapeString(r.Title) + "</title>" + page[titles[0][1]:]
	}
	page = changeHead(page, r.Tags, r.Changed)
	page = addToHead(page, r.Added, takeOver != "")
	page = setRootAttr(page, "lang", r.Lang)
	return setRootAttr(page, "dir", r.Dir)
}

// headElements are where the meta and link elements of page's head are.
func headElements(page string) [][]int {
	if body := bodyTag.FindStringIndex(page); body != nil {
		page = page[:body[0]]
	}
	return slices.DeleteFunc(headElement.FindAllStringIndex(page, -1), func(m []int) bool {
		tag := strings.ToLower(page[m[0]:min(m[1], m[0]+5)])
		return tag != "<meta" && tag != "<link"
	})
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
	end := headEnd.FindStringIndex(page)
	if end == nil {
		end = bodyTag.FindStringIndex(page)
	}
	if end == nil || len(elements) == 0 {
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
	return page[:end[0]] + b.String() + page[end[0]:]
}

// setRootAttr gives page's <html> the attribute name with the value, or takes
// it away for "". A nil value leaves it.
func setRootAttr(page, name string, value *string) string {
	m := htmlTag.FindStringIndex(page)
	if value == nil || m == nil {
		return page
	}
	tag := regexp.MustCompile(`(?i)\s`+name+`\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'>]+)`).ReplaceAllString(page[m[0]:m[1]], "")
	if *value != "" {
		tag = tag[:len("<html")] + " " + name + `="` + html.EscapeString(*value) + `"` + tag[len("<html"):]
	}
	return page[:m[0]] + tag + page[m[1]:]
}

// fill puts content into the empty element with the id, marking it as
// prerendered if marked.
func fill(page, id, content string, marked bool) string {
	body := bodyTag.FindStringIndex(page)
	for _, m := range emptyElement.FindAllStringSubmatchIndex(page[body[0]:], -1) {
		if page[body[0]+m[4]:body[0]+m[5]] != id {
			continue
		}
		start, end := body[0]+m[0], body[0]+m[1]
		element := page[start:end]
		open := element[:strings.Index(element, ">")]
		if marked {
			open += " data-udone-prerendered"
		}
		closing := element[strings.LastIndex(element, "</"):]
		return page[:start] + open + ">" + content + closing + page[end:]
	}
	return page
}

// relocate points the relative URLs of page, those of its src and href
// attributes and of its import map, at the same files from depth
// directories below: ./src/main.js becomes ../src/main.js one directory
// down, as build writes them with -base ./. A page with a <base> keeps its
// URLs, which resolve against that, and a URL from the root of the host, as
// build writes them by default, needs no change.
func relocate(page string, depth int) string {
	if depth == 0 || baseTag.MatchString(page) {
		return page
	}
	page = importMap.ReplaceAllStringFunc(page, func(script string) string {
		m := importMap.FindStringSubmatch(script)
		return m[1] + strings.ReplaceAll(m[2], `"./`, `"`+strings.Repeat("../", depth)) + m[3]
	})
	return urlAttr.ReplaceAllStringFunc(page, func(attr string) string {
		m := urlAttr.FindStringSubmatch(attr)
		if absoluteURL.MatchString(m[3]) {
			return attr
		}
		return m[1] + m[2] + relativeTo(depth, m[3]) + m[4]
	})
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
