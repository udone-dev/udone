package build

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStyles stands in for Tailwind.
type fakeStyles struct{}

func (fakeStyles) Compile(_ context.Context, file string, minify bool) ([]byte, error) {
	if !minify {
		return []byte("/* not minified */"), nil
	}
	return []byte("/* tailwind of " + file + " */"), nil
}

func TestBuild_Tailwind(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":    testPage,
		"src/main.tsx":  `import "greet"; import "./index.css"; import "./plain.css";`,
		"src/style.css": `@import "tailwindcss";`,
		"src/index.css": `@import "./style.css";`,
		"src/plain.css": `p { color: red }`,
	})
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), fakeStyles{}, app, out, importmap.LockID([]byte(testLock)), nil))

	_, compiled := readHashed(t, out, "src/style.css")
	assert.Equal(t, "/* tailwind of src/style.css */", compiled)
	_, importing := readHashed(t, out, "src/index.css")
	assert.Equal(t, "/* tailwind of src/index.css */", importing, "a sheet that reaches Tailwind through its own @import")
	_, plain := readHashed(t, out, "src/plain.css")
	assert.Equal(t, "p{color:red}\n", plain)
}

// Without the plugin the page would be served unstyled with nothing said.
func TestBuild_TailwindWithoutThePlugin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":    testPage,
		"src/main.tsx":  `import "greet";`,
		"src/style.css": `@import "tailwindcss";`,
	})

	err := build(t, ctx, wasmtest.Helper(t).Production(), nil, app, filepath.Join(app, "dist"), importmap.LockID([]byte(testLock)), nil)

	assert.ErrorContains(t, err, `run udone tidy, which turns on the "tailwind" plugin`)
}

// inliningStyles stands in for Tailwind that inlines a package's sheet with a
// font, which the copy of the sheet it reads names by its scheme.
type inliningStyles struct{}

func (inliningStyles) Compile(context.Context, string, bool) ([]byte, error) {
	return []byte(`@font-face{font-family:g;src:url("udone-package:greet@1.0.0/files/font.woff2?v=1")format("woff2")}`), nil
}

// A sheet Tailwind compiles that @imports a package's sheet, which Tailwind
// inlines, has the font that sheet refers to in the output, where its url()
// now points (#499).
func TestBuild_TailwindInlinesPackageSheet(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	made := &importmap.Record{
		Lock: importmap.LockID([]byte(testLock)),
		Production: importmap.Map{
			Imports: map[string]string{},
			// as tidy records the font of the sheet Tailwind inlines
			Integrity: map[string]string{"greet@1.0.0/files/font.woff2": ""},
		},
	}
	app := apptest.App(t, map[string]string{
		"index.html":    testPage,
		"src/main.tsx":  `import "./index.css"; console.log(1);`,
		"src/index.css": `@import "greet"; @import "tailwindcss";`,
	})
	_, err := importmap.Write(filepath.Join(app, "js.importmap.json"), made)
	require.NoError(t, err)
	tree := packageTree(t, app, map[string]string{"greet@1.0.0/files/font.woff2": "font"})
	out := filepath.Join(app, "dist")

	_, err = Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), Styles: inliningStyles{}, AppDir: app, OutDir: out, PkgDir: tree, LockID: made.Lock, Plugins: made.Plugins, Base: "/"})

	require.NoError(t, err)
	name, css := readHashed(t, out, "src/index.css")
	m := regexp.MustCompile(`url\("([^"?]+)\?v=1"\)`).FindStringSubmatch(css)
	require.NotNil(t, m, css)
	assert.Regexp(t, `^\.\./udone/npm/[0-9a-f]{8}/greet/1\.0\.0/files/font\.woff2$`, m[1])
	font, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(path.Join(path.Dir(name), m[1]))))
	require.NoError(t, err, "the url() names the font in the output")
	assert.Equal(t, "font", string(font))
}

// A record made before tidy recorded such fonts is outdated.
func TestBuild_TailwindInlinesPackageSheet_NotRecorded(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":    testPage,
		"src/main.tsx":  `import "greet"; import "./index.css";`,
		"src/index.css": `@import "greet/style.css"; @import "tailwindcss";`,
	})

	err := build(t, ctx, wasmtest.Helper(t).Production(), inliningStyles{}, app, filepath.Join(app, "dist"), importmap.LockID([]byte(testLock)), nil)

	assert.ErrorContains(t, err, "greet@1.0.0/files/font.woff2, which js.importmap.json does not have; run udone tidy")
}
