package compat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// IsCSSModule reports whether the file named name is a CSS module, as
// bundlers take a .module.css file: its class names are its own, and
// importing it gives them.
func IsCSSModule(name string) bool {
	return strings.HasSuffix(name, ".module.css")
}

// cssModuleNamespace holds the CSS module CSSModule compiles.
const cssModuleNamespace = "udone-css-module"

// CSSModule compiles the CSS module rel, a slash-separated path relative to
// appDir. css is the sheet with each class name made the file's own, as
// card_1a2b3c4d_title for src/card.module.css; the hash of rel keeps two
// files of one name apart, the same in dev and in a build. classes is a
// module whose default export maps each name the sheet gives, title, to the
// one it has in css. What the sheet imports or refers to stays as written,
// for the browser to load beside it.
func CSSModule(appDir, rel string, minify bool) (css, classes string, err error) {
	appDir = Real(appDir)
	file := filepath.Join(appDir, filepath.FromSlash(rel))
	sum := sha256.Sum256([]byte(rel))
	// esbuild names a class after the file it is in, without .module.css.
	name := strings.TrimSuffix(path.Base(rel), ".module.css") + "_" + hex.EncodeToString(sum[:4]) + ".module.css"
	stdin := `export { default } from "` + cssModuleNamespace + `";`
	result := api.Build(api.BuildOptions{
		Stdin:  &api.StdinOptions{Contents: stdin, Loader: api.LoaderJS},
		Bundle: true, Write: false, Outdir: appDir,
		Format: api.FormatESModule, Charset: api.CharsetUTF8,
		MinifyWhitespace: minify, MinifySyntax: minify,
		LegalComments: api.LegalCommentsNone,
		LogLevel:      api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "css-module", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				switch {
				case args.Kind == api.ResolveJSImportStatement && args.Path == cssModuleNamespace:
					return api.OnResolveResult{Path: name, Namespace: cssModuleNamespace}, nil
				case args.Kind == api.ResolveCSSComposesFrom:
					return api.OnResolveResult{}, errors.New("composes from another file is not supported: compose from a class of the same CSS module, or write the class there")
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: cssModuleNamespace}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
				source, err := os.ReadFile(file)
				contents := string(source)
				return api.OnLoadResult{Contents: &contents, Loader: api.LoaderLocalCSS, ResolveDir: filepath.Dir(file)}, err
			})
		}}},
	})
	if len(result.Errors) > 0 {
		return "", "", errors.New(rel + ": " + result.Errors[0].Text)
	}
	for _, out := range result.OutputFiles {
		switch filepath.Ext(out.Path) {
		case ".css":
			css = string(out.Contents)
		case ".js":
			classes = string(out.Contents)
		}
	}
	return css, classes, nil
}

// CSSModuleScript is the module that importing the CSS module sheet, beside
// it, loads: it gives classes, from CSSModule, and adds the sheet to the page.
func CSSModuleScript(classes, sheet string) string {
	return classes + StyleModule("./"+sheet, "")
}

// namedImport matches esbuild's error for an import of a name a CSS module
// does not export, the file perhaps behind a namespace.
var namedImport = regexp.MustCompile(`^No matching export in "(?:[^":]*:)?([^"]+\.module\.css)" for import "([^"]+)"$`)

// CSSModuleError is esbuild's error text, with how to write the import when
// it names one of a CSS module's classes: a CSS module exports only the
// object of its class names, as its default.
func CSSModuleError(text string) string {
	found := namedImport.FindStringSubmatch(text)
	if found == nil {
		return text
	}
	use := fmt.Sprintf("styles[%q]", found[2])
	if identifier.MatchString(found[2]) {
		use = "styles." + found[2]
	}
	return fmt.Sprintf("imports %q from %s, but a CSS module exports only its default, the object of its class names: write import styles from it, and use %s", found[2], found[1], use)
}

// identifier matches a name JavaScript can write after a dot.
var identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// checkCSSModuleImports reports an import in code, the compiled module of
// a file in dir, of a name of a CSS module, which only a bundle would say;
// a browser leaves the page blank.
func checkCSSModuleImports(appDir, dir, name, code, tsconfig string) error {
	result := api.Build(api.BuildOptions{
		Stdin:         &api.StdinOptions{Contents: code, ResolveDir: dir, Sourcefile: name, Loader: api.LoaderJS},
		AbsWorkingDir: appDir,
		Bundle:        true, Write: false, TreeShaking: api.TreeShakingFalse,
		Platform: api.PlatformNeutral, Format: api.FormatESModule,
		LogLevel:    api.LogLevelSilent,
		TsconfigRaw: tsconfig,
		Plugins: []api.Plugin{{Name: "css-module-imports", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				switch {
				case args.Kind == api.ResolveEntryPoint:
					return api.OnResolveResult{}, nil
				case IsCSSModule(args.Path) && len(args.With) == 0:
					return api.OnResolveResult{Path: args.Path, Namespace: cssModuleNamespace}, nil
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: cssModuleNamespace}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
				stub := "export default {};\n"
				return api.OnLoadResult{Contents: &stub, Loader: api.LoaderJS}, nil
			})
		}}},
	})
	for _, e := range result.Errors {
		if text := CSSModuleError(e.Text); text != e.Text {
			return errors.New(text)
		}
	}
	return nil
}
