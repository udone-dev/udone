package importmap

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/tailwind"
	"github.com/foalk-inc/udone/internal/viteenv"
	"github.com/foalk-inc/udone/internal/viteglob"
)

// builtInPlugin is a plugin udone has, with what it lets an app do.
type builtInPlugin struct{ name, does string }

// builtIn are the plugins udone has.
var builtIn = []builtInPlugin{
	{CommonJSPlugin, "run CommonJS packages, React among them"},
	{HonoPlugin, "compile JSX for Hono's hono/jsx/dom (a runtime)"},
	{PreactPlugin, "compile JSX for Preact (a runtime)"},
	{PreactCompatPlugin, "load preact/compat where an import names React"},
	{ReactPlugin, "compile JSX for React (a runtime)"},
	{ReactRefreshPlugin, "keep React components' state across edits in dev"},
	{SolidPlugin, "compile JSX with Solid's compiler (a runtime)"},
	{tailwind.Plugin, "compile Tailwind CSS 4"},
}

// builtInSince061 are the plugins of 0.6.0 whose work udone does for every
// app from 0.6.1, with what that is. Unlike those of 0.4.0, naming one only
// warns, so that an app of 0.6.0 keeps working on a patch release.
var builtInSince061 = map[string]string{
	viteenv.Plugin:  "a module reads import.meta.env as Vite defines it",
	viteglob.Plugin: "a module calls import.meta.glob as Vite defines it",
}

// PluginWarnings are the warnings for the plugins of plugins that udone has
// since come to do for every app.
func PluginWarnings(plugins []string) []string {
	var warnings []string
	for _, name := range plugins {
		if does, ok := builtInSince061[name]; ok {
			warnings = append(warnings, fmt.Sprintf("udone.plugins: udone does what the %s plugin did with no plugin since 0.6.1 (%s); take %q out of it", name, does, name))
		}
	}
	return warnings
}

// builtInSince050 are the plugins of 0.4.0 whose work udone does with no
// plugin from 0.5.0, with what that is.
var builtInSince050 = map[string]string{
	"css-import": "a module imports a style sheet",
	"ts-resolve": "an import leaves out the extension, or names a folder for its index file",
}

// unknownPlugin is the error for a plugin udone does not have.
func unknownPlugin(name string) error {
	if does, ok := builtInSince050[name]; ok {
		return fmt.Errorf("package.json: udone does what the %s plugin did with no plugin since 0.5.0 (%s); take %q out of udone.plugins", name, does, name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "package.json: unknown plugin %q in udone.plugins: udone runs only its own plugins, which are:", name)
	for _, p := range builtIn {
		fmt.Fprintf(&b, "\n  %-14s %s", p.name, p.does)
	}
	return fmt.Errorf("%s", b.String())
}

// needPlugins is the error for an app that needs plugins it does not have
// on. needed gives, for each, what in the app needs it. The error says all
// of them at once, and the plugins field that turns them on.
func needPlugins(plugins []string, needed map[string]string) error {
	var b strings.Builder
	b.WriteString("the app needs plugins it does not have on:")
	for _, p := range builtIn {
		if why, ok := needed[p.name]; ok {
			fmt.Fprintf(&b, "\n  %-14s %s, to %s", p.name, why, p.does)
		}
	}
	all := append(slices.Collect(maps.Keys(needed)), plugins...)
	slices.Sort(all)
	all = slices.Compact(all) // package.json may name a plugin twice
	quoted := make([]string, len(all))
	for i, name := range all {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	fmt.Fprintf(&b, "\nTurn them on in package.json:\n  \"udone\": { \"plugins\": [%s] }", strings.Join(quoted, ", "))
	b.WriteString("\nWhat each one does: https://docs.udone.dev/plugins")
	return fmt.Errorf("%s", b.String())
}
