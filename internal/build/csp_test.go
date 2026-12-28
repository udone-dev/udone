package build

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cspHash is the CSP source of the inline script whose text is text.
func cspHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// readCSP reads the script-src sources of the output's csp.json.
func readCSP(tb testing.TB, out string) []string {
	tb.Helper()
	content, err := os.ReadFile(filepath.Join(out, "udone", "csp.json"))
	require.NoError(tb, err)
	var got map[string][]string
	require.NoError(tb, json.Unmarshal(content, &got))
	return got["script-src"]
}

func TestBuild_ContentSecurityPolicy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	made := &importmap.Record{
		Lock:    importmap.LockID([]byte(testLock)),
		Plugins: []string{importmap.CommonJSPlugin},
		Production: importmap.Map{
			Imports:   map[string]string{"greet": "greet@1.0.0/index.js"},
			Integrity: map[string]string{"greet@1.0.0/index.js": ""},
			Process:   true,
		},
	}
	app := apptest.App(t, map[string]string{
		"index.html":   testPage,
		"src/main.tsx": `import { hello } from "greet"; console.log(hello);`,
	})
	_, err := importmap.Write(filepath.Join(app, "js.importmap.json"), made)
	require.NoError(t, err)
	out := filepath.Join(app, "dist")
	_, err = Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: made.Lock, Plugins: made.Plugins, Base: "/"})
	require.NoError(t, err)

	sources, err := WriteCSP(out)

	require.NoError(t, err)
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	scripts := importmap.InlineScripts(page)
	require.Len(t, scripts, 1, "the import map is the page's only inline script: %s", page)
	importMap := regexp.MustCompile(`<script type="importmap">(.*?)</script>`).FindSubmatch(page)
	require.NotNil(t, importMap, string(page))
	assert.Equal(t, string(importMap[1]), scripts[0].Code)
	assert.Equal(t, []string{"'self'", cspHash(string(importMap[1]))}, sources, "the hash of the import map's text")
	assert.Equal(t, sources, readCSP(t, out))

	shim, err := filepath.Glob(filepath.Join(out, "udone", "process.????????.js"))
	require.NoError(t, err)
	require.Len(t, shim, 1)
	code, err := os.ReadFile(shim[0])
	require.NoError(t, err)
	assert.Equal(t, importmap.ProcessShim("production"), string(code))
	assert.Contains(t, string(page), `</script><script src="/udone/`+filepath.Base(shim[0])+`"></script>`,
		"the shim loads right after the import map, before any module")
}

func TestWriteCSP(t *testing.T) {
	out := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(out, "about"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(out, "index.html"), []byte(
		"<script type=\"importmap\">{\"imports\":{}}</script><script src=\"./a.js\"></script>"+
			"<SCRIPT>let a = 1;\r\nlet b = 2;</SCRIPT><script type=\"module\" src=\"./main.js\"></script><p>text</p>"+
			"<script type=\"application/ld+json\">{\"@type\":\"Thing\"}</script>"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(out, "about", "index.html"), []byte(
		`<script type="importmap">{"imports":{"a":"../a.js"}}</script><script type="importmap">{"imports":{}}</script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(out, "notes.txt"), []byte(`<script>not a page</script>`), 0o644))

	got, err := WriteCSP(out)

	require.NoError(t, err)
	want := []string{cspHash(`{"imports":{}}`), cspHash("let a = 1;\nlet b = 2;"), cspHash(`{"imports":{"a":"../a.js"}}`)}
	slices.Sort(want)
	assert.Equal(t, append([]string{"'self'"}, want...), got,
		"each inline script of every page once, hashed as the browser reads it, with its line ends made line feeds; "+
			"a script with a src, structured data, and a file that is no page need nothing")
	assert.Equal(t, got, readCSP(t, out))
}

// The output may be a link to where it is, as a host's current release is.
func TestWriteCSP_Link(t *testing.T) {
	dir := t.TempDir()
	release, current := filepath.Join(dir, "42"), filepath.Join(dir, "current")
	require.NoError(t, os.Mkdir(release, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(release, "index.html"), []byte(`<script type="importmap">{}</script>`), 0o644))
	if err := os.Symlink(release, current); err != nil {
		t.Skip("no symbolic links here:", err)
	}

	sources, err := WriteCSP(current)

	require.NoError(t, err)
	assert.Len(t, sources, 2, "'self', and the import map's hash")
	assert.FileExists(t, filepath.Join(release, "udone", "csp.json"))
}
