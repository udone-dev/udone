package tidy

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
)

// insteadOfAlias is how to import what an alias leads to.
const insteadOfAlias = `import what is in src as "#/...", with "imports": { "#/*": "./src/*" } in package.json, and declare a package outside it in package.json by its directory, as "file:../dir"`

// explainUnknown says, if err is that npm has no package by a name the app
// imports, where the app imports it and what the name may be instead.
func explainUnknown(err error, appDir string, locals []localpkg.Package, walked *importmap.App) error {
	var unknown *npm.UnknownPackageError
	if !errors.As(err, &unknown) {
		return err
	}
	specifiers := slices.Sorted(maps.Keys(walked.Imports))
	first := "" // of the package's specifiers
	var alias compat.Alias
	aliased := false
	for _, s := range specifiers {
		if importmap.PackageName(s) != unknown.Name {
			continue
		}
		if first == "" {
			first = s
		}
		if alias, aliased = compat.FindAlias(appDir, s); aliased {
			break
		}
	}
	if first == "" {
		return err // a dependency of a package, or one only package.json names
	}
	if !aliased {
		err = fmt.Errorf("%s: %w", walked.ImportOf(appDir, locals, first), err)
		if configs, globErr := filepath.Glob(filepath.Join(appDir, "vite.config.*")); globErr == nil && len(configs) > 0 {
			err = fmt.Errorf("%w\nif it is an alias of %s, which udone does not read, %s", err, filepath.Base(configs[0]), insteadOfAlias)
		}
		return err
	}
	var imports []string
	for _, s := range specifiers {
		if alias.Matches(s) {
			imports = append(imports, walked.ImportOf(appDir, locals, s))
		}
	}
	return fmt.Errorf("%s\nnpm has no package %s: %s maps \"%s\" to \"%s\", which udone does not read; %s",
		strings.Join(imports, "\n"), unknown.Name, alias.File, alias.Key, alias.Target, insteadOf(alias))
}

// registryImport matches the walk's error for an import that names its
// registry, as Deno's do: the specifier.
var registryImport = regexp.MustCompile(`^imports "((?:npm|jsr):[^"]+)", which udone cannot resolve$`)

// npmSpecifier matches an import of npm's that names its registry: the
// package, its range and the subpath.
var npmSpecifier = regexp.MustCompile(`^npm:/?((?:@[^/@]+/)?[^/@]+)(?:@([^/]*))?(/.*)?$`)

// explainRegistryImport adds to err, if it is the walk's for an import of
// "npm:..." or "jsr:...", what to import instead, and to declare, so that
// tidy does the rest.
func explainRegistryImport(err error) error {
	var failed *importmap.FileError
	if !errors.As(err, &failed) {
		return err
	}
	m := registryImport.FindStringSubmatch(failed.Text)
	if m == nil {
		return err
	}
	specifier := m[1]
	if jsrTarget.MatchString(specifier) {
		return fmt.Errorf("%w: %s, and run udone tidy", err, insteadOf(compat.Alias{Key: specifier, Target: specifier}))
	}
	n := npmSpecifier.FindStringSubmatch(specifier)
	if n == nil {
		return err
	}
	if n[2] == "" {
		return fmt.Errorf(`%w: import "%s", and run udone tidy, which declares it`, err, n[1]+n[3])
	}
	return fmt.Errorf(`%w: import "%s", and run udone tidy, which declares %s at a version it picks`, err, n[1]+n[3], n[1])
}

// jsrTarget matches what deno.json maps a name to if it is JSR's: the
// package, its range and the subpath.
var jsrTarget = regexp.MustCompile(`^jsr:/?(@[^/@]+/[^/@]+)(?:@([^/]*))?(/.*)?$`)

// insteadOf is what to do instead of importing through alias.
func insteadOf(alias compat.Alias) string {
	if m := jsrTarget.FindStringSubmatch(alias.Target); m != nil {
		name, inRange, module := m[1], m[2], strings.TrimSuffix(m[1]+m[3], "/")
		if inRange == "" {
			inRange = "*"
		}
		instead := fmt.Sprintf(`declare it in package.json as "%s": "jsr:%s"`, name, inRange)
		if module != strings.TrimSuffix(alias.Key, "/") {
			instead += fmt.Sprintf(` and import it as "%s"`, module)
		}
		return instead
	}
	switch {
	case strings.HasPrefix(alias.Target, "npm:"):
		return "declare the package in package.json and import it by its own name"
	case strings.Contains(alias.Target, "://"):
		return "import the package from npm or JSR instead, declared in package.json"
	}
	return insteadOfAlias
}
