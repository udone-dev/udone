// Package site names the sites of a project: index.html is the page of the
// apex domain, and docs.index.html beside it that of the subdomain docs
// (ADR 0018).
package site

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
)

// Apex is the page of the site with no name, the only one most projects have.
const Apex = "index.html"

const (
	pageSuffix = "." + Apex
	outDir     = "dist"
)

// label matches a DNS label, in the lower case a host is compared in.
var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Name is the name of the site whose page is the file named page, beside
// package.json: "" for index.html, and docs for docs.index.html. ok is false
// for a file that is no site's page.
func Name(page string) (name string, ok bool) {
	if page == Apex {
		return "", true
	}
	name, ok = strings.CutSuffix(page, pageSuffix)
	return name, ok && label.MatchString(name)
}

// Page is the page of the site named name, the opposite of Name.
func Page(name string) string {
	if name == "" {
		return Apex
	}
	return name + pageSuffix
}

// Out is the directory build writes the site named name into, beside its
// page: dist, and docs.dist for docs.
func Out(name string) string {
	if name == "" {
		return outDir
	}
	return name + "." + outDir
}

// Reserved reports whether the file or directory named top, beside
// package.json, is the page or the output of a site with a name.
func Reserved(top string) bool {
	if name, ok := Name(top); ok {
		return name != ""
	}
	name, ok := strings.CutSuffix(top, "."+outDir)
	return ok && label.MatchString(name)
}

// Names are the names of the sites app has a page of, in order, the apex
// first.
func Names(app fs.FS) ([]string, error) {
	top, err := fs.ReadDir(app, ".")
	if err != nil {
		return nil, err
	}
	var names []string
	apex := false
	for _, entry := range top {
		name, ok := Name(entry.Name())
		switch {
		case !ok || entry.IsDir():
		case name == "":
			apex = true
		default:
			names = append(names, name)
		}
	}
	if apex {
		names = append([]string{""}, names...)
	}
	return names, nil
}

// OfHost is the name a request's host, with no port, asks a server on this
// machine for: docs for docs.localhost, and "" for any other.
func OfHost(host string) string {
	name, ok := strings.CutSuffix(strings.TrimSuffix(strings.ToLower(host), "."), ".localhost")
	if !ok || !label.MatchString(name) {
		return ""
	}
	return name
}

// Split takes what a command is given as DIR, which may name a site's page
// instead, as app/docs.index.html, into the project's directory and that
// page, "" if arg names none.
func Split(arg string) (dir, page string) {
	base := filepath.Base(arg)
	if _, ok := Name(base); !ok {
		return arg, ""
	}
	return filepath.Dir(arg), base
}
