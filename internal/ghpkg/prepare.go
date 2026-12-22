package ghpkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/compat"
)

// Prepare turns the files of a package fetched as source, in dir, into what
// the rest of udone takes a package to be: ES modules as published. Each
// .ts and .tsx file gets a .js beside it, with its relative imports naming
// the .js, and package.json's "exports" name the .js, with a "types"
// condition naming the .ts, which is where udonels reads the types from.
// The .ts files stay: there are no .d.ts. A Solid package's .tsx is compiled
// by solid, as an app's is for production; without one, it is an error.
func Prepare(ctx context.Context, dir string, solid Compiler) error {
	manifestPath := filepath.Join(dir, "package.json")
	content, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	parsed, err := parseOrdered(content)
	if err != nil {
		return fmt.Errorf("package.json: %w", err)
	}
	m, ok := parsed.(*object)
	if !ok {
		return errors.New("package.json: not an object")
	}
	importSource, err := jsxImportSource(content)
	if err != nil {
		return err
	}
	if importSource == solidSource && solid == nil {
		return errors.New("a Solid package needs the Solid compiler, which this command does not run")
	}
	err = filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "node_modules" || strings.HasPrefix(entry.Name(), ".") && name != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if isTest(entry.Name()) {
			return nil
		}
		if _, ok := compiledName(name); !ok {
			return nil
		}
		return compileFile(ctx, name, importSource, solid)
	})
	if err != nil {
		return err
	}
	if exports, ok := m.get("exports"); ok {
		rewritten, err := rewriteExports(exports)
		if err != nil {
			return err
		}
		m.set("exports", rewritten)
	}
	m.set("type", "module")
	out, err := encodeOrdered(m)
	if err != nil {
		return err
	}
	return os.WriteFile(manifestPath, out, 0o644)
}

// compiledName is the name of what file compiles to, if it is TypeScript
// udone compiles: not a declaration file.
func compiledName(file string) (string, bool) {
	switch {
	case strings.HasSuffix(file, ".d.ts"), strings.HasSuffix(file, ".d.mts"):
		return "", false
	case strings.HasSuffix(file, ".ts"), strings.HasSuffix(file, ".tsx"):
		return strings.TrimSuffix(strings.TrimSuffix(file, ".ts"), ".tsx") + ".js", true
	case strings.HasSuffix(file, ".mts"):
		return strings.TrimSuffix(file, ".mts") + ".mjs", true
	}
	return "", false
}

// Compiler compiles a Solid package's TSX into browser JavaScript, as the
// Solid compiler compiles an app's for production.
type Compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// solidSource stands for Solid's compiler as jsxImportSource's answer: its
// JSX is no function calls from an import source.
const solidSource = "solid"

// jsxImportSource is where the package's JSX comes from, by its own runtime
// plugin, as an app's does.
func jsxImportSource(content []byte) (string, error) {
	var m struct {
		Udone struct {
			Plugins []string `json:"plugins"`
		} `json:"udone"`
	}
	if err := json.Unmarshal(content, &m); err != nil {
		return "", fmt.Errorf("package.json: %w", err)
	}
	for _, p := range m.Udone.Plugins {
		switch p {
		case "react", "preact":
			return p, nil
		case "hono":
			return "hono/jsx/dom", nil
		case "solid":
			return solidSource, nil
		}
	}
	return "", nil
}

func compileFile(ctx context.Context, file, importSource string, solid Compiler) error {
	out, _ := compiledName(file)
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("%s: both it and %s exist; which one ships?", filepath.Base(file), filepath.Base(out))
	}
	source, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var code string
	if importSource == solidSource && strings.HasSuffix(file, ".tsx") {
		if code, err = solid.Compile(ctx, filepath.Base(file), source); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	} else if code, err = transform(file, source, importSource); err != nil {
		return err
	}
	return os.WriteFile(out, []byte(rewriteImports(code, filepath.Dir(file))), 0o644)
}

// transform compiles TypeScript with esbuild, and JSX by importSource's
// functions.
func transform(file string, source []byte, importSource string) (string, error) {
	loader := api.LoaderTS
	if strings.HasSuffix(file, ".tsx") {
		loader = api.LoaderTSX
	}
	options := api.TransformOptions{Loader: loader, Format: api.FormatESModule, Sourcefile: filepath.Base(file)}
	if importSource != "" && importSource != solidSource {
		options.JSX, options.JSXImportSource = api.JSXAutomatic, importSource
	}
	result := api.Transform(string(source), options)
	if len(result.Errors) > 0 {
		e := result.Errors[0]
		if e.Location != nil {
			return "", fmt.Errorf("%s:%d: %s", file, e.Location.Line, e.Text)
		}
		return "", fmt.Errorf("%s: %s", file, e.Text)
	}
	return string(result.Code), nil
}

// relativeImport finds what esbuild's output imports from relative paths,
// where compat.Specifiers cannot: esbuild always writes them in double
// quotes after from, import or import(, but text in a string may end so too.
var relativeImport = regexp.MustCompile(`(\bfrom\s*|\bimport\s*\(\s*|\bimport\s*)"(\.\.?/[^"]*)"`)

// rewriteImports names the compiled files in code's relative imports:
// "./x.ts" and "./x" are "./x.js" once x.ts is compiled.
func rewriteImports(code, dir string) string {
	if specs, ok := compat.Specifiers(code); ok {
		var out strings.Builder
		last := 0
		for _, s := range specs {
			if !strings.HasPrefix(s.Path, "./") && !strings.HasPrefix(s.Path, "../") {
				continue
			}
			out.WriteString(code[last:s.Start])
			out.WriteString(`"` + compiledSpecifier(s.Path, dir) + `"`)
			last = s.End
		}
		out.WriteString(code[last:])
		return out.String()
	}
	return relativeImport.ReplaceAllStringFunc(code, func(match string) string {
		m := relativeImport.FindStringSubmatch(match)
		return m[1] + `"` + compiledSpecifier(m[2], dir) + `"`
	})
}

// extensionless is what a relative import with no extension may name, in
// the order TypeScript's bundler resolution tries it: the TypeScript Prepare
// compiles first.
var extensionless = []string{".ts", ".tsx", "/index.ts", "/index.tsx", ".js", "/index.js"}

func compiledSpecifier(spec, dir string) string {
	if out, ok := compiledName(spec); ok {
		return out
	}
	if path.Ext(spec) != "" {
		return spec // .js, .json, .css: as they are
	}
	for _, try := range extensionless {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(spec+try))); err == nil {
			if out, ok := compiledName(spec + try); ok {
				return out
			}
			return spec + try
		}
	}
	return spec
}

// rewriteExports names the compiled files in exports, and the sources as
// "types" where no "types" condition is given.
func rewriteExports(exports any) (any, error) {
	switch v := exports.(type) {
	case string:
		return rewriteSubpath(v), nil
	case *object:
		if len(v.keys) > 0 && strings.HasPrefix(v.keys[0], ".") {
			for _, key := range v.keys {
				value, err := rewriteSubpathValue(v.values[key])
				if err != nil {
					return nil, err
				}
				v.values[key] = value
			}
			return v, nil
		}
		return rewriteConditions(v)
	}
	return exports, nil
}

func rewriteSubpathValue(value any) (any, error) {
	switch v := value.(type) {
	case string:
		return rewriteSubpath(v), nil
	case *object:
		return rewriteConditions(v)
	}
	return value, nil // null, or an array, which Check reports
}

// rewriteSubpath is a target given with no conditions.
func rewriteSubpath(target string) any {
	out, ok := compiledName(target)
	if !ok {
		return target
	}
	o := &object{values: map[string]any{}}
	o.set("types", target)
	o.set("default", out)
	return o
}

func rewriteConditions(o *object) (any, error) {
	firstSource := ""
	for _, key := range o.keys {
		if key == "types" {
			continue
		}
		switch v := o.values[key].(type) {
		case string:
			if out, ok := compiledName(v); ok {
				if firstSource == "" {
					firstSource = v
				}
				o.values[key] = out
			}
		case *object:
			rewritten, err := rewriteConditions(v)
			if err != nil {
				return nil, err
			}
			o.values[key] = rewritten
		}
	}
	if _, ok := o.get("types"); !ok && firstSource != "" {
		o.setFirst("types", firstSource)
	}
	return o, nil
}
