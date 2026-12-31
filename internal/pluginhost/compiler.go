package pluginhost

import (
	"context"
	"errors"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// Compiler compiles the files a plugin takes with the plugins, and the others
// with Fallback, udone's own compiler. It is what esbuild's load step calls in
// dev and build, as it calls udone's own compiler.
type Compiler struct {
	Host     *Starting
	Fallback compiler
	// Production is for build: the plugins are made with command "build",
	// and their output is minified.
	Production bool
}

// Compile compiles source, of the file named name. What a plugin gives may
// keep TypeScript's types, as the Solid compiler's output does: esbuild drops
// them, as it does after udone's own Solid compiler.
func (c Compiler) Compile(ctx context.Context, name string, source []byte) (string, error) {
	host, err := c.Host.Host(ctx)
	if err != nil {
		return "", err
	}
	if !host.Takes(name) {
		return c.Fallback.Compile(ctx, name, source)
	}
	command := "dev"
	if c.Production {
		command = "build"
	}
	t, err := host.Transform(ctx, command, name, string(source))
	if err != nil {
		return "", err
	}
	if !t.Changed {
		return c.Fallback.Compile(ctx, name, source)
	}
	return Finish(name, t.Code, c.Production)
}

// Finish drops the types of code, a plugin's output for the file name, and
// minifies it for production, with the options udone's Solid compiler
// finishes its output with.
func Finish(name, code string, production bool) (string, error) {
	result := esbuild.Transform(code, esbuild.TransformOptions{
		Loader: esbuild.LoaderTS, Format: esbuild.FormatDefault, Sourcefile: name,
		MinifyWhitespace: production, MinifyIdentifiers: production, MinifySyntax: production,
	})
	if len(result.Errors) > 0 {
		return "", errors.New(result.Errors[0].Text)
	}
	return string(result.Code), nil
}
