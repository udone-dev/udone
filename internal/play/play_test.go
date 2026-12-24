package play_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/play"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuilder_Build_React(t *testing.T) {
	resp := new(play.Builder).Build(t.Context(), play.Request{
		Framework: "react",
		Files: map[string]string{
			"main.tsx": `import { createRoot } from "react-dom/client";
import { Hello } from "./Hello.tsx";
import "./style.css";
createRoot(document.getElementById("root")!).render(<Hello name="udone" />);`,
			"Hello.tsx": `export function Hello(props: { name: string }) { return <h1>{props.name}</h1>; }`,
			"style.css": `h1 { color: #111; }`,
		},
	})
	require.True(t, resp.OK, resp.Error)
	assert.Contains(t, resp.Compiled["main.tsx"], `"@play/Hello.tsx"`)
	assert.Contains(t, resp.Compiled["main.tsx"], `"@play/style.css"`)
	assert.Contains(t, resp.Compiled["main.tsx"], `jsxDEV`)
	assert.Contains(t, resp.HTML, `<script type="importmap">`)
	assert.Contains(t, resp.HTML, `"@udone/cjs.js":"data:text/javascript;base64,`)
	assert.Contains(t, resp.HTML, `"react":"data:text/javascript;base64,`)
	assert.Contains(t, resp.HTML, `sha384-`)
	assert.Contains(t, resp.HTML, `"@play/style.css":"data:text/javascript;base64,`)
	assert.Contains(t, resp.ImportMap, `"/@udone/cjs/react.js"`)
}

func TestBuilder_Build_Preact(t *testing.T) {
	resp := new(play.Builder).Build(t.Context(), play.Request{
		Framework: "preact",
		Files: map[string]string{
			"main.tsx": `import { render } from "preact";
import { Msg } from "./Msg";
render(<Msg />, document.getElementById("root")!);`,
			"Msg.tsx": `export function Msg() { return <p>hi</p>; }`,
		},
	})
	require.True(t, resp.OK, resp.Error)
	assert.Contains(t, resp.Compiled["main.tsx"], `"@play/Msg.tsx"`)
	assert.Contains(t, resp.Compiled["main.tsx"], `preact/jsx-dev-runtime`)
	assert.NotContains(t, resp.HTML, `"@udone/cjs.js"`)
	assert.Contains(t, resp.HTML, `"preact":"https://cdn.jsdelivr.net/npm/preact@`)
}

func TestBuilder_Build_Solid(t *testing.T) {
	resp := new(play.Builder).Build(t.Context(), play.Request{
		Framework: "solid",
		Files: map[string]string{
			"main.tsx":  `// raw tsx ignored when precompiled is supplied`,
			"helper.ts": `export const label: string = "Solid 2.0";`,
		},
		Precompiled: map[string]string{
			"main.tsx": `import { render } from "@solidjs/web";
import { label } from "./helper.ts";
const msg: string = label;
render(() => msg, document.getElementById("root")!);`,
		},
	})
	require.True(t, resp.OK, resp.Error)
	assert.Contains(t, resp.Compiled["main.tsx"], `"@play/helper.ts"`)
	assert.NotContains(t, resp.Compiled["main.tsx"], `: string`)
	assert.NotContains(t, resp.Compiled["main.tsx"], `import.meta.hot`)
	assert.Contains(t, resp.Compiled["helper.ts"], `export const label = "Solid 2.0";`)
	// The development build of Solid, which has its hot reload, as udone dev.
	assert.Regexp(t, `"solid-js":"https://cdn\.jsdelivr\.net/npm/solid-js@[0-9.]+/dist/solid\.dev\.js"`, resp.HTML)
	assert.Contains(t, resp.HTML, `"solid-js/refresh":`)
	assert.Contains(t, resp.HTML, `"sha384-`)
}

func TestBuilder_Build_Errors(t *testing.T) {
	t.Run("resolves .js import to .tsx source", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "react",
			Files: map[string]string{
				"main.tsx":     `import { TaskItem } from "./TaskItem.js"; export default TaskItem;`,
				"TaskItem.tsx": `export function TaskItem() { return <li />; }`,
			},
		})
		require.True(t, resp.OK, resp.Error)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/TaskItem.tsx"`)
	})

	t.Run("syntax error", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "react",
			Files:     map[string]string{"main.tsx": `export const x = <;`},
		})
		assert.False(t, resp.OK)
		assert.NotEmpty(t, resp.Error)
	})

	t.Run("missing relative import", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files:     map[string]string{"main.tsx": `import "./missing.tsx";`},
		})
		assert.False(t, resp.OK)
		assert.Contains(t, resp.Error, "cannot find")
	})

	t.Run("missing entry", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "react",
			Files:     map[string]string{"other.tsx": `export const a = 1;`},
		})
		assert.False(t, resp.OK)
		assert.Contains(t, resp.Error, "entry file")
	})

	t.Run("invalid framework", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "vue",
			Files:     map[string]string{"main.tsx": `export const a = 1;`},
		})
		assert.False(t, resp.OK)
		assert.Contains(t, resp.Error, "unknown framework")
	})

	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		resp := new(play.Builder).Build(ctx, play.Request{
			Framework: "react",
			Files:     map[string]string{"main.tsx": `export const a = 1;`},
		})
		assert.False(t, resp.OK)
	})

	t.Run("ignores relative import text in comments and strings", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "react",
			Files: map[string]string{
				"main.tsx": `// copied from "./missing.tsx"
/* import "./also-missing.tsx" */
export const msg = 'Load from "./missing.json"';
export const tpl = ` + "`" + `import("./nope.js")` + "`" + `;`,
			},
		})
		require.True(t, resp.OK, resp.Error)
		assert.NotContains(t, resp.Compiled["main.tsx"], `"@play/`)
		assert.Contains(t, resp.Compiled["main.tsx"], `./missing.json`)
	})

	t.Run("rejects importing non-mappable package.json or index.html", func(t *testing.T) {
		for _, target := range []string{"./package.json", "./index.html"} {
			resp := new(play.Builder).Build(t.Context(), play.Request{
				Framework: "react",
				Files: map[string]string{
					"index.html":   `<!doctype html><html><body><div id="root"></div><script type="module" src="/main.tsx"></script></body></html>`,
					"package.json": `{"private":true}`,
					"main.tsx":     `import x from "` + target + `"; console.log(x);`,
				},
			})
			assert.False(t, resp.OK)
			assert.Contains(t, resp.Error, "cannot find")
		}
	})
}

func TestBuilder_Build_EscapesClosingTags(t *testing.T) {
	resp := new(play.Builder).Build(t.Context(), play.Request{
		Framework: "preact",
		Files: map[string]string{
			"index.html":      `<!doctype html><html><head><!-- importmap --><link rel="stylesheet" href="/style.css"></head><body><div id="root"></div><script type="module" src="/main.tsx"></script></body></html>`,
			"main.tsx":        `export const s = "</script>";`,
			"a</script>b.tsx": `export const x = 1;`,
			"style.css":       `/* </style> */ body { margin: 0; }`,
		},
	})
	require.True(t, resp.OK, resp.Error)
	assert.Contains(t, resp.HTML, `\u003c/script\u003e`)
	assert.NotContains(t, resp.HTML, `"@play/a</script>b.tsx"`)
	assert.NotContains(t, resp.HTML, `/* </style> */`)
	assert.Contains(t, resp.HTML, `<\/style>`)
}

func TestBuilder_Build_NestedProjectWithIndexHTML(t *testing.T) {
	resp := new(play.Builder).Build(t.Context(), play.Request{
		Framework: "react",
		Files: map[string]string{
			"index.html": `<!doctype html>
<html>
  <head>
    <meta charset="utf-8" />
    <title>Custom Play Title</title>
    <link rel="stylesheet" href="/src/style.css" />
    <!-- importmap -->
  </head>
  <body>
    <div id="root"></div>
    <script type="module" src="/src/main.tsx"></script>
  </body>
</html>`,
			"package.json": `{"private":true,"dependencies":{"react":"^19.3.1"}}`,
			"src/main.tsx": `import { createRoot } from "react-dom/client";
import App from "./App.tsx";
createRoot(document.getElementById("root")!).render(<App />);`,
			"src/App.tsx": `import { TaskItem } from "./components/TaskItem.tsx";
import type { Task } from "./types.ts";
export default function App() {
  const t: Task = { id: 1, text: "nested", done: false };
  return <ul><TaskItem task={t} /></ul>;
}`,
			"src/types.ts": `export type Task = { id: number; text: string; done: boolean };`,
			"src/components/TaskItem.tsx": `import type { Task } from "../types.ts";
export function TaskItem({ task }: { task: Task }) { return <li>{task.text}</li>; }`,
			"src/style.css": `body { margin: 0; }`,
		},
	})
	require.True(t, resp.OK, resp.Error)
	assert.Contains(t, resp.Compiled["src/main.tsx"], `"@play/src/App.tsx"`)
	assert.Contains(t, resp.Compiled["src/App.tsx"], `"@play/src/components/TaskItem.tsx"`)
	assert.Contains(t, resp.HTML, `<title>Custom Play Title</title>`)
	assert.Contains(t, resp.HTML, `<style data-file="src/style.css">body { margin: 0; }</style>`)
	assert.NotContains(t, resp.HTML, `<link rel="stylesheet" href="/src/style.css"`)
	assert.NotContains(t, resp.HTML, `<!-- importmap -->`)
	assert.Contains(t, resp.HTML, `import("@play/src/main.tsx")`)
}

// The playground's packages are an app's of the repository: React's are the
// React example's, which has the react-refresh plugin, as Fast Refresh in the
// preview needs.
func TestImportMapsMatchApps(t *testing.T) {
	apps := map[string]string{
		"react":  filepath.Join("examples", "react"),
		"preact": filepath.Join("demos", "preact"),
		"solid":  filepath.Join("demos", "solid"),
	}
	for fw, app := range apps {
		t.Run(fw, func(t *testing.T) {
			embedded, err := os.ReadFile(filepath.Join("importmaps", fw+".json"))
			require.NoError(t, err)
			want, err := os.ReadFile(filepath.Join("..", "..", app, "js.importmap.json"))
			require.NoError(t, err)
			assert.Equal(t, want, embedded, "internal/play/importmaps/%s.json must match %s/js.importmap.json", fw, filepath.ToSlash(app))
		})
	}
}

func TestBuilder_Build_ResolverAndAssets(t *testing.T) {
	t.Run("nested template literals and regex literals do not confuse import rewriting", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files: map[string]string{
				"main.tsx": `import { x } from "./dep";
export const re1 = /'/;
export const re2 = /https?:\/\//;
export const tpl = ` + "`outer ${`inner ${'import \"./nope\"'}`} end`" + `;
console.log(x, re1, re2, tpl);`,
				"dep.ts": `export const x = 42;`,
			},
		})
		require.True(t, resp.OK, resp.Error)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/dep.ts"`)
	})

	t.Run("resolves dotted stems, directory index, .mjs, and .jsx to .tsx", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files: map[string]string{
				"main.tsx": `import { ping } from "./api.client";
import { Box } from "./components";
import { util } from "./util.mjs";
import { Card } from "./Card.jsx";
console.log(ping, Box, util, Card);`,
				"api.client.ts":        `export const ping = 1;`,
				"components/index.tsx": `export const Box = () => <div />;`,
				"util.mjs":             `export const util = 2;`,
				"Card.tsx":             `export const Card = () => <span />;`,
			},
		})
		require.True(t, resp.OK, resp.Error)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/api.client.ts"`)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/components/index.tsx"`)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/util.mjs"`)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/Card.tsx"`)
	})

	t.Run("json import requires with type json", func(t *testing.T) {
		bad := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files: map[string]string{
				"main.tsx":  `import data from "./data.json"; console.log(data);`,
				"data.json": `{"ok":true}`,
			},
		})
		assert.False(t, bad.OK)
		assert.Contains(t, bad.Error, `with { type: "json" }`)

		good := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files: map[string]string{
				"main.tsx":  `import data from "./data.json" with { type: "json" }; console.log(data);`,
				"data.json": `{"ok":true}`,
			},
		})
		require.True(t, good.OK, good.Error)
		assert.Contains(t, good.Compiled["main.tsx"], `"@play/data.json"`)
		assert.Contains(t, good.HTML, `"@play/data.json":"data:application/json;base64,`)
	})

	t.Run("css side-effect module, with type css, and unreferenced css", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files: map[string]string{
				"main.tsx": `import "./extra.css";
import sheet from "./theme.css" with { type: "css" };
console.log(sheet);`,
				"extra.css":  `.a { color: red; }`,
				"theme.css":  `.b { color: blue; }`,
				"unused.css": `.c { color: green; }`,
			},
		})
		require.True(t, resp.OK, resp.Error)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play/extra.css"`)
		assert.Contains(t, resp.Compiled["main.tsx"], `"@play-css/theme.css"`)
		assert.Contains(t, resp.HTML, `"@play-css/theme.css":"data:text/css;base64,`)
		assert.NotContains(t, resp.HTML, `unused.css`)
	})

	t.Run("css containing html markers does not break importmap injection", func(t *testing.T) {
		resp := new(play.Builder).Build(t.Context(), play.Request{
			Framework: "preact",
			Files: map[string]string{
				"index.html": `<!doctype html><html><head><!-- importmap --><link rel="stylesheet" href="/evil.css"></head><body><div id="root"></div><script type="module" src="/main.tsx"></script></body></html>`,
				"main.tsx":   `export const ok = true;`,
				"evil.css":   `/* </head> <!-- importmap --> */ body { color: #000; }`,
			},
		})
		require.True(t, resp.OK, resp.Error)
		assert.Contains(t, resp.HTML, `<script type="importmap">`)
		assert.Contains(t, resp.HTML, `<style data-file="evil.css">/* </head> <!-- importmap --> */ body { color: #000; }</style></head>`)
	})
}

func TestBuilder_Build_AfterEdit(t *testing.T) {
	main := `import { createRoot } from "react-dom/client";
import App from "./App";
import "./style.css";
createRoot(document.getElementById("root")!).render(<App />);`
	app := `export default () => <h1>a</h1>;`
	tests := map[string]struct {
		before, after play.Request
	}{
		"one file edited": {
			before: play.Request{Framework: "react", Files: map[string]string{"main.tsx": main, "App.tsx": app, "style.css": `h1 {}`}},
			after:  play.Request{Framework: "react", Files: map[string]string{"main.tsx": main, "App.tsx": `export default () => <h1>b</h1>;`, "style.css": `h1 {}`}},
		},
		"an import of an unchanged file leads elsewhere": {
			before: play.Request{Framework: "react", Files: map[string]string{"main.tsx": main, "App.tsx": app, "style.css": `h1 {}`}},
			after:  play.Request{Framework: "react", Files: map[string]string{"main.tsx": main, "App/index.tsx": app, "style.css": `h1 {}`}},
		},
		"an import of an unchanged file is gone": {
			before: play.Request{Framework: "react", Files: map[string]string{"main.tsx": main, "App.tsx": app, "style.css": `h1 {}`}},
			after:  play.Request{Framework: "react", Files: map[string]string{"main.tsx": main, "style.css": `h1 {}`}},
		},
		"the framework changed": {
			before: play.Request{Framework: "react", Files: map[string]string{"main.tsx": `export const a = <b />;`}},
			after:  play.Request{Framework: "preact", Files: map[string]string{"main.tsx": `export const a = <b />;`}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var b play.Builder
			first := b.Build(t.Context(), tt.before)
			require.True(t, first.OK, first.Error)
			// Its second build, as b's, of nothing it built before.
			var fresh play.Builder
			unrelated := fresh.Build(t.Context(), play.Request{Framework: "preact", Files: map[string]string{"main.tsx": `export const unrelated = 0;`}})
			require.True(t, unrelated.OK, unrelated.Error)
			want := fresh.Build(t.Context(), tt.after)
			got := b.Build(t.Context(), tt.after)
			got.Hot = nil // only b's has a page before to update
			assert.Equal(t, want, got)
		})
	}
}

func TestBuilder_Build_Hot(t *testing.T) {
	index := `<!doctype html><html><head><link rel="stylesheet" href="/src/style.css"><!-- importmap --></head>` +
		`<body><div id="root"></div><script type="module" src="/src/main.tsx"></script></body></html>`
	react := map[string]string{
		"index.html":   index,
		"package.json": `{"private":true}`,
		"src/main.tsx": `import { createRoot } from "react-dom/client";
import App from "./App.tsx";
import "./imported.css";
createRoot(document.getElementById("root")!).render(<App />);`,
		"src/App.tsx": `import { useState } from "react";
import sheet from "./module.css" with { type: "css" };
document.adoptedStyleSheets = [sheet];
export default function App() { const [n] = useState(0); return <h1>{n}</h1>; }`,
		"src/util.ts":      `export const two = 2;`,
		"src/data.json":    `{"a":1}`,
		"src/style.css":    `h1 { color: red; }`,
		"src/imported.css": `p { color: red; }`,
		"src/module.css":   `.a { color: red; }`,
		"src/unused.css":   `.b { color: red; }`,
	}
	edit := func(files map[string]string, name, code string) map[string]string {
		next := maps.Clone(files)
		if code == "" {
			delete(next, name)
		} else {
			next[name] = code
		}
		return next
	}
	app := `import { useState } from "react";
import sheet from "./module.css" with { type: "css" };
document.adoptedStyleSheets = [sheet];
export default function App() { const [n] = useState(0); return <h2>{n}</h2>; }`
	tests := map[string]struct {
		framework string
		after     map[string]string
		want      []play.Update // nil for none in place
	}{
		"a component takes its next version": {
			framework: "react",
			after:     edit(react, "src/App.tsx", app),
			want:      []play.Update{{Type: "update", ID: "/src/App.tsx"}},
		},
		"a linked style sheet takes its text": {
			framework: "react",
			after:     edit(react, "src/style.css", `h1 { color: blue; }`),
			want:      []play.Update{{Type: "css", ID: "/src/style.css", CSS: `h1 { color: blue; }`}},
		},
		"an imported style sheet takes its text": {
			framework: "react",
			after:     edit(react, "src/imported.css", `p { color: blue; }`),
			want:      []play.Update{{Type: "css", ID: "/src/imported.css", CSS: `p { color: blue; }`}},
		},
		"a style sheet that nothing uses changes nothing": {
			framework: "react",
			after:     edit(react, "src/unused.css", `.b { color: blue; }`),
			want:      []play.Update{},
		},
		"a module without components loads the page": {
			framework: "react",
			after:     edit(react, "src/util.ts", `export const two = 3;`),
		},
		"the entry loads the page": {
			framework: "react",
			after:     edit(react, "src/main.tsx", react["src/main.tsx"]+"\nconsole.log(1);"),
		},
		"a package imported anew loads the page": {
			framework: "react",
			after:     edit(react, "src/App.tsx", `import "react-dom/client";`+"\n"+app),
		},
		"a CSS module loads the page": {
			framework: "react",
			after:     edit(react, "src/module.css", `.a { color: blue; }`),
		},
		"index.html loads the page": {
			framework: "react",
			after:     edit(react, "index.html", strings.Replace(index, "<head>", "<head><title>t</title>", 1)),
		},
		"package.json loads the page": {
			framework: "react",
			after:     edit(react, "package.json", `{"private":false}`),
		},
		"a JSON file loads the page": {
			framework: "react",
			after:     edit(react, "src/data.json", `{"a":2}`),
		},
		"a file added loads the page": {
			framework: "react",
			after:     edit(react, "src/more.ts", `export {};`),
		},
		"a file removed loads the page": {
			framework: "react",
			after:     edit(react, "src/util.ts", ""),
		},
		"another framework loads the page": {
			framework: "preact",
			after:     react,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var b play.Builder
			first := b.Build(t.Context(), play.Request{Framework: "react", Files: react})
			require.True(t, first.OK, first.Error)
			assert.Equal(t, 1, first.Build)
			assert.Nil(t, first.Hot)

			got := b.Build(t.Context(), play.Request{Framework: tt.framework, Files: tt.after})
			require.True(t, got.OK, got.Error)
			assert.Equal(t, 2, got.Build)
			if tt.want == nil {
				assert.Nil(t, got.Hot)
				return
			}
			require.NotNil(t, got.Hot)
			assert.Equal(t, 1, got.Hot.Base)
			for i := range got.Hot.Updates {
				if got.Hot.Updates[i].Type == "update" {
					// The module's next version, under its path.
					assert.True(t, strings.HasPrefix(got.Hot.Updates[i].URL, "data:text/javascript;base64,"))
					assert.True(t, strings.HasSuffix(got.Hot.Updates[i].URL, "#"+got.Hot.Updates[i].ID+"?t=2"))
					got.Hot.Updates[i].URL = ""
				}
			}
			assert.Equal(t, tt.want, got.Hot.Updates)
		})
	}
}

func TestBuilder_Build_Hot_Preact(t *testing.T) {
	// Preact has no HMR, in udone dev either: an edit of a component
	// loads the page.
	files := map[string]string{
		"main.tsx": `import { render } from "preact";
import { App } from "./App.tsx";
render(<App />, document.body);`,
		"App.tsx": `export function App() { return <p>a</p>; }`,
	}
	var b play.Builder
	first := b.Build(t.Context(), play.Request{Framework: "preact", Files: files})
	require.True(t, first.OK, first.Error)
	files["App.tsx"] = `export function App() { return <p>b</p>; }`
	got := b.Build(t.Context(), play.Request{Framework: "preact", Files: files})
	require.True(t, got.OK, got.Error)
	assert.Nil(t, got.Hot)
	assert.NotContains(t, got.HTML, "__REACT_DEVTOOLS_GLOBAL_HOOK__")
}

func TestBuilder_Build_Hot_Solid(t *testing.T) {
	files := map[string]string{
		"main.tsx": `raw`,
		"App.tsx":  `raw`,
	}
	precompiled := map[string]string{
		"main.tsx": `import { render } from "@solidjs/web";
import { App } from "./App.tsx";
render(() => App(), document.body);`,
		"App.tsx": `export function App() { return "a"; }
if (import.meta.hot) import.meta.hot.accept();`,
	}
	var b play.Builder
	first := b.Build(t.Context(), play.Request{Framework: "solid", Files: files, Precompiled: precompiled})
	require.True(t, first.OK, first.Error)
	assert.Contains(t, first.Compiled["App.tsx"], `import { createHotContext as __udoneHot } from "@udone/client";import.meta.hot = __udoneHot("/App.tsx");`)

	files = maps.Clone(files)
	files["App.tsx"] = `raw, edited`
	precompiled = maps.Clone(precompiled)
	precompiled["App.tsx"] = strings.Replace(precompiled["App.tsx"], `"a"`, `"b"`, 1)
	got := b.Build(t.Context(), play.Request{Framework: "solid", Files: files, Precompiled: precompiled})
	require.True(t, got.OK, got.Error)
	require.NotNil(t, got.Hot)
	require.Len(t, got.Hot.Updates, 1)
	assert.Equal(t, "/App.tsx", got.Hot.Updates[0].ID)
}

// A build that fails changes nothing in the preview, so the next is updated
// from the last that succeeded.
func TestBuilder_Build_Hot_AfterFailure(t *testing.T) {
	files := map[string]string{
		"main.tsx": `import { createRoot } from "react-dom/client";
import App from "./App.tsx";
createRoot(document.body).render(<App />);`,
		"App.tsx": `export default function App() { return <p>a</p>; }`,
	}
	var b play.Builder
	first := b.Build(t.Context(), play.Request{Framework: "react", Files: files})
	require.True(t, first.OK, first.Error)
	broken := maps.Clone(files)
	broken["App.tsx"] = `export default function App() { return <p>; }`
	failed := b.Build(t.Context(), play.Request{Framework: "react", Files: broken})
	require.False(t, failed.OK)
	fixed := maps.Clone(files)
	fixed["App.tsx"] = `export default function App() { return <p>b</p>; }`
	got := b.Build(t.Context(), play.Request{Framework: "react", Files: fixed})
	require.True(t, got.OK, got.Error)
	assert.Equal(t, 2, got.Build)
	require.NotNil(t, got.Hot)
	assert.Equal(t, 1, got.Hot.Base)
}

func TestBuilder_Build_React_FastRefresh(t *testing.T) {
	resp := new(play.Builder).Build(t.Context(), play.Request{
		Framework: "react",
		Files: map[string]string{
			"main.tsx": `import { createRoot } from "react-dom/client";
import { App } from "./App.tsx";
createRoot(document.body).render(<App />);`,
			"App.tsx": `export function App() { return <p>a</p>; }`,
		},
	})
	require.True(t, resp.OK, resp.Error)
	// The page has React Fast Refresh, as udone dev's with the react-refresh
	// plugin, and its modules tell their path for it.
	assert.Contains(t, resp.HTML, "__REACT_DEVTOOLS_GLOBAL_HOOK__")
	assert.Contains(t, resp.HTML, `"react-refresh/runtime":`)
	assert.Contains(t, resp.HTML, `"@udone/client":"data:text/javascript;base64,`)
	assert.Contains(t, resp.HTML, `#/App.tsx"`)
	assert.Contains(t, resp.Compiled["App.tsx"], `__udoneRefresh.register(App, "App")`)
	assert.NotContains(t, resp.Compiled["main.tsx"], `import.meta.hot`)
}
