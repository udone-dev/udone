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
import { runs } from "./state.ts";
import name, { bump, count } from "./shared.ts";
import "./first.ts";
import { big } from "./big.ts";
import { file } from "greet";
state.runs.push("large");
bump();
export const large = () => [count, big.length, file, name(), runs === state.runs && runs.length];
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
	assert.Contains(t, large, `from"@udone/chunk/src/main.js"`, "the chunk takes the page's modules from its file, by the import map")
	assert.NotContains(t, large, linkMark)
	assert.Regexp(t, `export\{[^}]*\bas N\d+(_\d+)?\b`, main, "the page's file exports what the chunk takes of state.ts by name")
	assert.Contains(t, large, `from"greet"`, "the chunk imports its packages itself")
	assert.NoFileExists(t, filepath.Join(out, "src", "Small.js"))
	workFile, _ := readHashed(t, out, "src/work.js")
	assert.Contains(t, large, `"./`+path.Base(workFile)+`"`, "the chunk names the bundle of the worker it starts")
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(page), `"@udone/chunk/src/Large.js":"/`+largeFile+`"`, "the import map maps the chunk")
	assert.Contains(t, string(page), `"@udone/chunk/src/main.js":"/`+mainFile+`"`, "the import map maps the page's file to the URL its script loads")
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
	require.Len(t, got.Large, 5)
	assert.JSONEq(t, `2`, string(got.Large[0]), "Large reads the count Small bumped: one module, live")
	assert.JSONEq(t, `"greet@1.0.0/index.js"`, string(got.Large[2]))
	assert.JSONEq(t, `"shared's default"`, string(got.Large[3]))
	assert.JSONEq(t, `5`, string(got.Large[4]), "Large has the page's state.ts by name and by namespace: one module, as the page ran it")
	assert.Equal(t, 2, got.Small)
	var preloaded []string
	require.NoError(t, p.Eval(ctx, `[...document.querySelectorAll("link[rel=modulepreload]:not([integrity])")].map((l) => l.href.split("/").slice(-3).join("/"))`, &preloaded))
	assert.Equal(t, []string{"greet/1.0.0/index.js"}, preloaded, "beside the links of index.html, which have a hash")
}

// The files of a split bundle name one another through the import map, so a
// change to a module renames its own file alone: one to a module of the
// page's file leaves every chunk's name as it was, and one to a module of a
// chunk leaves the page's file's.
func TestBuild_SplitRenamesOnlyTheChangedFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	app := splitApp(t)
	names := func() map[string]string {
		out := filepath.Join(app, "dist")
		require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, importmap.LockID([]byte(testLock)), nil))
		got := map[string]string{}
		for _, name := range []string{"src/main.js", "src/Large.js", "src/work.js"} {
			got[name], _ = readHashed(t, out, name)
		}
		return got
	}
	before := names()

	apptest.Write(t, filepath.Join(app, "src", "shared.ts"), `import { runs } from "./state.ts";
runs.push("shared");
export let count = 0;
export function bump() { count++; }
export default function name() { return "shared's other default"; }`)
	page := names()

	assert.NotEqual(t, before["src/main.js"], page["src/main.js"], "shared.ts is in the page's file")
	assert.Equal(t, before["src/Large.js"], page["src/Large.js"], "the chunk names the page's file by the import map, not by its hash")
	assert.Equal(t, before["src/work.js"], page["src/work.js"])

	apptest.Write(t, filepath.Join(app, "src", "first.ts"), `import { runs } from "./state.ts"; runs.push("first, changed");`)
	chunk := names()

	assert.NotEqual(t, page["src/Large.js"], chunk["src/Large.js"], "first.ts is in Large's chunk")
	assert.Equal(t, page["src/main.js"], chunk["src/main.js"], "the page's file names the chunk by the import map")
	assert.Equal(t, page["src/work.js"], chunk["src/work.js"])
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
// chunkAt, puts what two of them reach in a shared chunk, and leaves in the
// page's file what a smaller one reaches.
func TestPlanSplit(t *testing.T) {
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

	plan, err := planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	require.NotNil(t, plan)
	assert.Equal(t, []string{"src/A.js", "src/B.js", "udone/chunk/3.js"}, plan.chunks, "what A and B share, too small alone, is the pool")
	assert.Equal(t, map[string]int{
		"src/main.ts": 0, "src/state.ts": 0, "src/C.ts": 0,
		"src/A.ts": 1, "src/a-big.ts": 1, "src/B.ts": 2, "src/shared.ts": 3,
	}, plan.home)
	assert.Equal(t, []string{"src/shared.ts", "src/state.ts"}, plan.stubs, "what the chunks take of the page's file and of the shared chunk")
	assert.Equal(t, map[string]bool{"src/state.ts": true}, plan.linked, "what the page runs itself, the chunks import by name")
	assert.Equal(t, map[int][]int{1: {3}, 2: {3}}, plan.needs)
	assert.ElementsMatch(t, []string{"src/A.ts", "src/B.ts", "src/main.ts"}, slices.Collect(maps.Keys(plan.loaders)), "what another file import()s")

	sizes["src/A.tsx"] = chunkAt
	imports["src/main.ts"] = append(imports["src/main.ts"], [2]string{dynamic, "src/A.tsx"})
	plan, err = planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Equal(t, []string{"src/A.js", "udone/chunk/2.js", "src/B.js", "udone/chunk/4.js"}, plan.chunks, "a chunk whose built name another has is below udone's files")

	delete(sizes, "src/A.tsx")
	imports["src/main.ts"] = imports["src/main.ts"][:len(imports["src/main.ts"])-1]
	sizes["src/a.mjs"] = 10
	imports["src/A.ts"] = append(imports["src/A.ts"], [2]string{static, "src/a.mjs"})
	plan, err = planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.NotNil(t, plan, "a chunk's .mjs module that imports nothing of the page's file")

	imports["src/a.mjs"] = [][2]string{{static, "src/shared.ts"}}
	plan, err = planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Nil(t, plan, "a chunk's .mjs module would take a stub's exports as Node.js does")

	delete(sizes, "src/a.mjs")
	imports["src/A.ts"] = imports["src/A.ts"][:len(imports["src/A.ts"])-1]
	sizes["src/a-big.ts"] = splitAt - 6000
	plan, err = planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Nil(t, plan, "less lazy code than splitAt is one file")
}

// Only a module the page reaches by import statements alone, and that
// nothing require()s, is linked: one a require() reaches would run when the
// page's file starts, not when the require() does, and a CommonJS one's
// names would be copied once. One esbuild gives no format, with no import
// or export, is linked too.
func TestPlanSplit_Linked(t *testing.T) {
	const static, required, dynamic = "import-statement", "require-call", "dynamic-import"
	imports := map[string][][2]string{
		"src/main.ts": {
			{static, "src/state.ts"}, {static, "src/store.js"}, {required, "src/late.ts"}, {static, "src/polyfill.ts"},
			{static, "src/legacy.js"}, {dynamic, "src/A.ts"},
		},
		"src/legacy.js": {{static, "src/both.ts"}, {required, "src/both.ts"}},
		"src/A.ts": {
			{static, "src/state.ts"}, {static, "src/store.js"}, {static, "src/late.ts"}, {static, "src/polyfill.ts"},
			{static, "src/both.ts"}, {static, "src/a-big.ts"},
		},
	}
	sizes := map[string]int{
		"src/main.ts": 100, "src/state.ts": 100, "src/store.js": 100, "src/late.ts": 100, "src/polyfill.ts": 100,
		"src/legacy.js": 100, "src/both.ts": 100, "src/A.ts": 100, "src/a-big.ts": splitAt,
	}
	formats := map[string]string{"src/store.js": "cjs", "src/polyfill.ts": ""}

	plan, err := planSplit(testSplitMetaFormats(t, sizes, imports, formats), "src/main.ts")

	require.NoError(t, err)
	require.NotNil(t, plan)
	assert.Equal(t, []string{"src/both.ts", "src/late.ts", "src/polyfill.ts", "src/state.ts", "src/store.js"}, plan.stubs)
	assert.Equal(t, map[string]bool{"src/polyfill.ts": true, "src/state.ts": true}, plan.linked)
}

// A chunk whose built name is the page's file's is below udone's files: the
// import map names both by it.
func TestPlanSplit_PageName(t *testing.T) {
	imports := map[string][][2]string{"src/main.ts": {{"dynamic-import", "src/main.tsx"}}}
	sizes := map[string]int{"src/main.ts": 100, "src/main.tsx": splitAt}

	plan, err := planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	require.NotNil(t, plan)
	assert.Equal(t, "src/main.js", plan.page)
	assert.Equal(t, []string{"udone/chunk/1.js"}, plan.chunks)
}

// planSplit gives each set of targets whose shared modules come to chunkAt a
// chunk, named after its largest module; a small target that shares one has
// a chunk too, loaded with it; and what a target without a chunk reaches
// stays in the page's file.
func TestPlanSplit_Shared(t *testing.T) {
	const static, dynamic = "import-statement", "dynamic-import"
	imports := map[string][][2]string{
		"src/main.ts":   {{dynamic, "src/A.ts"}, {dynamic, "src/B.ts"}, {dynamic, "src/C.ts"}, {dynamic, "src/D.ts"}},
		"src/A.ts":      {{static, "src/a-big.ts"}, {static, "src/feed.ts"}},
		"src/B.ts":      {{static, "src/b-big.ts"}, {static, "src/feed.ts"}},
		"src/C.ts":      {{static, "src/helper.ts"}},
		"src/feed.ts":   {{static, "src/helper.ts"}, {static, "src/item.ts"}},
		"src/D.ts":      {{static, "src/note.ts"}},
		"src/note.ts":   nil,
		"src/helper.ts": nil,
		"src/item.ts":   nil,
	}
	sizes := map[string]int{
		"src/main.ts": 100, "src/A.ts": 100, "src/a-big.ts": splitAt / 2, "src/B.ts": 100, "src/b-big.ts": splitAt / 2,
		"src/feed.ts": chunkAt, "src/item.ts": 100, "src/helper.ts": chunkAt, "src/C.ts": 10, "src/D.ts": 10, "src/note.ts": 10,
	}
	plan, err := planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	require.NotNil(t, plan)
	assert.Equal(t, []string{"src/A.js", "src/B.js", "src/C.js", "src/feed.js", "src/helper.js"}, plan.chunks)
	assert.Equal(t, map[string]int{
		"src/main.ts": 0, "src/D.ts": 0, "src/note.ts": 0,
		"src/A.ts": 1, "src/a-big.ts": 1, "src/B.ts": 2, "src/b-big.ts": 2, "src/C.ts": 3,
		"src/feed.ts": 4, "src/item.ts": 4, "src/helper.ts": 5,
	}, plan.home, "C, small, shares helper, so has a chunk; D, small, shares nothing, so stays")
	assert.Equal(t, map[int][]int{1: {4, 5}, 2: {4, 5}, 3: {5}, 4: {5}}, plan.needs, "A needs helper through feed")
	assert.Equal(t, []string{"src/feed.ts", "src/helper.ts"}, plan.stubs)

	imports["src/D.ts"] = append(imports["src/D.ts"], [2]string{static, "src/helper.ts"})
	sizes["src/helper.ts"] = 100
	plan, err = planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	assert.Equal(t, 0, plan.home["src/helper.ts"], "D has no chunk, and reaches helper")
	assert.Equal(t, 0, plan.home["src/C.ts"], "C shares only helper, in the page's file")
	assert.Equal(t, 3, plan.home["src/feed.ts"])

	imports["src/main.ts"] = append(imports["src/main.ts"], [2]string{static, "src/core.ts"})
	imports["src/feed.ts"] = append(imports["src/feed.ts"], [2]string{static, "src/chart.mjs"})
	imports["src/chart.mjs"] = [][2]string{{static, "src/core.ts"}, {static, "src/item.ts"}}
	sizes["src/core.ts"], sizes["src/chart.mjs"] = 100, 100
	plan, err = planSplit(testSplitMeta(t, sizes, imports), "src/main.ts")

	require.NoError(t, err)
	require.NotNil(t, plan, "a shared .mjs module that imports the page's code")
	assert.Equal(t, 0, plan.home["src/chart.mjs"], "a shared .mjs module stays in the page's file")
	assert.Equal(t, 0, plan.home["src/item.ts"], "with what it reaches")
	assert.Equal(t, 3, plan.home["src/feed.ts"])
}

// testSplitMeta is a metafile of modules of sizes, each with its imports, as
// kinds and paths, in one output.
func testSplitMeta(tb testing.TB, sizes map[string]int, imports map[string][][2]string) string {
	tb.Helper()
	return testSplitMetaFormats(tb, sizes, imports, nil)
}

// testSplitMetaFormats is testSplitMeta with each module's format, as
// esbuild gives it: "esm" but for those formats names.
func testSplitMetaFormats(tb testing.TB, sizes map[string]int, imports map[string][][2]string, formats map[string]string) string {
	tb.Helper()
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
		format, ok := formats[key]
		if !ok {
			format = "esm"
		}
		input := map[string]any{"imports": list}
		if format != "" { // esbuild leaves out the format of a module of neither form
			input["format"] = format
		}
		inputs[key] = input
		outputInputs[key] = map[string]int{"bytesInOutput": size}
	}
	raw, err := json.Marshal(map[string]any{"inputs": inputs, "outputs": map[string]any{"src/main.js": map[string]any{"inputs": outputInputs}}})
	require.NoError(tb, err)
	return string(raw)
}

// What two large lazy modules share is a chunk of its own, not in the
// page's file, and what that shares with a small one is another, which the
// small one's chunk and the first take it from. An import() asks for a
// chunk's shared chunks at once. Every module runs once, in the order it
// would unbundled, and the chunks share its state.
func TestBuild_SplitsSharedLazyCode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	big := func(c string) string { return strings.Repeat(c, splitAt/2) }
	app := testBuildApp(t, map[string]string{
		"index.html":    `<!-- importmap --><script type="module" src="/src/main.tsx"></script>`,
		"src/state.mjs": `export const runs = [];`, // which the chunks take from the page's file
		"src/main.tsx": `import { runs } from "./state.mjs";
runs.push("main");
(window as any).result = (async () => {
  const one = await import("./One.ts");
  const two = await import("./Two.ts");
  const three = await import("./Three.ts");
  return { runs, one: one.one(), two: two.two(), three: three.three() };
})();`,
		"src/feed.ts": `import { runs } from "./state.mjs";
import { tick, ticks } from "./helper.ts";
runs.push("feed");
tick();
export let count = 0;
export function bump() { count++; }
(window as any).feed = "` + big("f") + `";
export const ticked = () => ticks;`,
		"src/helper.ts": `import { runs } from "./state.mjs";
runs.push("helper");
export let ticks = 0;
export function tick() { ticks++; }
(window as any).helper = "` + big("h")[:chunkAt*2] + `";`,
		"src/One.ts": `import { runs } from "./state.mjs";
import { bump, count, ticked } from "./feed.ts";
runs.push("one");
bump();
(window as any).one = "` + big("1") + `";
export const one = () => [count, ticked(), (window as any).one.length];`,
		"src/Two.ts": `import { runs } from "./state.mjs";
import { bump, count } from "./feed.ts";
runs.push("two");
bump();
(window as any).two = "` + big("2") + `";
export const two = () => [count, (window as any).two.length];`,
		"src/Three.ts": `import { runs } from "./state.mjs";
import { tick, ticks } from "./helper.ts";
runs.push("three");
tick();
export const three = () => ticks;`,
	})
	out := filepath.Join(app, "dist")

	require.NoError(t, build(t, ctx, wasmtest.Helper(t).Production(), nil, app, out, importmap.LockID([]byte(testLock)), nil))

	_, main := readHashed(t, out, "src/main.js")
	_, one := readHashed(t, out, "src/One.js")
	_, feed := readHashed(t, out, "src/feed.js")
	_, helper := readHashed(t, out, "src/helper.js")
	_, three := readHashed(t, out, "src/Three.js")
	assert.NotContains(t, main, "fff", "what One and Two share is not in the page's file")
	assert.NotContains(t, main, "hhh")
	assert.Contains(t, feed, "fff")
	assert.NotContains(t, one, "fff")
	assert.Contains(t, helper, "hhh")
	assert.NotContains(t, feed, "hhh")
	assert.Contains(t, feed, `from"@udone/chunk/src/helper.js"`, "feed takes helper from its chunk")
	assert.Contains(t, three, `from"@udone/chunk/src/helper.js"`)
	assert.Contains(t, main, `$udonePreload("@udone/chunk/src/helper.js","@udone/chunk/src/feed.js"),import("@udone/chunk/src/One.js")`, "One's import() asks for its shared chunks at once, and leaves running them, in their order, to it")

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
		Runs  []string `json:"runs"`
		One   []int    `json:"one"`
		Two   []int    `json:"two"`
		Three int      `json:"three"`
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
	assert.Equal(t, []string{"main", "helper", "feed", "one", "two", "three"}, got.Runs, "the order the modules run in unbundled")
	assert.Equal(t, []int{2, 2, splitAt / 2}, got.One, "One reads the count Two bumped and the ticks Three made: one module each, live")
	assert.Equal(t, []int{2, splitAt / 2}, got.Two)
	assert.Equal(t, 2, got.Three)
}

func TestChunkPackages(t *testing.T) {
	plan := &splitPlan{chunks: []string{"a.js", "b.js", "shared.js"}, needs: map[int][]int{1: {3}}}
	codes := []string{
		`import{h}from"udone-package:page";h();`,
		`import"udone-package:page";import{x}from"udone-package:a";import y from"./other.js";import d from"udone-package:a/data.json"with{type:"json"};x(y,d);`,
		`export{z}from"udone-package:b";import("udone-package:lazy");`,
		`import*as s from"udone-package:shared";import{x}from"udone-package:a";s.t(x);`,
	}

	assert.Equal(t, map[int][]string{1: {`"a"`, `"shared"`}, 2: {`"b"`}, 3: {`"a"`, `"shared"`}}, chunkPackages(plan, codes))
}
