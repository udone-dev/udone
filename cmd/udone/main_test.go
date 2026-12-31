package main

import (
	"flag"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/testrun"
	"github.com/foalk-inc/udone/internal/wasm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompilerFor(t *testing.T) {
	h := &wasm.Helper{}
	tests := map[string]struct {
		deps       map[string]string
		plugins    []string
		production bool
		want       compiler
		wantErr    string
	}{
		"solid":             {plugins: []string{"solid"}, want: h.Development("dev.pack")},
		"solid, production": {plugins: []string{"solid"}, production: true, want: h.Production()},
		"react":             {plugins: []string{"react"}, want: jsx.Compiler{ImportSource: "react"}},
		"react, production": {plugins: []string{"react"}, production: true, want: jsx.Compiler{ImportSource: "react", Production: true}},
		"preact":            {plugins: []string{"preact", "preact-compat"}, want: jsx.Compiler{ImportSource: "preact"}},
		"hono":              {plugins: []string{"hono"}, want: jsx.Compiler{ImportSource: "hono/jsx/dom"}},
		"none":              {want: jsx.Compiler{}},
		"none, production":  {production: true, want: jsx.Compiler{Production: true}},
		"declared, not a plugin": {
			deps: map[string]string{"react": "^19", "hono": "^5"}, want: jsx.Compiler{},
		},
		"react-refresh": {
			plugins: []string{"commonjs", "react", "react-refresh"},
			want:    jsx.Compiler{ImportSource: "react", Refresh: true},
		},
		"react-refresh, production": {
			plugins: []string{"commonjs", "react", "react-refresh"}, production: true,
			want: jsx.Compiler{ImportSource: "react", Production: true},
		},
		"two runtimes": {plugins: []string{"react", "solid"}, wantErr: "more than one runtime"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m := npm.Manifest{Dependencies: tt.deps}
			m.Udone.Plugins = tt.plugins
			got, err := compilerFor(m, h, tt.production, "dev.pack")

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// benchDefaults are udone test's flags about benchmarks, not given.
var benchDefaults = benchConfig{Bench: testrun.Bench{Time: testrun.Benchtime{D: time.Second}, Count: 1, CPUThrottle: 1}}

func TestParse(t *testing.T) {
	t.Setenv("UDONE_CACHE", "/cache")
	tests := map[string]struct {
		args    []string
		want    config
		wantErr string
	}{
		"no command":          {args: nil, wantErr: "Usage:"},
		"help":                {args: []string{"--help"}, want: config{command: "help"}},
		"version":             {args: []string{"version"}, want: config{command: "version"}},
		"upgrade":             {args: []string{"upgrade"}, want: config{command: "upgrade"}},
		"stats":               {args: []string{"stats"}, want: config{command: "stats"}},
		"stats off":           {args: []string{"stats", "off"}, want: config{command: "stats", statsMode: "off"}},
		"stats, unknown mode": {args: []string{"stats", "maybe"}, wantErr: "usage: udone stats [on|off|ask]"},
		"version flag":        {args: []string{"-version"}, want: config{command: "version"}},
		"unknown":             {args: []string{"install"}, wantErr: `unknown command "install"`},
		"check with a baseline": {
			args: []string{"check", "-baseline", "widely", "-browsers", "app"},
			want: config{command: "check", app: "app", cache: "/cache", minAge: 24 * time.Hour, baseline: "widely", browsers: true},
		},
		"dev here": {
			args: []string{"dev"},
			want: config{command: "dev", app: ".", cache: "/cache", cdn: "https://cdn.jsdelivr.net/npm/", addr: "127.0.0.1:5199", minAge: 24 * time.Hour, check: true},
		},
		"dev with flags and a directory": {
			args: []string{"dev", "-addr", ":3000", "-cache", "/c", "my-app"},
			want: config{command: "dev", app: "my-app", cache: "/c", cdn: "https://cdn.jsdelivr.net/npm/", addr: ":3000", minAge: 24 * time.Hour, check: true},
		},
		"dev without checking": {
			args: []string{"dev", "-check=false"},
			want: config{command: "dev", app: ".", cache: "/cache", cdn: "https://cdn.jsdelivr.net/npm/", addr: "127.0.0.1:5199", minAge: 24 * time.Hour},
		},
		"new": {
			args: []string{"new", "-template", "solid", "my-app"},
			want: config{command: "new", app: "my-app", cache: "/cache", template: "solid", minAge: 24 * time.Hour},
		},
		"check": {
			args: []string{"check", "my-app"},
			want: config{command: "check", app: "my-app", cache: "/cache", minAge: 24 * time.Hour},
		},
		"test, its own flags and the common ones": {
			args: []string{"test", "-run", "^adds$", "-timeout", "5s", "-parallel", "2", "-v", "my-app"},
			want: config{command: "test", app: "my-app", cache: "/cache", minAge: 24 * time.Hour, run: "^adds$", timeout: 5 * time.Second, parallel: 2, verbose: true, bench: benchDefaults},
		},
		"test -bench and its flags": {
			args: []string{"test", "-bench", "-benchtime", "100x", "-count", "6", "-benchmem", "-cpu-throttle", "4", "-cpuprofile", "cpu.cpuprofile", "-trace", "trace.json"},
			want: config{command: "test", app: ".", cache: "/cache", minAge: 24 * time.Hour, timeout: 10 * time.Minute, bench: benchConfig{on: true, Bench: testrun.Bench{
				Time: testrun.Benchtime{N: 100}, Count: 6, Mem: true, CPUThrottle: 4, CPUProfile: "cpu.cpuprofile", Trace: "trace.json",
			}}},
		},
		"test -bench, its timeout given": {
			args: []string{"test", "-bench", "-timeout", "1m"},
			want: config{command: "test", app: ".", cache: "/cache", minAge: 24 * time.Hour, timeout: time.Minute, bench: benchConfig{on: true, Bench: benchDefaults.Bench}},
		},
		"test with coverage": {
			args: []string{"test", "-coverage"},
			want: config{command: "test", app: ".", cache: "/cache", minAge: 24 * time.Hour, timeout: time.Minute, coverage: true, bench: benchDefaults},
		},
		"test with coverage to a file": {
			args: []string{"test", "-coverprofile", "lcov.info"},
			want: config{command: "test", app: ".", cache: "/cache", minAge: 24 * time.Hour, timeout: time.Minute, coverprofile: "lcov.info", bench: benchDefaults},
		},
		"test in DevTools": {
			args: []string{"test", "-inspect"},
			want: config{command: "test", app: ".", cache: "/cache", minAge: 24 * time.Hour, timeout: time.Minute, inspect: true, bench: benchDefaults},
		},
		"test files of the app here": {
			args: []string{"test", "-run", "^adds$", "src/a_test.ts", filepath.Join("src", "ui", "b.test.tsx")},
			want: config{command: "test", app: ".", cache: "/cache", minAge: 24 * time.Hour, run: "^adds$", timeout: time.Minute, tests: []string{"src/a_test.ts", filepath.Join("src", "ui", "b.test.tsx")}, bench: benchDefaults},
		},
		"test files of an app": {
			args: []string{"test", "my-app", "my-app/src/a.spec.js"},
			want: config{command: "test", app: "my-app", cache: "/cache", minAge: 24 * time.Hour, timeout: time.Minute, tests: []string{"my-app/src/a.spec.js"}, bench: benchDefaults},
		},
		"test, not a test file": {args: []string{"test", "src/a_test.ts", "src/main.ts"}, wantErr: `"src/main.ts" is not a test file`},
		"test, two directories": {args: []string{"test", "my-app", "other-app"}, wantErr: `"other-app" is not a test file`},
		"test, a file for DIR":  {args: []string{"test", "main_test.go"}, wantErr: `"main_test.go" is not a test file`},
		"fmt": {
			args: []string{"fmt", "-check", "src"},
			want: config{command: "fmt", fmtArgs: []string{"-check", "src"}, cache: "/cache"},
		},
		"shot of the app here": {
			args: []string{"shot"},
			want: config{command: "shot", app: ".", cache: "/cache", minAge: 24 * time.Hour, shot: shotConfig{routes: []string{"/"}, width: 1280, height: 800, scale: 2}},
		},
		"shot of routes of an app": {
			args: []string{"shot", "-width", "375", "-dark", "-build", "-o", "shots", "my-app", "/", "/milestones"},
			want: config{
				command: "shot", app: "my-app", cache: "/cache", minAge: 24 * time.Hour,
				shot: shotConfig{routes: []string{"/", "/milestones"}, out: "shots", width: 375, height: 800, scale: 2, dark: true, build: true},
			},
		},
		"build of one page": {
			args: []string{"build", filepath.Join("my-app", "docs.index.html")},
			want: config{command: "build", app: "my-app", page: "docs.index.html", base: "/", cache: "/cache", minAge: 24 * time.Hour},
		},
		"shot of one page": {
			args: []string{"shot", "docs.index.html", "/guide"},
			want: config{command: "shot", app: ".", page: "docs.index.html", cache: "/cache", minAge: 24 * time.Hour, shot: shotConfig{routes: []string{"/guide"}, width: 1280, height: 800, scale: 2}},
		},
		"shot of screens": {
			args: []string{"shot", "-screens", "/docs#install"},
			want: config{command: "shot", app: ".", cache: "/cache", minAge: 24 * time.Hour, shot: shotConfig{routes: []string{"/docs#install"}, width: 1280, height: 800, scale: 2, screens: true}},
		},
		"shot compared": {
			args: []string{"shot", "-compare", "shots", "/"},
			want: config{command: "shot", app: ".", cache: "/cache", minAge: 24 * time.Hour, shot: shotConfig{routes: []string{"/"}, width: 1280, height: 800, scale: 2, compare: "shots"}},
		},
		"shot, not a route":         {args: []string{"shot", "/", "milestones"}, wantErr: `"milestones" is not a route`},
		"shot at no width":          {args: []string{"shot", "-width", "0", "/"}, wantErr: "-width and -height must be above 0"},
		"shot at no scale":          {args: []string{"shot", "-scale", "0", "/"}, wantErr: "-scale must be above 0"},
		"check with a bad baseline": {args: []string{"check", "-baseline", "wide", "app"}, wantErr: `not "wide"`},
		"new without a directory":   {args: []string{"new"}, wantErr: "usage: udone new"},
		"flag after the directory":  {args: []string{"build", "my-app", "-out", "x"}, wantErr: "flags before it"},
		"flag of another command":   {args: []string{"build", "-addr", ":1"}, wantErr: "-addr"},
		"cdn, which only dev uses":  {args: []string{"build", "-cdn", "https://cdn.test/"}, wantErr: "-cdn"},
		"wasm, now UDONE_WASM":      {args: []string{"build", "-wasm", "x.wasm"}, wantErr: "set UDONE_WASM"},
		"common flags":              {args: []string{"tidy", "-cache", "/c", "-min-age", "1h", "-offline", "-v"}, want: config{command: "tidy", app: ".", cache: "/c", minAge: time.Hour, offline: true, verbose: true}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := parse(tt.args, io.Discard)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConfig_Sites(t *testing.T) {
	app := t.TempDir()
	for _, page := range []string{"index.html", "docs.index.html"} {
		require.NoError(t, os.WriteFile(filepath.Join(app, page), nil, 0o644))
	}

	all, err := config{}.sites(app)
	require.NoError(t, err)
	assert.Equal(t, []string{"", "docs"}, all)

	one, err := config{page: "docs.index.html", out: "x"}.sites(app)
	require.NoError(t, err)
	assert.Equal(t, []string{"docs"}, one)

	_, err = config{out: "x"}.sites(app)
	assert.ErrorContains(t, err, "udone build -out DIR docs.index.html", "one directory cannot hold two sites")
}

// The help lists the commands in their groups, the app's steps first and env
// apart, and the flags every command takes once.
func TestUsage(t *testing.T) {
	help := usage()

	groups := []struct {
		heading  string
		commands []string
	}{
		{"The app:", []string{"new", "dev", "build", "check", "fmt", "test"}},
		{"Look and run:", []string{"shot"}},
		{"Packages:", []string{"tidy"}},
		{"udone itself:", []string{"upgrade", "stats", "version"}},
		{"For editors and tools:", []string{"env"}},
		{"Flags of every command but fmt, upgrade, stats and version:", []string{"-cache", "-min-age", "-offline", "-v"}},
		{"Environment:", []string{"UDONE_CACHE", "UDONE_VERSION", "UDONELS", "UDONE_WASM"}},
	}
	var listed []string
	rest := help
	for i, g := range groups {
		start := strings.Index(rest, "\n"+g.heading+"\n")
		require.NotEqual(t, -1, start, "%q, after the groups before it", g.heading)
		rest = rest[start+len(g.heading)+2:]
		section := rest
		if i+1 < len(groups) {
			section = rest[:strings.Index(rest, "\n"+groups[i+1].heading+"\n")]
		}
		var names []string
		for _, line := range strings.Split(section, "\n") {
			if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
				names = append(names, strings.Fields(line)[0])
			}
		}
		assert.Equal(t, g.commands, names, g.heading)
		if !strings.HasPrefix(g.commands[0], "-") && !strings.HasPrefix(g.commands[0], "UDONE") {
			listed = append(listed, names...)
		}
	}
	// Every command is in a group, once.
	assert.ElementsMatch(t, append(slices.Clone(commands), "fmt", "upgrade", "stats", "version"), listed)
	assert.NotContains(t, help, "-wasm")
}

// A command's -h lists its own flags and points at the help for the common
// ones.
func TestParse_CommandHelp(t *testing.T) {
	var out strings.Builder

	_, err := parse([]string{"dev", "-h"}, &out)

	assert.ErrorIs(t, err, flag.ErrHelp)
	assert.Contains(t, out.String(), "Usage: udone dev [flags] [DIR]")
	assert.Contains(t, out.String(), "-addr")
	assert.Contains(t, out.String(), `see "udone help"`)
	for _, common := range []string{"-cache ", "-min-age ", "-offline\n", "-v\t", "-wasm"} {
		assert.NotContains(t, out.String(), "  "+common)
	}
}

// A bad -baseline is a usage error, as a bad flag is: status 2, before the
// app is read.
func TestCLI_BadBaseline(t *testing.T) {
	t.Setenv("UDONE_CACHE", t.TempDir())

	assert.Equal(t, 2, cli([]string{"check", "-baseline", "wide", t.TempDir()}))
}

// An app without Solid needs no Solid compiler: one that cannot run is not
// even compiled.
func TestCLI_BuildWithoutSolid(t *testing.T) {
	notWASM := filepath.Join(t.TempDir(), "solid.wasm")
	require.NoError(t, os.WriteFile(notWASM, []byte("not wasm"), 0o644))
	t.Setenv("UDONE_WASM", notWASM)
	t.Setenv("UDONE_CACHE", t.TempDir())
	app := apptest.App(t, map[string]string{
		"package.json": `{"private":true}`,
		"index.html":   `<!-- importmap --><script type="module" src="/src/main.tsx"></script>`,
		"src/main.tsx": `const n: number = 1; console.log(n);`,
	})

	assert.Equal(t, 0, cli([]string{"tidy", app}))
	assert.Equal(t, 0, cli([]string{"build", app}))
	assert.FileExists(t, filepath.Join(app, "dist", "index.html"))
}

func TestParse_TidyUpdate(t *testing.T) {
	cfg, err := parse([]string{"tidy", "-u"}, io.Discard)

	require.NoError(t, err)
	assert.True(t, cfg.update)
}

func TestCoverProfile(t *testing.T) {
	tests := map[string]struct {
		cfg  config
		want string
	}{
		"no coverage":  {cfg: config{}, want: ""},
		"in the app":   {cfg: config{coverage: true}, want: filepath.Join("my-app", "coverage", "lcov.info")},
		"a file given": {cfg: config{coverage: true, coverprofile: filepath.Join("out", "lcov.info")}, want: filepath.Join("out", "lcov.info")},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, coverProfile(tt.cfg, "my-app"))
		})
	}
}

func TestParse_BenchUsage(t *testing.T) {
	tests := map[string][]string{
		"-benchmem needs -bench":              {"test", "-benchmem"},
		"-cpuprofile needs -bench":            {"test", "-cpuprofile", "cpu.cpuprofile"},
		"-count must be 1 or more":            {"test", "-bench", "-count", "0"},
		"-cpu-throttle must be 1 or more":     {"test", "-bench", "-cpu-throttle", "0.5"},
		"invalid count":                       {"test", "-bench", "-benchtime", "0x"},
		"-bench runs none":                    {"test", "-bench", "-coverage"},
		"-coverage counts what the tests run": {"test", "-bench", "-coverprofile", "lcov.info"},
	}
	for want, args := range tests {
		t.Run(want, func(t *testing.T) {
			_, err := parse(args, io.Discard)

			assert.ErrorContains(t, err, want)
		})
	}
}

// update may mean udone or the app's packages: it points at both.
func TestParse_Update(t *testing.T) {
	_, err := parse([]string{"update"}, io.Discard)

	assert.ErrorContains(t, err, "udone upgrade")
	assert.ErrorContains(t, err, "udone tidy -u")
}

func TestWrittenByUdone(t *testing.T) {
	tests := map[string]struct {
		content *string
		want    bool
	}{
		"as 0.4.0 wrote it": {content: ptr("// Written by udone from package.json: set compilerOptions in \"udone\" there.\n{}"), want: true},
		"the app's own":     {content: ptr(`{"compilerOptions": {"strict": true}}`)},
		"empty":             {content: ptr("")},
		"none":              {},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tsconfig.json")
			if tt.content != nil {
				require.NoError(t, os.WriteFile(path, []byte(*tt.content), 0o644))
			}

			assert.Equal(t, tt.want, writtenByUdone(path))
		})
	}
}

func ptr(s string) *string { return &s }

func TestMissingRuntime(t *testing.T) {
	tests := map[string]struct {
		runtime      string
		dependencies map[string]string
		want         string
	}{
		"a framework without its plugin": {
			dependencies: map[string]string{"react": "^19", "lodash": "^4"},
			want:         `note: package.json declares react, but no runtime plugin: JSX compiles for a framework only with its plugin, "udone": { "plugins": ["react"] }`,
		},
		"with its plugin":  {runtime: importmap.ReactPlugin, dependencies: map[string]string{"react": "^19"}},
		"no framework":     {dependencies: map[string]string{"lodash": "^4"}},
		"hono for its RPC": {dependencies: map[string]string{"hono": "^4"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, missingRuntime(tt.runtime, npm.Manifest{Dependencies: tt.dependencies}))
		})
	}
}

func TestLeftOutNote(t *testing.T) {
	tests := map[string]struct {
		leftOut []string
		want    string
	}{
		"a few": {
			leftOut: []string{"README.md", "deps/"},
			want:    "left out, as the page does not refer to them: README.md, deps/",
		},
		"more than it prints": {
			leftOut: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"},
			want:    "left out, as the page does not refer to them: a, b, c, d, e, f, g, h and 2 more",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, leftOutNote(tt.leftOut))
		})
	}
}

// env, which an editor's udonels starts with, does not need the Tailwind
// that the plugin runs: it works before tidy has pinned it.
func TestRun_NoPackageJSON(t *testing.T) {
	app := filepath.Clean(t.TempDir())

	err := run(t.Context(), config{command: "dev", app: app, cache: t.TempDir()}, slog.New(slog.DiscardHandler))

	assert.EqualError(t, err, app+" has no package.json: name the app's directory, as udone dev DIR, or make a new app with udone new DIR")
}

func TestRun_PortTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { assert.NoError(t, ln.Close()) }()
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(`{}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "js.lock"), []byte(`{"version":"5"}`), 0o644))

	err = run(t.Context(), config{command: "dev", app: app, cache: t.TempDir(), addr: ln.Addr().String()}, slog.New(slog.DiscardHandler))

	assert.ErrorContains(t, err, "cannot listen at "+ln.Addr().String()+"; if another program has the port, as another udone dev, stop it, or take another port with -addr")
}

func TestRun_EnvWithoutTailwindPin(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(`{"udone":{"plugins":["tailwind"]}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(app, "js.lock"), []byte(`{"version":"5"}`), 0o644))

	err := run(t.Context(), config{command: "env", app: app, cache: t.TempDir()}, slog.New(slog.DiscardHandler))

	assert.NoError(t, err)
}

func TestOtherTemplates(t *testing.T) {
	tests := map[string]struct {
		chosen string
		want   string
	}{
		"react":   {chosen: "react", want: "lit, preact, solid or vanilla"},
		"vanilla": {chosen: "vanilla", want: "lit, preact, react or solid"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, otherTemplates(tt.chosen))
		})
	}
}

// TestParse_FmtNoCache fails, as the other commands do, where there is no
// cache directory for the udonels fmt downloads.
func TestParse_FmtNoCache(t *testing.T) {
	for _, name := range []string{"UDONE_CACHE", "LocalAppData", "XDG_CACHE_HOME", "HOME"} {
		t.Setenv(name, "")
	}

	_, err := parse([]string{"fmt", "src"}, io.Discard)

	assert.EqualError(t, err, "no cache directory: set UDONE_CACHE")
}
