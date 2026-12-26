// Package jsx compiles TSX with esbuild alone, for frameworks whose JSX needs
// no compiler of its own, such as React and Preact.
package jsx

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/srcmap"
)

// Compiler compiles TSX, TS and JSX to browser JavaScript.
type Compiler struct {
	// ImportSource is the package whose jsx-runtime the automatic JSX
	// transform imports, such as "react" or "preact". Empty keeps esbuild's
	// classic transform, which calls React.createElement in scope.
	ImportSource string
	// Production uses the production JSX runtime and minifies the output.
	// Otherwise the development runtime is used, as the Solid compiler does
	// with its own output.
	Production bool
	// Refresh registers each module's components with react-refresh's
	// runtime, for React Fast Refresh in the dev server. Not with Production.
	Refresh bool
}

// Compile compiles source, named name in messages. The extension of name
// says which language it is: .ts has no JSX and .jsx no types.
func (c Compiler) Compile(ctx context.Context, name string, source []byte) (string, error) {
	code, _, err := c.compile(ctx, source, c.options(name))
	return code, err
}

// CompileMapped is Compile whose output carries its source map (see srcmap).
func (c Compiler) CompileMapped(ctx context.Context, name string, source []byte) (string, error) {
	options := c.options(name)
	options.Sourcemap = api.SourceMapExternal
	code, m, err := c.compile(ctx, source, options)
	if err != nil {
		return "", err
	}
	return srcmap.Attach(code, m), nil
}

func (c Compiler) compile(ctx context.Context, source []byte, options api.TransformOptions) (code string, m []byte, err error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	result := api.Transform(string(source), options)
	if len(result.Errors) > 0 {
		e := result.Errors[0]
		if e.Location == nil {
			return "", nil, errors.New(e.Text)
		}
		return "", nil, fmt.Errorf("line %d: %s", e.Location.Line, e.Text)
	}
	if c.Refresh && !c.Production {
		return withRefresh(string(result.Code)), result.Map, nil
	}
	return string(result.Code), result.Map, nil
}

// options are the esbuild options that Compile compiles name with.
func (c Compiler) options(name string) api.TransformOptions {
	options := api.TransformOptions{
		Loader: Loader(name), Format: api.FormatDefault, Sourcefile: name,
		MinifyWhitespace: c.Production, MinifyIdentifiers: c.Production, MinifySyntax: c.Production,
		Supported: lowered(),
	}
	if c.ImportSource != "" {
		options.JSX = api.JSXAutomatic
		options.JSXImportSource = c.ImportSource
		options.JSXDev = !c.Production
	}
	return options
}

// Walk sets in o what makes esbuild's bundler read a file as c compiles it,
// so that a walk of the app's imports need not compile each file and then
// parse the result. It returns, by specifier, the names that c's output may
// import beyond what the bundler's does: with Refresh, react-refresh's
// runtime, which c imports in a module with components.
func (c Compiler) Walk(o *api.BuildOptions) map[string][]string {
	options := c.options("x.tsx")
	o.JSX, o.JSXImportSource, o.JSXDev = options.JSX, options.JSXImportSource, options.JSXDev
	if c.Refresh && !c.Production {
		return map[string][]string{refreshRuntime: {"default"}}
	}
	return nil
}

// CacheKey is all that Compile's output depends on besides the file's name
// and source and the version of esbuild: the options it gives esbuild, here
// for a .tsx file, since the name says the language. It is empty with
// Refresh, whose output also depends on udone's own code.
func (c Compiler) CacheKey() string {
	if c.Refresh && !c.Production {
		return ""
	}
	return fmt.Sprintf("jsx %#v", c.options("x.tsx"))
}

// Bundle sets the options of an esbuild bundle so that the bundle compiles a
// file, loaded as it is by Loader, as Compile does, and reports whether it
// can: not with Refresh, which is udone's own. That spares the bundle a
// second parse, of Compile's output. The bundle may minify where Compile
// does not.
func (c Compiler) Bundle(options *api.BuildOptions) bool {
	if c.Refresh && !c.Production {
		return false
	}
	options.Supported = lowered()
	if c.ImportSource != "" {
		options.JSX = api.JSXAutomatic
		options.JSXImportSource = c.ImportSource
		options.JSXDev = !c.Production
	}
	return true
}

// lowered are the features that Compile compiles away. esbuild's default
// target, esnext, keeps decorators as written, as Lit's @customElement, and no
// browser runs them yet.
func lowered() map[string]bool {
	return map[string]bool{"decorators": false}
}

// Loader is the esbuild loader of the file named name: .ts has no JSX and
// .jsx no types.
func Loader(name string) api.Loader {
	switch path.Ext(name) {
	case ".ts":
		return api.LoaderTS
	case ".jsx":
		return api.LoaderJSX
	}
	return api.LoaderTSX
}
