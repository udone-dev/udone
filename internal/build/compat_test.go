package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An app written for a bundler: the output holds only what a browser takes.
func TestBuild_Compat(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":       testPage,
		"src/main.tsx":     `import "greet"; import "./style.css"; import "./more.css"; import("./late.css"); import "./img/icon"; import { a } from "/src/lib/a"; import { b } from "./old"; console.log(a, b, new URL("./worker.js", import.meta.url));`,
		"src/lib/a.ts":     `export const a = 1;`,
		"src/old/index.js": `export { a as b } from "../lib/a";`,
		"src/style.css":    `p { color: red }`,
		"src/more.css":     `b { color: blue }`,
		"src/late.css":     `i { color: green }`,
		"src/worker.js":    `import "./style.css"; import "./old/index.js";`,
		"src/img/icon.ts":  `import logo from "../logo.svg"; console.log(logo);`,
		"src/logo.svg":     `<svg/>`,
	})
	var plugins []string
	recordPath := filepath.Join(app, "js.importmap.json")
	made, err := importmap.Read(recordPath)
	require.NoError(t, err)
	made.Plugins = plugins
	_, err = importmap.Write(recordPath, &made)
	require.NoError(t, err)
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, made.Lock, plugins))

	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
		require.NoError(t, err)
		return string(content)
	}
	_, main := readHashed(t, out, "src/main.js")
	assert.NotContains(t, main, "style.css", "the style sheets it imports are linked from index.html")
	assert.Contains(t, main, "Promise.resolve({})", "a dynamic import of one is already applied")
	page := read("index.html")
	style, more, late := strings.Index(page, `href="/src/style.`), strings.Index(page, `href="/src/more.`), strings.Index(page, `href="/src/late.`)
	assert.True(t, 0 < style && style < more && more < late, "linked in the order the imports apply: %s", page)
	assert.NotContains(t, page, `href="/src/style.css"`, "by the name that carries its content's hash")
	assert.Contains(t, main, `console.log(1,1,`, "the import from the root and the folder's index are bundled")
	assert.NotContains(t, main, "lib/a")
	assert.Contains(t, read("src/old/index.js"), `"../lib/a.js"`, "a plain module, copied, has its imports rewritten")
	assert.Contains(t, read("src/worker.js"), `"./style.css.js"`, "a copied module imports the module beside the sheet")
	assert.Contains(t, read("src/style.css.js"), `new URL("./style.css", import.meta.url)`)
	assert.NoFileExists(t, filepath.Join(out, "src", "more.css.js"), "no module beside a sheet only the bundle imports")
	assert.Contains(t, main, `"./logo.svg"`, "an asset's URL is its own, as copied")
	assert.NotContains(t, main, "logo.svg.js")
	assert.Equal(t, "<svg/>", read("src/logo.svg"))
}
