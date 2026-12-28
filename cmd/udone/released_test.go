package main

import (
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	viteEnvWarning          = `warning: udone.plugins: udone does what the vite-env plugin did with no plugin since 0.6.1 (a module reads import.meta.env as Vite defines it); take "vite-env" out of it`
	viteGlobWarning         = `warning: udone.plugins: udone does what the vite-glob plugin did with no plugin since 0.6.1 (a module calls import.meta.glob as Vite defines it); take "vite-glob" out of it`
	oldExperimentWarning    = `warning: udone.experiments: "prerender" is no experiment since udone 0.8.0, whose build prerenders every app: remove it`
	oldPrerenderListWarning = "warning: " + prerenderWarning
)

// TestReleased runs check, build and tidy on apps that released versions of
// udone wrote. Each directory of testdata/released is a version, and holds an
// app of its udone new for each template named, tidied by that same version:
// v0.1.0's stand for 0.2 and 0.3 too, which wrote the same bytes. In those of
// 0.4 to 0.7, package.json and src/main.tsx were first given the settings of
// the time. An app may not be changed to make the test pass: that is a break
// for whoever has one like it.
//
// It needs the packages and chrome-headless-shell, from udone's cache or
// fetched, and is skipped without them, but in CI, where that would hide what
// it is to find.
func TestReleased(t *testing.T) {
	tests := map[string]struct {
		// The breaks of 0.5.0, in its changelog. broken is what tidy says of
		// the app as it was written, and buildSays what build says, which
		// fails too if buildFails. migrate are the changes to package.json,
		// old and new, that the changelog asks for: the rest runs with them.
		broken     string
		buildSays  string
		buildFails bool
		migrate    []string

		// typeErrors is a part of what check finds, or empty for nothing.
		typeErrors string
		warnings   []string // of check, build and tidy each
		notes      []string // what tidy says is to be removed
		heading    string   // on the page build prerenders
	}{
		"v0.1.0/react": {
			broken:    "to compile JSX for React (a runtime)\nTurn them on in package.json:\n  \"udone\": { \"plugins\": [\"commonjs\", \"react\"] }",
			buildSays: `warning: the app imports "react" with no runtime plugin on`,
			migrate:   []string{`"commonjs"`, `"commonjs", "react"`},
			// The template had no @types/react before 0.4.0, nor udone a
			// check before 0.5.0.
			typeErrors: "Could not find a declaration file for module 'react'",
			heading:    "udone + React: no bundle",
		},
		"v0.1.0/solid": {
			broken:    "to compile JSX with Solid's compiler (a runtime)\nTurn them on in package.json:\n  \"udone\": { \"plugins\": [\"solid\"] }",
			buildSays: `warning: the app imports "@solidjs/web" with no runtime plugin on`,
			migrate:   []string{`"private": true,`, `"private": true, "udone": { "plugins": ["solid"] },`},
			heading:   "udone: no bundle",
		},
		"v0.4.0/react": {
			broken:     `the react-refresh plugin works on the react runtime; udone.plugins needs "react" too`,
			buildSays:  `the react-refresh plugin works on the react runtime; udone.plugins needs "react" too`,
			buildFails: true,
			migrate:    []string{"\"ts-resolve\",\n      \"css-import\"", `"react"`},
			warnings:   []string{viteEnvWarning},
			notes: []string{
				"udone no longer reads udone.compilerOptions in package.json; remove it",
				"udone no longer reads udone.tsconfig in package.json; remove it",
			},
			heading: "production",
		},
		"v0.5.0/react": {warnings: []string{oldExperimentWarning, oldPrerenderListWarning, viteEnvWarning}, heading: "production"},
		"v0.6.0/react": {warnings: []string{viteEnvWarning, viteGlobWarning}, heading: "production"},
		"v0.7.0/react": {warnings: []string{oldExperimentWarning, oldPrerenderListWarning}, heading: "udone + React"},
		"v0.8.0/react": {heading: "udone + React"},
		"v0.8.0/solid": {heading: "udone"},
		"v0.9.0/react": {heading: "udone + React"},
		"v0.9.0/solid": {heading: "udone"},
	}
	kept, err := filepath.Glob("testdata/released/*/*")
	require.NoError(t, err)
	for i, dir := range kept {
		rel, err := filepath.Rel("testdata/released", dir)
		require.NoError(t, err)
		kept[i] = filepath.ToSlash(rel)
	}
	require.ElementsMatch(t, slices.Collect(maps.Keys(tests)), kept, "each app of testdata/released has a case here")

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := t.TempDir()
			require.NoError(t, os.CopyFS(app, os.DirFS(filepath.Join("testdata", "released", filepath.FromSlash(name)))))
			read := func(file string) string {
				t.Helper()
				content, err := os.ReadFile(filepath.Join(app, filepath.FromSlash(file)))
				require.NoError(t, err)
				return string(content)
			}
			manifest, lock, record := read("package.json"), read("js.lock"), read("js.importmap.json")
			want, err := importmap.Read(filepath.Join(app, "js.importmap.json"))
			require.NoError(t, err)

			if tt.migrate != nil {
				_, _, err := runUdone(t, "tidy", app)
				require.ErrorContains(t, err, tt.broken)
				_, stderr, err := runUdone(t, "build", app)
				if tt.buildFails {
					require.ErrorContains(t, err, tt.buildSays)
				} else {
					require.NoError(t, err)
					assert.Contains(t, stderr, tt.buildSays)
				}
				manifest = strings.NewReplacer(tt.migrate...).Replace(manifest)
				require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(manifest), 0o644))
				_, _, err = runUdone(t, "tidy", app)
				require.NoError(t, err)
			}

			stdout, stderr, err := runUdone(t, "check", app)
			if tt.typeErrors == "" {
				require.NoError(t, err)
				assert.Empty(t, stdout)
			} else {
				require.ErrorIs(t, err, errReported)
				assert.Contains(t, stdout, tt.typeErrors)
			}
			assert.Equal(t, tt.warnings, warningLines(stderr))

			_, stderr, err = runUdone(t, "build", app)
			require.NoError(t, err)
			assert.Equal(t, tt.warnings, warningLines(stderr))
			assert.Contains(t, read("dist/index.html"), "<h1>"+tt.heading+"</h1>", "the app runs in a browser")

			stdout, stderr, err = runUdone(t, "tidy", app)
			require.NoError(t, err)
			assert.Equal(t, tt.warnings, warningLines(stderr))
			var notes []string
			for line := range strings.Lines(stdout) {
				if strings.Contains(line, "remove it") {
					notes = append(notes, strings.TrimSpace(line))
				}
			}
			assert.Equal(t, tt.notes, notes)
			assert.Equal(t, manifest, read("package.json"))
			assert.Equal(t, lock, read("js.lock"), "the app keeps the packages it was locked to")
			if tt.migrate == nil {
				assert.Equal(t, record, read("js.importmap.json"))
				return
			}
			// The same files with the same hashes, for the plugins now on.
			declared, err := npm.ParseManifest([]byte(manifest))
			require.NoError(t, err)
			want.Plugins = slices.Sorted(slices.Values(declared.Udone.Plugins))
			want.Production.Fetch = slices.Sorted(maps.Keys(want.Production.Requires)) // since 0.4.0
			got, err := importmap.Read(filepath.Join(app, "js.importmap.json"))
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

// TestReleased_Newest fails until the newest release of CHANGELOG.md has an
// app in testdata/released.
func TestReleased_Newest(t *testing.T) {
	changelog, err := os.ReadFile(filepath.Join("..", "..", "CHANGELOG.md"))
	require.NoError(t, err)
	newest := regexp.MustCompile(`(?m)^## \[(v\d+\.\d+)\.\d+\]`).FindSubmatch(changelog)
	require.NotNil(t, newest)

	apps, err := filepath.Glob("testdata/released/" + string(newest[1]) + ".*/*")

	require.NoError(t, err)
	assert.NotEmpty(t, apps, `CHANGELOG.md has %[1]s, and testdata/released no app of it. Write one, and give it a case in TestReleased:
  go run ./cmd/udone new -template react cmd/udone/testdata/released/%[1]s.0/react`, newest[1])
}

// runUdone runs the udone command on app, with this test's binary as udonels,
// and returns what it wrote. But in CI, it skips the test without a browser,
// or the packages.
func runUdone(t *testing.T, command, app string) (stdout, stderr string, err error) {
	t.Helper()
	exe, exeErr := os.Executable()
	require.NoError(t, exeErr)
	t.Setenv("UDONELS", exe)
	t.Setenv("UDONE_TEST_UDONELS_CHECK", "1")
	maySkip := os.Getenv("CI") == ""
	if command == "build" && maySkip {
		require.NoError(t, browsertest.Launch(t).Stop()) // only to skip the test without one
	}
	wasm, _ := wasmtest.Paths(t)
	t.Setenv("UDONE_WASM", wasm)
	cfg, parseErr := parse([]string{command, "-cache", browsertest.Cache(t), app}, os.Stderr)
	require.NoError(t, parseErr)

	stdout = captureOutput(t, &os.Stdout, func() {
		stderr = captureStderr(t, func() { err = run(t.Context(), cfg, slog.New(slog.DiscardHandler)) })
	})

	if browsertest.Unreachable(err) && maySkip {
		t.Skip(err)
	}
	return stdout, stderr, err
}

// warningLines are the warnings of stderr, in order.
func warningLines(stderr string) []string {
	var lines []string
	for line := range strings.Lines(stderr) {
		if strings.HasPrefix(line, "warning: ") {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}
