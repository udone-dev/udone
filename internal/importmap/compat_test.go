package importmap

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/tailwind"
	"github.com/foalk-inc/udone/internal/viteenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bundlerApp is written as for a bundler, and imports no package but the one
// in pkgDir, imported from the root.
func bundlerApp(tb testing.TB) (app, pkgDir string) {
	tb.Helper()
	app, pkgDir = tb.TempDir(), tb.TempDir()
	write := func(dir, name, content string) {
		file := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(tb, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(tb, os.WriteFile(file, []byte(content), 0o644))
	}
	write(app, "index.html", `<script type="module" src="/src/main.ts"></script>`)
	write(app, "src/main.ts", `import { a } from "/src/lib/a"; import "./style.css"; console.log(a);`)
	write(app, "src/lib/a.ts", `export { greet as a } from "greet";`)
	write(app, "src/style.css", `@import "tailwindcss"; p { background: url("./missing.png") }`)
	write(pkgDir, "greet/package.json", `{"name": "greet", "version": "1.0.0", "exports": "./index.js"}`)
	write(pkgDir, "greet/index.js", `export const greet = 1;`)
	return app, pkgDir
}

func TestMake_Compat(t *testing.T) {
	app, pkgDir := bundlerApp(t)
	c := jsx.Compiler{ImportSource: "react"}

	made, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"greet": "greet@1.0.0/index.js"}, made.Imports, "an import from the root is not a package, and what a style sheet imports is not either")
}

// All the plugins an app needs are named at once, with the field that turns
// them on.
func TestMake_NeedPlugins(t *testing.T) {
	app, pkgDir := bundlerApp(t)
	c := jsx.Compiler{ImportSource: "react"}

	_, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{CommonJSPlugin})

	require.Error(t, err)
	assert.Equal(t, `the app needs plugins it does not have on:
  tailwind       src/style.css uses Tailwind, to compile Tailwind CSS 4
Turn them on in package.json:
  "udone": { "plugins": ["commonjs", "tailwind"] }
What each one does: https://docs.udone.dev/plugins`, err.Error())
}

func TestMake_UnknownPlugin(t *testing.T) {
	app, pkgDir := bundlerApp(t)
	c := jsx.Compiler{ImportSource: "react"}

	_, err := Make(t.Context(), c, c, app, pkgDir, nil, nil, []string{"tailwindcss"})

	assert.ErrorContains(t, err, `unknown plugin "tailwindcss" in udone.plugins: udone runs only its own plugins, which are:`)
	assert.ErrorContains(t, err, "\n  tailwind       compile Tailwind CSS 4")
}

// The app imports a package's style sheet as bundlers let it: the import map
// sends it to a module that adds it to the page, and the record holds the
// files the sheet pulls in too, which build hosts beside it.
func TestMake_PackageStyleSheet(t *testing.T) {
	app, pkgDir := bundlerApp(t)
	write := func(name, content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "greet", name), []byte(content), 0o644))
	}
	write("package.json", `{"name": "greet", "version": "1.0.0"}`)
	write("style.css", `@import "./base.css"; p { background: url(./bg.png) } @font-face { src: url("font.woff2?#iefix") } a { background: url(data:image/png;base64,AA) }`)
	write("base.css", `body { background: url(./missing.png) }`)
	write("bg.png", "png")
	write("font.woff2", "font")
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.ts"), []byte(`import "greet/style.css";`), 0o644))
	c := jsx.Compiler{ImportSource: "react"}

	made, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

	require.NoError(t, err)
	assert.Equal(t, []string{"greet/style.css"}, made.Styles)
	assert.Equal(t, "greet@1.0.0/style.css", made.Imports["greet/style.css"])
	for _, file := range []string{"style.css", "base.css", "bg.png", "font.woff2"} {
		assert.Contains(t, made.Production.Integrity, "greet@1.0.0/"+file)
	}
	assert.NotContains(t, made.Integrity, "greet@1.0.0/missing.png", "the browser does not find it either")
	assert.NotContains(t, made.Production.Preload, "greet@1.0.0/style.css", "a style sheet is not a module")
	head, err := made.Head(func(file string) string { return "/npm/" + file }, func(path string) string { return "/@udone/" + path })
	require.NoError(t, err)
	assert.Contains(t, head, `"greet/style.css":"/@udone/css/greet/style.css.js"`)
	file, integrity, ok := made.Style("greet/style.css")
	assert.True(t, ok)
	assert.Equal(t, "greet@1.0.0/style.css", file)
	assert.Equal(t, made.Integrity[file], integrity)
}

// What only bundlers make of a package's style sheet is an error.
func TestMake_PackageStyleSheet_Unsupported(t *testing.T) {
	tests := map[string]struct {
		main, index, want string
	}{
		"imported by the package": {
			main: `import { greet } from "greet"; console.log(greet);`, index: `import "./style.css"; export const greet = 1;`,
			want: `greet/index.js imports "./style.css", a .css file of a package, which a browser cannot load as a module`,
		},
		"a CSS module": {
			main: `import "greet/style.module.css";`, index: `export const greet = 1;`,
			want: `src/main.ts imports "greet/style.module.css", a CSS module of a package, which udone does not load`,
		},
		"importing another package's sheet": {
			main: `import "greet/themed.css";`, index: `export const greet = 1;`,
			want: `greet/themed.css imports "base/theme.css", a style sheet of another package, which udone does not serve`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app, pkgDir := bundlerApp(t)
			for file, content := range map[string]string{
				"package.json": `{"name": "greet", "version": "1.0.0"}`, "index.js": tt.index,
				"style.css": `p {}`, "style.module.css": `.a {}`, "themed.css": `@import "base/theme.css";`,
			} {
				require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "greet", file), []byte(content), 0o644))
			}
			require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.ts"), []byte(tt.main), 0o644))
			c := jsx.Compiler{ImportSource: "react"}

			_, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

			assert.ErrorContains(t, err, tt.want)
		})
	}
}

// A style sheet of the app that @imports a package's sheet by its specifier,
// as bundlers let it, has the record hold that sheet as a style sheet of the
// package, and the files it pulls in, wherever the app's sheet is reached
// from.
func TestMake_SheetImportsPackageSheet(t *testing.T) {
	tests := map[string]struct {
		files map[string]string // of the app
	}{
		"linked by the page": {files: map[string]string{
			"src/main.ts":   `console.log(1);`,
			"src/style.css": `@import "greet/style.css"; p { color: red }`,
		}},
		"imported by a module": {files: map[string]string{
			"src/main.ts":   `import "./style.css";`,
			"src/style.css": `@import url("greet/style.css") layer(base);`,
		}},
		"nested in a sheet a module imports": {files: map[string]string{
			"src/main.ts":        `import "./style.css";`,
			"src/style.css":      `@import "./base/fonts.css";`,
			"src/base/fonts.css": `@import url(greet/style.css);`,
		}},
		"in a CSS module": {files: map[string]string{
			"src/main.ts":         `import card from "./card.module.css"; console.log(card);`,
			"src/card.module.css": `@import "greet/style.css"; .card {}`,
		}},
		"in a plain sheet a CSS module imports": {files: map[string]string{
			"src/main.ts":         `import card from "./card.module.css"; console.log(card);`,
			"src/card.module.css": `@import "./fonts.css"; .card {}`,
			"src/fonts.css":       `@import "greet/style.css";`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app, pkgDir := sheetApp(t, tt.files)
			c := jsx.Compiler{ImportSource: "react"}

			made, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

			require.NoError(t, err)
			for _, m := range []Map{made.Map, made.Production} {
				assert.Equal(t, []string{"greet/style.css"}, m.Styles)
				assert.Equal(t, "greet@1.0.0/style.css", m.Imports["greet/style.css"])
				assert.Contains(t, m.Integrity, "greet@1.0.0/style.css")
				assert.Contains(t, m.Integrity, "greet@1.0.0/font.woff2", "the font the sheet refers to")
			}
		})
	}
}

// What the browser or Tailwind loads itself is left out: a sheet beside the
// app's of the name it @imports, and all a sheet Tailwind compiles @imports.
func TestMake_SheetImportsPackageSheet_LeftAlone(t *testing.T) {
	tests := map[string]struct {
		files map[string]string // of the app
	}{
		"a sheet beside it": {files: map[string]string{
			"src/main.ts":         `import "./style.css";`,
			"src/style.css":       `@import "greet/style.css";`,
			"src/greet/style.css": `p {}`,
		}},
		"in a sheet Tailwind compiles": {files: map[string]string{
			"src/main.ts":   `import "./style.css";`,
			"src/style.css": `@import "tailwindcss"; @import "greet/style.css";`,
		}},
		"in a comment": {files: map[string]string{
			"src/main.ts":   `import "./style.css";`,
			"src/style.css": `/* @import "greet/style.css"; */ p {}`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app, pkgDir := sheetApp(t, tt.files)
			c := jsx.Compiler{ImportSource: "react"}

			made, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

			require.NoError(t, err)
			assert.Empty(t, made.Styles)
			assert.NotContains(t, made.Integrity, "greet@1.0.0/style.css")
		})
	}
}

// A package's sheet that Tailwind inlines is not served, but the files it
// refers to are, for tailwind.PackageURLs to point its url()s at: those of
// the sheets it @imports too. tailwindcss's own sheets are not walked.
func TestMake_TailwindInlinesPackageSheet(t *testing.T) {
	tests := map[string]struct {
		files map[string]string // of the app
		// plain is whether the sheet that @imports it is a plain sheet too,
		// which the page may link, and which dev and build point at it.
		plain bool
	}{
		"in a sheet Tailwind compiles": {files: map[string]string{
			"src/main.ts":   `import "./style.css";`,
			"src/style.css": `@import "greet/all.css"; @import "tailwindcss";`,
		}},
		"in a partial of one": {files: map[string]string{
			"src/main.ts":   `import "./style.css";`,
			"src/style.css": `@import "./fonts.css"; @import "tailwindcss";`,
			"src/fonts.css": `@import url(greet/all.css) layer(base);`,
		}, plain: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app, pkgDir := sheetApp(t, tt.files)
			require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "greet", "all.css"), []byte(`@import "./style.css"; @font-face { font-family: Bold; src: url("./bold.woff2?v=1") format("woff2"), url(https://cdn.example/x.woff2) }`), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "greet", "bold.woff2"), []byte("bold"), 0o644))
			c := jsx.Compiler{ImportSource: "react"}

			made, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

			require.NoError(t, err)
			for _, m := range []Map{made.Map, made.Production} {
				assert.Contains(t, m.Integrity, "greet@1.0.0/bold.woff2")
				assert.Contains(t, m.Integrity, "greet@1.0.0/font.woff2", "of the sheet it @imports")
				if !tt.plain {
					assert.Equal(t, []string{"greet@1.0.0/bold.woff2", "greet@1.0.0/font.woff2"}, slices.Sorted(maps.Keys(m.Integrity)), "the fonts, not the sheets")
					assert.Empty(t, m.Styles)
				}
			}
		})
	}
}

// A sheet of a package that no locked package provides is an error, as a
// module's import of one is.
func TestMake_SheetImportsPackageSheet_Unlocked(t *testing.T) {
	app, pkgDir := sheetApp(t, map[string]string{
		"src/main.ts":   `console.log(1);`,
		"src/style.css": `@import "other/style.css";`,
	})
	c := jsx.Compiler{ImportSource: "react"}

	_, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "greet", Version: "1.0.0"}}, nil, []string{tailwind.Plugin})

	assert.EqualError(t, err, `src/style.css:1: imports "other/style.css", which is neither a file beside it nor a sheet of a locked package`)
}

// sheetApp is an app of files, besides index.html, and a package, greet,
// with a style sheet that refers to a font.
func sheetApp(t *testing.T, files map[string]string) (app, pkgDir string) {
	t.Helper()
	app, pkgDir = t.TempDir(), t.TempDir()
	write := func(dir, name, content string) {
		file := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
	}
	write(app, "index.html", `<link rel="stylesheet" href="/src/style.css"><script type="module" src="/src/main.ts"></script>`)
	for name, content := range files {
		write(app, name, content)
	}
	write(pkgDir, "greet/package.json", `{"name": "greet", "version": "1.0.0"}`)
	write(pkgDir, "greet/style.css", `@font-face { font-family: Greet; src: url(./font.woff2) }`)
	write(pkgDir, "greet/font.woff2", "font")
	return app, pkgDir
}

// A style sheet the page links is not among what the modules import, and
// needs the plugin all the same.
func TestMake_NeedPlugins_LinkedSheet(t *testing.T) {
	app, pkgDir := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(app, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(app, "index.html"), []byte(`<link rel="stylesheet" href="/src/style.css"><script type="module" src="/src/main.ts"></script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.ts"), []byte(`console.log(1);`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "style.css"), []byte(`@import "tailwindcss";`), 0o644))
	c := jsx.Compiler{ImportSource: "react"}

	_, err := Make(t.Context(), c, c, app, pkgDir, nil, nil, nil)

	assert.ErrorContains(t, err, "tailwind       src/style.css uses Tailwind")
}

// import.meta.env needs no plugin since 0.6.1, and the plugin's name of 0.6.0
// is taken still, which PluginWarnings says to take out.
func TestMake_ViteEnvBuiltIn(t *testing.T) {
	app, pkgDir := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(app, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(app, "index.html"), []byte(`<script type="module" src="/src/main.tsx"></script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.tsx"), []byte(`const api: string = import.meta.env.VITE_API; console.log(api);`), 0o644))
	c := jsx.Compiler{ImportSource: "react"}
	tests := map[string][]string{
		"no plugin":                   nil,
		"the plugin's name, of 0.6.0": {viteenv.Plugin},
	}
	for name, plugins := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Make(t.Context(), c, c, app, pkgDir, nil, nil, plugins)

			assert.NoError(t, err)
		})
	}
}

func TestPluginWarnings(t *testing.T) {
	tests := map[string]struct {
		plugins []string
		want    []string
	}{
		"none": {plugins: []string{"react", "tailwind"}},
		"retired": {plugins: []string{"react", "vite-env", "vite-glob"}, want: []string{
			`udone.plugins: udone does what the vite-env plugin did with no plugin since 0.6.1 (a module reads import.meta.env as Vite defines it); take "vite-env" out of it`,
			`udone.plugins: udone does what the vite-glob plugin did with no plugin since 0.6.1 (a module calls import.meta.glob as Vite defines it); take "vite-glob" out of it`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, PluginWarnings(tt.plugins))
		})
	}
}

// An asset needs no plugin, though esbuild has no loader for it.
func TestMake_Asset(t *testing.T) {
	app, pkgDir := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(app, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(app, "index.html"), []byte(`<script type="module" src="/src/main.ts"></script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.ts"), []byte(`import logo from "./logo.svg"; console.log(logo);`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "logo.svg"), []byte(`<svg/>`), 0o644))
	c := jsx.Compiler{ImportSource: "react"}

	_, err := Make(t.Context(), c, c, app, pkgDir, nil, nil, nil)

	assert.NoError(t, err)
}

func TestExportNames_Comments(t *testing.T) {
	pkgDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(pkgDir, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "pkg", "index.js"), []byte(`
module.exports = {
  // Don't break on apostrophes or { braces }
  first: 1,
  /* { nested, "quotes" */
  second: 2,
};
`), 0o644))

	names, err := exportNames(pkgDir, map[string]map[string]string{"pkg@1.0.0/index.js": {}}, "pkg@1.0.0/index.js", map[string]bool{})
	require.NoError(t, err)
	assert.Equal(t, []string{"first", "second"}, names)
}

func TestMake_RelativeDirImportError(t *testing.T) {
	tests := map[string]struct {
		entry string
		spec  string
	}{
		"dot":       {entry: "pkg/sub.js", spec: "."},
		"dotdot":    {entry: "pkg/a/b/c/sub.js", spec: "../.."},
		"slash dot": {entry: "pkg/sub.js", spec: "./sub/."},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app, pkgDir := t.TempDir(), t.TempDir()
			write := func(dir, fileName, content string) {
				file := filepath.Join(dir, filepath.FromSlash(fileName))
				require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
				require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
			}
			write(app, "index.html", `<script type="module" src="/src/main.ts"></script>`)
			write(app, "src/main.ts", `import "pkg/sub";`)
			write(pkgDir, "pkg/package.json", `{"name":"pkg","version":"1.0.0","type":"module","exports":{"./sub":"./`+strings.TrimPrefix(tt.entry, "pkg/")+`"}}`)
			write(pkgDir, "pkg/index.js", `export const root = 1;`)
			write(pkgDir, "pkg/a/index.js", `export const a = 1;`)
			write(pkgDir, "pkg/sub/index.js", `export const sub = 1;`)
			write(pkgDir, tt.entry, `export * from "`+tt.spec+`";`)
			c := jsx.Compiler{ImportSource: "react"}

			_, err := Make(t.Context(), c, c, app, pkgDir, []npm.Package{{Name: "pkg", Version: "1.0.0"}}, nil, nil)

			assert.ErrorContains(t, err, `directory URL ending in "/"`)
		})
	}
}
