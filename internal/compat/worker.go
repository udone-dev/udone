package compat

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// workerURL matches new URL() of a string and import.meta.url, with what
// calls it, if that starts a worker or adds a worklet.
var workerURL = regexp.MustCompile(`(new\s+(?:Shared)?Worker\(\s*|\.addModule\(\s*)?(new\s+URL\(\s*)("[^"\\\n]*"|'[^'\\\n]*')(\s*,\s*import\.meta\.url\s*,?\s*\))`)

// optionsStart matches what is between new URL() and a worker's options.
var optionsStart = regexp.MustCompile(`^\s*,\s*\{`)

// moduleWorker matches the options of a worker that is a module.
var moduleWorker = regexp.MustCompile(`\btype["']?\s*:\s*["']module["']`)

// PointWorkers points each worker or worklet that code, the module at rel,
// starts by new URL("./w.ts", import.meta.url) at the URL to gives for its
// script, a file of the app or of a local package; to reports false for one
// to leave as it is.
//
// A compiled file so named can only be one, since a browser cannot run it
// as it is, however the URL is used. A plain .js may be anything, such as a
// service worker, whose URL must not change, or a classic worker, which runs
// as it is: it is one only where a module worker or a worklet is made of it.
func PointWorkers(rel, code string, to func(file string) (url string, ok bool)) string {
	if !strings.Contains(code, "import.meta.url") {
		return code
	}
	var out strings.Builder
	last := 0
	for _, at := range workerURL.FindAllStringSubmatchIndex(code, -1) {
		group := func(i int) string {
			if at[2*i] < 0 {
				return ""
			}
			return code[at[2*i]:at[2*i+1]]
		}
		quoted := group(3)
		named := quoted[1 : len(quoted)-1]
		if !strings.HasPrefix(named, "./") && !strings.HasPrefix(named, "../") && !strings.HasPrefix(named, "/") {
			continue
		}
		file, ok := ResolveURL(rel, named)
		if !ok {
			continue
		}
		switch ext := path.Ext(file); {
		case slices.Contains(compiledExts, ext):
		case ext != ".js" && ext != ".mjs":
			continue
		case !strings.HasPrefix(group(1), ".addModule") && (group(1) == "" || !moduleWorker.MatchString(options(code[at[1]:]))):
			continue
		}
		url, ok := to(file)
		if !ok {
			continue
		}
		written, _ := json.Marshal(url) // not actionable: a string always marshals
		out.WriteString(code[last:at[6]])
		out.Write(written)
		last = at[7]
	}
	if last == 0 {
		return code
	}
	return out.String() + code[last:]
}

// options is the object literal that after, what follows a worker's new
// URL(), gives as the worker's options, or "" if it gives none.
func options(after string) string {
	at := optionsStart.FindStringIndex(after)
	if at == nil {
		return ""
	}
	return after[at[1]-1 : at[1]-1+braces(after[at[1]-1:])]
}

// braces is the length of code, which starts with a {, up to the } that
// closes it, or all of it if none does. Braces in a string or a template
// literal are not counted, but for a template's ${}.
func braces(code string) int {
	depth := 0
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i + 1
			}
		case '"', '\'', '`':
			quote := code[i]
			for i++; i < len(code) && code[i] != quote; i++ {
				switch {
				case code[i] == '\\':
					i++
				case quote == '`' && strings.HasPrefix(code[i:], "${"):
					i += braces(code[i+1:]) // to its }
				}
			}
		}
	}
	return len(code)
}

// OwnURL keeps import.meta.url in code, a module to bundle, url, the URL of
// the module's own file from the file it is bundled into, and has
// import.meta.resolve resolve a relative URL against it. esbuild replaces the
// expressions, not text in strings or comments.
func OwnURL(code, url string) (string, error) {
	if !strings.Contains(code, "import.meta.url") && !strings.Contains(code, "import.meta.resolve") {
		return code, nil
	}
	// The bundle renames them apart in each module, and drops what is unused.
	const own, resolve = "__udoneModuleURL", "__udoneResolve"
	result := api.Transform(code, api.TransformOptions{
		Loader: api.LoaderJS, Format: api.FormatDefault,
		Define: map[string]string{"import.meta.url": own, "import.meta.resolve": resolve},
	})
	if len(result.Errors) > 0 {
		return "", errors.New(result.Errors[0].Text)
	}
	// A bare specifier is the import map's to resolve.
	quoted, _ := json.Marshal(url) // not actionable: a string always marshals
	return `const ` + own + `=/* @__PURE__ */new URL(` + string(quoted) + `,import.meta.url).href;` +
		`const ` + resolve + `=s=>/^\.{0,2}\//.test(s)?new URL(s,` + own + `).href:import.meta.resolve(s);` +
		string(result.Code), nil
}
