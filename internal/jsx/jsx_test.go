package jsx_test

import (
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompiler_Compile(t *testing.T) {
	tests := map[string]struct {
		importSource string
		want         string
	}{
		"react":   {importSource: "react", want: `from "react/jsx-dev-runtime"`},
		"preact":  {importSource: "preact", want: `from "preact/jsx-dev-runtime"`},
		"classic": {want: `React.createElement("p"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := jsx.Compiler{ImportSource: tt.importSource}

			got, err := c.Compile(t.Context(), "App.tsx", []byte(`const n: number = 1; export const App = () => <p>{n}</p>;`))

			require.NoError(t, err)
			assert.Contains(t, got, tt.want)
			assert.NotContains(t, got, "number", "types must be stripped")
		})
	}
}

func TestCompiler_Compile_Language(t *testing.T) {
	tests := map[string]struct {
		name    string
		source  string
		want    string
		wantErr bool
	}{
		"ts has no jsx":    {name: "util.ts", source: `export const f = <T,>(x: T): T => x; export const n = <number>3;`, want: "export const f = (x) => x;"},
		"ts rejects jsx":   {name: "util.ts", source: `export const a = <p>a</p>;`, wantErr: true},
		"jsx":              {name: "App.jsx", source: `export const App = (props) => <p>{props.n}</p>;`, want: `from "react/jsx-dev-runtime"`},
		"jsx has no types": {name: "App.jsx", source: `export const n: number = 1;`, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := jsx.Compiler{ImportSource: "react"}.Compile(t.Context(), tt.name, []byte(tt.source))

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got, tt.want)
		})
	}
}

func TestCompiler_Compile_Production(t *testing.T) {
	c := jsx.Compiler{ImportSource: "react", Production: true}

	got, err := c.Compile(t.Context(), "App.tsx", []byte(`export const App = (props: { label: string }) => <p>{props.label}</p>;`))

	require.NoError(t, err)
	assert.Contains(t, got, `from"react/jsx-runtime"`, "the production runtime, minified")
	assert.NotContains(t, got, "props", "the output must be minified")
}

func TestCompiler_Bundle(t *testing.T) {
	lowered := map[string]bool{"decorators": false}
	tests := map[string]struct {
		c        jsx.Compiler
		expected api.BuildOptions
		ok       bool
	}{
		"react":           {c: jsx.Compiler{ImportSource: "react", Production: true}, expected: api.BuildOptions{JSX: api.JSXAutomatic, JSXImportSource: "react", Supported: lowered}, ok: true},
		"development":     {c: jsx.Compiler{ImportSource: "preact"}, expected: api.BuildOptions{JSX: api.JSXAutomatic, JSXImportSource: "preact", JSXDev: true, Supported: lowered}, ok: true},
		"classic":         {c: jsx.Compiler{Production: true}, expected: api.BuildOptions{Supported: lowered}, ok: true},
		"refresh":         {c: jsx.Compiler{ImportSource: "react", Refresh: true}},
		"refresh ignored": {c: jsx.Compiler{ImportSource: "react", Production: true, Refresh: true}, expected: api.BuildOptions{JSX: api.JSXAutomatic, JSXImportSource: "react", Supported: lowered}, ok: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var options api.BuildOptions

			ok := tt.c.Bundle(&options)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.expected, options)
		})
	}
}

// No browser runs decorators yet, so they are compiled away: Lit's, written
// as TC39 has them, with accessor.
func TestCompiler_Compile_Decorators(t *testing.T) {
	source := `@customElement("my-counter") class Counter { @property() accessor count = 0; }`
	tests := map[string]jsx.Compiler{
		"development": {},
		"production":  {Production: true},
	}
	for name, c := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := c.Compile(t.Context(), "counter.ts", []byte(source))

			require.NoError(t, err)
			assert.NotRegexp(t, `@(customElement|property)`, got)
		})
	}
}

func TestCompiler_Bundle_Decorators(t *testing.T) {
	options := api.BuildOptions{Stdin: &api.StdinOptions{
		Contents: `@customElement("my-counter") export class Counter { @property() accessor count = 0; }`,
		Loader:   api.LoaderTS,
	}}
	require.True(t, jsx.Compiler{Production: true}.Bundle(&options))

	result := api.Build(options)

	require.Empty(t, result.Errors)
	require.Len(t, result.OutputFiles, 1)
	assert.NotRegexp(t, `@(customElement|property)`, string(result.OutputFiles[0].Contents))
}

func TestCompiler_Compile_Error(t *testing.T) {
	_, err := jsx.Compiler{ImportSource: "react"}.Compile(t.Context(), "App.tsx", []byte("type A = 1;\n\nconst a = ;"))

	assert.EqualError(t, err, `line 3: Unexpected ";"`)
}
