package tidy

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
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
const insteadOfAlias = `import what is in src as "@/...", and declare a package outside it in package.json by its directory, as "file:../dir"`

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
		err = fmt.Errorf("%s: %w", importOf(appDir, locals, walked, first), err)
		if configs, globErr := filepath.Glob(filepath.Join(appDir, "vite.config.*")); globErr == nil && len(configs) > 0 {
			err = fmt.Errorf("%w\nif it is an alias of %s, which udone does not read, %s", err, filepath.Base(configs[0]), insteadOfAlias)
		}
		return err
	}
	var imports []string
	for _, s := range specifiers {
		if alias.Matches(s) {
			imports = append(imports, importOf(appDir, locals, walked, s))
		}
	}
	return fmt.Errorf("%s\nnpm has no package %s: %s maps \"%s\" to \"%s\", which udone does not read; %s",
		strings.Join(imports, "\n"), unknown.Name, alias.File, alias.Key, alias.Target, insteadOf(alias))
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

// importOf names the import of specifier and the first line that looks like
// it, in the files walked.
func importOf(appDir string, locals []localpkg.Package, walked *importmap.App, specifier string) string {
	quoted := regexp.QuoteMeta(specifier)
	statement := regexp.MustCompile(`\b(?:from|import(?:\s*\(|\s+url\()?)\s*(?:"` + quoted + `"|'` + quoted + `')`)
	for _, name := range slices.Sorted(maps.Keys(walked.Files)) {
		content, err := os.ReadFile(compat.File(appDir, locals, name))
		if err != nil {
			continue // only the place is lost
		}
		if at := statement.FindIndex(content); at != nil {
			return fmt.Sprintf(`%s:%d imports "%s"`, name, bytes.Count(content[:at[1]], []byte("\n"))+1, specifier)
		}
	}
	return fmt.Sprintf(`the app imports "%s"`, specifier)
}
