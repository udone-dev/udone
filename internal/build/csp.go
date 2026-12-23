package build

import (
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
)

// cspFile is where the output holds the Content Security Policy sources its
// pages need (see WriteCSP).
const cspFile = udone + "/csp.json"

// csp is the content of cspFile, keyed by the directive, as a server or a
// static host's header rules use it.
type csp struct {
	ScriptSrc []string `json:"script-src"`
}

// WriteCSP writes into outDir, as udone/csp.json, the script-src sources
// that the pages of the output need, and returns them: 'self', for the
// scripts the output holds, and the hash of each inline script of its HTML
// files, as the import map, which a browser loads from no file, but for
// structured data, which does not run and so needs none: a hash for that of
// each page would outgrow a header. Run it once nothing changes the pages any
// more, as after the prerender experiment, whose pages below the top hold
// import maps of their own URLs.
func WriteCSP(outDir string) ([]string, error) {
	outDir = compat.Real(outDir) // WalkDir follows no link, even to start at
	sources := []string{"'self'"}
	err := filepath.WalkDir(outDir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(path.Ext(d.Name()), ".html") {
			return err
		}
		page, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		for _, script := range importmap.InlineScripts(page) {
			if script.Type == "application/ld+json" {
				continue
			}
			if source := scriptHash(script.Code); !slices.Contains(sources, source) {
				sources = append(sources, source)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(sources[1:]) // in the same order from one build to the next
	content, err := json.MarshalIndent(csp{ScriptSrc: sources}, "", "  ")
	if err != nil {
		return nil, err
	}
	return sources, writeFile(outDir, cspFile, string(content)+"\n")
}

// scriptHash is the CSP source that allows the inline script whose text is
// script: the hash of its text as the browser reads it, once the HTML
// parser has made each line end a line feed.
func scriptHash(script string) string {
	text := strings.ReplaceAll(strings.ReplaceAll(script, "\r\n", "\n"), "\r", "\n")
	return "'" + integrity([]byte(text)) + "'"
}
