package site

import (
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestName(t *testing.T) {
	tests := map[string]struct {
		page string
		want string
		ok   bool
	}{
		"the apex":                 {page: "index.html", want: "", ok: true},
		"a subdomain":              {page: "docs.index.html", want: "docs", ok: true},
		"a hyphen":                 {page: "my-docs.index.html", want: "my-docs", ok: true},
		"two labels":               {page: "a.b.index.html"},
		"upper case":               {page: "Docs.index.html"},
		"a leading hyphen":         {page: "-docs.index.html"},
		"no name before the dot":   {page: ".index.html"},
		"another page":             {page: "docs.html"},
		"a name that only ends so": {page: "myindex.html"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := Name(tt.page)

			assert.Equal(t, tt.ok, ok)
			if tt.ok {
				assert.Equal(t, tt.want, got)
				assert.Equal(t, tt.page, Page(got))
			}
		})
	}
}

func TestReserved(t *testing.T) {
	for name, want := range map[string]bool{
		"docs.index.html": true, "docs.dist": true,
		"index.html": false, "dist": false, "docs._headers": false, "a.b.dist": false, "docs.html": false,
	} {
		assert.Equal(t, want, Reserved(name), name)
	}
}

func TestNames(t *testing.T) {
	names, err := Names(fstest.MapFS{
		"play.index.html": {}, "index.html": {}, "docs.index.html": {}, "about.html": {}, "x.index.html/file": {}, "src/y.index.html": {},
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"", "docs", "play"}, names)
}

func TestOfHost(t *testing.T) {
	for host, want := range map[string]string{
		"localhost": "", "docs.localhost": "docs", "Docs.Localhost.": "docs", "a.b.localhost": "", "127.0.0.1": "", "docs.example.com": "",
	} {
		assert.Equal(t, want, OfHost(host), host)
	}
}

func TestSplit(t *testing.T) {
	for arg, want := range map[string][2]string{
		".":                                     {".", ""},
		"app":                                   {"app", ""},
		"docs.index.html":                       {".", "docs.index.html"},
		filepath.Join("app", "docs.index.html"): {"app", "docs.index.html"},
		filepath.Join("app", "index.html"):      {"app", "index.html"},
	} {
		dir, page := Split(arg)
		assert.Equal(t, want, [2]string{dir, page}, arg)
	}
}
