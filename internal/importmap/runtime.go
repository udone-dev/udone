package importmap

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// The runtime plugins say which framework the app's JSX is written for, and
// so how it compiles. An app has one at most: with none, TSX only loses its
// types and JSX takes the classic transform. The framework is not read from
// package.json's dependencies, which tidy writes from the compiled app.
const (
	HonoPlugin   = "hono"
	PreactPlugin = "preact"
	ReactPlugin  = "react"
	SolidPlugin  = "solid"
)

// runtimePlugin is a runtime plugin, with the imports that show an app is
// written for it.
type runtimePlugin struct {
	name    string
	imports *regexp.Regexp
}

// runtimes are the runtime plugins, each with the imports that show an app is
// written for it. hono alone shows nothing: an app may use hono/client with
// any framework.
var runtimes = []runtimePlugin{
	{HonoPlugin, regexp.MustCompile(`^hono/jsx(/|$)`)},
	{PreactPlugin, regexp.MustCompile(`^preact(/|$)`)},
	{ReactPlugin, regexp.MustCompile(`^react(-dom)?(/|$)`)},
	{SolidPlugin, regexp.MustCompile(`^(solid-js|@solidjs/web)(/|$)`)},
}

// onRuntime are the plugins that work only on top of one runtime.
var onRuntime = []struct{ plugin, runtime string }{
	{PreactCompatPlugin, PreactPlugin},
	{ReactRefreshPlugin, ReactPlugin},
}

// Runtime returns the runtime plugin of plugins, or empty for none. More than
// one is an error, as is a plugin that works on top of a runtime plugins lacks.
func Runtime(plugins []string) (string, error) {
	var found []string
	for _, r := range runtimes {
		if slices.Contains(plugins, r.name) {
			found = append(found, r.name)
		}
	}
	if len(found) > 1 {
		return "", fmt.Errorf("package.json: udone.plugins has more than one runtime: %s; the app's JSX is written for one of them: keep that one in udone.plugins, and take out the others", strings.Join(found, ", "))
	}
	runtime := ""
	if len(found) == 1 {
		runtime = found[0]
	}
	for _, o := range onRuntime {
		if slices.Contains(plugins, o.plugin) && runtime != o.runtime {
			return "", fmt.Errorf("package.json: the %s plugin works on the %s runtime; udone.plugins needs %q too, and no other runtime", o.plugin, o.runtime, o.runtime)
		}
	}
	return runtime, nil
}

// JSXImportSource is the package that gives the JSX of runtime its types and,
// but for solid, whose compiler has its own, its jsx-runtime; empty for none.
func JSXImportSource(runtime string) string {
	switch runtime {
	case HonoPlugin:
		return "hono/jsx/dom"
	case PreactPlugin, ReactPlugin:
		return runtime
	case SolidPlugin:
		return "@solidjs/web"
	}
	return ""
}

// Defines are the globals that the packages of an app with plugins read, as
// a browser has them, for build to fold: code behind them that only a server
// runs then drops out. Solid's router keeps its server-forms code, and what
// it imports from @solidjs/web/server-functions, behind a check of
// __SOLID_SERVER_COMPONENTS__, which only Solid's server sets.
func Defines(plugins []string) map[string]string {
	if slices.Contains(plugins, SolidPlugin) {
		return map[string]string{"__SOLID_SERVER_COMPONENTS__": "false"}
	}
	return nil
}

// RendersInPlace reports whether the render of runtime draws in place of
// what its element holds, as React's and Preact's do. Solid's adds to it, as
// may any other: a page prerendered for it needs what was written removed
// once the app has drawn.
func RendersInPlace(runtime string) bool {
	return runtime == ReactPlugin || runtime == PreactPlugin
}

// RuntimeOf is the runtime plugin that an import or a dependency named
// specifier shows the app is written for, or empty.
func RuntimeOf(specifier string) string {
	for _, r := range runtimes {
		if r.imports.MatchString(specifier) {
			return r.name
		}
	}
	return ""
}

// RuntimeWarning is a warning for an app that imports a framework with no
// runtime plugin on, or empty: tidy refuses one, but dev and build take the
// record that udone 0.4.0 or older wrote, from before the runtimes were
// plugins. It is no error, as an app whose modules each import React works.
// imports are the package specifiers the app's modules import.
func RuntimeWarning(plugins []string, imports map[string]bool) string {
	if slices.ContainsFunc(runtimes, func(r runtimePlugin) bool { return slices.Contains(plugins, r.name) }) {
		return ""
	}
	for _, specifier := range slices.Sorted(maps.Keys(imports)) {
		if r := RuntimeOf(specifier); r != "" {
			return fmt.Sprintf("the app imports %q with no runtime plugin on, so its JSX is not compiled for %s and may fail in the browser; add %q to udone.plugins in package.json and run udone tidy", specifier, r, r)
		}
	}
	return ""
}
