// Package viteglob gives the app's modules import.meta.glob as Vite defines
// it, for every app since 0.6.1: a call with literal patterns becomes
// an object of the files they match, keyed by path, each the file's module,
// its text (?raw) or its URL (?url). Only the eager form is taken for now.
//
// The call is rewritten into what udone already serves and builds: imports
// at the top of the module, string literals, and new URL(..., import.meta.url)
// for each file, which build follows and hashes as it does any asset a module
// names.
package viteglob

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// Plugin is the name package.json turned it on by before 0.6.1, which only
// warns now.
const Plugin = "vite-glob"

// call is the expression the plugin rewrites.
const call = "import.meta.glob"

// Module rewrites the import.meta.glob calls in code, the compiled module of
// the app file named file (slash-separated, relative to the app), reading the
// files they match from app. It also returns the patterns the calls gave,
// relative to the app, by which dev knows what to watch.
func Module(app fs.FS, file, code string) (string, []string, error) {
	if !strings.Contains(code, call) {
		return code, nil, nil
	}
	found := calls(code)
	if len(found) == 0 {
		return code, nil, nil
	}
	var b strings.Builder
	var imports []string
	var patterns []string
	last := 0
	for _, c := range found {
		args, err := parseArgs(code[c.open+1 : c.end])
		if err != nil {
			return "", nil, fmt.Errorf("%s: %s(%s): %w", file, call, code[c.open+1:c.end], err)
		}
		expr, imps, pats, err := expand(app, file, args, len(imports))
		if err != nil {
			return "", nil, fmt.Errorf("%s: %s: %w", file, call, err)
		}
		b.WriteString(code[last:c.start])
		b.WriteString(expr)
		// The lines after stay where they are, as a stack names them.
		b.WriteString(strings.Repeat("\n", strings.Count(code[c.start:c.end+1], "\n")))
		last = c.end + 1
		imports = append(imports, imps...)
		patterns = append(patterns, pats...)
	}
	b.WriteString(code[last:])
	if len(imports) == 0 {
		return b.String(), patterns, nil
	}
	return strings.Join(imports, "") + b.String(), patterns, nil
}

// options are the second argument of a call, as Vite takes them.
type options struct {
	eager bool
	query string // "", "?raw" or "?url"
	name  string // the export to take; empty for the whole module
}

// expand is the object a call with args gives, the imports it needs (named
// from __udoneGlob<first> on) and its patterns, relative to the app.
func expand(app fs.FS, file string, args parsed, first int) (string, []string, []string, error) {
	o, err := readOptions(args.options)
	if err != nil {
		return "", nil, nil, err
	}
	if !o.eager {
		return "", nil, nil, fmt.Errorf("udone takes { eager: true } only for now, which loads every file with the module; write it in the call")
	}
	var include, exclude []string
	relative := false // keys are relative to the module when its first pattern is
	for _, p := range args.patterns {
		negate := strings.HasPrefix(p, "!")
		rel, err := resolve(file, strings.TrimPrefix(p, "!"))
		if err != nil {
			return "", nil, nil, err
		}
		if negate {
			exclude = append(exclude, rel)
		} else {
			if include == nil {
				relative = strings.HasPrefix(p, ".")
			}
			include = append(include, rel)
		}
	}
	files, err := match(app, include, exclude)
	if err != nil {
		return "", nil, nil, err
	}
	if o.query == "" {
		// dev compiles and serves the modules under src only.
		for _, f := range files {
			if !strings.HasPrefix(f, "src/") {
				return "", nil, nil, fmt.Errorf("%s is a module outside src, which udone does not serve: import it as text (query: \"?raw\") or a URL (query: \"?url\"), or move it under src", f)
			}
		}
	}
	dir := path.Dir(file)
	var entries, imports []string
	for i, f := range files {
		spec := relativeTo(dir, f)
		key := "/" + f
		if relative {
			key = spec
		}
		var value string
		switch o.query {
		case "?raw":
			text, err := fs.ReadFile(app, f)
			if err != nil {
				return "", nil, nil, err
			}
			lit, err := json.Marshal(string(text))
			if err != nil {
				return "", nil, nil, err
			}
			value = string(lit)
		case "?url":
			value = "new URL(" + strconv.Quote(spec) + ", import.meta.url).href"
		default:
			ns := fmt.Sprintf("__udoneGlob%d", first+i)
			attrs := ""
			if path.Ext(f) == ".json" {
				attrs = ` with { type: "json" }`
			}
			imports = append(imports, "import * as "+ns+" from "+strconv.Quote(spec)+attrs+";")
			value = ns
			if o.name != "" {
				value = ns + "[" + strconv.Quote(o.name) + "]"
			}
		}
		if o.query != "" && o.name == "" {
			value = "{ default: " + value + " }"
		} else if o.query != "" && o.name != "default" {
			return "", nil, nil, fmt.Errorf("a %s file has only a default export, not %q", o.query, o.name)
		}
		entries = append(entries, strconv.Quote(key)+": "+value)
	}
	return "({" + strings.Join(entries, ", ") + "})", imports, append(include, exclude...), nil
}

func readOptions(raw map[string]any) (options, error) {
	var o options
	for k, v := range raw {
		switch k {
		case "eager":
			b, ok := v.(bool)
			if !ok {
				return o, fmt.Errorf("eager is true or false")
			}
			o.eager = b
		case "query":
			s, ok := v.(string)
			if !ok {
				return o, fmt.Errorf("query is a string")
			}
			if s != "?raw" && s != "?url" {
				return o, fmt.Errorf("udone takes the queries ?raw and ?url, not %q", s)
			}
			o.query = s
		case "import":
			s, ok := v.(string)
			if !ok || s == "" {
				return o, fmt.Errorf("import names an export, such as \"default\"")
			}
			o.name = s
		default:
			return o, fmt.Errorf("udone takes eager, query and import, not %s", k)
		}
	}
	return o, nil
}

// resolve is the app-relative form of a pattern written in the module file:
// relative to it (./, ../), from the app's root (/), or from src (@/).
func resolve(file, p string) (string, error) {
	var rel string
	switch {
	case strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../"):
		rel = path.Join(path.Dir(file), p)
	case strings.HasPrefix(p, "@/"):
		rel = path.Join("src", p[2:])
	case strings.HasPrefix(p, "/"):
		rel = path.Clean(p[1:])
	default:
		return "", fmt.Errorf("the pattern %q starts with ./, ../, / or @/", p)
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("the pattern %q leaves the app", p)
	}
	return rel, nil
}

// relativeTo is the import specifier of the app file f from the directory dir.
func relativeTo(dir, f string) string {
	from := strings.Split(dir, "/")
	if dir == "." {
		from = nil
	}
	to := strings.Split(f, "/")
	i := 0
	for i < len(from) && i < len(to)-1 && from[i] == to[i] {
		i++
	}
	up := len(from) - i
	if up == 0 {
		return "./" + strings.Join(to[i:], "/")
	}
	return strings.Repeat("../", up) + strings.Join(to[i:], "/")
}
