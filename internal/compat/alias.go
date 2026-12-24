package compat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Alias is a name that a file of another tool's gives a module or a package.
type Alias struct {
	File   string // the file that has it, such as "deno.json"
	Key    string // as the file writes it, such as "@lib/" or "@lib/*"
	Target string // what Key leads to, such as "../lib/"
}

// Matches reports whether specifier is imported through a.
func (a Alias) Matches(specifier string) bool {
	prefix, _, wildcard := strings.Cut(a.Key, "*")
	switch {
	case prefix == "":
		return false // every import, so it says nothing of this one
	case wildcard || strings.HasSuffix(prefix, "/"):
		return strings.HasPrefix(specifier, prefix)
	}
	return specifier == prefix || strings.HasPrefix(specifier, prefix+"/")
}

// Local reports whether a leads to a file, not to a package or a URL.
func (a Alias) Local() bool {
	return !strings.Contains(a.Target, ":")
}

// aliasFiles are where an app that comes from another tool may declare
// aliases, in JSON. create-vite writes tsconfig.app.json.
var aliasFiles = []string{"deno.json", "deno.jsonc", "import_map.json", "tsconfig.json", "tsconfig.app.json"}

// trailingComma matches the comma that these files, unlike JSON, may have
// after the last element.
var trailingComma = regexp.MustCompile(`,(\s*[}\]])`)

// FindAlias finds the alias that specifier is imported through, the longest
// if several match. udone reads none of them: this is to say so. A file it
// cannot read has none.
func FindAlias(appDir, specifier string) (Alias, bool) {
	var found Alias
	for _, name := range aliasFiles {
		content, err := os.ReadFile(filepath.Join(appDir, name))
		if err != nil {
			continue
		}
		var config struct {
			Imports         map[string]string `json:"imports"`
			CompilerOptions struct {
				Paths map[string][]string `json:"paths"`
			} `json:"compilerOptions"`
		}
		if json.Unmarshal(trailingComma.ReplaceAll(withoutComments(content), []byte("$1")), &config) != nil {
			continue
		}
		aliases := config.Imports
		if aliases == nil {
			aliases = map[string]string{}
		}
		for key, targets := range config.CompilerOptions.Paths {
			if len(targets) > 0 {
				aliases[key] = targets[0]
			}
		}
		for key, target := range aliases {
			a := Alias{File: name, Key: key, Target: target}
			if a.Matches(specifier) && len(key) > len(found.Key) {
				found = a
			}
		}
	}
	return found, found.Key != ""
}
