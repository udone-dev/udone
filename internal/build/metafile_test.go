package build

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The metafile names each file of the app's scripts as written, and says
// which modules it holds: in a split bundle, the large lazy module is in its
// chunk and not in the page's file. A worker, bundled apart, is not in it.
func TestBuild_Metafile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := splitApp(t)
	out := filepath.Join(app, "dist")
	metafile := filepath.Join(t.TempDir(), "meta.json")

	_, err := Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: importmap.LockID([]byte(testLock)), Base: "/", Metafile: metafile})
	require.NoError(t, err)

	content, err := os.ReadFile(metafile)
	require.NoError(t, err)
	assert.NotContains(t, string(content), packageMark)
	var meta struct {
		Inputs  map[string]json.RawMessage `json:"inputs"`
		Outputs map[string]struct {
			Inputs map[string]struct {
				BytesInOutput int `json:"bytesInOutput"`
			} `json:"inputs"`
		} `json:"outputs"`
	}
	require.NoError(t, json.Unmarshal(content, &meta))
	mainFile, _ := readHashed(t, out, "src/main.js")
	largeFile, _ := readHashed(t, out, "src/Large.js")
	assert.Equal(t, []string{largeFile, mainFile}, slices.Sorted(maps.Keys(meta.Outputs)))
	assert.Contains(t, meta.Inputs, "src/big.ts")
	assert.Positive(t, meta.Outputs[largeFile].Inputs["src/big.ts"].BytesInOutput)
	assert.NotContains(t, meta.Outputs[mainFile].Inputs, "src/big.ts")
	assert.Positive(t, meta.Outputs[mainFile].Inputs["src/Small.ts"].BytesInOutput)
}

// An app that is not split has one file in its metafile.
func TestBuild_MetafileOneFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":  `<!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"src/main.ts": `import { two } from "./two.ts"; console.log(two);`,
		"src/two.ts":  `export const two = 2;`,
	})
	out := filepath.Join(app, "dist")
	metafile := filepath.Join(t.TempDir(), "meta.json")

	_, err := Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: importmap.LockID([]byte(testLock)), Base: "/", Metafile: metafile})
	require.NoError(t, err)

	content, err := os.ReadFile(metafile)
	require.NoError(t, err)
	var meta esbuildMeta
	require.NoError(t, json.Unmarshal(content, &meta))
	mainFile, _ := readHashed(t, out, "src/main.js")
	assert.Equal(t, []string{mainFile}, slices.Sorted(maps.Keys(meta.Outputs)))
	assert.ElementsMatch(t, []string{"src/main.ts", "src/two.ts"}, slices.Collect(maps.Keys(meta.Inputs)))
}

// A metafile that cannot be written stops the build before it clears the
// output, so the last build stays whole.
func TestBuild_MetafileUnwritableKeepsLastBuild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":  `<!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"src/main.ts": `console.log(1);`,
	})
	out := filepath.Join(app, "dist")
	lock := importmap.LockID([]byte(testLock))
	_, err := Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: lock, Base: "/"})
	require.NoError(t, err)

	_, err = Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: lock, Base: "/", Metafile: filepath.Join(t.TempDir(), "missing", "meta.json")})

	require.ErrorContains(t, err, "write the metafile")
	assert.FileExists(t, filepath.Join(out, "index.html"), "the last build")
}

// A metafile inside the output would be cleared with it, so it is an error,
// before anything is cleared.
func TestBuild_MetafileInsideOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	app := testBuildApp(t, map[string]string{
		"index.html":  `<!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"src/main.ts": `console.log(1);`,
	})
	out := filepath.Join(app, "dist")

	_, err := Build(ctx, Options{Compiler: wasmtest.Helper(t).Production(), AppDir: app, OutDir: out, PkgDir: packageTree(t, app, nil), LockID: importmap.LockID([]byte(testLock)), Base: "/", Metafile: filepath.Join(out, "meta.json")})

	require.ErrorContains(t, err, "is inside the output")
	assert.NoDirExists(t, out, "nothing written")
}
