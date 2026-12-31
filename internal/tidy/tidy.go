// Package tidy makes the dependencies in package.json match what the app
// imports.
package tidy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/tailwind"
)

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

type resolver interface {
	Resolve(ctx context.Context, reqs []string, lock []byte, frozen bool) ([]npm.Package, []byte, error)
}

// Result is what Tidy changed.
type Result struct {
	Manifest []byte   // the new package.json
	Lock     []byte   // the lock to install it from
	Added    []string // "name@range"
	Removed  []string // names
	TurnedOn []string // plugins
	LeftOut  []string // of the tools, those nothing in src uses, which Lock lacks
}

// tailwindPackage is what the tailwind plugin runs, of the version declared.
const tailwindPackage = "tailwindcss"

// Rejects what only looks like a package, such as "@/x", which is src/x, and
// the alias "~/x".
var npmName = regexp.MustCompile(`^(@[a-z0-9-][a-z0-9._-]*/)?[a-z0-9-][A-Za-z0-9._-]*$`)

// Tidy makes "dependencies" in package.json match what src imports, and the
// local packages it reaches. A package that js.lock already holds is
// declared at that version, and another one at the newest version r allows,
// within the range a local package that imports it gives, of JSR when that
// range is "jsr:". devDependencies are left alone, and so are local packages,
// which only the app's author can declare. Of tools, the devDependencies not
// locked before, those that nothing in src uses, such as a linter, are not
// locked. What only tests import is not added, as the tool that runs them may
// find it elsewhere, but a dependency a test still mentions is kept. A style
// sheet that uses Tailwind turns on the tailwind plugin, and adds tailwindcss
// 4 to devDependencies unless declared.
// content and lock are package.json and js.lock as they are.
func Tidy(ctx context.Context, c compiler, r resolver, appDir string, content, lock []byte, tools []string) (Result, error) {
	unchanged := Result{Manifest: content, Lock: lock}
	m, err := npm.ParseManifest(content)
	if err != nil {
		return Result{}, err
	}
	files, text, err := sources(appDir)
	if err != nil {
		return Result{}, err
	}
	sheets, err := tailwind.Sheets(os.DirFS(appDir))
	if err != nil {
		return Result{}, err
	}
	var turnedOn []string
	if len(sheets) > 0 && !slices.Contains(m.Udone.Plugins, tailwind.Plugin) {
		turnedOn = append(turnedOn, tailwind.Plugin)
		m.Udone.Plugins = append(m.Udone.Plugins, tailwind.Plugin)
	}
	addTailwind := len(sheets) > 0 && !m.Declares(tailwindPackage)
	walked := &importmap.App{}
	if len(files) > 0 {
		walked, err = importmap.WalkApp(ctx, c, compat.NewResolver(appDir), files)
		if err != nil {
			return Result{}, explainRegistryImport(err)
		}
	}
	var aliased []string
	for specifier := range walked.Imports {
		if strings.HasPrefix(specifier, "~/") {
			aliased = append(aliased, specifier)
		}
	}
	if len(aliased) > 0 {
		slices.Sort(aliased)
		return Result{}, fmt.Errorf(`the app imports "%s", an alias: udone has none; import what is in src as "#/...", with "imports": { "#/*": "./src/*" } in package.json`, strings.Join(aliased, `", "`))
	}
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return Result{}, err
	}
	// The local packages' modules count too, those the app reaches.
	for name := range walked.Files {
		if file, ok := localpkg.File(locals, name); ok {
			content, err := os.ReadFile(file)
			if err != nil {
				return Result{}, err
			}
			text += "\n" + string(content)
		}
	}
	used := map[string]bool{}
	for specifier := range walked.Imports {
		if importmap.Provided(m.Udone.Plugins, specifier) {
			continue
		}
		if name, ok := m.DeclaredPackage(specifier); ok {
			used[name] = true
			continue
		}
		if name := importmap.PackageName(specifier); npmName.MatchString(name) {
			used[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(used)) {
		if npm.IsViteTool(name) {
			return Result{}, fmt.Errorf("the app imports %q, a Vite package udone does not run: udone runs no build plugins or tools but its own; take the import out (https://docs.udone.dev/scope)", name)
		}
	}

	unchanged.LeftOut = slices.DeleteFunc(unused(text, m, tools), func(name string) bool { return used[name] })
	if err := m.Without(unchanged.LeftOut).CheckAliases(); err != nil {
		return Result{}, err
	}

	deps := maps.Clone(m.Dependencies)
	if deps == nil {
		deps = map[string]string{}
	}
	result := unchanged
	for _, name := range slices.Sorted(maps.Keys(m.Dependencies)) {
		// Type-only imports vanish when compiled, so a mention also counts.
		if !used[name] && !mentions(text, name) && !localpkg.Local(m.Dependencies[name]) {
			delete(deps, name)
			result.Removed = append(result.Removed, name)
		}
	}
	var added []string
	for _, name := range slices.Sorted(maps.Keys(used)) {
		if !m.Declares(name) {
			added = append(added, name)
		}
	}
	if len(added) == 0 && len(result.Removed) == 0 && len(turnedOn) == 0 && !addTailwind {
		return unchanged, nil
	}

	var devDeps map[string]string // nil to leave them as they are
	if len(added) > 0 || addTailwind {
		// The resolver prefers a version the lock already holds, so "*" keeps it.
		updated := m
		updated.Dependencies = maps.Clone(deps)
		for _, name := range added {
			if updated.Dependencies[name], err = wanted(locals, name); err != nil {
				return Result{}, err
			}
		}
		if addTailwind {
			updated.DevDependencies = maps.Clone(m.DevDependencies)
			if updated.DevDependencies == nil {
				updated.DevDependencies = map[string]string{}
			}
			updated.DevDependencies[tailwindPackage] = "^4" // the plugin compiles Tailwind 4
		}
		sheetsOnly, err := SheetsOnly(appDir, updated)
		if err != nil {
			return Result{}, err
		}
		packages, resolved, err := r.Resolve(ctx, updated.Without(unchanged.LeftOut).ForSheets(sheetsOnly).Reqs(), lock, false)
		if err != nil {
			return Result{}, explainUnknown(err, appDir, locals, walked)
		}
		result.Lock = resolved
		versions := versionsByName(packages)
		jsr := updated.JSR()
		for _, name := range added {
			published, declared := name, "^"
			if inRegistry, ok := jsr[name]; ok {
				published, declared = inRegistry, "jsr:^"
			}
			version, ok := versions[published]
			if !ok {
				return Result{}, fmt.Errorf("%s: no version resolved", name)
			}
			deps[name] = declared + version
			result.Added = append(result.Added, name+"@"+declared+version)
		}
		if addTailwind {
			version, ok := versions[tailwindPackage]
			if !ok {
				return Result{}, fmt.Errorf("%s: no version resolved", tailwindPackage)
			}
			updated.DevDependencies[tailwindPackage] = "^" + version
			devDeps = updated.DevDependencies
			result.Added = append(result.Added, tailwindPackage+"@^"+version)
		}
	}

	result.Manifest, err = withFields(content, deps, devDeps, turnedOn)
	if err != nil {
		return Result{}, err
	}
	result.TurnedOn = turnedOn
	return result, nil
}

// Unused lists which of tools, devDependencies of m that js.lock lacks, tidy
// left out of it as nothing in src uses them. Any other was declared since.
func Unused(appDir string, m npm.Manifest, tools []string) ([]string, error) {
	if len(tools) == 0 {
		return nil, nil
	}
	_, text, err := sources(appDir)
	return unused(text, m, tools), err
}

// SheetsOnly lists, sorted, the packages m declares that only style sheets
// under src @import: no module there mentions them, no plugin of m uses them,
// and no local package depends on them. The page loads their sheets and none
// of their modules, so they are resolved without their dependencies (see
// npm.Manifest.ForSheets), as shadcn is, whose package is also a command-line
// tool, for "shadcn/tailwind.css".
func SheetsOnly(appDir string, m npm.Manifest) ([]string, error) {
	srcDir := filepath.Join(appDir, "src")
	if _, err := os.Stat(srcDir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	app := os.DirFS(appDir)
	var modules strings.Builder
	imported := map[string]bool{}
	err := fs.WalkDir(app, "src", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		ext := path.Ext(name)
		if ext != ".css" && !slices.Contains(moduleExts, ext) {
			return nil
		}
		content, err := fs.ReadFile(app, name)
		if err != nil {
			return err
		}
		if ext != ".css" {
			modules.Write(content)
			modules.WriteByte('\n')
			return nil
		}
		for _, at := range tailwind.ImportURLs(content) {
			if url := string(content[at[0]:at[1]]); importmap.PackageImport(app, name, url) {
				imported[importmap.PackageName(url)] = true
			}
		}
		return nil
	})
	if err != nil || len(imported) == 0 {
		return nil, err
	}
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return nil, err
	}
	text := modules.String()
	var names []string
	for _, name := range slices.Sorted(maps.Keys(imported)) {
		if !m.Declares(name) || mentions(text, name) || implied(m.Udone.Plugins, name) ||
			slices.ContainsFunc(locals, func(p localpkg.Package) bool { _, ok := p.Ranges[name]; return ok }) {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

// moduleExts are the extensions of the modules that sources reads.
var moduleExts = []string{".ts", ".tsx", ".js", ".jsx", ".mjs"}

// unused lists which of tools neither text, all of src, nor m's plugins use.
// An npm alias is used only if text imports it: one kept would be an error
// (see npm.Manifest.CheckAliases), as npm may have someone else's package
// under its name.
func unused(text string, m npm.Manifest, tools []string) []string {
	if text == "" {
		return nil // a package, whose modules are not in src
	}
	var names []string
	for _, name := range tools {
		use := mentions
		if m.NPMAlias(name) {
			use = imports
		}
		if !use(text, name) && !implied(m.Udone.Plugins, name) {
			names = append(names, name)
		}
	}
	return names
}

// implied reports whether the package name is used though no module of the app
// says so: by a plugin of plugins, or as types, which TypeScript finds.
func implied(plugins []string, name string) bool {
	return strings.HasPrefix(name, "@types/") ||
		name == tailwindPackage && slices.Contains(plugins, tailwind.Plugin) ||
		name == "preact" && slices.Contains(plugins, importmap.PreactCompatPlugin)
}

// wanted is the range to resolve name in: the first that a local package
// gives it, or else any. The resolver prefers a version the lock already
// holds. A local package's "jsr:" range makes name a JSR package of the app
// too, since the app's package.json is what resolves it. A range of a
// workspace, such as "workspace:^", means the version the workspace has,
// which here is the app's: any.
func wanted(locals []localpkg.Package, name string) (string, error) {
	for _, p := range locals {
		version, ok := p.Ranges[name]
		if !ok {
			continue
		}
		if slices.ContainsFunc(workspaceProtocols, func(protocol string) bool { return strings.HasPrefix(version, protocol) }) {
			return "*", nil
		}
		by := filepath.ToSlash(filepath.Join(p.Dir, "package.json"))
		if protocol, _, ok := strings.Cut(version, ":"); ok && protocol+":" != jsrProtocol {
			return "", fmt.Errorf(`%s: %q: %q: udone reads a range of npm or "jsr:" here; declare %s by its own name and a range`, by, name, version, name)
		}
		// As the app's package.json would declare it.
		declared, err := json.Marshal(map[string]map[string]string{"dependencies": {name: version}})
		if err != nil {
			return "", err
		}
		if _, err := npm.ParseManifest(declared); err != nil {
			return "", fmt.Errorf("%s: %s", by, strings.TrimPrefix(err.Error(), "package.json: "))
		}
		return version, nil
	}
	return "*", nil
}

// workspaceProtocols start the ranges of pnpm, Yarn and Bun workspaces that
// mean whatever version the workspace has.
var workspaceProtocols = []string{"workspace:", "catalog:", "link:"}

// jsrProtocol starts a JSR package's range, which the app's package.json
// takes as it is.
const jsrProtocol = "jsr:"

// OutsideRanges says of each package that a local package gives a range,
// and that the app resolved, as packages has them, to a version outside that
// range: the local package runs on the app's version, one version of each,
// which its author may not expect, as after tidy -u. jsr maps the names the
// app imports JSR packages by to their names in packages. A range udone
// cannot read is left out.
func OutsideRanges(locals []localpkg.Package, packages []npm.Package, jsr map[string]string) []string {
	versions := versionsByName(packages)
	var outside []string
	for _, p := range locals {
		for _, name := range slices.Sorted(maps.Keys(p.Ranges)) {
			declared := p.Ranges[name]
			published := name
			if r, ok := strings.CutPrefix(declared, jsrProtocol); ok {
				published, declared = jsr[name], r
			}
			resolved, ok := versions[published]
			if !ok {
				continue
			}
			if in, ok := npm.InRange(declared, resolved); ok && !in {
				outside = append(outside, fmt.Sprintf("%s gives %s %q, but the app has %s %s, which its modules get too",
					filepath.ToSlash(filepath.Join(p.Dir, "package.json")), name, p.Ranges[name], name, resolved))
			}
		}
	}
	return outside
}

// Fetch allows one version per name, so there is nothing to choose between.
func versionsByName(packages []npm.Package) map[string]string {
	versions := map[string]string{}
	for _, p := range packages {
		versions[p.Name] = p.Version
	}
	return versions
}

// sources lists every module and style sheet below src but the tests and
// declaration files, with the text of all of them, theirs too. Unlike dev, tidy looks at all of
// them, not only what main.tsx reaches.
func sources(appDir string) (files []string, text string, err error) {
	srcDir := filepath.Join(appDir, "src")
	if _, err := os.Stat(srcDir); errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	var all strings.Builder
	err = filepath.WalkDir(srcDir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if ext := filepath.Ext(name); ext != ".css" && !slices.Contains(moduleExts, ext) {
			return nil
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(appDir, name)
		if err != nil {
			return err
		}
		// A declaration file is no module, but what it names is used.
		if !compat.IsTest(filepath.ToSlash(rel)) && !strings.HasSuffix(name, ".d.ts") {
			files = append(files, name)
		}
		all.Write(content)
		all.WriteByte('\n')
		return nil
	})
	return files, all.String(), err
}

// mentions reports whether name appears quoted, alone or before a subpath.
func mentions(text, name string) bool {
	for _, quote := range []string{`"`, `'`} {
		if strings.Contains(text, quote+name+quote) || strings.Contains(text, quote+name+"/") {
			return true
		}
	}
	return false
}

// imports reports whether text imports name, alone or with a subpath: as
// import, export or import() from it, or require() it. A string that only
// equals the name, as lang="typescript", does not.
func imports(text, name string) bool {
	if !strings.Contains(text, name) {
		return false
	}
	return regexp.MustCompile(`\b(?:from|import|require)\s*\(?\s*["']` + regexp.QuoteMeta(name) + `(?:/[^"'\n]*)?["']`).MatchString(text)
}

// withFields sets "dependencies" in package.json, and, unless nil,
// "devDependencies", each written sorted, as npm writes it, and adds plugins
// after those of "udone.plugins". It keeps the other fields, their order and
// the line endings.
func withFields(content []byte, deps, devDeps map[string]string, plugins []string) ([]byte, error) {
	keys, fields, err := objectFields(content)
	if err != nil {
		return nil, fmt.Errorf("package.json: %w", err)
	}
	set := func(key string, value map[string]string) error {
		if _, ok := fields[key]; !ok {
			keys = append(keys, key)
		}
		fields[key], err = encodeJSON(value)
		return err
	}
	if err := set("dependencies", deps); err != nil {
		return nil, err
	}
	if devDeps != nil {
		if err := set("devDependencies", devDeps); err != nil {
			return nil, err
		}
	}
	if len(plugins) > 0 {
		udone := json.RawMessage("{}")
		if raw, ok := fields["udone"]; ok {
			udone = raw
		} else {
			keys = append(keys, "udone")
		}
		if fields["udone"], err = withPlugins(udone, plugins); err != nil {
			return nil, err
		}
	}
	compact, err := encodeObject(keys, fields)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	if bytes.Contains(content, []byte("\r\n")) {
		return bytes.ReplaceAll(out.Bytes(), []byte("\n"), []byte("\r\n")), nil
	}
	return out.Bytes(), nil
}

// withPlugins is the "udone" object udone, with added after the plugins it
// names.
func withPlugins(udone json.RawMessage, added []string) (json.RawMessage, error) {
	keys, fields, err := objectFields(udone)
	if err != nil {
		return nil, fmt.Errorf("package.json: udone: %w", err)
	}
	var plugins []string
	if raw, ok := fields["plugins"]; ok {
		if err := json.Unmarshal(raw, &plugins); err != nil {
			return nil, fmt.Errorf("package.json: udone.plugins: %w", err)
		}
	} else {
		keys = append([]string{"plugins"}, keys...)
	}
	if fields["plugins"], err = encodeJSON(append(plugins, added...)); err != nil {
		return nil, err
	}
	return encodeObject(keys, fields)
}

// objectFields reads a JSON object's fields, and their keys in order.
func objectFields(content []byte) ([]string, map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	if _, err := decoder.Token(); err != nil { // the opening brace
		return nil, nil, err
	}
	var keys []string
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, nil, fmt.Errorf("unexpected %v", token)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, nil, err
		}
		keys = append(keys, key)
		fields[key] = value
	}
	return keys, fields, nil
}

// encodeObject is the object of fields, compact, in the order of keys.
func encodeObject(keys []string, fields map[string]json.RawMessage) (json.RawMessage, error) {
	var compact bytes.Buffer
	compact.WriteByte('{')
	for i, key := range keys {
		name, err := encodeJSON(key)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			compact.WriteByte(',')
		}
		compact.Write(name)
		compact.WriteByte(':')
		compact.Write(fields[key])
	}
	compact.WriteByte('}')
	return compact.Bytes(), nil
}

// encodeJSON keeps "<" and ">" in version ranges readable.
func encodeJSON(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
