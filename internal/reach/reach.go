// Package reach finds the files of an app that its page refers to, which
// build writes and dev serves: what index.html, the style sheets and the
// modules name, and the well-known files that a browser, a crawler or a host
// asks for by a fixed URL. Paths are slash-separated and relative to the app.
package reach

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"github.com/tdewolff/parse/v2/html"
)

// wellKnownDir holds the files of RFC 8615, such as security.txt and
// assetlinks.json, which are served though their directory's name starts
// with a dot.
const wellKnownDir = ".well-known"

// wellKnown are the files beside index.html that something asks for by a
// fixed URL, though the page need not name them:
//
//   - a browser: favicon.ico, the icon the HTML standard says to fetch when a
//     page names none, and Safari's apple-touch-icon.png and
//     apple-touch-icon-precomposed.png, which it fetches the same way;
//   - a crawler: robots.txt (RFC 9309), and ads.txt and app-ads.txt (IAB Tech
//     Lab);
//   - the host: _headers and _redirects (Cloudflare Pages and Netlify),
//     _routes.json and _worker.js (Cloudflare Pages), 404.html, which those
//     and GitHub Pages serve for a path that has no file, and CNAME (GitHub
//     Pages).
//
// A web app manifest is not one of them: a browser finds it by the page's
// <link rel="manifest">, which build follows, to the manifest's icons too.
var wellKnown = []string{
	"favicon.ico", "apple-touch-icon.png", "apple-touch-icon-precomposed.png",
	"robots.txt", "ads.txt", "app-ads.txt",
	"_headers", "_redirects", "_routes.json", "_worker.js", "404.html", "CNAME",
}

// WellKnown reports whether the file at rel is one that something asks for
// by a fixed URL: one of wellKnown, or a file below .well-known.
func WellKnown(rel string) bool {
	if slices.Contains(wellKnown, rel) {
		return true
	}
	rest, ok := strings.CutPrefix(rel, wellKnownDir+"/")
	if !ok {
		return false
	}
	for part := range strings.SplitSeq(rest, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

// Hidden reports whether the app file at rel stays out of the page: build
// never writes it and dev never serves it, whatever names it. That is what
// udone and the tools before it read (compat.HiddenAppPath), but for the
// well-known files, though .well-known starts with a dot.
func Hidden(rel string) bool {
	return compat.HiddenAppPath(rel) && !WellKnown(rel)
}

// kind is how of reads a file for what it refers to.
type kind int

const (
	kindOther kind = iota
	kindPage
	kindSheet
	kindManifest
	kindRobots
)

// kindOf is how of reads the file at rel, by its name: a page or style sheet
// by its extension, whatever its case, a manifest by .webmanifest or the name
// manifest.json, and robots.txt. A page's <link rel="manifest"> makes a file
// a manifest whatever its name, which Walk knows.
func kindOf(rel string) kind {
	switch strings.ToLower(path.Ext(rel)) {
	case ".html", ".htm":
		return kindPage
	case ".css":
		return kindSheet
	case ".webmanifest":
		return kindManifest
	}
	switch {
	case path.Base(rel) == "manifest.json":
		return kindManifest
	case rel == "robots.txt":
		return kindRobots
	}
	return kindOther
}

// of returns the files that the file at rel, holding content and read as k,
// refers to: an HTML page's, a style sheet's, a web app manifest's and
// robots.txt's sitemaps; other files refer to none. manifests are those of
// files that a page links as its web app manifests.
func of(rel string, k kind, content []byte) (files, manifests []string) {
	switch k {
	case kindPage:
		return htmlRefs(rel, content)
	case kindSheet:
		return CSS(rel, content), nil
	case kindManifest:
		return manifest(rel, content), nil
	case kindRobots:
		return sitemaps(content), nil
	}
	return nil, nil
}

// A File is what Walk's visit gives of a file.
type File struct {
	// Content is what the file holds, as the output has it, which Walk reads
	// for what it refers to (of) if Walk asked to read it. nil is a file
	// that is not there, or is not read.
	Content []byte
	// Refs, if not nil, are the files it refers to, which the caller found
	// itself, as build does in a module: Walk reads no Content then.
	Refs []string
}

// Walk visits the files of the app in app that the page refers to: seeds,
// such as index.html and what the modules name, and the well-known files the
// app has (WellKnown), then what each refers to in turn, breadth first, each
// once. visit gives what Walk reads of each file; read reports whether Walk
// reads its Content, which it does for a page, a style sheet, robots.txt and
// a web app manifest, by its name or a page's <link rel="manifest">. build
// and dev both walk with it, so that what dev serves is what build writes.
func Walk(app fs.FS, seeds []string, visit func(file string, read bool) (File, error)) error {
	known, err := wellKnownFiles(app)
	if err != nil {
		return err
	}
	queue := slices.Concat(seeds, known)
	manifests := map[string]bool{}
	seen := map[string]bool{}
	for len(queue) > 0 {
		file := queue[0]
		queue = queue[1:]
		if seen[file] {
			continue
		}
		seen[file] = true
		k := kindOf(file)
		if manifests[file] {
			k = kindManifest
		}
		got, err := visit(file, k != kindOther)
		if err != nil {
			return err
		}
		if got.Refs != nil {
			queue = append(queue, got.Refs...)
			continue
		}
		files, linked := of(file, k, got.Content)
		for _, m := range linked {
			manifests[m] = true
		}
		queue = append(queue, files...)
	}
	return nil
}

// wellKnownFiles are the well-known files that app has.
func wellKnownFiles(app fs.FS) ([]string, error) {
	top, err := fs.ReadDir(app, ".")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range top {
		if entry.Type().IsRegular() && WellKnown(entry.Name()) {
			files = append(files, entry.Name())
		}
	}
	err = fs.WalkDir(app, wellKnownDir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && WellKnown(name) {
			files = append(files, name)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return files, err
}

// Glob returns the files of app that pattern, one of Module's, matches.
func Glob(app fs.FS, pattern string) ([]string, error) {
	files, err := fs.Glob(app, pattern)
	if err != nil {
		return nil, fmt.Errorf("the pattern %q of a new URL(): %w", pattern, err)
	}
	return files, nil
}

// urlAttributes are the attributes of HTML that hold a URL, or with srcset,
// a list of URLs, each with a size.
var urlAttributes = []string{"src", "href", "xlink:href", "poster", "data", "srcset", "imagesrcset", "content"}

// htmlRefs returns the files that the page at rel refers to: the URLs in its
// elements' attributes, such as src, href and srcset, and in its <style>
// elements and style attributes. A <meta> that names an image, as og:image
// must, does so by an absolute URL, so an absolute URL in a <meta>'s content
// names the file at its path, whatever the host. manifests are those of the
// files that the page links with <link rel="manifest">.
func htmlRefs(rel string, page []byte) (found, manifests []string) {
	add := func(u string) {
		if file, ok := compat.ResolveURL(rel, u); ok {
			found = append(found, file)
		}
	}
	// What the tag being read links, and how.
	var linkHref, linkRel string
	isLink := false
	// A copy: the lexer writes into what it reads.
	l := html.NewLexer(parse.NewInputBytes(bytes.Clone(page)))
	inStyle := false
	for {
		tt, data := l.Next()
		switch tt {
		case html.ErrorToken:
			return found, manifests
		case html.StartTagToken:
			inStyle = bytes.EqualFold(l.Text(), []byte("style"))
			isLink, linkHref, linkRel = bytes.EqualFold(l.Text(), []byte("link")), "", ""
		case html.StartTagCloseToken, html.StartTagVoidToken:
			if isLink && slices.Contains(strings.Fields(strings.ToLower(linkRel)), "manifest") {
				if file, ok := compat.ResolveURL(rel, linkHref); ok {
					manifests = append(manifests, file)
				}
			}
			isLink = false
		case html.EndTagToken:
			inStyle = false
		case html.SVGToken, html.MathToken:
			// The lexer gives the whole element: read what is inside it,
			// past its <.
			inner, innerManifests := htmlRefs(rel, data[1:])
			found, manifests = append(found, inner...), append(manifests, innerManifests...)
		case html.TextToken:
			if inStyle {
				found = append(found, CSS(rel, data)...)
			}
		case html.AttributeToken:
			key, value := strings.ToLower(string(l.AttrKey())), compat.AttrValue(l.AttrVal())
			if isLink {
				switch key {
				case "href":
					linkHref = value
				case "rel":
					linkRel = value
				}
			}
			switch {
			case key == "style":
				found = append(found, CSS(rel, []byte(value))...)
			case !slices.Contains(urlAttributes, key):
			case strings.HasSuffix(key, "srcset"):
				for candidate := range strings.SplitSeq(value, ",") {
					if fields := strings.Fields(candidate); len(fields) > 0 {
						add(fields[0])
					}
				}
			case key == "content":
				// Most of <meta>'s contents are not URLs: only what reads as one.
				v := strings.TrimSpace(value)
				if parsed, err := url.Parse(v); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
					add(parsed.EscapedPath())
				} else if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "./") || strings.HasPrefix(v, "../") {
					add(v)
				}
			default:
				add(value)
			}
		}
	}
}

// CSS returns the files that the style sheet at rel refers to: by url(),
// src(), @import, and the strings of image-set() and -webkit-image-set().
func CSS(rel string, sheet []byte) []string {
	var found []string
	add := func(u string) {
		if file, ok := compat.ResolveURL(rel, u); ok {
			found = append(found, file)
		}
	}
	// A copy: the lexer may write into what it reads.
	l := css.NewLexer(parse.NewInputBytes(bytes.Clone(sheet)))
	var last css.TokenType // the last token read that is not white space or a comment
	var lastData string
	var open []string // the functions and parentheses the token is in, innermost last
	for {
		tt, data := l.Next()
		switch tt {
		case css.ErrorToken:
			return found
		case css.WhitespaceToken, css.CommentToken:
			continue
		case css.URLToken:
			add(urlToken(string(data)))
		case css.FunctionToken:
			open = append(open, strings.ToLower(string(data)))
		case css.LeftParenthesisToken:
			open = append(open, "(")
		case css.RightParenthesisToken:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		case css.StringToken:
			in := ""
			if len(open) > 0 {
				in = open[len(open)-1]
			}
			switch {
			case last == css.FunctionToken && (lastData == "url(" || lastData == "src("),
				last == css.AtKeywordToken && lastData == "@import",
				in == "image-set(" || in == "-webkit-image-set(":
				add(cssString(string(data)))
			}
		}
		last, lastData = tt, strings.ToLower(string(data))
	}
}

// urlToken is the URL of a url() token that is not a quoted string.
func urlToken(token string) string {
	inner := strings.TrimSpace(token[strings.IndexByte(token, '(')+1 : len(token)-1])
	if inner != "" && (inner[0] == '"' || inner[0] == '\'') {
		return cssString(inner)
	}
	return inner
}

// cssString is the value of a CSS string token, without its quotes.
func cssString(token string) string {
	if n := len(token); n >= 2 && token[n-1] == token[0] {
		return token[1 : n-1]
	}
	return strings.Trim(token, `"'`)
}

// manifest returns the files that the web app manifest at rel refers to: the
// src of its icons, screenshots and shortcuts' icons, which resolve against
// the manifest's URL.
func manifest(rel string, content []byte) []string {
	var doc any
	if json.Unmarshal(content, &doc) != nil {
		return nil // a manifest that does not parse is the browser's to report
	}
	var found []string
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for key, value := range v {
				if s, ok := value.(string); ok && key == "src" {
					if file, ok := compat.ResolveURL(rel, s); ok {
						found = append(found, file)
					}
					continue
				}
				walk(value)
			}
		case []any:
			for _, value := range v {
				walk(value)
			}
		}
	}
	walk(doc)
	slices.Sort(found)
	return found
}

// sitemaps returns the files that robots.txt names as sitemaps, by absolute
// URLs, as RFC 9309 has it.
func sitemaps(content []byte) []string {
	var found []string
	for line := range strings.SplitSeq(string(content), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "sitemap") {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		if file, ok := compat.ResolveURL("robots.txt", u.EscapedPath()); ok {
			found = append(found, file)
		}
	}
	return found
}

// quoted matches a string in double or single quotes, in two groups.
const quoted = `(?:"([^"\\\n]*)"|'([^'\\\n]*)')`

// moduleURL matches what names a file relative to a module: new URL() with
// import.meta.url, with a string or a template; import.meta.resolve(); and
// an import with a type, as of JSON, static or not.
var moduleURL = regexp.MustCompile(`new\s+URL\(\s*(?:"([^"\\\n]*)"|'([^'\\\n]*)'|` + "`([^`\\\\]*)`" + `)\s*,\s*import\.meta\.url\s*\)` +
	`|import\.meta\.resolve\(\s*` + quoted + `\s*\)` +
	`|\b(?:from|import)\s*` + quoted + `\s*(?:with|assert)\s*\{` +
	`|\bimport\(\s*` + quoted + `\s*,\s*\{\s*(?:with|assert)\b`)

// templateValue matches what a template inserts.
var templateValue = regexp.MustCompile(`\$\{[^}]*\}`)

// Module returns the files that the module at rel names relative to itself,
// by new URL("./x.svg", import.meta.url), import.meta.resolve("./x.json") or
// an import with a type, as a browser resolves them against the module's
// URL. A template, as
// new URL(`./tags/${name}.svg`, import.meta.url), names the files its
// pattern matches, as path.Match reads it: patterns holds those, each value
// a *, which matches within one directory, as Vite has it.
func Module(rel, code string) (files, patterns []string) {
	for _, m := range moduleURL.FindAllStringSubmatch(code, -1) {
		switch {
		case m[3] != "" && strings.Contains(m[3], "${"):
			if !strings.HasPrefix(m[3], "./") && !strings.HasPrefix(m[3], "../") {
				continue // where the files are depends on the values
			}
			parts := templateValue.Split(m[3], -1)
			for i, part := range parts {
				// A query or fragment, as ?inline, names no other file.
				if end := strings.IndexAny(part, "?#"); end >= 0 {
					parts = append(parts[:i], part[:end])
					break
				}
			}
			for i, part := range parts {
				parts[i] = escapeMatch(part)
			}
			if pattern, ok := compat.ResolveURL(rel, strings.Join(parts, "*")); ok {
				patterns = append(patterns, pattern)
			}
		default:
			u := strings.Join(m[1:], "") // the one group that matched
			if !strings.HasPrefix(u, "./") && !strings.HasPrefix(u, "../") {
				continue // a package's, or a URL
			}
			if file, ok := compat.ResolveURL(rel, u); ok {
				files = append(files, file)
			}
		}
	}
	return files, patterns
}

// escapeMatch escapes what path.Match would read as a pattern in s.
func escapeMatch(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}
