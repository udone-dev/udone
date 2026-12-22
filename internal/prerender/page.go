package prerender

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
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
// it: index.html for /, about/index.html for /about, and the file itself for
// a path that ends in .html. depth is how many directories below the output
// the file is.
func outputFile(p string) (file string, depth int, err error) {
	if p == "/" {
		return "index.html", 0, nil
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
}

var (
	// An element of the body with an id and nothing in it, as
	// <div id="root"></div>: where an app renders.
	emptyElement = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\b[^>]*?\sid\s*=\s*["']([^"']+)["'][^>]*>\s*</([a-z][a-z0-9-]*)\s*>`)
	bodyTag      = regexp.MustCompile(`(?i)<body\b`)
	titleElement = regexp.MustCompile(`(?is)<title\b[^>]*>.*?</title\s*>`)
	baseTag      = regexp.MustCompile(`(?i)<base\b`)
	importMap    = regexp.MustCompile(`(?is)(<script\b[^>]*\btype\s*=\s*["']?importmap["']?[^>]*>)(.*?)(</script\s*>)`)
	urlAttr      = regexp.MustCompile(`(?i)(\s(?:src|href)\s*=\s*)(["'])([^"']*)(["'])`)
	moduleScript = regexp.MustCompile(`(?i)<script\b[^>]*\btype\s*=\s*["']?module["']?`)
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
}

// write is the HTML of the page depth directories below the output: the
// shell, with its own URLs pointed at the same files from there, and with
// r's content in its elements. takeOver, unless it is "", is the URL of
// the script, from the output or from the root of the host, that removes the
// content once the app draws its own; it is for frameworks that add to what
// an element holds.
func (s shell) write(depth int, r rendered, takeOver string) string {
	page := relocate(s.page, depth)
	for _, id := range s.mounts {
		content, ok := r.Mounts[id]
		if !ok {
			continue
		}
		page = fill(page, id, content, takeOver != "")
	}
	if takeOver != "" && len(r.Mounts) > 0 {
		if i := moduleScript.FindStringIndex(page); i != nil {
			page = page[:i[0]] + `<script type="module" src="` + html.EscapeString(fromPage(depth, takeOver)) + `"></script>` + page[i[0]:]
		}
	}
	if titles := titleElement.FindAllStringIndex(page, -1); len(titles) == 1 && r.Title != "" {
		t := page[titles[0][0]:titles[0][1]]
		open := t[:strings.Index(t, ">")+1]
		page = page[:titles[0][0]] + open + html.EscapeString(r.Title) + "</title>" + page[titles[0][1]:]
	}
	return page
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
