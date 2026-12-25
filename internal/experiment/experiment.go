// Package experiment says what to do about each name an app lists in
// "udone": {"experiments": ["name"]} of its package.json, which turned on an
// experiment by its name, as Go's GOEXPERIMENT does. udone has none now, and
// a name is only worth a warning.
package experiment

import "fmt"

// retired is every name that was an experiment and is none any more, with
// what the warning says of it.
func retired() map[string]string {
	return map[string]string{
		"packages":  "since udone 0.6.0, which does it for every app: remove it",
		"prerender": `since udone 0.8.0: remove it; build prerenders by default now, and "prerender" in "udone" has it fail if a page does not render: true, or a list of pages to add to those the app's links reach`,
	}
}

// Warnings is a warning for each of names, which the app's package.json
// lists.
func Warnings(names []string) []string {
	var warnings []string
	for _, name := range names {
		if what, ok := retired()[name]; ok {
			warnings = append(warnings, fmt.Sprintf("udone.experiments: %q is no experiment %s", name, what))
		} else {
			warnings = append(warnings, fmt.Sprintf("udone.experiments: %q is not an experiment of this udone, which has none", name))
		}
	}
	return warnings
}
