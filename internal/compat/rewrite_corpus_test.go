package compat

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// corpusCompiler compiles an app's modules as dev does.
type corpusCompiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// compilerOf is the development compiler of the app at dir, by the plugins
// of its package.json.
func compilerOf(t *testing.T, dir string) corpusCompiler {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, "package.json"))
	require.NoError(t, err)
	var manifest struct {
		Udone struct {
			Plugins []string `json:"plugins"`
		} `json:"udone"`
	}
	require.NoError(t, json.Unmarshal(content, &manifest))
	plugins := manifest.Udone.Plugins
	switch {
	case slices.Contains(plugins, "solid"):
		return wasmtest.Helper(t)
	case slices.Contains(plugins, "react"):
		return jsx.Compiler{ImportSource: "react", Refresh: slices.Contains(plugins, "react-refresh")}
	case slices.Contains(plugins, "preact"):
		return jsx.Compiler{ImportSource: "preact"}
	}
	return jsx.Compiler{}
}

// printed is code as esbuild prints a module whose imports it leaves as
// they are, with the options rewriteBuild prints with.
func printed(t *testing.T, appDir, file, code string) string {
	t.Helper()
	result := api.Build(api.BuildOptions{
		Stdin:         &api.StdinOptions{Contents: code, ResolveDir: filepath.Dir(filepath.Join(appDir, filepath.FromSlash(file))), Sourcefile: path.Base(file), Loader: api.LoaderJS},
		AbsWorkingDir: appDir,
		Bundle:        true, Write: false, TreeShaking: api.TreeShakingFalse,
		Platform: api.PlatformNeutral, Format: api.FormatESModule, Charset: api.CharsetUTF8,
		LogLevel:    api.LogLevelSilent,
		TsconfigRaw: Tsconfig(appDir),
		Plugins: []api.Plugin{{Name: "as-written", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
		}}},
	})
	require.Empty(t, result.Errors, "%s", file)
	return string(result.OutputFiles[0].Contents)
}

// extension is that of a relative import's file, as written in source.
var extension = regexp.MustCompile(`((?:from|import)\s*\(?\s*["']\.\.?/[^"'\n]*)\.(?:tsx|ts|jsx)(["'])`)

// Every module of this repository's apps, compiled as dev compiles it, is
// rewritten in place to what esbuild's rewrite prints: the same module, or,
// where esbuild prints it anew, one that esbuild prints the same; only one
// that imports an asset, which becomes code, is left to esbuild. Each is
// also rewritten with its imports written without their extensions, which
// these apps write.
func TestRewrite_InPlaceAsEsbuild_Corpus(t *testing.T) {
	ctx := t.Context()
	var modules, inPlace, changed int
	for _, app := range []string{"docs", "site", "play", "examples/solid", "examples/react", "examples/preact", "demos/solid", "demos/react", "demos/preact"} {
		appDir, err := filepath.Abs(filepath.Join("..", "..", filepath.FromSlash(app)))
		require.NoError(t, err)
		c := compilerOf(t, appDir)
		files := NewResolver(appDir)
		err = filepath.WalkDir(filepath.Join(appDir, "src"), func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !slices.Contains(compiledExts, filepath.Ext(file)) {
				return err
			}
			rel, err := filepath.Rel(appDir, file)
			if err != nil {
				return err
			}
			name := filepath.ToSlash(rel)
			source, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			for variant, source := range map[string][]byte{"as written": source, "without extensions": extension.ReplaceAll(source, []byte("$1$2"))} {
				code, err := c.Compile(ctx, path.Base(name), source)
				if err != nil {
					return err
				}
				modules++
				t.Run(app+"/"+name+"/"+variant, func(t *testing.T) {
					want, wantErr := rewriteBuild(files, name, code, false)

					got, ok, err := rewriteInPlace(files, name, code, false)

					if !ok {
						refs, _ := Specifiers(code)
						assert.True(t, slices.ContainsFunc(refs, func(ref Specifier) bool { return IsAsset(ref.Path) }), "left to esbuild, but imports no asset")
						return
					}
					inPlace++
					if wantErr != nil {
						assert.EqualError(t, err, wantErr.Error())
						return
					}
					require.NoError(t, err)
					if want == code {
						assert.Equal(t, code, got)
						return
					}
					changed++
					assert.Equal(t, want, printed(t, appDir, name, got))
				})
			}
			return nil
		})
		require.NoError(t, err)
	}
	t.Logf("%d modules: %d rewritten in place, %d of them changed", modules, inPlace, changed)
	assert.Greater(t, changed, 0, "a module whose imports change")
}
