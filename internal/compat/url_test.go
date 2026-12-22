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
