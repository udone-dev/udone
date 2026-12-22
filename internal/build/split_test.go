package build

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// splitApp is an app whose lazy code is large: Large reaches a module of
// more than splitAt, Small little, and both a module that counts what they
// do and the page's state. The page loads Large, then Small, and keeps what
// ran, in its order, in window.result.
func splitApp(tb testing.TB) string {
	tb.Helper()
	return testBuildApp(tb, map[string]string{
		"index.html":   `<!-- importmap --><script type="module" src="/src/main.tsx"></script>`,
		"src/state.ts": `export const runs: string[] = [];`,
		"src/main.tsx": `import { runs } from "./state.ts";
runs.push("main");
(window as any).result = (async () => {
  const large = await import("./Large.ts");
  const small = await import("./Small.ts");
  return { runs, large: large.large(), small: small.small() };
})();`,
		"src/shared.ts": `import { runs } from "./state.ts";
runs.push("shared");
export let count = 0;
export function bump() { count++; }
export default function name() { return "shared's default"; }`,
		"src/first.ts": `import { runs } from "./state.ts"; runs.push("first");`,
		"src/big.ts":   `export const big = "` + strings.Repeat("0123456789abcdef", splitAt/16+1) + `";`,
		"src/Large.ts": `import * as state from "./state.ts";
import name, { bump, count } from "./shared.ts";
import "./first.ts";
import { big } from "./big.ts";
import { file } from "greet";
state.runs.push("large");
bump();
export const large = () => [count, big.length, file, name()];
export const work = () => new Worker(new URL("./work.ts", import.meta.url), { type: "module" });`,
		"src/work.ts": `postMessage("working");`,
		"src/Small.ts": `import { runs } from "./state.ts";
import { bump, count } from "./shared.ts";
runs.push("small");
bump();
export const small = () => count;`,
	})
}

// A large lazy module is a chunk of its own, which the page's import() loads
// through the import map; a small one stays in the page's file. What both
// import stays there too, one module for both, and every module runs in the
// order it would unbundled.
func TestBuild_SplitsLargeLazyCode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := splitApp(t)
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, importmap.LockID([]byte(testLock)), nil))

	mainFile, main := readHashed(t, out, "src/main.js")
	largeFile, large := readHashed(t, out, "src/Large.js")
	assert.NotContains(t, main, "0123456789abcdef", "the large module is not in the page's file")
	assert.Contains(t, large, "0123456789abcdef")
	assert.Contains(t, main, `"small"`, "the small module stays in the page's file")
	assert.Contains(t, main, `"shared"`, "what both import stays in the page's file")
	assert.NotContains(t, large, `"shared"`)
	assert.Contains(t, large, `from"./main.`, "the chunk takes the page's modules from its file")
	assert.Contains(t, large, `from"greet"`, "the chunk imports its packages itself")
	assert.NoFileExists(t, filepath.Join(out, "src", "Small.js"))
	workFile, _ := readHashed(t, out, "src/work.js")
	assert.Contains(t, large, `"./`+path.Base(workFile)+`"`, "the chunk names the bundle of the worker it starts")
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(page), `"@udone/chunk/src/Large.js":"/`+largeFile+`"`, "the import map maps the chunk")
	assert.Contains(t, string(page), `src="/`+mainFile+`"`)
	assert.NotContains(t, string(page), `modulepreload" href="/src/`, "the chunk loads when the page asks for it")

	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	files := http.FileServer(http.Dir(out))
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Ext(r.URL.Path) == ".js" {
			w.Header().Set("Content-Type", "text/javascript") // whatever the system's table says
		}
		files.ServeHTTP(w, r)
	}))
	defer host.Close()
	p, err := b.Open(ctx, host.URL+"/", "", nil)
	require.NoError(t, err)
	defer func() { assert.NoError(t, p.Close()) }()
	var got struct {
		Runs  []string          `json:"runs"`
		Large []json.RawMessage `json:"large"`
		Small int               `json:"small"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := p.Eval(ctx, `window.result`, &got)
		if err == nil && got.Runs != nil {
			break
		}
		require.True(t, time.Now().Before(deadline), "the page never had a result: %v", err)
		time.Sleep(50 * time.Millisecond)
	}
	assert.Equal(t, []string{"main", "shared", "first", "large", "small"}, got.Runs, "the order the modules run in unbundled")
	require.Len(t, got.Large, 4)
	assert.JSONEq(t, `2`, string(got.Large[0]), "Large reads the count Small bumped: one module, live")
	assert.JSONEq(t, `"greet@1.0.0/index.js"`, string(got.Large[2]))
	assert.JSONEq(t, `"shared's default"`, string(got.Large[3]))
	assert.Equal(t, 2, got.Small)
}

// Below splitAt of lazy code, the app is one file, as before.
func TestBuild_KeepsSmallLazyCode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := splitApp(t)
	apptest.Write(t, filepath.Join(app, "src", "big.ts"), `export const big = "small";`)
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, importmap.LockID([]byte(testLock)), nil))

	_, main := readHashed(t, out, "src/main.js")
	assert.Contains(t, main, `"large"`)
	assert.Contains(t, main, `"small"`)
	written, err := filepath.Glob(filepath.Join(out, "src", "*.js"))
	require.NoError(t, err)
	assert.Len(t, written, 2, "the app's file and its worker's")
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	assert.NotContains(t, string(page), chunkSpecifier)
}

// A page whose modules await at their top keeps one file: a chunk would wait
// for the page's file, which waits for the chunk.
func TestBuild_SplitAwaitsAtTop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := splitApp(t)
	apptest.Write(t, filepath.Join(app, "src", "main.tsx"), `const large = await import("./Large.ts"); console.log(large.large());`)
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, importmap.LockID([]byte(testLock)), nil))

	_, main := readHashed(t, out, "src/main.js")
	assert.Contains(t, main, "0123456789abcdef")
}

// A lazy module that a chunk takes from the page's file, and that awaits at
// its top, keeps the page one file: the chunk would run it at once and take
// what it exports before the await is done.
func TestBuild_SplitSharedAwaitsAtTop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := splitApp(t)
	apptest.Write(t, filepath.Join(app, "src", "shared.ts"), `export let count = await Promise.resolve(0);
export function bump() { count++; }
export default function name() { return ""; }`)
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, importmap.LockID([]byte(testLock)), nil))

	_, main := readHashed(t, out, "src/main.js")
	assert.Contains(t, main, "0123456789abcdef")
	assert.NoFileExists(t, filepath.Join(out, "src", "Large.js"))
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	assert.NotContains(t, string(page), chunkSpecifier)
}

// planSplit gives a chunk to each import()ed module that alone reaches
// chunkAt, and leaves in the page's file what two of them reach and what a
// smaller one reaches.
func TestPlanSplit(t *testing.T) {
	meta := func(sizes map[string]int, imports map[string][][2]string) string {
		type imp struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		}
		inputs := map[string]any{}
		outputInputs := map[string]any{}
		for key, size := range sizes {
			var list []imp
			for _, i := range imports[key] {
				list = append(list, imp{Path: i[1], Kind: i[0]})
			}
			inputs[key] = map[string]any{"imports": list}
			outputInputs[key] = map[string]int{"bytesInOutput": size}
		}
		raw, err := json.Marshal(map[string]any{"inputs": inputs, "outputs": map[string]any{"src/main.js": map[string]any{"inputs": outputInputs}}})
		require.NoError(t, err)
		return string(raw)
	}
	const static, dynamic = "import-statement", "dynamic-import"
	imports := map[string][][2]string{
		"src/main.ts":   {{static, "src/state.ts"}, {dynamic, "src/A.ts"}, {dynamic, "src/B.ts"}, {dynamic, "src/C.ts"}},
		"src/A.ts":      {{static, "src/state.ts"}, {static, "src/shared.ts"}, {static, "src/a-big.ts"}},
		"src/B.ts":      {{static, "src/shared.ts"}, {dynamic, "src/main.ts"}},
		"src/C.ts":      {{static, "udone-style:src/c.css"}},
		"src/shared.ts": nil,
	}
	sizes := map[string]int{
		"src/main.ts": 100, "src/state.ts": 100, "src/A.ts": 100, "src/a-big.ts": splitAt,
		"src/B.ts": chunkAt, "src/C.ts": 10, "src/shared.ts": 1000, "udone-style:src/c.css": 0,
	}

	plan, err := planSplit(meta(sizes, imports), "src/main.ts")

	require.NoError(t, err)
	require.NotNil(t, plan)
	assert.Equal(t, []string{"src/A.js", "src/B.js"}, plan.chunks)
	assert.Equal(t, map[string]int{
		"src/main.ts": 0, "src/state.ts": 0, "src/shared.ts": 0, "src/C.ts": 0,
		"src/A.ts": 1, "src/a-big.ts": 1, "src/B.ts": 2,
	}, plan.home)
	assert.Equal(t, []string{"src/shared.ts", "src/state.ts"}, plan.stubs, "what the chunks take of the page's file")
	assert.ElementsMatch(t, []string{"src/A.ts", "src/B.ts", "src/main.ts"}, slices.Collect(maps.Keys(plan.loaders)), "what another file import()s")

	sizes["src/A.tsx"] = chunkAt
	imports["src/main.ts"] = append(imports["src/main.ts"], [2]string{dynamic, "src/A.tsx"})
	plan, err = planSplit(meta(sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Equal(t, []string{"src/A.js", "udone/chunk/2.js", "src/B.js"}, plan.chunks, "a chunk whose built name another has is below udone's files")

	delete(sizes, "src/A.tsx")
	imports["src/main.ts"] = imports["src/main.ts"][:len(imports["src/main.ts"])-1]
	sizes["src/a.mjs"] = 10
	imports["src/A.ts"] = append(imports["src/A.ts"], [2]string{static, "src/a.mjs"})
	plan, err = planSplit(meta(sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.NotNil(t, plan, "a chunk's .mjs module that imports nothing of the page's file")

	imports["src/a.mjs"] = [][2]string{{static, "src/shared.ts"}}
	plan, err = planSplit(meta(sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Nil(t, plan, "a chunk's .mjs module would take a stub's exports as Node.js does")

	delete(sizes, "src/a.mjs")
	imports["src/A.ts"] = imports["src/A.ts"][:len(imports["src/A.ts"])-1]
	sizes["src/a-big.ts"] = splitAt - 6000
	plan, err = planSplit(meta(sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Nil(t, plan, "less lazy code than splitAt is one file")
}
