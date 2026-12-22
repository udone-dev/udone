package reach

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSite(t *testing.T) {
	app := fstest.MapFS{
		"index.html": {Data: []byte("apex")}, "docs.index.html": {Data: []byte("docs")},
		"_headers": {Data: []byte("shared")}, "docs._headers": {Data: []byte("docs's")},
		"docs._redirects": {Data: []byte("only docs's")}, "favicon.ico": {Data: []byte("icon")},
		"logo.svg": {Data: []byte("logo")}, "docs.logo.svg": {Data: []byte("another logo")},
	}
	docs := Site(app, "docs")

	for name, want := range map[string]string{
		"index.html": "docs", "_headers": "docs's", "_redirects": "only docs's", "favicon.ico": "icon", "logo.svg": "logo",
	} {
		got, err := fs.ReadFile(docs, name)
		require.NoError(t, err, name)
		assert.Equal(t, want, string(got), name)
	}
	entries, err := fs.ReadDir(docs, ".")
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.Equal(t, []string{"_headers", "_redirects", "docs.logo.svg", "favicon.ico", "index.html", "logo.svg"}, names)
}

func TestSite_NoPage(t *testing.T) {
	_, err := fs.ReadFile(Site(fstest.MapFS{"index.html": {}}, "docs"), "index.html")

	assert.ErrorIs(t, err, fs.ErrNotExist, "the apex's page is not another site's")
}
