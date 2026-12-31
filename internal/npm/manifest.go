package npm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/localpkg"
)

// jsrPrefix starts a declaration of a JSR package, as "jsr:^0.31.0", the form
// pnpm and Deno write in package.json.
const jsrPrefix = "jsr:"

// npmPrefix starts npm's alias, as "npm:@jsr/qumo__moq@^0.31.0", the form
// npx jsr add writes for a JSR package. udone reads that one and no other.
const npmPrefix = "npm:"

// Manifest is the part of package.json that udone reads.
type Manifest struct {
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	Udone           struct {
		Plugins []string                   `json:"plugins"` // sorted by ParseManifest
		Proxy   map[string]json.RawMessage `json:"proxy"`   // path prefix to origin, for dev, which reads it

		// Read only to say that udone no longer reads them: see Gone.
		CompilerOptions json.RawMessage `json:"compilerOptions"`
		Tsconfig        json.RawMessage `json:"tsconfig"`

		// Experiments are the names of the experiments the app turns on,
		// which package experiment warns of.
		Experiments []string `json:"experiments"`
		// Prerender is read only to say that it is no longer needed: build
		// prerenders every app, whatever it says.
		Prerender json.RawMessage `json:"prerender"`
	} `json:"udone"`

	// sheetsOnly are the packages, as ForSheets names them, that Reqs asks
	// for without their dependencies.
	sheetsOnly []string
}

// ParseManifest reads package.json content. It accepts any npm alias in
// devDependencies, which may be of a tool that udone does not read: see
// CheckAliases.
func ParseManifest(content []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			line := bytes.Count(content[:syntax.Offset], []byte("\n")) + 1
			return m, fmt.Errorf("package.json:%d: %w", line, err)
		}
		return m, fmt.Errorf("package.json: %w", err)
	}
	slices.Sort(m.Udone.Plugins)
	for i, deps := range []map[string]string{m.Dependencies, m.DevDependencies} {
		for _, name := range slices.Sorted(maps.Keys(deps)) {
			if i == 1 && strings.HasPrefix(deps[name], npmPrefix) {
				continue
			}
			if err := m.checkDeclaration(name, deps[name]); err != nil {
				return m, fmt.Errorf("package.json: %w", err)
			}
		}
	}
	return m, nil
}

// NPMAlias reports whether m declares name in devDependencies as an npm
// alias of another package than JSR's under its own name, as
// "typescript": "npm:@typescript/typescript6@^6".
func (m Manifest) NPMAlias(name string) bool {
	declared := m.DevDependencies[name]
	_, isJSR := jsrRange(declared)
	return strings.HasPrefix(declared, npmPrefix) && !isJSR
}

// CheckAliases reports an npm alias in devDependencies that udone does not
// read. Call it on a manifest without the tools that nothing in src uses: one
// that is used would otherwise be resolved as the package npm has under the
// alias's name, which may be someone else's.
func (m Manifest) CheckAliases() error {
	for _, name := range slices.Sorted(maps.Keys(m.DevDependencies)) {
		declared := m.DevDependencies[name]
		if _, ok := m.Dependencies[name]; ok || IsViteTool(name) || !strings.HasPrefix(declared, npmPrefix) {
			continue
		}
		if err := m.checkDeclaration(name, declared); err != nil {
			return fmt.Errorf("package.json: %w", err)
		}
	}
	return nil
}

// checkDeclaration reports a declaration that udone does not read: a JSR
// package under another name than its own, and an npm alias of anything but
// a JSR package under its own name.
func (m Manifest) checkDeclaration(name, declared string) error {
	if version, ok := strings.CutPrefix(declared, jsrPrefix); ok {
		if !jsrNamed(name) {
			return fmt.Errorf("%q is declared as a JSR package, whose names are @scope/name", name)
		}
		if strings.Contains(version, "@") {
			return fmt.Errorf(`%q: %q: declare a JSR package by its own name, as "%s": "jsr:^1.0.0"`, name, declared, name)
		}
		return nil
	}
	aliased, ok := strings.CutPrefix(declared, npmPrefix)
	if !ok {
		return nil
	}
	published, version := splitAlias(aliased)
	own, isJSR := jsrOwnName(published)
	if isJSR && name == own && version != "" {
		return nil
	}
	if isJSR && name == own {
		return fmt.Errorf(`%q: %q: give the range, as "%s": "npm:%s@<range>"`, name, declared, own, published)
	}
	if version == "" {
		version = "<range>" // none was given, so none is suggested
	}
	if isJSR {
		return fmt.Errorf(`%q: %q: declare a JSR package by its own name, as "%s": "jsr:%s" or "%s": "npm:%s@%s"`, name, declared, own, version, own, published, version)
	}
	advice := fmt.Sprintf(`declare %s by its own name, as "%s": "%s", and import it by that name`, published, published, version)
	own, ok = m.Dependencies[published]
	if !ok {
		own, ok = m.DevDependencies[published]
	}
	switch {
	case strings.HasPrefix(name, "@types/"): // which nothing imports
		advice = fmt.Sprintf(`declare a version of its own, as "%s": "*"`, name)
	case ok && !strings.HasPrefix(own, npmPrefix):
		advice = fmt.Sprintf(`package.json has %s too: import that, and remove %s`, published, name)
	}
	return fmt.Errorf(`%q: %q: udone reads no npm aliases but those of JSR packages; %s`, name, declared, advice)
}

// splitAlias splits what follows "npm:" into the package's name and range,
// as "@jsr/qumo__moq@^0.31.0" into "@jsr/qumo__moq" and "^0.31.0". With no
// range, version is empty.
func splitAlias(aliased string) (name, version string) {
	at := strings.LastIndex(aliased, "@")
	if at <= 0 {
		return aliased, ""
	}
	return aliased[:at], aliased[at+1:]
}

// jsrOwnName is the JSR name of a package npm.jsr.io publishes, such as
// @qumo/moq for @jsr/qumo__moq, and whether published is one.
func jsrOwnName(published string) (string, bool) {
	rest, ok := strings.CutPrefix(published, jsrScope)
	scope, name, found := strings.Cut(rest, "__")
	if !ok || !found || scope == "" || name == "" {
		return "", false
	}
	return "@" + scope + "/" + name, true
}

// jsrRange is the range of a JSR package's declaration, as "jsr:^0.31.0" or
// "npm:@jsr/qumo__moq@^0.31.0", and whether declared is one. ParseManifest,
// or for devDependencies CheckAliases, checks that the name it is declared
// under is the package's own.
func jsrRange(declared string) (string, bool) {
	if version, ok := strings.CutPrefix(declared, jsrPrefix); ok {
		return version, true
	}
	aliased, ok := strings.CutPrefix(declared, npmPrefix)
	if !ok {
		return "", false
	}
	published, version := splitAlias(aliased)
	if _, isJSR := jsrOwnName(published); !isJSR {
		return "", false
	}
	return version, true
}

// jsrNamed reports whether name is a JSR package's, @scope/name.
func jsrNamed(name string) bool {
	scope, rest, ok := strings.Cut(strings.TrimPrefix(name, "@"), "/")
	return strings.HasPrefix(name, "@") && ok && scope != "" && rest != "" && !strings.Contains(rest, "/")
}

// jsrName is the name npm.jsr.io publishes the JSR package name, such as
// @qumo/moq, under: @jsr/qumo__moq. ParseManifest has checked name.
func jsrName(name string) string {
	scope, rest, _ := strings.Cut(strings.TrimPrefix(name, "@"), "/")
	return jsrScope + scope + "__" + rest
}

// JSR maps the name the app imports each JSR package by, as package.json
// declares it, as "jsr:" or as npm's alias, to the name npm.jsr.io publishes
// it under.
func (m Manifest) JSR() map[string]string {
	found := map[string]string{}
	for _, deps := range []map[string]string{m.DevDependencies, m.Dependencies} {
		for name, version := range deps {
			if _, ok := jsrRange(version); !ok {
				delete(found, name) // dependencies wins, as in Reqs
				continue
			}
			found[name] = jsrName(name)
		}
	}
	if len(found) == 0 {
		return nil
	}
	return found
}

// Reqs lists every dependency of a registry as "name@range", sorted, but for
// Vite's (see ViteTools) and a local package, which a file: range names, and
// which no registry has. A JSR package is named as npm.jsr.io publishes it,
// however it is declared. One of ForSheets is asked for as
// "sheets:name@range": its own files, without its dependencies.
func (m Manifest) Reqs() []string {
	merged := map[string]string{}
	for name, version := range m.DevDependencies {
		merged[name] = version
	}
	for name, version := range m.Dependencies {
		merged[name] = version
	}
	for _, name := range m.ViteTools() {
		delete(merged, name)
	}
	for name, version := range merged {
		if localpkg.Local(version) {
			delete(merged, name)
		}
	}
	if len(merged) == 0 {
		return nil
	}
	reqs := make([]string, 0, len(merged))
	for declared, version := range merged {
		name := declared
		if jsr, ok := jsrRange(version); ok {
			name, version = jsrName(name), jsr
		}
		req := name + "@" + version
		if slices.Contains(m.sheetsOnly, declared) && !strings.HasPrefix(version, "git:") {
			req = sheetsPrefix + req
		}
		reqs = append(reqs, req)
	}
	slices.Sort(reqs)
	return reqs
}

// sheetsPrefix starts a requirement of Reqs for a package that only style
// sheets @import: the page loads its sheets, and none of its modules, so its
// dependencies are not resolved.
const sheetsPrefix = "sheets:"

// ForSheets returns m with the packages names, as package.json declares them,
// asked for by Reqs without their dependencies, as only style sheets @import
// them. A package that another one depends on still gets them.
func (m Manifest) ForSheets(names []string) Manifest {
	m.sheetsOnly = names
	return m
}

// CheckJSRNames returns an error when a name the app imports a JSR package
// by, as jsr maps them, is also the name of a package in the tree. The import
// map has one entry for a name, which every module of the page shares, so the
// importers of the npm package would get the JSR one.
func CheckJSRNames(jsr map[string]string, packages []Package) error {
	for _, p := range packages {
		if published, ok := jsr[p.Name]; ok {
			return fmt.Errorf(`%s: one name, two packages: package.json declares the JSR package %s by it, and a package depends on the npm package %s; `+
				`the page can import only one of them by that name, so declare the npm package instead, or drop what depends on it`, p.Name, published, p.ID)
		}
	}
	return nil
}

// NotLocked lists, sorted, the devDependencies of a registry that lock, which
// may be nil, has under no range, but for Vite's, which it never has. tidy
// leaves them out if nothing in src uses them, as a linter. An npm alias is
// among them whatever lock has under its name, which is another package.
func (m Manifest) NotLocked(lock []byte) ([]string, error) {
	var file lockFile
	if lock != nil {
		if err := json.Unmarshal(lock, &file); err != nil {
			return nil, fmt.Errorf("js.lock: %w", err)
		}
	}
	locked := map[string]bool{}
	for key := range file.Specifiers {
		if name, _, ok := splitNameAt(strings.TrimPrefix(key, "npm:")); ok {
			locked[name] = true
		}
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(m.DevDependencies)) {
		declared := m.DevDependencies[name]
		if _, ok := m.Dependencies[name]; ok || IsViteTool(name) || localpkg.Local(declared) || strings.HasPrefix(declared, "git:") {
			continue
		}
		published := name
		_, isJSR := jsrRange(declared)
		if isJSR {
			published = jsrName(name)
		}
		if !locked[published] || m.NPMAlias(name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// Without returns m without the devDependencies names.
func (m Manifest) Without(names []string) Manifest {
	m.DevDependencies = maps.Clone(m.DevDependencies)
	for _, name := range names {
		delete(m.DevDependencies, name)
	}
	return m
}

// ViteTools lists, sorted, the dependencies that are Vite's own, such as
// vite, @vitejs/plugin-react, vite-plugin-solid and @tailwindcss/vite. They
// run in Node to build the app, which udone does instead, so udone does not
// fetch them: an app moved from Vite may still declare them.
func (m Manifest) ViteTools() []string {
	var tools []string
	for _, deps := range []map[string]string{m.Dependencies, m.DevDependencies} {
		for name := range deps {
			if IsViteTool(name) && !slices.Contains(tools, name) {
				tools = append(tools, name)
			}
		}
	}
	slices.Sort(tools)
	return tools
}

// Gone lists the fields of "udone" that 0.4.0 read and udone no longer does,
// as package.json writes them: compilerOptions, whose aliases are gone but
// for @/, which is src/, and tsconfig, as udone writes no tsconfig.json.
func (m Manifest) Gone() []string {
	var gone []string
	if m.Udone.CompilerOptions != nil {
		gone = append(gone, "udone.compilerOptions")
	}
	if m.Udone.Tsconfig != nil {
		gone = append(gone, "udone.tsconfig")
	}
	return gone
}

// IsViteTool reports whether the package named name is Vite's own: vite,
// one under @vitejs, or one whose name starts with vite- or ends in -vite.
func IsViteTool(name string) bool {
	scope, base, scoped := strings.Cut(name, "/")
	if !scoped {
		base = scope
	} else if scope == "@vitejs" {
		return true
	}
	return base == "vite" || strings.HasPrefix(base, "vite-") || strings.HasSuffix(base, "-vite")
}

// solidMajor is the one major version an npm range allows, as in ^1.9.12,
// ~1.9, 1.x, 1.9.12 or =v1. A range that starts with > or < may reach
// another major, so it does not match.
var solidMajor = regexp.MustCompile(`^\s*(?:[\^~]|=)?\s*v?(\d+)(?:[.\s]|$)`)

// SolidBeforeTwo is the range declared for solid-js when it asks for a
// version before 2.0, or empty. udone compiles Solid with the official Solid
// 2.0 compiler, whose output needs Solid 2's runtime (ADR 0001), so an app on
// Solid 1 must move first. A range udone cannot read as one major is left
// alone: resolving then settles it.
func (m Manifest) SolidBeforeTwo() string {
	for _, deps := range []map[string]string{m.Dependencies, m.DevDependencies} {
		r, ok := deps["solid-js"]
		if !ok || strings.Contains(r, "||") {
			continue
		}
		found := solidMajor.FindStringSubmatch(r)
		if found != nil && (found[1] == "0" || found[1] == "1") {
			return r
		}
	}
	return ""
}

// Declares reports whether name is a dependency of either kind.
func (m Manifest) Declares(name string) bool {
	_, dependency := m.Dependencies[name]
	_, dev := m.DevDependencies[name]
	return dependency || dev
}

// DeclaredPackage returns the declared dependency name that specifier imports
// (exact match or "<name>/..." subpath), choosing the longest match when
// nested.
func (m Manifest) DeclaredPackage(specifier string) (string, bool) {
	best := ""
	for _, deps := range []map[string]string{m.Dependencies, m.DevDependencies} {
		for name := range deps {
			if (specifier == name || strings.HasPrefix(specifier, name+"/")) && len(name) > len(best) {
				best = name
			}
		}
	}
	return best, best != ""
}
