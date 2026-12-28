package build_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// siteApp is an app of two sites: both use the package shared, docs alone
// the package editor and its style sheet, and each has files of its own.
func siteApp(t *testing.T) (app, tree string, packages []npm.Package) {
	t.Helper()
	manifest := func(name string) string {
		return `{"name":"` + name + `","version":"1.0.0","type":"module","exports":{".":"./index.js","./style.css":"./style.css"}}`
	}
	shared, _ := npmtest.Package(t, "shared", "1.0.0", map[string]string{
		"package.json": manifest("shared"), "index.js": `export const shared = "of-shared";`,
	})
	editor, _ := npmtest.Package(t, "editor", "1.0.0", map[string]string{
		"package.json": manifest("editor"), "index.js": `import { shared } from "shared"; export const editor = "of-editor" + shared;`,
		"style.css": `.editor { color: red }`,
	})
	packages = []npm.Package{editor, shared}
	cache := t.TempDir()
	tree = filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, packages))
	app = apptest.App(t, map[string]string{
		"index.html":         `<html><head><title>apex</title><link rel="icon" href="/favicon.svg"><!-- importmap --></head><script type="module" src="/src/www/main.ts"></script></html>`,
		"docs.index.html":    `<html><head><title>docs</title><link rel="icon" href="/favicon.svg"><link rel="stylesheet" href="/src/docs/style.css"><!-- importmap --></head><script type="module" src="/src/docs/main.ts"></script></html>`,
		"favicon.svg":        `<svg/>`,
		"_headers":           "shared",
		"docs._headers":      "of docs",
		"notes.txt":          "",
		"src/logo.svg":       `<svg>logo</svg>`,
		"src/www/main.ts":    `import { shared } from "shared"; import logo from "../logo.svg"; console.log("www", shared, logo);`,
		"src/docs/main.ts":   `import { editor } from "editor"; import logo from "../logo.svg"; console.log("docs", editor, logo);`,
		"src/docs/style.css": `@import "editor/style.css"; p { color: blue }`,
	})
	made, err := importmap.Make(t.Context(), jsx.Compiler{}, jsx.Compiler{Production: true}, app, tree, packages, nil, nil)
	require.NoError(t, err)
	made.Lock = "lock-1"
	_, err = importmap.Write(filepath.Join(app, "js.importmap.json"), made)
	require.NoError(t, err)
	return app, tree, packages
}

// built are the files below out by their names, the hashes taken out.
func built(t *testing.T, out string) map[string]string {
	t.Helper()
	hash := regexp.MustCompile(`[0-9a-f]{8}`)
	got := map[string]string{}
	require.NoError(t, fs.WalkDir(os.DirFS(out), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
		got[hash.ReplaceAllString(name, "#")] = string(content)
		return err
	}))
	return got
}

// Each site's output is complete by itself, and has nothing only another
// site needs.
func TestBuild_Sites(t *testing.T) {
	app, tree, packages := siteApp(t)
	outs := map[string]map[string]string{}
	left := map[string][]string{}
	for _, name := range []string{"", "docs"} {
		out := filepath.Join(app, map[string]string{"": "dist", "docs": "docs.dist"}[name])

		result, err := build.Build(t.Context(), build.Options{Compiler: jsx.Compiler{Production: true}, AppDir: app, Name: name, OutDir: out, PkgDir: tree, LockID: "lock-1", Base: "/", Locked: packages})

		require.NoError(t, err)
		assert.Empty(t, result.Warnings)
		outs[name], left[name] = built(t, out), result.LeftOut
	}

	www, docs := outs[""], outs["docs"]
	assert.Contains(t, www["index.html"], "<title>apex</title>")
	assert.Contains(t, docs["index.html"], "<title>docs</title>")
	assert.Equal(t, "shared", www["_headers"])
	assert.Equal(t, "of docs", docs["_headers"], "a site's own takes the place of the shared one")
	for name, out := range outs {
		assert.Contains(t, out, "favicon.svg", name)
		assert.Contains(t, out, "src/logo.svg", name)
		assert.Contains(t, out, "udone/npm/#/shared/1.0.0/index.js", name)
	}
	assert.Contains(t, docs, "udone/npm/#/editor/1.0.0/index.js")
	assert.Contains(t, www, "src/www/main.#.js")
	for file, content := range www {
		assert.NotContains(t, file, "docs", "a file only docs needs")
		assert.NotContains(t, file, "editor", "a package only docs needs")
		assert.NotContains(t, content, "editor", "%s names a package only docs needs", file)
	}
	for file := range docs {
		assert.NotContains(t, file, "www")
	}
	assert.Equal(t, []string{"docs._headers", "notes.txt"}, left[""])
	assert.Equal(t, []string{"notes.txt"}, left["docs"])
}

// fakeTailwind is a Tailwind that inlines the editor's sheet, whose
// font tailwind.Open names so.
type fakeTailwind struct{}

func (fakeTailwind) Compile(context.Context, string, bool) ([]byte, error) {
	return []byte(`@font-face{font-family:e;src:url("udone-package:editor@1.0.0/font.woff2")}`), nil
}

// What a sheet that Tailwind compiles for one site inlines is not in the
// output of another, whether the page links the sheet or a module imports it.
func TestBuild_SitesTailwind(t *testing.T) {
	tests := map[string]struct{ link, module string }{
		"linked":   {link: `<link rel="stylesheet" href="/src/docs/style.css">`},
		"imported": {module: `import "./style.css";`},
	}
	editor, _ := npmtest.Package(t, "editor", "1.0.0", map[string]string{
		"package.json": `{"name":"editor","version":"1.0.0","exports":{"./style.css":"./style.css"}}`,
		"style.css":    `@font-face { font-family: e; src: url(./font.woff2) }`, "font.woff2": "font",
	})
	packages := []npm.Package{editor}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, packages))
	plugins := []string{"tailwind"}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{
				"index.html":         `<html><head><!-- importmap --></head><script type="module" src="/src/www/main.ts"></script></html>`,
				"docs.index.html":    `<html><head>` + tt.link + `<!-- importmap --></head><script type="module" src="/src/docs/main.ts"></script></html>`,
				"src/www/main.ts":    `console.log("www");`,
				"src/docs/main.ts":   tt.module + `console.log("docs");`,
				"src/docs/style.css": `@import "tailwindcss"; @import "./part.css";`,
				"src/docs/part.css":  `@import "editor/style.css";`,
			})
			made, err := importmap.Make(t.Context(), jsx.Compiler{}, jsx.Compiler{Production: true}, app, tree, packages, nil, plugins)
			require.NoError(t, err)
			made.Lock = "lock-1"
			_, err = importmap.Write(filepath.Join(app, "js.importmap.json"), made)
			require.NoError(t, err)
			outs := map[string]map[string]string{}
			for _, site := range []string{"", "docs"} {
				out := filepath.Join(t.TempDir(), "out")
				_, err := build.Build(t.Context(), build.Options{Compiler: jsx.Compiler{Production: true}, Styles: fakeTailwind{}, AppDir: app, Name: site, OutDir: out, PkgDir: tree, LockID: "lock-1", Plugins: plugins, Base: "/", Locked: packages})
				require.NoError(t, err)
				outs[site] = built(t, out)
			}

			assert.Contains(t, outs["docs"], "udone/npm/#/editor/1.0.0/font.woff2")
			for file := range outs[""] {
				assert.NotContains(t, file, "editor", "a font only docs shows")
			}
		})
	}
}

// A site's sheets are those its other pages link and its modules name, too.
func TestBuild_SitesSheets(t *testing.T) {
	tests := map[string]map[string]string{
		"another page links it": {"404.html": `<link rel="stylesheet" href="/src/print.css">`},
		"a module names it": {
			"src/www/main.ts": `import { shared } from "shared"; console.log(shared, new URL("../print.css", import.meta.url).href);`,
		},
		"a module names it by a pattern": {
			"src/www/main.ts": "import { shared } from \"shared\"; console.log(new URL(`../${shared}.css`, import.meta.url).href);",
		},
		"a worker names it": {
			"src/www/main.ts": `import { shared } from "shared"; console.log(shared); new Worker(new URL("./w.ts", import.meta.url), { type: "module" });`,
			"src/www/w.ts":    `self.postMessage(new URL("../print.css", import.meta.url).href);`,
		},
	}
	for name, files := range tests {
		t.Run(name, func(t *testing.T) {
			app, tree, packages := siteApp(t)
			apptest.Write(t, filepath.Join(app, "src", "print.css"), `@import "editor/style.css";`)
			for name, content := range files {
				apptest.Write(t, filepath.Join(app, filepath.FromSlash(name)), content)
			}
			out := filepath.Join(app, "dist")

			_, err := build.Build(t.Context(), build.Options{Compiler: jsx.Compiler{Production: true}, AppDir: app, OutDir: out, PkgDir: tree, LockID: "lock-1", Base: "/", Locked: packages})

			require.NoError(t, err)
			assert.Contains(t, built(t, out)["src/print.css"], ".editor")
		})
	}
}

// A record made before a site needed a package does not cover the site.
func TestBuild_SitesStaleRecord(t *testing.T) {
	app, tree, packages := siteApp(t)
	record := filepath.Join(app, "js.importmap.json")
	made, err := importmap.Read(record)
	require.NoError(t, err)
	delete(made.Production.Integrity, "editor@1.0.0/index.js")
	_, err = importmap.Write(record, &made)
	require.NoError(t, err)

	_, err = build.Build(t.Context(), build.Options{Compiler: jsx.Compiler{Production: true}, AppDir: app, Name: "docs", OutDir: filepath.Join(app, "docs.dist"), PkgDir: tree, LockID: "lock-1", Base: "/", Locked: packages})

	assert.ErrorContains(t, err, "js.importmap.json does not cover editor@1.0.0/index.js; run udone tidy")
	assert.NoDirExists(t, filepath.Join(app, "docs.dist"))
}
