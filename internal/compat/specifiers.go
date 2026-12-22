package compat

import (
	"errors"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// RewriteSpecifiers replaces each specifier code imports, exports from or
// import()s with a string with what to gives for it. It replaces them where
// they are written when it can read the module's imports without parsing it
// (scanImports), and has esbuild print the module anew where it cannot, as
// for a package's module with require().
func RewriteSpecifiers(code string, to func(specifier string) string) (string, error) {
	if refs, ok := scanImports(code); ok {
		var out strings.Builder
		last, changed := 0, false
		for _, ref := range refs {
			s := to(ref.path)
			if s == ref.path {
				continue
			}
			out.WriteString(code[last:ref.start])
			out.WriteString(`"` + specifierEscaper.Replace(s) + `"`)
			last, changed = ref.end, true
		}
		if !changed {
			return code, nil
		}
		out.WriteString(code[last:])
		return out.String(), nil
	}
	result := api.Build(api.BuildOptions{
		Stdin:  &api.StdinOptions{Contents: code, Loader: api.LoaderJS},
		Bundle: true, Write: false, TreeShaking: api.TreeShakingFalse,
		// Not the browser platform, which would replace process.env.NODE_ENV.
		Platform: api.PlatformNeutral, Format: api.FormatESModule, Charset: api.CharsetUTF8,
		LogLevel: api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "specifiers", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind == api.ResolveEntryPoint {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: to(args.Path), External: true}, nil
			})
		}}},
	})
	if len(result.Errors) > 0 {
		return "", errors.New(result.Errors[0].Text)
	}
	return string(result.OutputFiles[0].Contents), nil
}
