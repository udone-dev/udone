package reach

import (
	"io/fs"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/site"
)

// Site is app as the site named name has it: its page is index.html, and a
// well-known file of its own, as docs._headers, takes the place of the one
// every site shares. What reads the app's index.html then reads the site's.
func Site(app fs.FS, name string) fs.FS {
	if name == "" {
		return app
	}
	return siteFS{app: app, name: name}
}

type siteFS struct {
	app  fs.FS
	name string
}

var _ fs.ReadDirFS = siteFS{}

func (s siteFS) Open(name string) (fs.File, error) {
	switch {
	case name == site.Apex:
		return s.app.Open(site.Page(s.name))
	case slices.Contains(wellKnown, name):
		if own := s.name + "." + name; isFile(s.app, own) {
			return s.app.Open(own)
		}
	}
	return s.app.Open(name)
}

// ReadDir lists at the top the files the site has under another name in app
// by the name Open takes, sorted as fs.ReadDirFS asks.
func (s siteFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(s.app, name)
	if err != nil || name != "." {
		return entries, err
	}
	var listed []fs.DirEntry
	own := map[string]bool{}
	for _, entry := range entries {
		as, ok := strings.CutPrefix(entry.Name(), s.name+".")
		if ok && !entry.IsDir() && (as == site.Apex || slices.Contains(wellKnown, as)) {
			own[as], own[entry.Name()] = true, true
			listed = append(listed, renamed{entry, as})
		}
	}
	for _, entry := range entries {
		if !own[entry.Name()] && entry.Name() != site.Apex {
			listed = append(listed, entry)
		}
	}
	slices.SortFunc(listed, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return listed, nil
}

// renamed is an entry listed by another name.
type renamed struct {
	fs.DirEntry
	name string
}

var _ fs.DirEntry = renamed{}

func (r renamed) Name() string { return r.name }
