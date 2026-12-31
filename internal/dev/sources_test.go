package dev

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testOrigin = "http://127.0.0.1:5199"

// testPlace is the line and column, from 1, of boom( in code.
func testPlace(tb testing.TB, code string) string {
	tb.Helper()
	before, _, ok := strings.Cut(code, "boom(")
	require.True(tb, ok, code)
	line := strings.Count(before, "\n") + 1
	return fmt.Sprintf("%d:%d", line, len(before)-strings.LastIndex(before, "\n"))
}

// testScript is the script that s serves at target.
func testScript(tb testing.TB, s *server, target string) string {
	tb.Helper()
	w := httptest.NewRecorder()
	s.source(w, httptest.NewRequest(http.MethodGet, target, nil))
	require.Equal(tb, http.StatusOK, w.Code, w.Body.String())
	return w.Body.String()
}

func TestServer_Stack(t *testing.T) {
	const types = "type T = {\n  a: number;\n};\n\n"
	tests := map[string]struct {
		c       compiler
		target  string
		content string
	}{
		"types dropped":             {c: jsx.Compiler{}, target: "/src/a.ts", content: types + "export const f = (t: T) => t.a + boom();\n"},
		"an updated module":         {c: jsx.Compiler{}, target: "/src/a.ts?t=17-1", content: types + "boom();\n"},
		"a name the URL escapes":    {c: jsx.Compiler{}, target: "/src/%E3%83%91%20(a).ts", content: types + "boom();\n"},
		"HMR on the first line":     {c: jsx.Compiler{}, target: "/src/a.ts", content: "/* a */ import.meta.hot.accept(); boom();\n"},
		"the env":                   {c: jsx.Compiler{}, target: "/src/a.ts", content: types + "if (import.meta.env.DEV) {\n\n  // why\n  boom();\n}\n"},
		"the env, in plain js":      {c: jsx.Compiler{}, target: "/src/a.js", content: "// why\n\nif (import.meta.env.DEV) { boom(); }"},
		"plain js":                  {c: jsx.Compiler{}, target: "/src/a.js", content: "// why\n\n  boom();"},
		"an asset imported":         {c: jsx.Compiler{}, target: "/src/a.ts", content: types + "import logo from \"./logo.svg\";\n\nboom(logo);\n"},
		"a glob of several lines":   {c: jsx.Compiler{}, target: "/src/a.ts", content: types + "const all = import.meta.glob(\"./lib/*.ts\", {\n  eager: true,\n});\nboom(all);\n"},
		"a component, refreshed":    {c: jsx.Compiler{ImportSource: "react", Refresh: true}, target: "/src/App.tsx", content: types + "export function App(t: T) {\n  return (\n    <p>\n      {boom()}\n    </p>\n  );\n}\n"},
		"a component of Solid's":    {c: wasmtest.Helper(t), target: "/src/App.tsx", content: types + "export function App(t: T) {\n  return (\n    <p class=\"a\">\n      {boom(t.a)}\n    </p>\n  );\n}\n"},
		"a statement under Solid's": {c: wasmtest.Helper(t), target: "/src/a.ts", content: types + "boom();\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, tt.target, nil)
			dir := apptest.App(t, map[string]string{
				strings.TrimPrefix(request.URL.Path, "/"): tt.content,
				"src/logo.svg": "<svg/>", "src/lib/a.ts": "export default 1;",
			})
			s := &server{c: tt.c, mapper: tt.c.(mapper), dir: dir, app: os.DirFS(dir), log: slog.New(slog.DiscardHandler)}
			served := testScript(t, s, tt.target)
			path, _, _ := strings.Cut(tt.target, "?")

			got := s.stack(t.Context(), testOrigin, "Error: x\n    at f ("+testOrigin+tt.target+":"+testPlace(t, served)+")")

			assert.Equal(t, "Error: x\n    at f ("+testOrigin+path+":"+testPlace(t, tt.content)+")", got, served)
		})
	}
}

// What stack cannot tell the source of stays as the page gave it.
func TestServer_Stack_AsItCame(t *testing.T) {
	dir := apptest.App(t, map[string]string{"src/a.ts": "type T = 1;\n\nboom();\n", "src/edited.ts": "\n\nboom();\n", "src/fake.ts": "\n\nboom();\n"})
	c := jsx.Compiler{}
	s := &server{c: c, mapper: c, dir: dir, app: os.DirFS(dir), log: slog.New(slog.DiscardHandler)}
	testScript(t, s, "/src/a.ts")
	tests := map[string]string{
		"no stack":              "Error: http://127.0.0.1:5199/src/a.ts is odd",
		"a package's module":    "at f (" + testOrigin + "/@udone/npm/react@19.0.0/index.js:3:4)",
		"a module not served":   "at " + testOrigin + "/src/b.ts:1:1",
		"another version":       "at " + testOrigin + "/src/a.ts?t=17-1:1:1",
		"past the module's end": "at " + testOrigin + "/src/a.ts:900:1",
		"another origin":        "at http://127.0.0.1:1/src/a.ts:1:1",
		"a line beyond an int":  "at " + testOrigin + "/src/a.ts:99999999999999999999:1",
		"a bad escape":          "at " + testOrigin + "/src/%zz.ts:1:1",
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, text, s.stack(t.Context(), testOrigin, text))
		})
	}

	t.Run("an edit since", func(t *testing.T) {
		testScript(t, s, "/src/edited.ts")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "src", "edited.ts"), []byte("boom(); // moved\n"), 0o644))
		text := "at " + testOrigin + "/src/edited.ts:1:1"

		assert.Equal(t, text, s.stack(t.Context(), testOrigin, text))
	})
	t.Run("a compiler with no maps", func(t *testing.T) {
		s := &server{c: &fakeCompiler{c: c}, dir: dir, app: os.DirFS(dir), log: slog.New(slog.DiscardHandler)}
		testScript(t, s, "/src/fake.ts")
		text := "at " + testOrigin + "/src/fake.ts:1:1"

		assert.Equal(t, text, s.stack(t.Context(), testOrigin, text))
	})
}

func TestSources_Stack_NotServed(t *testing.T) {
	assert.Equal(t, "at a.js:1:2", new(Sources).Stack(t.Context(), testOrigin, "at a.js:1:2"))
}

func TestSources_Script(t *testing.T) {
	dir := apptest.App(t, map[string]string{"src/a.ts": "type T = 1;\n\nboom();\n"})
	s := &server{c: jsx.Compiler{}, mapper: jsx.Compiler{}, dir: dir, app: os.DirFS(dir), log: slog.New(slog.DiscardHandler)}
	served := testScript(t, s, "/src/a.ts")
	sources := &Sources{}
	sources.server.Store(s)
	var line, column int
	_, err := fmt.Sscanf(testPlace(t, served), "%d:%d", &line, &column)
	require.NoError(t, err)

	code, lineOf, ok := sources.Script(t.Context(), "src/a.ts", "")

	require.True(t, ok)
	assert.Equal(t, served, code, "the code as the page got it")
	from, ok := lineOf(line, column)
	assert.True(t, ok)
	assert.Equal(t, 3, from, "the line of boom( in the file")
}
