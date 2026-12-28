package build

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/viteglob"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuild_ViteGlob(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	files := map[string]string{
		"index.html":         testPage,
		"content/posts/a.md": "# A post\n",
		"src/logos/red.svg":  `<svg xmlns="http://www.w3.org/2000/svg"/>`,
		"src/pages/one.ts":   `export const title = "page one";`,
		"src/style.css":      `p { color: red }`, // testPage links it
		"src/main.tsx": `import "greet";
const posts = import.meta.glob("/content/posts/*.md", { query: "?raw", import: "default", eager: true });
const logos = import.meta.glob("./logos/*.svg", { query: "?url", import: "default", eager: true });
const pages = import.meta.glob("./pages/*.ts", { eager: true });
console.log(posts, logos, pages);`,
	}
	run := func(t *testing.T, plugins []string) (string, error) {
		app := testBuildApp(t, files)
		recordPath := filepath.Join(app, "js.importmap.json")
		made, err := importmap.Read(recordPath)
		require.NoError(t, err)
		made.Plugins = plugins
		_, err = importmap.Write(recordPath, &made)
		require.NoError(t, err)
		out := filepath.Join(app, "dist")
		_, err = Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: made.Lock, Plugins: plugins, Base: "/"})
		return out, err
	}

	t.Run("with the plugin's name, of 0.6.0", func(t *testing.T) {
		out, err := run(t, []string{viteglob.Plugin})

		require.NoError(t, err)
		_, main := readHashed(t, out, "src/main.js")
		assert.Contains(t, main, "# A post", "the text is written into the module")
		assert.Contains(t, main, "page one", "the module is bundled")
		assert.Contains(t, main, `"./logos/red.svg"`, "the logo is named by its URL")
		assert.NotContains(t, main, "import.meta.glob")
		_, err = os.Stat(filepath.Join(out, "src", "logos", "red.svg"))
		assert.NoError(t, err, "build writes the file a ?url names")
		_, err = os.Stat(filepath.Join(out, "content"))
		assert.True(t, os.IsNotExist(err), "the ?raw text is in the module, so its file is not written")
	})

	t.Run("without it, as since 0.6.1", func(t *testing.T) {
		out, err := run(t, nil)

		require.NoError(t, err)
		_, main := readHashed(t, out, "src/main.js")
		assert.Contains(t, main, "# A post")
	})
}
