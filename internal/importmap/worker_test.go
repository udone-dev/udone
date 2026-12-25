package importmap_test

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkerBundler_Bundle(t *testing.T) {
	greet, _ := npmtest.Package(t, "greet", "1.0.0", map[string]string{
		"package.json": `{"name":"greet","version":"1.0.0","type":"module","exports":{"development":"./dev.js","default":"./prod.js"}}`,
		"dev.js":       `import { word } from "word"; export const hello = "development " + word;`,
		"prod.js":      `/*! greet's license */ import { word } from "word"; export const hello = "production " + word;`,
	})
	word, _ := npmtest.Package(t, "word", "1.0.0", map[string]string{
		"package.json": `{"name":"word","version":"1.0.0","main":"index.js"}`,
		"index.js":     `exports.word = process.env.NODE_ENV + process.env.OTHER;`, // CommonJS
	})
	packages := []npm.Package{greet, word}
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, packages))
	app := apptest.App(t, map[string]string{
		"src/w.ts":      `import { hello } from "greet"; import { n } from "./util.ts"; self.postMessage(hello + n);`,
		"src/util.ts":   `export const n: number = 41;`,
		"src/styled.ts": `import "./a.css.js";`,
		"src/lost.ts":   `import "nowhere";`,
		"src/out.ts":    `import "../../out.ts";`,
		"src/bad.ts":    `const = 1;`,
	})
	tests := map[string]struct {
		file       string
		production bool
		want       []string
		wantNot    []string
		wantLegal  string
		wantErr    string
	}{
		"in development": {
			file:    "src/w.ts",
			want:    []string{`"development "`, `n = 41`, `globalThis.process??={env:{NODE_ENV:"development"}}`, "sourceMappingURL=data:"},
			wantNot: []string{`"production "`, `from "`, "process.env.NODE_ENV"},
		},
		"in production": {
			file: "src/w.ts", production: true,
			want:      []string{`"production "`, `NODE_ENV:"production"`},
			wantNot:   []string{`"development "`, `from"`, "sourceMappingURL", "license"},
			wantLegal: "greet's license",
		},
		"a style sheet":                {file: "src/styled.ts", wantErr: `src/styled.ts:1: imports "./a.css.js": a worker has no page to style`},
		"a path out of the app":        {file: "src/out.ts", wantErr: `src/out.ts:1: imports "../../out.ts", which is not a file of the app`},
		"a script that does not parse": {file: "src/bad.ts", wantErr: `Expected identifier but found "="`},
		"a package not locked":         {file: "src/lost.ts", wantErr: `Could not resolve "nowhere"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex // esbuild loads modules at once
			var modules []string
			bundler := &importmap.WorkerBundler{
				Compiler: jsx.Compiler{Production: tt.production}, AppDir: app, PkgDir: tree, Packages: packages, Production: tt.production,
				Module: func(name, code string) (string, error) {
					mu.Lock()
					defer mu.Unlock()
					modules = append(modules, name)
					return code, nil
				},
			}

			made, err := bundler.Bundle(t.Context(), tt.file)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			for _, w := range tt.want {
				assert.Contains(t, made.Code, w)
			}
			for _, w := range tt.wantNot {
				assert.NotContains(t, made.Code, w)
			}
			assert.Contains(t, made.Legal, tt.wantLegal)
			assert.ElementsMatch(t, []string{"src/w.ts", "src/util.ts"}, modules, "only the app's modules are readied")
		})
	}
}

// A module at a URL stays an import: a worker can load it as the page does.
func TestWorkerBundler_Bundle_URL(t *testing.T) {
	app := apptest.App(t, map[string]string{"src/w.ts": `import { x } from "https://example.test/x.js"; self.postMessage(x);`})
	bundler := &importmap.WorkerBundler{
		Compiler: jsx.Compiler{}, AppDir: app, PkgDir: t.TempDir(), Module: func(_, code string) (string, error) { return code, nil },
	}

	made, err := bundler.Bundle(t.Context(), "src/w.ts")

	require.NoError(t, err)
	assert.Contains(t, made.Code, `from "https://example.test/x.js"`)
}

// With preact-compat, a worker's react is Preact, as the page's is.
func TestWorkerBundler_Bundle_PreactCompat(t *testing.T) {
	preact, _ := npmtest.Package(t, "preact", "10.0.0", map[string]string{
		"package.json":    `{"name":"preact","version":"10.0.0","type":"module","exports":{"./compat":"./compat/index.js"}}`,
		"compat/index.js": `export const version = "from preact";`,
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, []npm.Package{preact}))
	app := apptest.App(t, map[string]string{"src/w.ts": `import { version } from "react"; self.postMessage(version);`})
	bundler := &importmap.WorkerBundler{
		Compiler: jsx.Compiler{}, AppDir: app, PkgDir: tree, Packages: []npm.Package{preact}, Plugins: []string{importmap.PreactCompatPlugin},
		Module: func(_, code string) (string, error) { return code, nil },
	}

	made, err := bundler.Bundle(t.Context(), "src/w.ts")

	require.NoError(t, err)
	assert.Contains(t, made.Code, "from preact")
}

// A file that a package's module loads from beside itself is not beside the
// bundle, which the user hears of, unless the bundle left out what loads it.
func TestWorkerBundler_Bundle_FileBeside(t *testing.T) {
	db, _ := npmtest.Package(t, "db", "1.0.0", map[string]string{
		"package.json": `{"name":"db","version":"1.0.0","type":"module","sideEffects":false,"main":"index.js"}`,
		"index.js":     `export const wasm = () => new URL("./db.wasm", import.meta.url); export const n = 1;`,
		"db.wasm":      "wasm",
	})
	cache := t.TempDir()
	tree := filepath.Join(cache, "tree")
	require.NoError(t, npmtest.Client(t, "").Fetch(t.Context(), cache, tree, []npm.Package{db}))
	app := apptest.App(t, map[string]string{
		"src/w.ts":      `import { wasm } from "db"; self.postMessage(wasm().href);`,
		"src/unused.ts": `import { n } from "db"; self.postMessage(n);`,
	})
	bundler := &importmap.WorkerBundler{
		Compiler: jsx.Compiler{}, AppDir: app, PkgDir: tree, Packages: []npm.Package{db}, Module: func(_, code string) (string, error) { return code, nil },
	}

	loads, err := bundler.Bundle(t.Context(), "src/w.ts")
	require.NoError(t, err)
	unused, err := bundler.Bundle(t.Context(), "src/unused.ts")
	require.NoError(t, err)

	require.Len(t, loads.Warnings, 1)
	assert.Contains(t, loads.Warnings[0], "worker src/w.ts: db/index.js loads ./db.wasm from beside itself")
	assert.Empty(t, unused.Warnings)
}
