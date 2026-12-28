package build

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/viteenv"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuild_ViteEnv(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	files := map[string]string{
		"index.html":      testPage,
		".env":            "VITE_API=https://a.example\n",
		".env.production": "VITE_API=https://prod.example\n",
		"src/main.tsx":    `import "greet"; new Worker(new URL("./plain.js", import.meta.url)); console.log(import.meta.env.VITE_API, import.meta.env.PROD, import.meta.env.VITE_MISSING ?? "none");`,
		"src/plain.js":    `console.log(import.meta.env.MODE);`,
		"src/style.css":   `p { color: red }`, // testPage links it
	}
	run := func(t *testing.T, plugins []string) (string, []string, error) {
		app := testBuildApp(t, files)
		recordPath := filepath.Join(app, "js.importmap.json")
		made, err := importmap.Read(recordPath)
		require.NoError(t, err)
		made.Plugins = plugins
		_, err = importmap.Write(recordPath, &made)
		require.NoError(t, err)
		out := filepath.Join(app, "dist")
		result, err := Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: made.Lock, Plugins: plugins, Base: "/"})
		return out, result.Warnings, err
	}

	t.Run("with the plugin's name, of 0.6.0", func(t *testing.T) {
		out, warnings, err := run(t, []string{viteenv.Plugin})

		require.NoError(t, err)
		assert.Equal(t, []string{"src/main.tsx reads import.meta.env.VITE_MISSING, which has no value; it is undefined in this build"}, warnings)
		_, main := readHashed(t, out, "src/main.js")
		assert.Contains(t, main, `"https://prod.example"`)
		assert.NotContains(t, main, "import.meta.env")
		plain, err := os.ReadFile(filepath.Join(out, "src", "plain.js"))
		require.NoError(t, err)
		assert.Contains(t, string(plain), `"production"`, "a plain module, copied, gets it too")
	})

	t.Run("without it, as since 0.6.1", func(t *testing.T) {
		out, _, err := run(t, nil)

		require.NoError(t, err)
		_, main := readHashed(t, out, "src/main.js")
		assert.Contains(t, main, `"https://prod.example"`)
	})
}
