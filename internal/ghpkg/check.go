package ghpkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/compat"
)

// Check reports what in the package in dir keeps it from being one udone
// can use from its source: "exports" that do not resolve to files, CommonJS,
// style sheets imported by modules, imports that only resolve in the
// author's app or not at all, and packages imported but not declared. It
// reads the source as written, before Prepare. advice is what an app can do
// without but the package's author should hear of: no "sideEffects", entry
// points without types, and a "files" that a git package does not read.
func Check(dir string) (problems, advice []string, err error) {
	content, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, nil, err
	}
	report := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	advise := func(format string, args ...any) { advice = append(advice, fmt.Sprintf(format, args...)) }
	var m struct {
		Type                 string            `json:"type"`
		Dependencies         map[string]string `json:"dependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
		SideEffects          json.RawMessage   `json:"sideEffects"`
		Files                json.RawMessage   `json:"files"`
	}
	if err := json.Unmarshal(content, &m); err != nil {
		return nil, nil, fmt.Errorf("package.json: %w", err)
	}
	if m.Type == "commonjs" {
		report(`package.json: "type": "commonjs"; a package is ES modules only`)
	}
	checkSideEffects(m.SideEffects, advise)
	if m.Files != nil {
		advise(`package.json: "files" is not read; a git package ships every file committed under its directory`)
	}
	parsed, err := parseOrdered(content)
	if err != nil {
		return nil, nil, fmt.Errorf("package.json: %w", err)
	}
	exports, ok := parsed.(*object).get("exports")
	if !ok {
		report(`package.json: no "exports"; name the modules the package offers, such as "exports": "./src/index.ts"`)
	} else {
		checkExports(dir, exports, report, advise)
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
		if !isModule(name) || isTest(entry.Name()) {
			return nil
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		checkModule(dir, rel, source, func(spec string) bool {
			p := packageName(spec)
			_, a := m.Dependencies[p]
			_, b := m.PeerDependencies[p]
			_, c := m.OptionalDependencies[p]
			return a || b || c
		}, report)
		return nil
	})
	return problems, advice, err
}

// Committed lists the files a tag of the package in dir would ship: those
// committed under dir, as git's index has them, but for symbolic links and
// submodules, which Unpack leaves out.
func Committed(ctx context.Context, dir string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "--stage", "-z")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("git ls-files: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	var files []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		// "<mode> <object> <stage>\t<path>"
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok || strings.HasPrefix(meta, "120000 ") || strings.HasPrefix(meta, "160000 ") {
			continue
		}
		files = append(files, name)
	}
	return files, nil
}

// checkSideEffects advises on "sideEffects", which udone shakes a package by:
// without it, every module of the package is kept whole.
func checkSideEffects(raw json.RawMessage, advise func(string, ...any)) {
	if raw == nil {
		advise(`package.json: no "sideEffects"; say false, or list the files that do something on import, so that apps leave out what they do not use`)
		return
	}
	var flag bool
	var files []string
	if json.Unmarshal(raw, &flag) != nil && json.Unmarshal(raw, &files) != nil {
		advise(`package.json: "sideEffects" is neither true, false nor a list of files, so it is not read`)
	}
}

func isModule(name string) bool {
	if strings.HasSuffix(name, ".d.ts") {
		return false
	}
	switch filepath.Ext(name) {
	case ".ts", ".tsx", ".mts", ".js", ".jsx", ".mjs", ".cjs":
		return true
	}
	return false
}

// isTest reports what only the package's own tests load.
func isTest(base string) bool {
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".spec")
}

// anyImport finds what esbuild's output imports, in double quotes, where
// compat.Specifiers cannot: it takes text in a string that ends with from
// or import for an import too.
var anyImport = regexp.MustCompile(`(\bfrom\s*|\bimport\s*\(\s*|\bimport\s*)"([^"]*)"`)

// imports is what code, esbuild's output, imports.
func imports(code string) []string {
	if specs, ok := compat.Specifiers(code); ok {
		paths := make([]string, len(specs))
		for i, s := range specs {
			paths[i] = s.Path
		}
		return paths
	}
	var paths []string
	for _, m := range anyImport.FindAllStringSubmatch(code, -1) {
		paths = append(paths, m[2])
	}
	return paths
}

var requireCall = regexp.MustCompile(`\brequire\s*\(|\bmodule\.exports\b|\bexports\.[A-Za-z_$]`)

func checkModule(dir, rel string, source []byte, declared func(spec string) bool, report func(string, ...any)) {
	if strings.HasSuffix(rel, ".cjs") {
		report("%s: CommonJS; a package is ES modules only", rel)
		return
	}
	loader := api.LoaderTS
	switch filepath.Ext(rel) {
	case ".tsx", ".jsx":
		loader = api.LoaderTSX
	case ".js", ".mjs":
		loader = api.LoaderJS
	}
	result := api.Transform(string(source), api.TransformOptions{Loader: loader, Format: api.FormatESModule, JSX: api.JSXPreserve})
	if len(result.Errors) > 0 {
		report("%s: %s", rel, result.Errors[0].Text)
		return
	}
	code := string(result.Code)
	if requireCall.MatchString(code) {
		report("%s: uses require or module.exports; a package is ES modules only", rel)
	}
	for _, spec := range imports(code) {
		switch {
		case strings.HasSuffix(spec, ".css"):
			report("%s: imports %s; a module imports no style sheet: name it in \"exports\" and let the app load it", rel, spec)
		case strings.HasPrefix(spec, "@/"), strings.HasPrefix(spec, "/"):
			report("%s: imports %s, which resolves only in an app; import it by a relative path", rel, spec)
		case strings.HasPrefix(spec, "."):
			joined := path.Join(path.Dir(rel), spec)
			switch {
			case joined == ".." || strings.HasPrefix(joined, "../"):
				report("%s: imports %s, which escapes the package directory", rel, spec)
			case !resolves(dir, joined):
				report("%s: imports %s, which is not a file of the package", rel, spec)
			}
		case strings.HasPrefix(spec, "node:"):
		case !declared(spec):
			report("%s: imports %s, which package.json's dependencies and peerDependencies do not declare", rel, packageName(spec))
		}
	}
}

// resolves reports whether a relative import of name, slash-separated from
// dir, finds a file once Prepare compiled the package: as written, as the
// TypeScript a ".js" names, or without an extension as compiledSpecifier
// tries it, by extensionless.
func resolves(dir, name string) bool {
	var tries []string
	switch ext := path.Ext(name); ext {
	case ".js", ".mjs":
		base := strings.TrimSuffix(name, ext)
		tries = []string{name, base + ".ts", base + ".tsx", base + strings.Replace(ext, "j", "t", 1)}
	case "":
		for _, try := range extensionless {
			tries = append(tries, name+try)
		}
	default:
		tries = []string{name}
	}
	for _, t := range tries {
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(t))); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// packageName is the package a bare specifier is of.
func packageName(spec string) string {
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// checkExports reports targets that are not files of the package, and
// conditions in an order that never picks some of them. It advises on a
// JavaScript target with no types: no "types" condition beside it and no
// .d.ts. A TypeScript target is its own types.
func checkExports(dir string, exports any, report, advise func(string, ...any)) {
	target := func(where, t string, typed bool) {
		switch {
		case !strings.HasPrefix(t, "./"):
			report("exports%s: %q does not start with ./", where, t)
		case strings.Contains(t, "*"):
			report("exports%s: %q is a pattern, which this experiment does not check", where, t)
		case strings.HasSuffix(t, ".cjs"):
			report("exports%s: %q is CommonJS; a package is ES modules only", where, t)
		default:
			if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(t))); err != nil || info.IsDir() {
				report("exports%s: %q is not a file of the package", where, t)
			} else if !typed && !hasTypes(dir, t) {
				advise(`exports%s: %q has no types; add a "types" condition before it, or a .d.ts beside it`, where, t)
			}
		}
	}
	var conditions func(where string, o *object, typed bool)
	value := func(where string, v any, typed bool) {
		switch v := v.(type) {
		case string:
			target(where, v, typed)
		case *object:
			conditions(where, v, typed)
		case json.RawMessage:
			if strings.TrimSpace(string(v)) != "null" {
				report("exports%s: arrays and other values are not read; give one target or conditions", where)
			}
		}
	}
	conditions = func(where string, o *object, typed bool) {
		if _, ok := o.values["types"]; ok {
			typed = true
		}
		for i, key := range o.keys {
			at := where + "[" + key + "]"
			switch {
			case key == "require":
				report("exports%s: a package is ES modules only; drop the require condition", at)
				continue
			case key == "default" && i != len(o.keys)-1:
				report("exports%s: default is not last, so the conditions after it are never picked", at)
			case key == "types" && i != 0:
				report("exports%s: types is not first, so TypeScript may pick another condition", at)
			}
			value(at, o.values[key], typed)
		}
	}
	switch v := exports.(type) {
	case *object:
		if len(v.keys) > 0 && strings.HasPrefix(v.keys[0], ".") {
			for _, key := range v.keys {
				if !strings.HasPrefix(key, ".") {
					report("exports: %q mixes a condition with subpaths", key)
					continue
				}
				value("["+key+"]", v.values[key], false)
			}
			return
		}
		conditions("", v, false)
	default:
		value("", v, false)
	}
}

// hasTypes reports whether target, an export's file, is TypeScript or has a
// declaration file beside it.
func hasTypes(dir, target string) bool {
	ext := path.Ext(target)
	switch ext {
	case ".ts", ".tsx", ".mts":
		return true
	case ".js", ".mjs":
		decl := strings.TrimSuffix(target, ext) + ".d" + strings.Replace(ext, "j", "t", 1)
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(decl)))
		return err == nil
	}
	return true // JSON and the like: TypeScript types them itself
}
