package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/build"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/foalk-inc/udone/internal/tidy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scopePage is the docs' page whose rules TestScope holds udone to.
var scopePage = filepath.Join("..", "..", "web", "src", "docs", "Scope.tsx")

// scopeCase is an app on one side of a rule, and what udone does with it.
type scopeCase struct {
	app     map[string]string // its files, over scopeApp's
	beside  map[string]string // files beside the app, as of its local packages
	command string            // "tidy", or "build" after tidy; tidy if ""
	// wantErr are the words of the error udone stops with: the rule's, and
	// what to do. None for an app that works.
	wantErr []string
	want    func(t *testing.T, got scopeRun) // what more an app that works shows
}

// scopeRule is one rule of the Scope page: its cases, and the other tests that
// hold a side of it, as "dir.TestName" or "dir.TestName/subtest" with dir
// from the repository's root. Each such test asserts the rule's words, and
// what to do when it says to do something.
type scopeRule struct {
	cases    map[string]scopeCase
	pinnedBy []string
}

// scopeBoundary is the sentence of the Scope page that its rules go beyond.
const scopeBoundary = "udone resolves what the modules below src import, and nothing else"

// TestScope holds udone to the Scope page, "What udone does not do, and why":
// for each rule, an app just inside it works, and an app just outside it
// stops with an error that names the rule and says what to do. The rules are
// keyed by the page's own words, which must match it.
//
// A case marked "current behaviour" is what udone does today where it does
// not do what the page says, or stops with no rule: it is a question for the
// rules, not a promise.
func TestScope(t *testing.T) {
	rules := map[string]scopeRule{
		scopeBoundary: {
			cases: map[string]scopeCase{
				"a package src imports is resolved, and what it imports in turn": {
					app: map[string]string{"src/main.ts": `import { a } from "needs-shared-1"; console.log(a);`},
					want: func(t *testing.T, got scopeRun) {
						assert.Equal(t, []string{"needs-shared-1@^1.0.0"}, got.tidied.Added)
						assert.Equal(t, "shared@1.0.0/index.js", got.record.Imports["shared"])
					},
				},
				"a package only a style sheet @imports has its sheets fetched, not its JavaScript dependencies": {
					app: map[string]string{
						"package.json": `{"dependencies":{"themed":"^1.0.0"}}`,
						"src/main.ts":  `import "./main.css";`,
						"src/main.css": `@import "themed/theme.css";`,
					},
					want: func(t *testing.T, got scopeRun) {
						assert.FileExists(t, filepath.Join(got.tree, "themed", "theme.css"))
						assert.NotContains(t, string(got.lock), "shared@", "its dependencies ask for two versions of shared")
					},
				},
				"a package a module imports too has its dependencies resolved": {
					app: map[string]string{
						"package.json": `{"dependencies":{"themed":"^1.0.0"}}`,
						"src/main.ts":  `import "./main.css"; import { themed } from "themed"; console.log(themed);`,
						"src/main.css": `@import "themed/theme.css";`,
					},
					wantErr: []string{"no version of shared satisfies all that ask for it", "udone has one version of each package"},
				},
				"a module below src that no page loads is resolved": {
					app: map[string]string{
						"src/main.ts":   `console.log(1);`,
						"src/unused.ts": `import { plain } from "plain"; console.log(plain);`,
					},
					want: func(t *testing.T, got scopeRun) {
						assert.Equal(t, []string{"plain@^1.0.0"}, got.tidied.Added)
					},
				},
			},
			pinnedBy: []string{
				"internal/tidy.TestTidy_LeftOut", // a devDependency nothing in src mentions is left alone
			},
		},
		"A package's install script does not run.": {
			cases: map[string]scopeCase{
				"a package with an install script is used as published, and js.lock marks it": {
					app: map[string]string{"src/main.ts": `import { setUp } from "postinstalled"; console.log(setUp);`},
					want: func(t *testing.T, got scopeRun) {
						assert.Contains(t, got.record.Imports, "postinstalled")
						assert.Contains(t, string(got.lock), `"scripts": true`)
						assert.NoFileExists(t, filepath.Join(got.tree, "postinstalled", "ran"))
					},
				},
				"a package that builds itself when installed stops on the file it lacks, and says it has a script": {
					app:     map[string]string{"src/main.ts": `import { native } from "native"; console.log(native);`},
					wantErr: []string{`Could not resolve "native"`, "native makes files with an install script, which udone does not run"},
				},
			},
		},
		"udone runs no build plugin but its own.": {
			cases: map[string]scopeCase{
				"a plugin of udone's own works": {
					app: map[string]string{
						"package.json": `{"udone":{"plugins":["commonjs"]}}`,
						"src/main.ts":  `import { cjs } from "cjs"; console.log(cjs);`,
					},
				},
				"a Vite plugin in udone.plugins stops": {
					app:     map[string]string{"package.json": `{"udone":{"plugins":["vite-plugin-pwa"]}}`},
					wantErr: []string{`unknown plugin "vite-plugin-pwa" in udone.plugins`, "udone runs only its own plugins, which are:", "tailwind"},
				},
			},
			pinnedBy: []string{
				"internal/tidy.TestTidy_ViteTool", // an import of a Vite package stops tidy
			},
		},
		"An import names a package, or a file of the app.": {
			cases: map[string]scopeCase{
				"an import of node:fs stops": {
					app:     map[string]string{"src/main.ts": `import { readFileSync } from "node:fs"; console.log(readFileSync);`},
					wantErr: []string{`src/main.ts:1: imports "node:fs", which udone cannot resolve`},
				},
				"an import of another name with a colon stops alike": {
					app:     map[string]string{"src/main.ts": `import { registerSW } from "virtual:pwa-register"; console.log(registerSW);`},
					wantErr: []string{`src/main.ts:1: imports "virtual:pwa-register", which udone cannot resolve`},
				},
				// fs is a name npm could have, so the app's import of it is
				// asked of npm.
				"an import of fs from the app is asked of npm": {
					app:     map[string]string{"src/main.ts": `import { readFileSync } from "fs"; console.log(readFileSync);`},
					wantErr: []string{`imports "fs": npm has no package fs`},
				},
				"a package's import of fs stops": {
					app:     map[string]string{"src/main.ts": `import { nodeish } from "nodeish"; console.log(nodeish);`},
					wantErr: []string{`Could not resolve "fs"`},
				},
			},
			pinnedBy: []string{
				"internal/importmap.TestMake_BrowserFalse/a_require", // what a package's browser field maps to false is no import
				"internal/tidy.TestTidy_RegistryImport",              // npm: and jsr: say what to import and declare instead
			},
		},
		// Nothing in an app's source for udone to stop on: udone has no
		// server side, and check reports no rule that a linter has.
		"An app has no Server Components or Server Functions.": {},
		"Pages are not rendered on the server.":                {},
		"udone check has no lint rules a linter already has.":  {},
		"An app has one version of each package.": {
			cases: map[string]scopeCase{
				"packages that ask for one version share it": {
					app: map[string]string{"src/main.ts": `import { a } from "needs-shared-1"; import { b } from "also-needs-shared-1"; console.log(a, b);`},
				},
				"packages that ask for two versions stop tidy": {
					app:     map[string]string{"src/main.ts": `import { a } from "needs-shared-1"; import { b } from "needs-shared-2"; console.log(a, b);`},
					wantErr: []string{"no version of shared satisfies all that ask for it", "udone has one version of each package", "needs-shared-1", "needs-shared-2"},
				},
			},
		},
		"An app uses one runtime framework.": {
			cases: map[string]scopeCase{
				"one runtime plugin compiles the app's JSX for it": {
					app: map[string]string{
						"package.json": `{"udone":{"plugins":["preact"]}}`,
						"src/main.tsx": `import { render } from "preact"; render(<p />);`,
					},
					want: func(t *testing.T, got scopeRun) {
						assert.Contains(t, got.record.Imports, "preact/jsx-dev-runtime")
					},
				},
			},
			pinnedBy: []string{
				"internal/importmap.TestRuntime/two_runtimes",                                   // two in udone.plugins stop
				"internal/importmap.TestMake_RuntimeImports/another_framework_than_the_runtime", // a module importing another stops
				"internal/importmap.TestMake_PreactCompat",                                      // with preact-compat, React's imports go to Preact
			},
		},
		"A package's code is read as a browser reads it.": {
			cases: map[string]scopeCase{
				"a package's ES modules work": {
					app: map[string]string{"src/main.ts": `import { plain } from "plain"; console.log(plain);`},
				},
				"a package's module that imports a style sheet stops": {
					app:     map[string]string{"src/main.ts": `import { styled } from "styled"; console.log(styled);`},
					wantErr: []string{`imports "./style.css", a .css file of a package, which a browser cannot load as a module`},
				},
			},
			pinnedBy: []string{
				"internal/importmap.TestMake_PackageStyleSheet",             // the app's style sheet loads a package's
				"internal/importmap.TestMake_PackageStyleSheet_Unsupported", // a CSS module, a sheet that @imports another package's
				"internal/importmap.TestMake_BrowserFalse/an_import",        // a module its browser field maps to false
			},
		},
		"A CSS module is plain CSS.": {
			cases: map[string]scopeCase{
				"a CSS module that composes from a class of its own builds": {
					app: map[string]string{
						"src/main.ts":         `import styles from "./card.module.css"; console.log(styles);`,
						"src/card.module.css": `.base { color: red; } .card { composes: base; }`,
					},
					command: "build",
				},
				"a CSS module that uses Tailwind stops build": {
					app: map[string]string{
						"package.json":        `{"devDependencies":{"tailwindcss":"^4.0.0"},"udone":{"plugins":["tailwind"]}}`,
						"src/main.ts":         `import styles from "./card.module.css"; console.log(styles);`,
						"src/card.module.css": `@import "tailwindcss"; .card { color: red; }`,
					},
					command: "build",
					wantErr: []string{"a CSS module that uses Tailwind is not supported", "use Tailwind in a plain style sheet"},
				},
				"a CSS module that composes from another file stops build": {
					app: map[string]string{
						"src/main.ts":         `import styles from "./card.module.css"; console.log(styles);`,
						"src/card.module.css": `.card { composes: base from "./base.module.css"; }`,
						"src/base.module.css": `.base { color: red; }`,
					},
					command: "build",
					wantErr: []string{"composes from another file is not supported", "compose from a class of the same CSS module"},
				},
			},
		},
		"What the page loads is below src.": {
			cases: map[string]scopeCase{
				"#/ and relative imports work": {
					app: map[string]string{
						"package.json": `{"imports":{"#/*":"./src/*"}}`,
						"src/main.ts":  `import { a } from "#/lib/a.ts"; import { b } from "./lib/b.ts"; console.log(a, b);`,
						"src/lib/a.ts": `export const a = 1;`,
						"src/lib/b.ts": `export const b = 1;`,
					},
				},
				"an import of a file outside src stops": {
					app: map[string]string{
						"src/main.ts": `import { a } from "../lib/a.ts"; console.log(a);`,
						"lib/a.ts":    `export const a = 1;`,
					},
					command: "build",
					wantErr: []string{`imports "../lib/a.ts", which is outside src`, "only what is under src is served"},
				},
			},
			pinnedBy: []string{
				"internal/tidy.TestTidy_FromSrc",        // @/ works
				"internal/tidy.TestTidy_Alias",          // ~/ stops tidy
				"internal/tidy.TestTidy_AppImportsTest", // an import of a test stops
			},
		},
		"udone compiles TypeScript, JSX and CSS.": {
			cases: map[string]scopeCase{
				"TypeScript, JSX and CSS work": {
					app: map[string]string{
						"src/main.tsx": `import "./main.css"; const n: number = 1; console.log(<p>{n}</p>);`,
						"src/main.css": `p { color: red; }`,
					},
				},
			},
			pinnedBy: []string{
				"internal/importmap.TestWalkApp_NoSuchFile/a_Sass_sheet", // an import of a .scss file stops
			},
		},
		"package.json names a package by an npm range, jsr:, file: or a git host.": {
			cases: map[string]scopeCase{
				"an npm range works": {
					app: map[string]string{
						"package.json": `{"dependencies":{"plain":"^1.0.0"}}`,
						"src/main.ts":  `import { plain } from "plain"; console.log(plain);`,
					},
				},
				"a local package of modules, beside the app, works": {
					app: map[string]string{
						"package.json": `{"dependencies":{"ui":"file:../ui"}}`,
						"src/main.ts":  `import { button } from "ui"; console.log(button);`,
					},
					beside: map[string]string{
						"ui/package.json": `{"name":"ui","exports":{".":"./mod.ts"}}`,
						"ui/mod.ts":       `export const button = 1;`,
					},
				},
				"an image in a local package stops": {
					app: map[string]string{
						"package.json": `{"dependencies":{"ui":"file:../ui"}}`,
						"src/main.ts":  `import { logo } from "ui"; console.log(logo);`,
					},
					beside: map[string]string{
						"ui/package.json": `{"name":"ui","exports":{".":"./mod.ts"}}`,
						"ui/mod.ts":       `import logo from "./logo.svg"; export { logo };`,
						"ui/logo.svg":     `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
					},
					command: "build",
					wantErr: []string{"an asset inside a local package", "#251", "keep the file in the app, below src"},
				},
			},
			pinnedBy: []string{
				"internal/tidy.TestTidy_JSR",                                          // jsr: works
				"internal/tidy.TestTidy_GitPackages",                                  // a git host works
				"internal/npm.TestClient_Resolve_Workspace",                           // a workspace range stops
				"internal/npm.TestParseManifest_Invalid/npm_alias_of_another_package", // an npm alias stops
			},
		},
	}

	t.Run("the rules are the page's", func(t *testing.T) {
		page, err := os.ReadFile(scopePage)
		require.NoError(t, err)
		onPage := []string{}
		for _, m := range regexp.MustCompile(`rule: "([^"]+)"`).FindAllSubmatch(page, -1) {
			onPage = append(onPage, string(m[1]))
		}
		text := regexp.MustCompile(`<[^>]+>`).ReplaceAllString(string(page), "") // its words, not its markup
		if strings.Contains(strings.Join(strings.Fields(text), " "), scopeBoundary) {
			onPage = append(onPage, scopeBoundary)
		}
		tested := []string{}
		for rule := range rules {
			tested = append(tested, rule)
		}
		assert.ElementsMatch(t, onPage, tested, "a rule on %s, in its words, and its cases here", scopePage)
	})
	t.Run("the tests that pin a rule are there", func(t *testing.T) {
		for _, r := range rules {
			for _, pin := range r.pinnedBy {
				dir, test, _ := strings.Cut(pin, ".")
				test, _, _ = strings.Cut(test, "/")
				assert.True(t, declares(t, filepath.Join("..", "..", filepath.FromSlash(dir)), test), "%s has no %s", dir, test)
			}
		}
	})

	registry := scopeRegistry(t, map[string]map[string]string{
		"plain@1.0.0":  esModule("plain", "1.0.0", nil, `export const plain = 1;`),
		"shared@1.0.0": esModule("shared", "1.0.0", nil, `export const shared = 1;`),
		"shared@2.0.0": esModule("shared", "2.0.0", nil, `export const shared = 2;`),
		"needs-shared-1@1.0.0": esModule("needs-shared-1", "1.0.0", map[string]string{"shared": "^1.0.0"},
			`import { shared } from "shared"; export const a = shared;`),
		"also-needs-shared-1@1.0.0": esModule("also-needs-shared-1", "1.0.0", map[string]string{"shared": "^1.0.0"},
			`import { shared } from "shared"; export const b = shared;`),
		"needs-shared-2@1.0.0": esModule("needs-shared-2", "1.0.0", map[string]string{"shared": "^2.0.0"},
			`import { shared } from "shared"; export const b = shared;`),
		"postinstalled@1.0.0": {
			"package.json": `{"name":"postinstalled","version":"1.0.0","type":"module","exports":"./index.js",
				"scripts":{"postinstall":"node -e \"require('fs').writeFileSync('ran','')\""}}`,
			"index.js": `export const setUp = 1;`,
		},
		"native@1.0.0": { // what its install script builds is not in its archive
			"package.json": `{"name":"native","version":"1.0.0","main":"build/index.js","scripts":{"install":"node-gyp rebuild"}}`,
			"binding.gyp":  `{}`,
		},
		"themed@1.0.0": { // a command-line tool too, as shadcn is, whose dependencies conflict
			"package.json": `{"name":"themed","version":"1.0.0","type":"module","exports":{".":"./index.js","./theme.css":"./theme.css"},
				"dependencies":{"needs-shared-1":"^1.0.0","needs-shared-2":"^1.0.0"}}`,
			"index.js":  `import { a } from "needs-shared-1"; import { b } from "needs-shared-2"; export const themed = [a, b];`,
			"theme.css": `p { color: red; }`,
		},
		"nodeish@1.0.0": esModule("nodeish", "1.0.0", nil, `import { readFileSync } from "fs"; export const nodeish = readFileSync;`),
		"styled@1.0.0": {
			"package.json": `{"name":"styled","version":"1.0.0","type":"module","exports":"./index.js"}`,
			"index.js":     `import "./style.css"; export const styled = 1;`,
			"style.css":    `p { color: red; }`,
		},
		"cjs@1.0.0": {
			"package.json": `{"name":"cjs","version":"1.0.0","main":"index.js"}`,
			"index.js":     `exports.cjs = 1;`,
		},
		"preact@10.0.0": {
			"package.json": `{"name":"preact","version":"10.0.0","type":"module","exports":{
				".":"./index.js","./jsx-runtime":"./jsx-runtime.js","./jsx-dev-runtime":"./jsx-runtime.js"}}`,
			"index.js":       `export const render = () => {};`,
			"jsx-runtime.js": `export const jsx = () => {}, jsxs = jsx, jsxDEV = jsx, Fragment = 1;`,
		},
		"tailwindcss@4.0.0": {
			"package.json": `{"name":"tailwindcss","version":"4.0.0","exports":{".":"./index.css"}}`,
			"index.css":    ``,
		},
	})
	for rule, r := range rules {
		for name, tt := range r.cases {
			t.Run(rule+"/"+name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				files := map[string]string{
					"app/package.json": `{}`,
					"app/index.html":   `<html><head><!-- importmap --></head><script type="module" src="/src/main.ts"></script></html>`,
					"app/src/main.ts":  `console.log(1);`,
				}
				if _, ok := tt.app["src/main.tsx"]; ok {
					delete(files, "app/src/main.ts")
					files["app/index.html"] = strings.Replace(files["app/index.html"], "main.ts", "main.tsx", 1)
				}
				for name, content := range tt.app {
					files["app/"+name] = content
				}
				for name, content := range tt.beside {
					files[name] = content
				}
				app := filepath.Join(apptest.App(t, files), "app")

				got, err := udoneScope(ctx, t, registry, app, tt.command == "build")

				if len(tt.wantErr) > 0 {
					require.Error(t, err)
					for _, words := range tt.wantErr {
						assert.ErrorContains(t, err, words)
					}
					return
				}
				require.NoError(t, err)
				if tt.want != nil {
					tt.want(t, got)
				}
			})
		}
	}
}

// declares is whether a test file in dir declares the function test.
func declares(tb testing.TB, dir, test string) bool {
	tb.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	require.NoError(tb, err)
	for _, name := range names {
		content, err := os.ReadFile(name)
		require.NoError(tb, err)
		if strings.Contains(string(content), "\nfunc "+test+"(") {
			return true
		}
	}
	return false
}

// scopeRun is what udone made of an app.
type scopeRun struct {
	tidied tidy.Result
	lock   []byte            // js.lock
	tree   string            // the packages, unpacked
	record *importmap.Record // js.importmap.json
}

// udoneScope does to app what udone tidy does, and then udone build if
// build, as run does them, but against registry, and with no Tailwind
// executable. The lock is resolved anew after tidy, as tidy's own is read
// from the default registry.
func udoneScope(ctx context.Context, t *testing.T, registry, app string, andBuild bool) (scopeRun, error) {
	client := npmtest.Client(t, registry)
	content, err := os.ReadFile(filepath.Join(app, "package.json"))
	require.NoError(t, err)
	declared, err := npm.ParseManifest(content)
	if err != nil {
		return scopeRun{}, err
	}
	if _, err := importmap.Runtime(declared.Udone.Plugins); err != nil {
		return scopeRun{}, err
	}
	development, err := compilerFor(declared, nil, false, "")
	if err != nil {
		return scopeRun{}, err
	}
	production, err := compilerFor(declared, nil, true, "")
	if err != nil {
		return scopeRun{}, err
	}
	tools, err := declared.NotLocked(nil)
	if err != nil {
		return scopeRun{}, err
	}
	got := scopeRun{}
	if got.tidied, err = tidy.Tidy(ctx, development, client, app, content, nil, tools); err != nil {
		return scopeRun{}, err
	}
	if declared, err = npm.ParseManifest(got.tidied.Manifest); err != nil {
		return scopeRun{}, err
	}
	sheetsOnly, err := tidy.SheetsOnly(app, declared)
	if err != nil {
		return scopeRun{}, err
	}
	declared = declared.Without(got.tidied.LeftOut).ForSheets(sheetsOnly)
	if err := declared.CheckAliases(); err != nil {
		return scopeRun{}, err
	}
	var packages []npm.Package
	if packages, got.lock, err = client.Resolve(ctx, declared.Reqs(), nil, false); err != nil {
		return scopeRun{}, err
	}
	cache := t.TempDir()
	got.tree = filepath.Join(cache, "tree")
	if err := client.Fetch(ctx, cache, got.tree, packages); err != nil {
		return scopeRun{}, err
	}
	if got.record, err = importmap.Make(ctx, development, production, app, got.tree, packages, declared.JSR(), declared.Udone.Plugins); err != nil {
		return scopeRun{}, err
	}
	if !andBuild {
		return got, nil
	}
	got.record.Lock = importmap.LockID(got.lock)
	_, err = importmap.Write(filepath.Join(app, "js.importmap.json"), got.record)
	require.NoError(t, err)
	_, err = build.Build(ctx, build.Options{
		Compiler: production, AppDir: app, OutDir: filepath.Join(app, "dist"), PkgDir: got.tree, LockID: got.record.Lock,
		Plugins: declared.Udone.Plugins, Locked: packages, JSR: declared.JSR(),
	})
	return got, err
}

// esModule is the files of a package of one ES module, index.js, which says
// code, and of deps.
func esModule(name, version string, deps map[string]string, code string) map[string]string {
	manifest, _ := json.Marshal(map[string]any{
		"name": name, "version": version, "type": "module", "exports": "./index.js", "dependencies": deps,
	})
	return map[string]string{"package.json": string(manifest), "index.js": code}
}

// scopeRegistry publishes packages, "name@version" -> its files, as npm's
// registry does, with the dependencies and scripts of their package.json, and
// returns its URL.
func scopeRegistry(tb testing.TB, packages map[string]map[string]string) string {
	tb.Helper()
	versions := map[string]map[string]any{} // name -> version -> its document
	latest := map[string]string{}
	for id, files := range packages {
		name, version, _ := strings.Cut(id, "@")
		var m struct {
			Dependencies map[string]string `json:"dependencies"`
			Scripts      map[string]string `json:"scripts"`
		}
		require.NoError(tb, json.Unmarshal([]byte(files["package.json"]), &m))
		p, _ := npmtest.Package(tb, name, version, files)
		if versions[name] == nil {
			versions[name] = map[string]any{}
		}
		versions[name][version] = map[string]any{
			"name": name, "version": version, "dependencies": m.Dependencies, "scripts": m.Scripts,
			"dist": map[string]string{"tarball": p.Dist.Tarball, "integrity": p.Dist.Integrity},
		}
		if all := []string{latest[name], version}; slices.Max(all) == version {
			latest[name] = version
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if versions[name] == nil {
			http.NotFound(w, r)
			return
		}
		assert.NoError(tb, json.NewEncoder(w).Encode(map[string]any{
			"name": name, "versions": versions[name], "dist-tags": map[string]string{"latest": latest[name]},
		}))
	}))
	tb.Cleanup(server.Close)
	return server.URL + "/"
}
