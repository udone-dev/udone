package npm

import (
	"encoding/json"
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

		// Experiments are the names of the experiments the app turns on:
		// package experiment warns of them, and Prerenders reads its own.
		Experiments []string `json:"experiments"`
		// Prerender is nil if package.json does not say: see Prerenders.
		Prerender *prerender `json:"prerender"`
	} `json:"udone"`
}

// prerender is udone.prerender: true, false, or a list of pages, as URL
// paths, which turns it on even when empty, as one that a tool writes may be.
type prerender struct {
	on    bool
	pages []string
}

// UnmarshalJSON reads one of the two forms.
func (p *prerender) UnmarshalJSON(content []byte) error {
	var value any
	if err := json.Unmarshal(content, &value); err != nil {
		return err
	}
	switch v := value.(type) {
	case bool:
		*p = prerender{on: v}
		return nil
	case []any:
		*p = prerender{on: true}
		for _, page := range v {
			s, ok := page.(string)
			if !ok {
				return badPrerender("lists", page)
			}
			p.pages = append(p.pages, s)
		}
		return nil
	}
	return badPrerender("is", value)
}

// badPrerender is the error for value, on one line however package.json
// writes it: what udone.prerender is, or lists.
func badPrerender(verb string, value any) error {
	written, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return fmt.Errorf(`udone.prerender %s %s: write true, for the pages the app's links reach, or a list of pages to add to those, such as ["/404"]`, verb, written)
}

// Prerenders is how build writes each page's first render into its HTML: by
// default, or required, by an app that says so in udone.prerender or names the
// experiment this was before 0.8.0. pages are those to render though no link
// reaches them, such as "/404".
func (m Manifest) Prerenders() (mode PrerenderMode, pages []string) {
	p := m.Udone.Prerender
	switch {
	case p == nil && !slices.Contains(m.Udone.Experiments, "prerender"):
		return PrerenderDefault, nil
	case p == nil:
		return PrerenderRequired, nil
	case !p.on:
		return PrerenderOff, nil
	}
	return PrerenderRequired, p.pages
}

// PrerenderMode is whether build prerenders an app, and what comes of a page
// that does not render.
type PrerenderMode int

const (
	PrerenderDefault  PrerenderMode = iota // it is left as it was built, with a warning
	PrerenderOff                           // none is rendered
	PrerenderRequired                      // it fails the build
)

// ParseManifest reads package.json content.
func ParseManifest(content []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return m, fmt.Errorf("package.json: %w", err)
	}
	slices.Sort(m.Udone.Plugins)
	for _, deps := range []map[string]string{m.Dependencies, m.DevDependencies} {
		for _, name := range slices.Sorted(maps.Keys(deps)) {
			if err := checkDeclaration(name, deps[name]); err != nil {
				return m, fmt.Errorf("package.json: %w", err)
			}
		}
	}
	return m, nil
}

// checkDeclaration reports a declaration that udone does not read: a JSR
// package under another name than its own, and an npm alias of anything but
// a JSR package under its own name.
func checkDeclaration(name, declared string) error {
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
	return fmt.Errorf(`%q: %q: udone reads no npm aliases but those of JSR packages; declare %s by its own name, as "%s": "%s"`, name, declared, published, published, version)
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
// "npm:@jsr/qumo__moq@^0.31.0", and whether declared is one. ParseManifest
// has checked that the name it is declared under is the package's own.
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
// however it is declared.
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
	for name, version := range merged {
		if jsr, ok := jsrRange(version); ok {
			name, version = jsrName(name), jsr
		}
		reqs = append(reqs, name+"@"+version)
	}
	slices.Sort(reqs)
	return reqs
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
