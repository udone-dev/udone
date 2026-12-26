package prerender

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// pageLink is the path of the page a link of the app at the URL at, an
// origin and the path the app is served at, if any, points at, as the
// browser resolved it, such as "/about", relative to the app's path: a link
// to another origin or out of that path, or to a file of a kind that is not
// a page, such as /logo.svg, is none. The path is escaped as in a URL; its
// query and fragment are left out, so a link to a part of a page is a link
// to the page.
func pageLink(href, at string) (string, bool) {
	p, ok := appPath(href, at)
	if !ok {
		return "", false
	}
	return pagePath(p)
}

// appPath is the path, escaped, of the URL s below at, an origin and the path
// the app is served at, without its query and fragment; a URL elsewhere has
// none.
func appPath(s, at string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	return within(u.Scheme+"://"+u.Host+u.EscapedPath(), at)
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

// pagePath is p as udone renders it: absolute, cleaned and without index.html,
// which is /en/ for /en/index.html. It ends in a slash if p does, as the app
// may read its address: /en and /en/ are written to one file, but only the
// app's links say which it is made for, and a router may know only /en. The
// pages that are written to a file of their name, /404 and those in .html,
// have none. A path whose last part has an extension other than .html is a
// file's, not a page's.
func pagePath(p string) (string, bool) {
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	slash := strings.HasSuffix(p, "/")
	p = path.Clean(p)
	if path.Base(p) == "index.html" {
		p, slash = path.Dir(p), true
	}
	ext := path.Ext(p)
	if ext != "" && ext != ".html" {
		return "", false
	}
	if slash && ext == "" && p != "/" && p != "/404" {
		p += "/"
	}
	return p, true
}

// outputFile is the file, relative to the output and slash-separated, that
// holds the page at p, as pagePath gives it, where a static host looks for
// it: index.html for /, about/index.html for /about and /about/, 404.html for
// /404, which a host answers a path that has no file with, and the file itself
// for a path that ends in .html. Only the /404 at the top is that page:
// /posts/404 may be a post. depth is how many directories below the output the
// file is.
func outputFile(p string) (file string, depth int, err error) {
	if p == "/" {
		return "index.html", 0, nil
	}
	if p == "/404" {
		return "404.html", 0, nil
	}
	decoded, err := url.PathUnescape(strings.TrimSuffix(p, "/"))
	if err != nil {
		return "", 0, err
	}
	segments := strings.Split(strings.TrimPrefix(decoded, "/"), "/")
	for _, s := range segments {
		if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.ContainsAny(s, `<>:"\|?*`) || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' }) || device.MatchString(s) {
			return "", 0, fmt.Errorf("%s cannot be a file's path", p)
		}
	}
	if path.Ext(decoded) == ".html" {
		return strings.TrimPrefix(decoded, "/"), len(segments) - 1, nil
	}
	return strings.TrimPrefix(decoded, "/") + "/index.html", len(segments), nil
}

// device matches the name of a file that Windows takes for a device, as con
// or nul.txt, which cannot be written: with an extension or without, and
// with spaces before it.
var device = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|com[1-9]|lpt[1-9]) *(?:\.|$)`)

// pageFile is what tells the page at p from others: the file it is written to,
// or, if it cannot be one, p without a trailing slash.
func pageFile(p string) string {
	file, _, err := outputFile(p)
	if err != nil {
		return strings.TrimSuffix(p, "/")
	}
	return file
}

// overrides reports whether the page rendered at the path p is written rather
// than that at q, for one file: /en rather than /en/, as a router may know only
// that, and else the later in order, as /会社 rather than /%E4%BC%9A%E7%A4%BE.
func overrides(p, q string) bool {
	if slash := strings.HasSuffix(p, "/"); slash != strings.HasSuffix(q, "/") {
		return !slash
	}
	return p > q
}

// shell is the built index.html, which every page starts as.
type shell struct {
	page     string            // with a commentMark for each comment
	comments *strings.Replacer // puts the comments back
	mounts   []string          // the ids of the elements the app renders into
	// inPlace says that the app draws in place of what those elements hold
	// (see Options.RendersInPlace).
	inPlace bool
	// modules are the URLs that its import map maps to, with the hash it
	// gives each, if any: the modules of the build, whose names have their
	// hash in them.
	modules map[string]string
	// loads are the URLs of its attributes that hold URLs (see eachURL).
	loads map[string]bool
}

// tagAttrs matches the rest of a tag, whose quoted attributes may have a ">".
const tagAttrs = `(?:"[^"]*"|'[^']*'|[^"'>])*`

// attrValue matches the value of an attribute, quoted or not, as a group.
const attrValue = `("[^"]*"|'[^']*'|[^\s"'>]+)`

var (
	// An element of the body with an id and nothing in it, as
	// <div id="root"></div>: where an app renders.
	emptyElement = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\b[^>]*?\sid\s*=\s*["']([^"']+)["'][^>]*>\s*</([a-z][a-z0-9-]*)\s*>`)
	// The body's tag, and before it what may hold text that only looks
	// like one.
	bodyTag      = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>|<body\b`)
	titleElement = regexp.MustCompile(`(?is)<title\b[^>]*>.*?</title\s*>`)
	htmlTag      = regexp.MustCompile(`(?i)<html\b` + tagAttrs + `>`)
	headTag      = regexp.MustCompile(`(?i)<head\b` + tagAttrs + `>`)
	charset      = regexp.MustCompile(`(?i)<meta\b[^>]*\bcharset\s*=[^>]*>`)
	headEnd      = regexp.MustCompile(`(?i)</head\s*>`)
	// The meta and link elements of a head, and before them what may hold
	// text that only looks like one, each to its own end tag.
	headElement  = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>|<noscript\b.*?</noscript\s*>|<template\b.*?</template\s*>|<(?:meta|link)\b` + tagAttrs + `>`)
	baseTag      = regexp.MustCompile(`(?i)<base\b`)
	importMap    = regexp.MustCompile(`(?is)(<script\b[^>]*\btype\s*=\s*["']?importmap["']?[^>]*>)(.*?)(</script\s*>)`)
	moduleScript = regexp.MustCompile(`(?i)<script\b[^>]*\btype\s*=\s*["']?module["']?`)
	// A URL with a scheme, or one that a page anywhere resolves alike.
	absoluteURL = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|/|#|\?|$)`)
)

// errNoMount is the error of an index.html with no empty element with an id,
// as <div id="root"></div>, to render into. Run leaves such a page alone.
var errNoMount = errors.New("no element to render into")

// newShell reads the built index.html.
func newShell(page string) (shell, error) {
	var comments []string // out of the page, so that no tag in one is taken for the page's
	page = anyTag.ReplaceAllStringFunc(page, func(tag string) string {
		if !strings.HasPrefix(tag, "<!--") {
			return tag
		}
		comments = append(comments, commentMark(len(comments)), tag)
		return comments[len(comments)-2]
	})
	body := findBody(page)
	if body == nil {
		return shell{}, errNoMount
	}
	s := shell{page: page, comments: strings.NewReplacer(comments...)}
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
	s.modules = importMapModules(page)
	s.loads = map[string]bool{}
	eachURL(page, func(u string) string {
		s.loads[html.UnescapeString(u)] = true
		return u
	}, nil)
	return s, nil
}

// findBody is where the tag of page's body starts, as FindStringIndex gives
// it, or nil.
func findBody(page string) []int {
	for _, m := range bodyTag.FindAllStringIndex(page, -1) {
		if strings.EqualFold(page[m[0]:m[1]], "<body") {
			return m
		}
	}
	return nil
}

// commentMark is what a shell's page has in place of its nth comment.
func commentMark(n int) string { return fmt.Sprintf("<!--udone:%d-->", n) }

// importMapModules are the URLs the import maps of page map to, with the
// hash each gives them, if any. An import map that is not JSON maps none.
func importMapModules(page string) map[string]string {
	modules := map[string]string{}
	for _, m := range importMap.FindAllStringSubmatch(page, -1) {
		var im struct {
			Imports   map[string]string            `json:"imports"`
			Scopes    map[string]map[string]string `json:"scopes"`
			Integrity map[string]string            `json:"integrity"`
		}
		if json.Unmarshal([]byte(m[2]), &im) != nil {
			continue
		}
		for _, u := range im.Imports {
			modules[u] = im.Integrity[u]
		}
		for _, scope := range im.Scopes {
			for _, u := range scope {
				modules[u] = im.Integrity[u]
			}
		}
	}
	return modules
}

// preload is a module a page declares up front, as the build writes its URL.
type preload struct {
	href      string
	integrity string
}

// preloads are the modules of the build, those the import map maps to, at
// the paths, from the path the app is served at, that the page does not load
// already, sorted, with the hash the import map gives each. base is the
// build's, which their URLs start with. These are the lazy chunks and the
// packages that a page loaded as it rendered: without them, the browser finds
// a page's chunk only once the page's file has run, and its packages only once
// that chunk has.
func (s shell) preloads(base string, paths []string) []preload {
	var ps []preload
	for _, p := range slices.Sorted(slices.Values(paths)) {
		href := base + strings.TrimPrefix(p, "/")
		integrity, ok := s.modules[href]
		if !ok || s.loads[href] || (len(ps) > 0 && ps[len(ps)-1].href == href) {
			continue
		}
		ps = append(ps, preload{href: href, integrity: integrity})
	}
	return ps
}

// scriptPaths are the paths, from the path the app is served at and
// unescaped, of the scripts at the URLs below at, the origin and path it is
// served at; those elsewhere are left out.
func scriptPaths(urls []string, at string) []string {
	var paths []string
	for _, s := range urls {
		p, ok := appPath(s, at)
		if !ok {
			continue
		}
		if p, err := url.PathUnescape(p); err == nil {
			paths = append(paths, p)
		}
	}
	return paths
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
	// FoundEmpty says that the app read innerHTML of an element it renders
	// into while that was empty, as one does that draws only then.
	FoundEmpty bool `json:"foundEmpty"`
}

// localAddress matches host, an address with its port where the pages are
// rendered, as a URL has it and as a URL in another's query does, with its
// ":" as %3A. The rest of the URL may be escaped in any way, as in JSON.
func localAddress(host string) *regexp.Regexp {
	return regexp.MustCompile(`(` + strings.Replace(regexp.QuoteMeta(host), ":", "(?::|%3[Aa])", 1) + `)(?:\D|$)`)
}

var (
	// A tag, and before it what may hold text that only looks like one: a
	// script ends only at </script>, a style sheet only at </style>.
	anyTag = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>|<[a-z][^\s/>]*` + tagAttrs + `>`)
	// The opening tag of an element.
	openTag = regexp.MustCompile(`(?i)^<[a-z][^\s/>]*` + tagAttrs + `>`)
)

// urlAttrs are the attributes whose values are URLs, or hold them, each with
// the elements, by their names in lower case, where they do; nil for every
// element.
var urlAttrs = map[string][]string{
	"href":        {"a", "area", "base", "link", "use", "image", "feimage", "textpath", "script"},
	"xlink:href":  nil,
	"src":         {"img", "script", "iframe", "frame", "embed", "source", "track", "audio", "video", "input"},
	"srcset":      {"img", "source"},
	"imagesrcset": {"link"},
	"poster":      {"video"},
	"data":        {"object"},
	"action":      {"form"},
	"formaction":  {"button", "input"},
	"srcdoc":      {"iframe"}, // HTML, whose URLs resolve against the page
}

// attr is an attribute of a tag: its name, in lower case, and where its value
// is in the tag, without its quotes; start is -1 for one with no value.
type attr struct {
	name       string
	start, end int
}

// attrs are the name, in lower case, of the opening tag, as openTag matches
// it, and its attributes, read one by one as a browser reads them.
func attrs(tag string) (string, []attr) {
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }
	i := 1
	for i < len(tag) && !isSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	name := strings.ToLower(tag[1:i])
	var as []attr
	for i < len(tag) {
		for i < len(tag) && (isSpace(tag[i]) || tag[i] == '/') {
			i++
		}
		if i >= len(tag) || tag[i] == '>' {
			break
		}
		start := i
		for i++; i < len(tag) && !isSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' && tag[i] != '='; i++ {
		}
		a := attr{name: strings.ToLower(tag[start:i]), start: -1, end: -1}
		j := i
		for j < len(tag) && isSpace(tag[j]) {
			j++
		}
		if j < len(tag) && tag[j] == '=' {
			for j++; j < len(tag) && isSpace(tag[j]); j++ {
			}
			if j < len(tag) && (tag[j] == '"' || tag[j] == '\'') {
				end := strings.IndexByte(tag[j+1:], tag[j])
				if end < 0 {
					break // openTag matches no such tag
				}
				a.start, a.end = j+1, j+1+end
				i = a.end + 1
			} else {
				a.start = j
				for j < len(tag) && !isSpace(tag[j]) && tag[j] != '>' {
					j++
				}
				a.end, i = j, j
			}
		}
		as = append(as, a)
	}
	return name, as
}

// value is the value of the attribute name of the opening tag, and whether it
// has that attribute.
func value(tag, name string) (string, bool) {
	_, as := attrs(tag)
	for _, a := range as {
		if a.name == name {
			if a.start < 0 {
				return "", true
			}
			return tag[a.start:a.end], true
		}
	}
	return "", false
}

// toSite puts site, the URL of the app on the site as a page of its has it,
// where a URL of r's head elements or content has at, the URL the app was
// rendered at, in an attribute that holds URLs: the URL of an imported file,
// as new URL("./logo.svg", import.meta.url).href gives, is absolute, and so
// has the address the page was rendered at. A canonical link, a link to the
// page in other languages and the content of a meta element keep theirs,
// as those must be the site's own address, which is not known.
func (r *rendered) toSite(at, site string) {
	for i, element := range r.Added {
		r.Added[i] = siteURLs(element, at, site)
	}
	for i, element := range r.Changed {
		r.Changed[i] = siteURLs(element, at, site)
	}
	for id, content := range r.Mounts {
		r.Mounts[id] = siteURLs(content, at, site)
	}
}

// siteURLs is s, HTML, with site in place of at where a URL attribute's
// value starts with at and the path it is served at (see toSite). What the
// app's scripts and style sheets hold is left as it is, and so are the
// links that only the site's own address can be in.
func siteURLs(s, at, site string) string {
	return eachURL(s, func(u string) string {
		if p, ok := within(u, at); ok {
			return site + p
		}
		return u
	}, func(tag string) bool {
		lower := strings.ToLower(tag)
		return strings.HasPrefix(lower, "<script") || strings.HasPrefix(lower, "<style") || ownAddress(tag)
	})
}

// ownAddress reports whether only the site's own address can be in the tag: a
// canonical link, or a link to a page in another language.
func ownAddress(tag string) bool {
	open := openTag.FindString(tag)
	if name, _ := attrs(open); name != "link" {
		return false
	}
	if _, ok := value(open, "hreflang"); ok {
		return true
	}
	rel, _ := value(open, "rel")
	return slices.Contains(strings.Fields(strings.ToLower(rel)), "canonical")
}

// eachURL is s, HTML, with f of each URL in its tags' attributes that hold
// URLs (see urlAttrs): src, href, srcset and the like, and the URLs of the
// HTML of an iframe's srcdoc. A comment is left as it is, and so is an
// element keep says to keep, if keep is not nil; of a script or a style
// sheet, only the opening tag is read.
func eachURL(s string, f func(string) string, keep func(tag string) bool) string {
	return anyTag.ReplaceAllStringFunc(s, func(tag string) string {
		if strings.HasPrefix(tag, "<!--") || (keep != nil && keep(tag)) {
			return tag
		}
		open := openTag.FindString(tag)
		rest := tag[len(open):]
		name, as := attrs(open)
		for _, a := range slices.Backward(as) {
			elements, ok := urlAttrs[a.name]
			if !ok || a.start < 0 || (elements != nil && !slices.Contains(elements, name)) {
				continue
			}
			v := open[a.start:a.end]
			switch a.name {
			case "srcset", "imagesrcset":
				v = eachCandidate(v, f)
			case "srcdoc":
				// Written again only if a URL in it changed.
				if doc := html.UnescapeString(v); eachURL(doc, f, keep) != doc {
					v = html.EscapeString(eachURL(doc, f, keep))
				}
			default:
				if u := strings.TrimSpace(v); u != "" {
					v = strings.Replace(v, u, f(u), 1)
				}
			}
			open = open[:a.start] + v + open[a.end:]
		}
		return open + rest
	})
}

// eachCandidate is the srcset value v with f of each candidate's URL: a
// candidate is a URL, then a descriptor, as 2x, up to the next comma; a URL
// that ends in a comma has none.
func eachCandidate(v string, f func(string) string) string {
	var b strings.Builder
	for v != "" {
		start := len(v) - len(strings.TrimLeft(v, " \t\n\f\r,"))
		b.WriteString(v[:start])
		v = v[start:]
		end := strings.IndexAny(v, " \t\n\f\r")
		if end < 0 {
			end = len(v)
		}
		u := strings.TrimRight(v[:end], ",")
		b.WriteString(f(u))
		v = v[len(u):]
		if len(u) == end {
			descriptors := strings.IndexByte(v, ',')
			if descriptors < 0 {
				descriptors = len(v)
			}
			b.WriteString(v[:descriptors])
			v = v[descriptors:]
		}
	}
	return b.String()
}

// dropLocal leaves out the head elements that have address, where the page
// was rendered, and returns them: published, a canonical link to it would
// send search engines to nowhere. One the app changed from an element of
// index.html is removed, as the built one, the page at /'s, is wrong here too.
// toSite has taken the address out of the URLs it can.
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
			r.Changed[i] = ""
		}
	}
	return dropped
}

// local is the first place where the title or the content has address, where
// the page was rendered, with some of what is around it, or "".
func (r rendered) local(address *regexp.Regexp) string {
	contents := []string{r.Title}
	for _, id := range slices.Sorted(maps.Keys(r.Mounts)) {
		contents = append(contents, r.Mounts[id])
	}
	for _, content := range contents {
		if m := address.FindStringSubmatchIndex(content); m != nil {
			return oneLine(around(content, m[2], m[3]))
		}
	}
	return ""
}

// around is s[start:end] with some of what is before and after it.
func around(s string, start, end int) string {
	const most = 60 // bytes on each side
	before, after := s[:start], s[end:]
	if len(before) > most {
		before = "…" + strings.ToValidUTF8(before[len(before)-most:], "")
	}
	if len(after) > most {
		after = strings.ToValidUTF8(after[:most], "") + "…"
	}
	return before + s[start:end] + after
}

// oneLine is s for a terminal: on one line, without control characters.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(s), " "))
}

// write is the HTML of the page depth directories below the output: the
// shell, with its own URLs pointed at the same files from there, and with
// r's content in its elements and r's head. takeOver is the URL of the
// script, from the output or from the root of the host, that removes what was
// written once the app adds its own: the content, for frameworks that add to
// what an element holds, and the head's elements. It also has an app that
// draws only into an empty element find it so.
// The preloads are linked at the end of the head. The comments are still to be
// put back.
func (s shell) write(depth int, r rendered, takeOver string, preloads []preload) string {
	page := relocate(s.page, depth)
	if t := headTitle(page); t != nil && r.Title != "" {
		open := page[t[0] : t[0]+strings.Index(page[t[0]:t[1]], ">")+1]
		page = page[:t[0]] + open + html.EscapeString(r.Title) + "</title>" + page[t[1]:]
	}
	mark := " data-udone-prerendered"
	if s.inPlace {
		mark = ""
		if r.FoundEmpty {
			mark = ` data-udone-prerendered="in-place"`
		}
	}
	for _, id := range s.mounts {
		content, ok := r.Mounts[id]
		if !ok {
			continue
		}
		page = fill(page, id, content, mark)
	}
	if mark != "" && len(r.Mounts) > 0 || len(r.Added) > 0 {
		if i := moduleScript.FindStringIndex(page); i != nil {
			page = page[:i[0]] + `<script type="module" src="` + html.EscapeString(fromPage(depth, takeOver)) + `"></script>` + page[i[0]:]
		}
	}
	page = changeHead(page, r.Changed)
	page = addToHead(page, r.Added, true)
	page = addToHead(page, preloadLinks(depth, preloads), false)
	page = setRootAttr(page, "lang", r.Lang)
	return setRootAttr(page, "dir", r.Dir)
}

// undoneElsewhere is page, the page at / as write has it, with the script that
// undoes what was written into it at a path that is none of paths: changed
// are the head elements of index.html the app changed there, by their index,
// as write was given them. It is at the start of the head, so that it runs
// before the content is there to show, but after the page's encoding, which a
// browser looks for in the first 1024 bytes.
func (s shell) undoneElsewhere(page string, changed map[int]string, paths []string) (string, error) {
	built := elsewhere{Paths: paths, Mounts: s.mounts, Head: []builtElement{}}
	at := 0 // where the element is among those of the page's head
	for i, m := range headElements(s.page) {
		element, ok := changed[i]
		if !ok {
			at++
			continue
		}
		built.Head = append(built.Head, builtElement{At: at, HTML: s.page[m[0]:m[1]], Replace: element != ""})
		if element != "" {
			at++
		}
	}
	if t := headTitle(s.page); t != nil {
		m := s.page[t[0]:t[1]]
		built.Title = html.UnescapeString(m[strings.Index(m, ">")+1 : strings.LastIndex(m, "</")])
	}
	built.Lang, built.Dir = rootAttr(s.page, "lang"), rootAttr(s.page, "dir")
	arg, err := json.Marshal(built)
	if err != nil {
		return "", err
	}
	var start []int
	for _, tag := range []*regexp.Regexp{charset, headTag, htmlTag} {
		if start = tag.FindStringIndex(page); start != nil {
			break
		}
	}
	if start == nil {
		return page, nil
	}
	return page[:start[1]] + "<script>" + fmt.Sprintf(elsewhereScript, arg) + "</script>" + page[start[1]:], nil
}

// headTitle is where the <title> of page's head is, if it has one alone: one
// in the body is an SVG's.
func headTitle(page string) []int {
	if body := findBody(page); body != nil {
		page = page[:body[0]]
	}
	titles := titleElement.FindAllStringIndex(page, -1)
	if len(titles) != 1 {
		return nil
	}
	return titles[0]
}

// preloadLinks are the modulepreload links of the preloads, from depth
// directories below the output.
func preloadLinks(depth int, preloads []preload) []string {
	links := make([]string, 0, len(preloads))
	for _, p := range preloads {
		link := `<link rel="modulepreload" href="` + html.EscapeString(fromPage(depth, p.href)) + `"`
		if p.integrity != "" {
			link += ` integrity="` + html.EscapeString(p.integrity) + `"`
		}
		links = append(links, link+">")
	}
	return links
}

// headElements are where the meta and link elements of page's head are.
func headElements(page string) [][]int {
	if body := findBody(page); body != nil {
		page = page[:body[0]]
	}
	return slices.DeleteFunc(headElement.FindAllStringIndex(page, -1), func(m []int) bool {
		tag := strings.ToLower(page[m[0]:min(m[1], m[0]+5)])
		return tag != "<meta" && tag != "<link"
	})
}

// changeHead puts what the app made of the built head elements in their
// places, by their indexes.
func changeHead(page string, changed map[int]string) string {
	elements := headElements(page)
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
		end = findBody(page)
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

// attrOf matches the attribute name of a tag, with its value.
func attrOf(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\s` + name + `\s*=\s*` + attrValue)
}

// unquote is v, an attribute's value as attrValue matches it, without its
// quotes.
func unquote(v string) string {
	if v[0] == '"' || v[0] == '\'' {
		return v[1 : len(v)-1]
	}
	return v
}

// rootAttr is the value of the attribute name of page's <html>, or "".
func rootAttr(page, name string) string {
	m := attrOf(name).FindStringSubmatch(htmlTag.FindString(page))
	if m == nil {
		return ""
	}
	return html.UnescapeString(unquote(m[1]))
}

// setRootAttr gives page's <html> the attribute name with the value, or takes
// it away for "". A nil value leaves it.
func setRootAttr(page, name string, value *string) string {
	m := htmlTag.FindStringIndex(page)
	if value == nil || m == nil {
		return page
	}
	tag := attrOf(name).ReplaceAllString(page[m[0]:m[1]], "")
	if *value != "" {
		tag = tag[:len("<html")] + " " + name + `="` + html.EscapeString(*value) + `"` + tag[len("<html"):]
	}
	return page[:m[0]] + tag + page[m[1]:]
}

// fill puts content into the empty element with the id, and mark, an attribute
// for the take-over script or nothing, into its tag.
func fill(page, id, content, mark string) string {
	body := findBody(page)
	for _, m := range emptyElement.FindAllStringSubmatchIndex(page[body[0]:], -1) {
		if page[body[0]+m[4]:body[0]+m[5]] != id {
			continue
		}
		start, end := body[0]+m[0], body[0]+m[1]
		element := page[start:end]
		open := element[:strings.Index(element, ">")]
		open += mark
		closing := element[strings.LastIndex(element, "</"):]
		return page[:start] + open + ">" + content + closing + page[end:]
	}
	return page
}

// relocate points the relative URLs of page, those of its attributes that
// hold URLs (see eachURL) and of its import map, at the same files from depth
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
	return eachURL(page, func(u string) string {
		if absoluteURL.MatchString(u) {
			return u
		}
		return relativeTo(depth, u)
	}, nil)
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
