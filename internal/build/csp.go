package build

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tdewolff/parse/v2"
	htmllex "github.com/tdewolff/parse/v2/html"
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
// files, as the import map, which a browser loads from no file. Run it once
// nothing changes the pages any more, as after the prerender experiment,
// whose pages below the top hold import maps of their own URLs.
func WriteCSP(outDir string) ([]string, error) {
	sources := []string{"'self'"}
	err := filepath.WalkDir(outDir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(path.Ext(d.Name()), ".html") {
			return err
		}
		page, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		for _, script := range inlineScripts(page) {
			if source := scriptHash(script); !slices.Contains(sources, source) {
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
func scriptHash(script []byte) string {
	text := strings.ReplaceAll(strings.ReplaceAll(string(script), "\r\n", "\n"), "\r", "\n")
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// inlineScripts gives the text of each script element of page with no src,
// as it is between its tags.
func inlineScripts(page []byte) [][]byte {
	var scripts [][]byte
	// A copy: the lexer writes into what it reads.
	l := htmllex.NewLexer(parse.NewInputString(string(page)))
	inScript, hasSrc, open := false, false, false
	for {
		tt, data := l.Next()
		switch tt {
		case htmllex.ErrorToken:
			return scripts
		case htmllex.StartTagToken:
			inScript, hasSrc, open = strings.EqualFold(string(l.Text()), "script"), false, false
		case htmllex.AttributeToken:
			if inScript && strings.EqualFold(string(l.AttrKey()), "src") {
				hasSrc = true
			}
		case htmllex.StartTagCloseToken:
			open = inScript && !hasSrc
			if open {
				scripts = append(scripts, nil) // empty unless text follows
			}
		case htmllex.TextToken:
			if open {
				scripts[len(scripts)-1] = append(scripts[len(scripts)-1], data...)
			}
		case htmllex.EndTagToken:
			inScript, open = false, false
		default:
			open = false
		}
	}
}
