package compat

import (
	"html"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// scheme matches the start of a URL that names its scheme, as data: does.
var scheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// ResolveURL is the file of the app that the URL u names from the file at rel,
// if it names one: a path relative to rel, or to the app if it starts with
// /. A URL with a scheme or a host, such as data: or //cdn.example, names
// none, and neither does one outside the app or a fragment of the page.
func ResolveURL(rel, u string) (string, bool) {
	u = strings.TrimSpace(u)
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	if u == "" || strings.HasPrefix(u, "//") || scheme.MatchString(u) {
		return "", false
	}
	if unescaped, err := url.PathUnescape(u); err == nil {
		u = unescaped
	}
	var file string
	if root, ok := strings.CutPrefix(u, "/"); ok {
		file = path.Clean(root)
	} else {
		file = path.Join(path.Dir(rel), u)
	}
	if file == "." || file == ".." || strings.HasPrefix(file, "../") || strings.HasPrefix(file, "/") {
		return "", false
	}
	return file, true
}

// AttrValue is an attribute's value without its quotes, with its
// character references decoded, as &amp; for &.
func AttrValue(value []byte) string {
	if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
		value = value[1 : n-1]
	}
	return html.UnescapeString(string(value))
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

// ModuleFiles returns the files that the module at rel names relative to itself,
// by new URL("./x.svg", import.meta.url), import.meta.resolve("./x.json") or
// an import with a type, as a browser resolves them against the module's
// URL. A template, as
// new URL(`./tags/${name}.svg`, import.meta.url), names the files its
// pattern matches, as path.Match reads it: patterns holds those, each value
// a *, which matches within one directory, as Vite has it.
func ModuleFiles(rel, code string) (files, patterns []string) {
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
			if pattern, ok := ResolveURL(rel, strings.Join(parts, "*")); ok {
				patterns = append(patterns, pattern)
			}
		default:
			u := strings.Join(m[1:], "") // the one group that matched
			if !strings.HasPrefix(u, "./") && !strings.HasPrefix(u, "../") {
				continue // a package's, or a URL
			}
			if file, ok := ResolveURL(rel, u); ok {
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
