package compat

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeApp writes files, by their slash-separated names, into a new app.
func writeApp(t *testing.T, files ...string) string {
	t.Helper()
	// By its real path, as the resolver names the app and esbuild the folders
	// it resolves from: on macOS the temporary directory's /var is a link to
	// /private/var.
	app := Real(t.TempDir())
	for _, name := range files {
		file := filepath.Join(app, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, nil, 0o644))
	}
	return app
}

func TestResolver_Rules(t *testing.T) {
	app := writeApp(t,
		"src/main.tsx",
		"src/App.tsx",
		"src/both.ts", "src/both.tsx",
		"src/plain.js", "src/plain.js.ts",
		"src/util.ts", "src/util/index.ts",
		"src/comp.tsx",
		"src/view.ts",
		"src/esm.mts",
		"src/data.json",
		"src/index.css",
		"src/components/index.tsx",
		"src/components/ui/b.tsx",
		"src/lib/utils.ts",
		"src/js/index.js",
		"outside.ts",
		"node_modules/react/index.js",
		"src/node_modules/x/index.ts",
	)
	tests := map[string]struct {
		from string // the importing module's folder, below the app
		path string
		want string // "" for none
	}{
		"as written":                         {path: "./App.tsx", want: "src/App.tsx"},
		"without the extension":              {path: "./App", want: "src/App.tsx"},
		".tsx before .ts":                    {path: "./both", want: "src/both.tsx"},
		"as written before an extension":     {path: "./plain.js", want: "src/plain.js"},
		"the .ts a .js stands for":           {path: "./lib/utils.js", want: "src/lib/utils.ts"},
		"the .tsx a .js stands for":          {path: "./comp.js", want: "src/comp.tsx"},
		"the .ts a .jsx stands for":          {path: "./view.jsx", want: "src/view.ts"},
		"the .mts a .mjs stands for":         {path: "./esm.mjs", want: "src/esm.mts"},
		"JSON":                               {path: "./data", want: "src/data.json"},
		"a style sheet":                      {path: "./index.css", want: "src/index.css"},
		"a folder's index":                   {path: "./components", want: "src/components/index.tsx"},
		"a folder's index.js":                {path: "./js", want: "src/js/index.js"},
		"a file before a folder":             {path: "./util", want: "src/util.ts"},
		"a folder, said with a slash":        {path: "./util/", want: "src/util/index.ts"},
		"the folder of the module":           {from: "src/components", path: ".", want: "src/components/index.tsx"},
		"up":                                 {from: "src/components/ui", path: "../../lib/utils", want: "src/lib/utils.ts"},
		"from the root":                      {from: "src/components/ui", path: "/src/lib/utils", want: "src/lib/utils.ts"},
		"from src":                           {from: "src/components/ui", path: "@/lib/utils", want: "src/lib/utils.ts"},
		"outside src, in the app":            {path: "../outside", want: "outside.ts"},
		"another case":                       {path: "./app", want: ""},
		"nothing there":                      {path: "./missing", want: ""},
		"a package":                          {path: "react", want: ""},
		"a scoped package":                   {path: "@solidjs/web", want: ""},
		"a URL":                              {path: "https://example.com/a.js", want: ""},
		"outside the app":                    {path: "../../elsewhere", want: ""},
		"in node_modules":                    {path: "./node_modules/x", want: ""},
		"in the app's node_modules, by path": {path: "../node_modules/react/index.js", want: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.from == "" {
				tt.from = "src"
			}
			resolve := NewResolver(app).For(api.PluginBuild{}) // none of these is esbuild's

			got, ok := resolve(api.OnResolveArgs{
				Path: tt.path, ResolveDir: filepath.Join(app, filepath.FromSlash(tt.from)),
				Namespace: "file", Kind: api.ResolveJSImportStatement,
			})

			if tt.want == "" {
				assert.False(t, ok, got)
				return
			}
			require.True(t, ok)
			assert.Equal(t, filepath.Join(app, filepath.FromSlash(tt.want)), got)
		})
	}
}

// A link in the app is the file it links to, where it really is, if that is
// in the app; one that leads out of it is no file of the app.
func TestResolver_Links(t *testing.T) {
	app := writeApp(t, "src/real/a.ts", "src/b.ts")
	outside := writeApp(t, "secret.ts")
	if err := os.Symlink(filepath.Join(app, "src", "b.ts"), filepath.Join(app, "src", "link.ts")); err != nil {
		t.Skip("cannot make a link here:", err)
	}
	require.NoError(t, os.Symlink(filepath.Join(app, "src", "real"), filepath.Join(app, "src", "alias")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.ts"), filepath.Join(app, "src", "secret.ts")))
	require.NoError(t, os.Symlink(outside, filepath.Join(app, "src", "ext")))
	tests := map[string]struct {
		path string
		want string
	}{
		"a linked file":          {path: "./link", want: "src/b.ts"},
		"below a linked folder":  {path: "./alias/a", want: "src/real/a.ts"},
		"a link out of the app":  {path: "./secret"},
		"below a link out of it": {path: "./ext/secret.ts"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			resolve := NewResolver(app).For(api.PluginBuild{})

			got, ok := resolve(api.OnResolveArgs{Path: tt.path, ResolveDir: filepath.Join(app, "src"), Namespace: "file", Kind: api.ResolveJSImportStatement})

			if tt.want == "" {
				assert.False(t, ok, got)
				return
			}
			require.True(t, ok)
			assert.Equal(t, filepath.Join(app, filepath.FromSlash(tt.want)), got)
		})
	}
}

// countingDirs lists folders as os.ReadDir does, counting how often each.
type countingDirs struct {
	mu     sync.Mutex
	listed map[string]int
}

func (c *countingDirs) ReadDir(dir string) ([]fs.DirEntry, error) {
	c.mu.Lock()
	c.listed[dir]++
	c.mu.Unlock()
	return os.ReadDir(dir)
}

// However many modules import however many files, from however many
// folders, each folder is listed once, and no folder above the app.
func TestResolver_ListsEachFolderOnce(t *testing.T) {
	app := writeApp(t, "src/a/x.ts", "src/a/y.tsx", "src/b/index.ts", "src/c/z.ts")
	dirs := &countingDirs{listed: map[string]int{}}
	r := NewResolver(app)
	r.readDir = dirs.ReadDir
	resolve := r.For(api.PluginBuild{})
	var wg sync.WaitGroup
	for _, from := range []string{"src", "src/a", "src/b", "src/c"} {
		for _, path := range []string{"/src/a/x", "/src/a/y.js", "@/b", "/src/c/z.ts", "/src/a/missing", "react", "solid-js/web"} {
			wg.Go(func() {
				resolve(api.OnResolveArgs{Path: path, ResolveDir: filepath.Join(app, filepath.FromSlash(from)), Namespace: "file", Kind: api.ResolveJSImportStatement})
			})
		}
	}
	wg.Wait()

	for dir, n := range dirs.listed {
		assert.Equal(t, 1, n, dir)
		rel, err := filepath.Rel(app, dir)
		require.NoError(t, err)
		assert.True(t, rel == "." || filepath.IsLocal(rel), dir)
	}
	assert.Contains(t, dirs.listed, filepath.Join(app, "src", "a"))
}

// Under a package.json that names itself, only its own name is left to
// esbuild's "exports"; another package is a package all the same.
func TestResolver_SelfReferencingOnlyByItsName(t *testing.T) {
	app := writeApp(t, "src/util.ts")
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(`{"name": "app", "exports": {"./util": "./src/util.ts"}}`), 0o644))
	resolve := NewResolver(app).For(api.PluginBuild{}) // would fail if asked

	for _, path := range []string{"react", "application", "@app/x"} {
		got, ok := resolve(api.OnResolveArgs{Path: path, ResolveDir: filepath.Join(app, "src"), Namespace: "file", Kind: api.ResolveJSImportStatement})

		assert.False(t, ok, "%s: %s", path, got)
	}
}

// An app imports a local package by its name, or a subpath it exports, as
// tsconfig.json's paths map them: a name the package's only starts is
// another package's. A local package reaches only its own files, and other
// local packages by their names.
func TestResolver_LocalPackages(t *testing.T) {
	app := localApp(t)
	packages := filepath.Join(filepath.Dir(app), "packages")
	tests := map[string]struct {
		from string // the importing module's folder, as a path on disk
		path string
		want string // a path on disk, "" for none
	}{
		"by its name":                        {path: "@acme/client", want: filepath.Join(packages, "client", "mod.ts")},
		"a subpath it exports":               {path: "@acme/client/http", want: filepath.Join(packages, "client", "http.ts")},
		"a name it only starts":              {path: "@acme/clientele"},
		"its own file":                       {from: filepath.Join(packages, "client"), path: "./state/a", want: filepath.Join(packages, "client", "state", "a.ts")},
		"another local package, by its name": {from: filepath.Join(packages, "client"), path: "@acme/api", want: filepath.Join(packages, "api", "mod.ts")},
		"another local package, by its path": {from: filepath.Join(packages, "client"), path: "../api/mod.ts"},
		"the app's root":                     {from: filepath.Join(packages, "client"), path: "/src/main.tsx"},
		"a file of the app":                  {from: filepath.Join(packages, "client"), path: "../../app/src/main.tsx"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.from == "" {
				tt.from = filepath.Join(app, "src")
			}

			got, ok, known := NewResolver(app).resolve(nil, api.OnResolveArgs{
				Path: tt.path, ResolveDir: tt.from, Namespace: "file", Kind: api.ResolveJSImportStatement,
			})

			require.True(t, known, "left to esbuild")
			if tt.want == "" {
				assert.False(t, ok, got)
				return
			}
			require.True(t, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A name that starts with a local package's, but that the package does not
// export, is left to esbuild, which may find it, as through a link in
// node_modules.
func TestResolver_LocalPackages_NotExported(t *testing.T) {
	app := localApp(t)

	_, _, known := NewResolver(app).resolve(nil, api.OnResolveArgs{
		Path: "@acme/client/state/a", ResolveDir: filepath.Join(app, "src"), Namespace: "file", Kind: api.ResolveJSImportStatement,
	})

	assert.False(t, known)
}

// One Resolver serves builds with other conditions, as makeMap's walk and its
// map with "development": esbuild's answer for one is not the other's.
func TestResolver_EsbuildByConditions(t *testing.T) {
	app := writeApp(t, "src/env.ts", "src/env.dev.ts", "src/main.ts")
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"),
		[]byte(`{"name": "app", "exports": {"./env": {"development": "./src/env.dev.ts", "default": "./src/env.ts"}}}`), 0o644))
	r := NewResolver(app)
	build := func(conditions []string, file string) api.PluginBuild {
		// low-level utility: esbuild's build, which answers the self-reference
		return api.PluginBuild{
			InitialOptions: &api.BuildOptions{Conditions: conditions},
			Resolve: func(string, api.ResolveOptions) api.ResolveResult {
				return api.ResolveResult{Path: filepath.Join(app, "src", file)}
			},
		}
	}
	args := api.OnResolveArgs{Path: "app/env", ResolveDir: filepath.Join(app, "src"), Namespace: "file", Kind: api.ResolveJSImportStatement}

	walked, ok := r.For(build(nil, "env.ts"))(args)
	require.True(t, ok)
	mapped, ok := r.For(build([]string{"development"}, "env.dev.ts"))(args)
	require.True(t, ok)

	assert.Equal(t, filepath.Join(app, "src", "env.ts"), walked)
	assert.Equal(t, filepath.Join(app, "src", "env.dev.ts"), mapped)
}

func TestResolver_CaseMismatch(t *testing.T) {
	app := writeApp(t, "src/App.tsx", "src/util.ts", "src/main.tsx", "lib/Pic.svg")
	manifest := `{"imports": {"#/*": "./src/*", "#lib/*": {"development": "./lib/*"}, "#app": "./src/app.tsx", "#dep": "preact"}}`
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(manifest), 0o644))
	r := NewResolver(app)
	tests := map[string]struct {
		path    string
		wantErr string
	}{
		"another case":             {path: "./app", wantErr: `imports "./app", but the file is App.tsx: write it in the same case`},
		"another case, with ext":   {path: "./APP.tsx", wantErr: `imports "./APP.tsx", but the file is App.tsx: write it in the same case`},
		"another case, by #/":      {path: "#/app.tsx", wantErr: `imports "#/app.tsx", but the file is App.tsx: write it in the same case`},
		"by #/, no extension":      {path: "#/app"},
		"another case, by #lib/":   {path: "#lib/pic.svg", wantErr: `imports "#lib/pic.svg", but the file is Pic.svg: write it in the same case`},
		"another case, by a #name": {path: "#app", wantErr: `imports "#app", but the file is App.tsx: write it in the same case`},
		"a package's #name":        {path: "#dep"},
		"a #name not declared":     {path: "#other"},
		"another case, by @/":      {path: "@/app", wantErr: `imports "@/app", but the file is App.tsx: write it in the same case`},
		"the same case":            {path: "./App"},
		"no such file in any case": {path: "./nothing"},
		"a package":                {path: "react"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := r.CaseMismatch(api.OnResolveArgs{Path: tt.path, ResolveDir: filepath.Join(app, "src"), Namespace: "file", Kind: api.ResolveJSImportStatement})

			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}
