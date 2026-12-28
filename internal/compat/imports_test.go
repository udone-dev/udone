package compat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testApp writes an app with the files the cases import.
func testApp(tb testing.TB) string {
	tb.Helper()
	app := tb.TempDir()
	for name, content := range map[string]string{
		"src/App.tsx":                 "",
		"src/lib/utils.ts":            "",
		"src/components/index.ts":     "",
		"src/components/ui/b.tsx":     "",
		"src/index.css":               "",
		"src/card.module.css":         "",
		"src/data.json":               "{}",
		"src/logo.svg":                "<svg/>",
		"src/photo.JPG":               "",
		"node_modules/react/index.js": "",
	} {
		file := filepath.Join(app, filepath.FromSlash(name))
		require.NoError(tb, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(tb, os.WriteFile(file, []byte(content), 0o644))
	}
	return app
}

func TestRewrite(t *testing.T) {
	app := testApp(t)
	tests := map[string]struct {
		file string
		code string
		want string
	}{
		"a file as written":                   {code: `import "./lib/utils.ts";`, want: `import "./lib/utils.ts";`},
		"without the extension":               {code: `import "./App";`, want: `import "./App.tsx";`},
		"the .js a file builds to":            {code: `import "./lib/utils.js";`, want: `import "./lib/utils.ts";`},
		"a folder":                            {code: `import "./components";`, want: `import "./components/index.ts";`},
		"from the root":                       {code: `import "/src/lib/utils";`, want: `import "./lib/utils.ts";`},
		"from the root, from below":           {file: "src/components/ui/b.tsx", code: `import "/src/lib/utils";`, want: `import "../../lib/utils.ts";`},
		"a style sheet":                       {code: `import "./index.css";`, want: `import "./index.css.js";`},
		"a CSS module":                        {code: `import s from "./card.module.css"; s;`, want: `from "./card.module.css.js"`},
		"an asset":                            {code: `import logo from "./logo.svg"; logo;`, want: `new URL("./logo.svg", import.meta.url).href`},
		"an asset from the root":              {file: "src/components/ui/b.tsx", code: `import logo from "/src/logo.svg"; logo;`, want: `new URL("../../logo.svg", import.meta.url).href`},
		"import()":                            {code: `import("./App");`, want: `import("./App.tsx");`},
		"export from":                         {code: `export * from "./lib/utils";`, want: `export * from "./lib/utils.ts";`},
		"a package, even one in node_modules": {code: `import "react";`, want: `import "react";`},
		"nothing there":                       {code: `import "./missing";`, want: `import "./missing";`},
		"JSON said to be JSON":                {code: `import d from "./data.json" with { type: "json" }; d;`, want: `from "./data.json" with { type: "json" }`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.file == "" {
				tt.file = "src/main.tsx"
			}

			got, err := Rewrite(NewResolver(app), tt.file, tt.code, false)

			require.NoError(t, err)
			assert.Contains(t, got, tt.want)
		})
	}
}

// What a browser would answer with a blank page is an error here.
func TestRewrite_Refused(t *testing.T) {
	app := testApp(t)
	tests := map[string]struct {
		code string
		want string
	}{
		"JSON": {code: `import d from "./data.json"; d;`, want: `imports "./data.json", which a browser takes only as: with { type: "json" }`},
		"a name of a CSS module": {
			code: `import { title } from "./card.module.css"; title;`,
			want: `imports "title" from ./card.module.css, but a CSS module exports only its default, the object of its class names: write import styles from it, and use styles.title`,
		},
		"a name of a CSS module, exported": {
			code: `export { "accent-border" as accent } from "/src/card.module.css";`,
			want: `use styles["accent-border"]`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Rewrite(NewResolver(app), "src/main.tsx", tt.code, false)

			assert.ErrorContains(t, err, tt.want)
		})
	}
}

// The rest of the module is what the compiler made of it, byte for byte:
// only the specifiers change.
func TestRewrite_KeepsTheModule(t *testing.T) {
	code := `import { a } from './lib/utils';
// what it says
const unused = 1;
import.meta.hot?.accept();
export default function App() { return import(` + "`./App`" + `).then(() => a); }
`

	got, err := Rewrite(NewResolver(testApp(t)), "src/main.tsx", code, false)

	require.NoError(t, err)
	assert.Equal(t, `import { a } from "./lib/utils.ts";
// what it says
const unused = 1;
import.meta.hot?.accept();
export default function App() { return import("./App.tsx").then(() => a); }
`, got)
}

// A module whose imports all name their files is left as it is, but an
// import that would leave the page blank is still an error.
func TestImports_Rewrite_AsIs(t *testing.T) {
	app := testApp(t)
	tests := map[string]struct {
		code    string
		wantErr string
	}{
		"JSON":                      {code: `import d from "./data.json"; d;`, wantErr: `with { type: "json" }`},
		"a file as written":         {code: `import   "./App.tsx";`},
		"a style sheet in a string": {code: `const example = 'import "./index.css";';`},
		"a package":                 {code: `import   "react";`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Rewrite(NewResolver(app), "src/main.tsx", tt.code, true)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.code, got)
		})
	}
}

// Without aliases, a bare specifier still names a file of the app through the
// "exports" of a package.json that names itself.
func TestImports_Rewrite_SelfReference(t *testing.T) {
	app := t.TempDir()
	for name, content := range map[string]string{
		"package.json":           `{"name": "app", "exports": {"./util": "./src/util.ts"}}`,
		"src/util.ts":            "",
		"src/lib/package.json":   `{"name": "lib", "exports": {".": "./index.ts"}}`,
		"src/lib/index.ts":       "",
		"src/plain/package.json": `{"name": "plain"}`,
	} {
		file := filepath.Join(app, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
	}
	tests := map[string]struct {
		file string
		code string
		want string
	}{
		"by the app's name":          {file: "src/main.ts", code: `import "app/util";`, want: `import "./util.ts";`},
		"by a nearer package's name": {file: "src/lib/a.ts", code: `import "lib";`, want: `import "./index.ts";`},
		"a package":                  {file: "src/main.ts", code: `import "react";`, want: `import "react";`},
		"under one without exports":  {file: "src/plain/a.ts", code: `import "app/util";`, want: `import "app/util";`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Rewrite(NewResolver(app), tt.file, tt.code, false)

			require.NoError(t, err)
			assert.Contains(t, got, tt.want)
		})
	}
}

func TestImports_Rewrite_OutsideSrc(t *testing.T) {
	app := testApp(t)
	require.NoError(t, os.WriteFile(filepath.Join(app, "outside.ts"), nil, 0o644))

	_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "../outside.ts";`, false)

	assert.ErrorContains(t, err, "outside src")
}

// A link under src is the file it links to, which here is outside src, though
// the import names the link exactly.
func TestImports_Rewrite_Link(t *testing.T) {
	app := testApp(t)
	require.NoError(t, os.WriteFile(filepath.Join(app, "outside.ts"), nil, 0o644))
	if err := os.Symlink(filepath.Join(app, "outside.ts"), filepath.Join(app, "src", "link.ts")); err != nil {
		t.Skip("cannot make a link here:", err)
	}

	_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./link.ts";`, false)

	assert.ErrorContains(t, err, "outside src")
}

func TestImports_Rewrite_LinkDirEscape(t *testing.T) {
	app := testApp(t)
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.ts"), []byte("export const x = 1;\n"), 0o644))
	if err := os.Symlink(outside, filepath.Join(app, "src", "ext")); err != nil {
		t.Skip("cannot make a link here:", err)
	}

	_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./ext/secret.ts";`, false)

	assert.ErrorContains(t, err, "outside src")
}

// A folder below a linked one is where the link points too, after the folders
// of the app's own imports are known.
func TestRewrite_LinkDirEscapeDeep(t *testing.T) {
	app := testApp(t)
	outside := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(outside, "deep"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "deep", "secret.ts"), []byte("export const x = 1;\n"), 0o644))
	if err := os.Symlink(outside, filepath.Join(app, "src", "ext")); err != nil {
		t.Skip("cannot make a link here:", err)
	}

	_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./lib/utils.ts"; import "./ext/deep/secret.ts";`, false)

	assert.ErrorContains(t, err, "outside src")
}

// An app reached through a link is the app, though esbuild names its files
// by their real paths (#350).
func TestImports_Rewrite_ThroughALink(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(testApp(t), link); err != nil {
		t.Skip("cannot make a link here:", err)
	}

	got, err := Rewrite(NewResolver(link), "src/main.tsx", `import "./App"; import "/src/lib/utils";`, false)

	require.NoError(t, err)
	assert.Contains(t, got, `import "./App.tsx";`)
	assert.Contains(t, got, `import "./lib/utils.ts";`)
}

func TestRewrite_LinkDirInsideAppOutsideSrc(t *testing.T) {
	app := testApp(t)
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte("{}"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "secret.ts"), []byte("export const x = 1;\n"), 0o644))
	if err := os.Symlink(app, filepath.Join(app, "src", "root")); err != nil {
		t.Skip("cannot make a link here:", err)
	}

	_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./root/secret.ts";`, false)

	assert.ErrorContains(t, err, "outside src")
}

func TestRewrite_IndexlessDirAndExtensionlessEscape(t *testing.T) {
	app := testApp(t)
	require.NoError(t, os.MkdirAll(filepath.Join(app, "src", "empty"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(app, "outside.ts"), []byte("export const x = 1;\n"), 0o644))

	got, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./empty";`, false)
	require.NoError(t, err)
	assert.Contains(t, got, `import "./empty";`)

	_, err = Rewrite(NewResolver(app), "src/main.tsx", `import "../outside";`, false)
	assert.ErrorContains(t, err, "outside src")

	noIndex := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(noIndex, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(noIndex, "src", "main.tsx"), nil, 0o644))
	got, err = Rewrite(NewResolver(noIndex), "src/main.tsx", `import ".";`, false)
	require.NoError(t, err)
	assert.Contains(t, got, `import ".";`)
}

func TestRewrite_OutsideSrcSymlinkFallback(t *testing.T) {
	t.Run("symlinked dir", func(t *testing.T) {
		app := testApp(t)
		outside := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(outside, "index.ts"), []byte("export const x = 1;\n"), 0o644))
		if err := os.Symlink(outside, filepath.Join(app, "src", "ext")); err != nil {
			t.Skip("cannot make a link here:", err)
		}

		_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./ext";`, false)
		assert.ErrorContains(t, err, "outside src")
	})

	t.Run("extensionless symlink", func(t *testing.T) {
		app := testApp(t)
		outside := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(outside, "target.ts"), []byte("export const x = 1;\n"), 0o644))
		if err := os.Symlink(filepath.Join(outside, "target.ts"), filepath.Join(app, "src", "link.ts")); err != nil {
			t.Skip("cannot make a link here:", err)
		}

		_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "./link";`, false)
		assert.ErrorContains(t, err, "outside src")
	})
}

// What the compiler left for the build to decide stays: esbuild must not
// answer process.env.NODE_ENV itself, and a minified module stays minified.
func TestRewrite_Production(t *testing.T) {
	code := `import{a}from"./lib/utils";export const dev=process.env.NODE_ENV!=="production",b=a;`

	got, err := Rewrite(NewResolver(testApp(t)), "src/main.tsx", code, true)

	require.NoError(t, err)
	assert.Contains(t, got, "process.env.NODE_ENV")
	assert.Contains(t, got, `"./lib/utils.ts"`)
	assert.Less(t, strings.Count(got, "\n"), 3, "minified: %s", got)
}

// An asset needs no plugin: its import becomes the web's way to name it.
func TestRewrite_Asset(t *testing.T) {
	app := testApp(t)
	tests := map[string]struct {
		code    string
		want    string
		wantErr string
	}{
		"default":       {code: `import logo from "./logo.svg"; console.log(logo);`, want: `new URL("./logo.svg", import.meta.url).href`},
		"upper case":    {code: `import p from "./photo.JPG"; console.log(p);`, want: `new URL("./photo.JPG", import.meta.url).href`},
		"by name":       {code: `import { logo } from "./logo.svg"; console.log(logo);`, wantErr: "No matching export"},
		"from the root": {code: `import logo from "/src/logo.svg"; console.log(logo);`, want: `new URL("./logo.svg", import.meta.url).href`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Rewrite(NewResolver(app), "src/main.tsx", tt.code, false)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got, tt.want)
			assert.NotContains(t, got, "import ")
		})
	}
}

func TestHiddenAppPath(t *testing.T) {
	tests := map[string]bool{
		"package.json":          true,
		"PACKAGE.JSON":          true,
		"js.lock":               true,
		"JS.LOCK":               true,
		"tsconfig.json":         true,
		"dist":                  true,
		"dist/app.js":           true,
		"node_modules":          true,
		"node_modules/a/b.js":   true,
		".env":                  true,
		"src/.hidden.js":        true,
		"package-lock.json":     true,
		"pnpm-lock.yaml":        true,
		"bun.lock":              true,
		"vite.config.ts":        true,
		"vite.config.js":        true,
		"biome.json":            true,
		"biome.jsonc":           true,
		"eslint.config.js":      true,
		"eslint.config.mjs":     true,
		"src/eslint.config.js":  false,
		"index.html":            false,
		"src/main.tsx":          false,
		"src/vite.config.ts":    false,
		"public/robots.txt":     false,
		"vite.svg":              false,
		"src/package-lock.json": false,
	}
	for rel, want := range tests {
		t.Run(rel, func(t *testing.T) {
			assert.Equal(t, want, HiddenAppPath(rel))
		})
	}
}

func TestIsTestName(t *testing.T) {
	tests := map[string]bool{
		"a_test.ts":                   true,
		"src/ui/a.test.tsx":           true,
		`src\ui\a.spec.js`:            true, // as Windows writes it
		"../app/src/a_test.mjs":       true,
		"src/my feature/パース_test.ts":  true,
		"a.ts":                        false,
		"src":                         false,
		"my-app":                      false,
		"a.test.d.ts":                 false,
		"src/features/chat/":          false,
		"src/__snapshots__/a_test.md": false,
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, want, IsTestName(name))
		})
	}
}

func TestIsTest(t *testing.T) {
	tests := map[string]bool{
		"src/a_test.ts":          true,
		"src/ui/a.test.tsx":      true,
		"src/a.spec.js":          true,
		"src/a.test.mjs":         true,
		"src/a.ts":               false,
		"src/test.ts":            false,
		"src/latest.ts":          false,
		"src/a.test.d.ts":        false, // types
		"src/a.test.css":         false, // not a module
		"src/__snapshots__/a.ts": false,
		"a_test.ts":              false, // outside src
		"scripts/a.test.js":      false,
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, want, IsTest(name))
		})
	}
}

func TestImports_Rewrite_Test(t *testing.T) {
	app := testApp(t)
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "a_test.ts"), nil, 0o644))
	tests := map[string]string{
		"relative":      "./a_test.ts",
		"from the root": "/src/a_test.ts",
		"from @/":       "@/a_test.ts",
	}
	for name, specifier := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Rewrite(NewResolver(app), "src/main.tsx", `import "`+specifier+`";`, false)

			assert.ErrorContains(t, err, `imports "`+specifier+`", which is a test: tests are not part of the app`)
		})
	}
}

func TestImports_Rewrite_TestImportsTest(t *testing.T) {
	app := testApp(t)
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "fake_test.ts"), nil, 0o644))

	code, err := Rewrite(NewResolver(app), "src/a_test.ts", `import "./fake_test.ts";`, false)

	require.NoError(t, err)
	assert.Contains(t, code, `"./fake_test.ts"`)
}
