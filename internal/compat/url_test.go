package compat

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestResolveURL(t *testing.T) {
	tests := map[string]struct {
		rel, url string
		want     string
		wantOK   bool
	}{
		"from the root":          {rel: "index.html", url: "/favicon.svg", want: "favicon.svg", wantOK: true},
		"relative":               {rel: "src/style.css", url: "./font.woff2", want: "src/font.woff2", wantOK: true},
		"without ./":             {rel: "src/style.css", url: "font.woff2", want: "src/font.woff2", wantOK: true},
		"up":                     {rel: "src/a/style.css", url: "../img/x.png", want: "src/img/x.png", wantOK: true},
		"a query and a fragment": {rel: "index.html", url: "/icons.svg?v=2#home", want: "icons.svg", wantOK: true},
		"escaped":                {rel: "index.html", url: "/my%20logo.svg", want: "my logo.svg", wantOK: true},
		"outside the app":        {rel: "src/style.css", url: "../../x.png", wantOK: false},
		"a fragment of the page": {rel: "index.html", url: "#top", wantOK: false},
		"data:":                  {rel: "src/style.css", url: "data:image/png;base64,AA==", wantOK: false},
		"another host":           {rel: "index.html", url: "//cdn.example/x.js", wantOK: false},
		"with a scheme":          {rel: "index.html", url: "https://example.test/x.js", wantOK: false},
		"the root":               {rel: "index.html", url: "/", wantOK: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := ResolveURL(tt.rel, tt.url)

			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestModuleFiles(t *testing.T) {
	tests := map[string]struct {
		code         string
		wantFiles    []string
		wantPatterns []string
	}{
		"new URL": {
			code:      `const a = new URL("./logo.svg", import.meta.url); const b = new URL('../img/b.png',import.meta.url).href;`,
			wantFiles: []string{"src/parts/logo.svg", "src/img/b.png"},
		},
		"import.meta.resolve": {
			code:      `import.meta.resolve("./data.json"); import.meta.resolve("greet");`,
			wantFiles: []string{"src/parts/data.json"},
		},
		"imports with a type": {
			code:      `import data from "./data.json" with { type: "json" }; const more = await import("../more.json", { with: { type: "json" } }); import "./plain.js";`,
			wantFiles: []string{"src/parts/data.json", "src/more.json"},
		},
		"a template": {
			code:         "new URL(`./tags/${name}-${kind}.svg`, import.meta.url)",
			wantPatterns: []string{"src/parts/tags/*-*.svg"},
		},
		"a template with a character a pattern reads": {
			code:         "new URL(`./[x]/${name}.svg`, import.meta.url)",
			wantPatterns: []string{`src/parts/\[x]/*.svg`},
		},
		"a template with a query": {
			code:         "new URL(`./icons/${n}.svg?inline`, import.meta.url); new URL(`./tags/${n}.svg#i`, import.meta.url)",
			wantPatterns: []string{"src/parts/icons/*.svg", "src/parts/tags/*.svg"},
		},
		"a template with a query after a value": {
			code:         "new URL(`./icons/${n}?v=${v}`, import.meta.url)",
			wantPatterns: []string{"src/parts/icons/*"},
		},
		"a template that starts with a value": {
			code: "new URL(`${base}/x.svg`, import.meta.url)",
		},
		"against another base": {
			code: `new URL("./x.svg", location.href); new URL("https://example.test/x.svg", import.meta.url);`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files, patterns := ModuleFiles("src/parts/a.js", tt.code)

			assert.Equal(t, tt.wantFiles, files)
			assert.Equal(t, tt.wantPatterns, patterns)
		})
	}
}
