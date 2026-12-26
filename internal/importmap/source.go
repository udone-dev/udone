package importmap

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/site"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/html"
)

// compiledExts are the extensions of app files that are compiled. A plain .js
// is served and built as it is. Every import names its file with the
// extension, so these are never guessed.
var compiledExts = []string{".tsx", ".ts", ".jsx"}

// compiledFilter matches the files that are compiled, as an esbuild filter.
var compiledFilter = `\.(` + strings.ReplaceAll(strings.Join(compiledExts, "|"), ".", "") + `)$`

// Compiled reports whether a file with this extension is compiled, and so is
// built as a .js file.
func Compiled(ext string) bool { return slices.Contains(compiledExts, ext) }

// InlineScript is a script element of a page with no src: its type, in
// lower case, and its code, as it is between its tags.
type InlineScript struct {
	Type, Code string
}

// InlineScripts are the script elements page holds itself, with no src,
// read as PageEntries reads the page.
func InlineScripts(page []byte) []InlineScript {
	var scripts []InlineScript
	// A copy: the lexer writes into what it reads.
	l := html.NewLexer(parse.NewInputBytes(bytes.Clone(page)))
	var tag, kind string
	var src, inline bool
	for {
		tt, data := l.Next()
		switch tt {
		case html.ErrorToken:
			return scripts
		case html.StartTagToken:
			tag, kind, src = strings.ToLower(string(l.Text())), "", false
		case html.AttributeToken:
			switch strings.ToLower(string(l.AttrKey())) {
			case "src":
				src = true
			case "type":
				kind = strings.ToLower(strings.TrimSpace(compat.AttrValue(l.AttrVal())))
			}
		case html.StartTagCloseToken:
			inline = tag == "script" && !src
			if inline {
				scripts = append(scripts, InlineScript{Type: kind}) // no code unless text follows
			}
			continue
		case html.TextToken:
			if inline { // a script's text is one token
				scripts[len(scripts)-1].Code = string(data)
			}
		}
		inline = false
	}
}

// InlineModules are the code of the module scripts page, the app's
// index.html, holds itself, with no src (see InlineScripts).
func InlineModules(page []byte) []string {
	var modules []string
	for _, script := range InlineScripts(page) {
		if script.Type == "module" && script.Code != "" {
			modules = append(modules, script.Code)
		}
	}
	return modules
}

// Entries lists the modules the pages of the app's sites load themselves,
// each once: SiteEntries of each site. The app's imports are followed from
// them.
func Entries(appDir string) ([]string, error) {
	names, err := site.Names(os.DirFS(appDir))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		names = []string{""} // for the error that says index.html is missing
	}
	var all []string
	for _, name := range names {
		entries, err := SiteEntries(appDir, name)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !slices.Contains(all, entry) {
				all = append(all, entry)
			}
		}
	}
	return all, nil
}

// SiteEntries lists the modules the page of the site named name loads
// itself: the src of its module scripts (PageEntries), on disk.
func SiteEntries(appDir, name string) ([]string, error) {
	file := site.Page(name)
	page, err := os.ReadFile(filepath.Join(appDir, file))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf(`%s has no %s: add the app's page, with <!-- importmap --> in its <head> and <script type="module" src="/src/main.tsx"></script>`, appDir, file)
	}
	if err != nil {
		return nil, err
	}
	entries, err := PageEntries(page)
	if err != nil {
		if name != "" {
			err = fmt.Errorf("%s: %w", file, err)
		}
		return nil, err
	}
	for i, entry := range entries {
		entries[i] = filepath.Join(appDir, filepath.FromSlash(entry))
		if _, err := os.Stat(entries[i]); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("the page loads /%s, which the app does not have: add the file, or fix the src of the script in %s", entry, file)
		}
	}
	return entries, nil
}

// PageEntries lists the modules page, the app's index.html, loads itself:
// the src of its module scripts, relative to the app, read as a browser reads
// them: root-relative or relative to the page, the attributes quoted or not.
// A script of another site is not the app's.
func PageEntries(page []byte) ([]string, error) {
	var entries []string
	// A copy: the lexer writes into what it reads.
	l := html.NewLexer(parse.NewInputBytes(bytes.Clone(page)))
	var tag, src, kind string
	for {
		tt, _ := l.Next()
		switch tt {
		case html.ErrorToken:
			if len(entries) == 0 {
				return nil, errors.New(`index.html has no <script type="module" src="/...">: add one that loads the app, as <script type="module" src="/src/main.tsx"></script>`)
			}
			return entries, nil
		case html.StartTagToken:
			tag, src, kind = strings.ToLower(string(l.Text())), "", ""
		case html.AttributeToken:
			switch strings.ToLower(string(l.AttrKey())) {
			case "src":
				src = compat.AttrValue(l.AttrVal())
			case "type":
				kind = strings.ToLower(strings.TrimSpace(compat.AttrValue(l.AttrVal())))
			}
		case html.StartTagCloseToken, html.StartTagVoidToken:
			if tag != "script" || kind != "module" || strings.TrimSpace(src) == "" {
				continue
			}
			file, ok := compat.ResolveURL("index.html", src)
			if !ok {
				if u, err := url.Parse(strings.TrimSpace(src)); err == nil && (u.Scheme != "" || u.Host != "") {
					continue
				}
			}
			if !ok || path.Ext(file) == "" {
				return nil, fmt.Errorf("index.html loads %q, which is not a file of the app", src)
			}
			if compat.IsTest(file) {
				return nil, fmt.Errorf("index.html loads %q, which is a test: tests are not part of the app", src)
			}
			entries = append(entries, file)
		}
	}
}
