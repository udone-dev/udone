package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// udone build writes the site of each page of an app, or of the one it is
// given, and says what no site refers to.
func TestBuild_Sites(t *testing.T) {
	wasm, _ := wasmtest.Paths(t)
	t.Setenv("UDONE_WASM", wasm)
	cache := t.TempDir() // for all, as the WASM is compiled into it
	tests := map[string]struct {
		args     func(app string) []string
		want     map[string]string // each output, and the title of its page
		wantNot  []string
		leftOut  string // what the command says of it; "" for nothing
		wantCode int
		wantErr  string
	}{
		"every page": {
			args:    func(app string) []string { return []string{app} },
			want:    map[string]string{"dist": "apex", "docs.dist": "docs"},
			leftOut: "left out, as the page does not refer to them: notes.txt\n",
		},
		"one page": {
			args:    func(app string) []string { return []string{filepath.Join(app, "docs.index.html")} },
			want:    map[string]string{"docs.dist": "docs"},
			wantNot: []string{"dist"},
		},
		"one page into a directory": {
			args: func(app string) []string {
				return []string{"-out", filepath.Join(app, "x"), filepath.Join(app, "index.html")}
			},
			want:    map[string]string{"x": "apex"},
			wantNot: []string{"dist", "docs.dist"},
		},
		"every page into one directory": {
			args:     func(app string) []string { return []string{"-out", filepath.Join(app, "x"), app} },
			wantNot:  []string{"x", "dist", "docs.dist"},
			wantCode: 1, wantErr: "-out takes the output of one page, and the app has 2",
		},
		"the metafile of every page": {
			args:     func(app string) []string { return []string{"-metafile", filepath.Join(app, "meta.json"), app} },
			wantNot:  []string{"meta.json", "dist", "docs.dist"},
			wantCode: 1, wantErr: "-metafile takes the scripts of one page, and the app has 2",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{
				"package.json":    `{"private": true}`,
				"index.html":      `<html><head><title>apex</title><!-- importmap --></head><script type="module" src="/src/www.ts"></script></html>`,
				"docs.index.html": `<html><head><title>docs</title><link rel="icon" href="/docs.svg"><!-- importmap --></head><script type="module" src="/src/docs.ts"></script></html>`,
				"docs.svg":        `<svg/>`,
				"notes.txt":       ``,
				"src/www.ts":      `console.log("www");`,
				"src/docs.ts":     `console.log("docs");`,
			})
			require.Equal(t, 0, cli([]string{"tidy", "-cache", cache, app}), "tidy")
			var code int
			var stdout string

			stderr := captureStderr(t, func() {
				stdout = captureOutput(t, &os.Stdout, func() { code = cli(append([]string{"build", "-cache", cache}, tt.args(app)...)) })
			})

			assert.Equal(t, tt.wantCode, code, stderr)
			assert.Contains(t, stderr, tt.wantErr)
			for out, title := range tt.want {
				page, err := os.ReadFile(filepath.Join(app, out, "index.html"))
				require.NoError(t, err)
				assert.Contains(t, string(page), "<title>"+title+"</title>")
				assert.Contains(t, stdout, "built "+filepath.Join(app, out)+"\n")
				assert.FileExists(t, filepath.Join(app, out, "udone", "csp.json"))
			}
			for _, out := range tt.wantNot {
				assert.NoDirExists(t, filepath.Join(app, out))
			}
			if tt.leftOut == "" {
				assert.NotContains(t, stdout, "left out")
			} else {
				assert.Contains(t, stdout, tt.leftOut, "not docs.svg, which docs has")
			}
		})
	}
}
