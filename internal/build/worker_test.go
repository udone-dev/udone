package build_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/build"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuild_Worker(t *testing.T) {
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","main":"index.js"}`,
		"index.js":     `/*! greet's license */ export const hello = "from greet";`,
	})
	packages := []npm.Package{greet}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, packages))
	const start = `new Worker(new URL("./deep/w.ts", import.meta.url), { type: "module" });`
	tests := map[string]struct {
		files map[string]string
		// want is what each file of the output has, by its name with # for
		// the hash of its content; no other file is there.
		want    map[string][]string
		wantErr string
	}{
		"a worker, what it names, and the worker it starts": {
			files: map[string]string{
				"src/main.ts":       start,
				"src/deep/w.ts":     `import { hello } from "greet"; import logo from "../logo.svg"; new Worker(new URL("./inner.ts", import.meta.url), { type: "module" }); self.postMessage(hello + logo);`,
				"src/deep/inner.ts": `import { hello } from "greet"; self.postMessage("inner " + hello);`,
				"src/logo.svg":      `<svg/>`,
			},
			want: map[string][]string{
				"index.html":          nil,
				"src/main.#.js":       {`new URL("./deep/w.#.js",`},
				"src/deep/w.#.js":     {`"from greet"`, `new URL("./inner.#.js",`, `new URL("../logo.svg",`},
				"src/deep/inner.#.js": {`"inner "`, `"from greet"`},
				"src/logo.svg":        nil,
				"udone/licenses.txt":  {"src/deep/inner.#.js:", "src/deep/w.#.js:", "greet's license"},
			},
		},
		"one started twice is written once": {
			files: map[string]string{
				"src/main.ts":   start + start,
				"src/deep/w.ts": `self.postMessage(1);`,
			},
			want: map[string][]string{
				"index.html": nil, "src/main.#.js": {`new URL("./deep/w.#.js",`}, "src/deep/w.#.js": nil,
			},
		},
		"workers that start each other": {
			files: map[string]string{
				"src/main.ts":       start,
				"src/deep/w.ts":     `new Worker(new URL("./inner.ts", import.meta.url), { type: "module" });`,
				"src/deep/inner.ts": `new Worker(new URL("./w.ts", import.meta.url), { type: "module" });`,
			},
			wantErr: "src/deep/w.ts starts itself as a worker",
		},
		"a package not locked": {
			files: map[string]string{
				"src/main.ts":   start,
				"src/deep/w.ts": `import "nowhere";`,
			},
			wantErr: `worker src/deep/w.ts: src/deep/w.ts:1: Could not resolve "nowhere"`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tt.files["index.html"] = `<html><head><!-- importmap --></head><script type="module" src="/src/main.ts"></script></html>`
			app := apptest.App(t, tt.files)
			c := jsx.Compiler{Production: true}
			made, err := importmap.Make(t.Context(), jsx.Compiler{}, c, app, tree, packages, nil, nil)
			require.NoError(t, err)
			made.Lock = "lock-1"
			_, err = importmap.Write(filepath.Join(app, "js.importmap.json"), made)
			require.NoError(t, err)
			out := filepath.Join(app, "dist")

			_, err = build.Build(t.Context(), build.Options{Compiler: c, AppDir: app, OutDir: out, PkgDir: tree, LockID: made.Lock, Base: "/", Locked: packages})

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.NoDirExists(t, out)
				return
			}
			require.NoError(t, err)
			got := map[string]string{}
			hash := regexp.MustCompile(`\.[0-9a-f]{8}\.js`)
			require.NoError(t, fs.WalkDir(os.DirFS(out), ".", func(name string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() || name == "udone/shaken.json" {
					return err
				}
				content, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
				got[hash.ReplaceAllString(name, ".#.js")] = hash.ReplaceAllString(string(content), ".#.js")
				return err
			}))
			assert.Len(t, got, len(tt.want), "the files written")
			for name, has := range tt.want {
				require.Contains(t, got, name)
				for _, h := range has {
					assert.Contains(t, got[name], h, name)
				}
				assert.False(t, strings.Contains(got[name], "udone-worker:"), name)
			}
		})
	}
}
