package tidy

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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
	first := slices.IndexFunc(specifiers, func(s string) bool { return importmap.PackageName(s) == unknown.Name })
	if first < 0 {
		return err // a dependency of a package, or one only package.json names
	}
	alias, ok := compat.FindAlias(appDir, specifiers[first])
	if !ok {
		err = fmt.Errorf("%s: %w", importOf(appDir, locals, walked, specifiers[first]), err)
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
	instead := insteadOfAlias
	if !alias.Local() {
		instead = "declare the package in package.json and import it by its own name"
		if inRange, ok := strings.CutPrefix(alias.Target, "jsr:"+alias.Key+"@"); ok {
			instead = fmt.Sprintf(`declare it in package.json as "%s": "jsr:%s"`, alias.Key, inRange)
		}
	}
	return fmt.Errorf("%s\nnpm has no package %s: %s maps \"%s\" to \"%s\", which udone does not read; %s",
		strings.Join(imports, "\n"), unknown.Name, alias.File, alias.Key, alias.Target, instead)
}

// importOf names the import of specifier and the first line that has it, in
// the files walked.
func importOf(appDir string, locals []localpkg.Package, walked *importmap.App, specifier string) string {
	for _, name := range slices.Sorted(maps.Keys(walked.Files)) {
		content, err := os.ReadFile(compat.File(appDir, locals, name))
		if err != nil {
			continue // only the place is lost
		}
		for _, quote := range []string{`"`, `'`} {
			if at := bytes.Index(content, []byte(quote+specifier+quote)); at >= 0 {
				return fmt.Sprintf(`%s:%d imports "%s"`, name, bytes.Count(content[:at], []byte("\n"))+1, specifier)
			}
		}
	}
	return fmt.Sprintf(`the app imports "%s"`, specifier)
}
