package build_test

import (
	"path/filepath"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/build"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A package that only the files joined to a barrel's wrapper import, as clsx
// by a component of a library, is in the output: the wrapper imports it.
func TestBuild_BarrelImportsPackage(t *testing.T) {
	ui, _ := npmtest.Package(t, "ui", "1.0.0", map[string]string{
		"package.json": `{"name":"ui","version":"1.0.0","type":"module","sideEffects":false,"main":"index.js"}`,
		"index.js":     `export { Button } from "./button.js"; export { Card } from "./card.js";`,
		"button.js":    `import { cx } from "cx"; export const Button = () => cx("button");`,
		"card.js":      `export const Card = () => "card";`,
	})
	cx, _ := npmtest.Package(t, "cx", "1.0.0", map[string]string{
		"package.json": `{"name":"cx","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `export const cx = (s) => "cx-" + s;`,
	})
	packages := []npm.Package{cx, ui}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, packages))
	app := apptest.App(t, map[string]string{
		"index.html":  `<html><head><!-- importmap --></head><script type="module" src="/src/main.ts"></script></html>`,
		"src/main.ts": `import { Button } from "ui"; console.log(Button());`,
	})
	made, err := importmap.Make(t.Context(), jsx.Compiler{}, jsx.Compiler{Production: true}, app, tree, packages, nil, nil)
	require.NoError(t, err)
	require.Contains(t, made.Production.Barrels, "ui")
	made.Lock = "lock-1"
	_, err = importmap.Write(filepath.Join(app, "js.importmap.json"), made)
	require.NoError(t, err)
	out := filepath.Join(app, "dist")

	_, err = build.Build(t.Context(), build.Options{Compiler: jsx.Compiler{Production: true}, AppDir: app, OutDir: out, PkgDir: tree, LockID: "lock-1", Base: "/", Locked: packages})

	require.NoError(t, err)
	got := built(t, out)
	assert.Contains(t, got["udone/barrel/ui.js.#.js"]+got["udone/barrel/ui.#.js"], `from"cx"`, "the wrapper imports it")
	assert.Contains(t, got["index.html"], `"cx":`, "the import map says where it is")
	assert.Contains(t, got, "udone/npm/#/cx/1.0.0/index.js")
}
