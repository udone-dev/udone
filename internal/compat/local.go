package compat

import (
	"errors"
	"path"
	"path/filepath"

	"github.com/foalk-inc/udone/internal/localpkg"
)

// Name is the name udone gives file, a path on disk, if it is of the app at
// appDir or of one of its local packages: relative to the app, with
// slashes, or below localpkg.Prefix. It is the file's path in dev's URLs.
func Name(appDir string, packages []localpkg.Package, file string) (string, bool) {
	if name, ok := localpkg.Name(packages, file); ok {
		return name, true
	}
	rel, err := filepath.Rel(appDir, file)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// File is the path on disk of the file that name, as Name gives it, names.
func File(appDir string, packages []localpkg.Package, name string) string {
	if file, ok := localpkg.File(packages, name); ok {
		return file
	}
	return filepath.Join(appDir, filepath.FromSlash(name))
}

// ErrLocalAsset is why a local package may not give the page a file of its
// own: build writes nothing of a local package into the output.
var ErrLocalAsset = errors.New("an asset inside a local package, which udone does not support yet (#251): keep the file in the app, below src")

// LocalImport is why a module may not import name, a file of a local
// package as Name names it, or nil if it may: a module of the package. with
// is whether the import has attributes, as with { type: "json" }. A local
// package's style sheet reaches the page only through an app sheet's
// @import of it by the package's name.
func LocalImport(name string, with bool) error {
	switch {
	case IsCSSModule(name):
		return errors.New("a CSS module inside a local package, which udone does not support yet (#251): keep it in the app, below src")
	case path.Ext(name) == ".css":
		return errors.New(`a local package's style sheet, which only a style sheet of the app may load: @import it there by the package's name, as @import "<package>/<file>.css"`)
	case with || IsAsset(name):
		return ErrLocalAsset
	}
	return nil
}
