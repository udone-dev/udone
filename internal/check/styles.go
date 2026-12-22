package check

import (
	"io/fs"
	"os"

	"github.com/foalk-inc/udone/internal/baseline"
	"github.com/foalk-inc/udone/internal/site"
	"github.com/foalk-inc/udone/internal/tailwind"
)

// styleFeatures finds where the app uses a feature of CSS that d knows: in
// the <style> elements and style attributes of its pages, and in its style
// sheets under src. Like build, it leaves out names that start with a dot.
// A sheet Tailwind compiles (or a local partial it @imports) is read as
// Tailwind's: its @apply is not CSS's.
func styleFeatures(appDir string, d *baseline.Data) ([]baseline.Use, error) {
	app := os.DirFS(appDir)
	var uses []baseline.Use
	names, err := site.Names(app)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		page, err := fs.ReadFile(app, site.Page(name))
		if err != nil {
			return nil, err
		}
		uses = append(uses, d.HTMLUses(site.Page(name), page)...)
	}
	tracked, err := tailwind.TrackedSheets(app)
	if err != nil {
		return nil, err
	}
	err = tailwind.WalkSheets(app, func(name string) error {
		content, err := fs.ReadFile(app, name)
		if err != nil {
			return err
		}
		uses = append(uses, d.CSSUses(name, content, tracked[name])...)
		return nil
	})
	return uses, err
}
