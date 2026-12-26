// Package scaffold writes a new app from a template.
package scaffold

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The templates declare no dependencies: tidy adds what they import, at the
// newest versions, so they never go stale. Only packages of types, which no
// import names, are declared, as devDependencies.
//
//go:embed all:templates
var templates embed.FS

// Templates lists the names Write accepts, sorted.
func Templates() []string {
	entries, err := templates.ReadDir("templates")
	if err != nil {
		panic(err) // embedded at build time
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// descriptions say what each template is, for udone new's usage.
var descriptions = map[string]string{
	"react":   "React 19, with Fast Refresh (the default)",
	"preact":  "Preact",
	"solid":   "Solid 2",
	"lit":     "Lit web components",
	"vanilla": "TypeScript and no framework",
}

// Describe is what the template named name is.
func Describe(name string) string {
	return descriptions[name]
}

// Write writes the template named name into dir, which must be missing or
// empty, so that nothing of the user's is ever overwritten. Of a directory
// that holds an app already, the error says what to do instead. The app states
// version, such as 0.9, as the oldest udone it works with, or none if version
// is empty.
func Write(dir, name, version string) error {
	if !slices.Contains(Templates(), name) {
		return fmt.Errorf("unknown template %q; the templates are: %s", name, strings.Join(Templates(), ", "))
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(entries) > 0 {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "vite.config.") {
				return fmt.Errorf("%s is not empty\n  it has %s: to move a Vite app, see https://docs.udone.dev/from-vite", dir, e.Name())
			}
		}
		for _, e := range entries {
			if e.Name() == "package.json" {
				return fmt.Errorf("%s is not empty\n  it has package.json: to use udone there, run udone tidy %s", dir, dir)
			}
		}
		return fmt.Errorf("%s is not empty", dir)
	}
	root, err := fs.Sub(templates, "templates/"+name)
	if err != nil {
		return err
	}
	return fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		if name == "package.json" && version != "" {
			content = withVersion(content, version)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
}

// withVersion is manifest, a template's package.json, with version first in
// its "udone" field, which it adds to a template that has none.
func withVersion(manifest []byte, version string) []byte {
	const udone = `"udone": {`
	field := fmt.Sprintf("%s\n    \"version\": %q", udone, version)
	if before, after, ok := strings.Cut(string(manifest), udone); ok {
		return []byte(before + field + "," + after)
	}
	fields := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(string(manifest)), "}"))
	return []byte(fields + ",\n  " + field + "\n  }\n}\n")
}
