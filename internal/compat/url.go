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
