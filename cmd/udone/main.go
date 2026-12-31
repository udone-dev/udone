// Command udone builds React, Preact, Solid and Hono apps without Node.js: it
// resolves and fetches npm packages without node_modules, then serves every
// module unbundled with an import map.
//
//	udone new [flags] DIR      write the app of -template into DIR, then tidy it
//	udone dev [flags] [DIR]    serve the app; use js.lock exactly, never write it
//	udone build [flags] [DIR]  write static files to -out; never write the lock
//	udone tidy [flags] [DIR]   match package.json to the imports, keep locked versions
//	udone check [flags] [DIR]  check types and web features with udonels
//	udone fmt [-check] [PATH...]  format TypeScript and JavaScript with udonels, as gofmt does
//	udone test [flags] [DIR] [FILE...]
//	                           run the app's tests in a headless browser
//	udone shot [flags] [DIR] [ROUTE...]  write a PNG of each route, as a headless browser shows it
//	udone env [flags] [DIR]    print the app as appenv JSON for udonels and tools
//	udone upgrade              replace udone with the latest release
//	udone stats [on|off|ask]   print the usage statistics udone counts, or set what it does with them
//	udone version              print the version
//
// DIR is the app, the current directory by default. Flags come before it.
//
// The cache, in the user's cache directory unless -cache or UDONE_CACHE says
// otherwise, only makes things faster: dev serves the locked packages it holds
// locally, and the browser loads the rest from -cdn. build writes the
// packages into its output, minified, from the cache, where it keeps them
// minified for the next build. tidy also records js.importmap.json, so that dev
// needs no package files. When the app imports something the record does not
// cover, dev remakes the record.
//
// The runtime plugin in package.json ("udone": {"plugins": ["react"|"preact"|"solid"|"hono"]})
// chooses how JSX compiles: Solid is compiled by the Solid compiler built into
// this binary as WASM, React, Preact and Hono by esbuild's automatic JSX
// transform. CommonJS packages need the commonjs plugin: in dev a loader runs
// their files as published, and build makes them ES modules. With preact-compat,
// code written for React runs on Preact instead. With react-refresh, an edit of
// a React component keeps the page's state.
//
// Limits for now: one version per package name, default registry only; a change
// to package.json needs tidy and a dev restart. Solid has HMR, and React with
// the react-refresh plugin; otherwise, and for Preact, an edit reloads the page.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	// The roots of Mozilla's store, for a machine with none of its own, such
	// as a container image without CA certificates: udone gets packages over
	// HTTPS. The system's roots, a company proxy's CA among them, are used
	// whenever there are any.
	_ "golang.org/x/crypto/x509roots/fallback"

	"github.com/foalk-inc/udone/internal/appenv"
	"github.com/foalk-inc/udone/internal/baseline"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/build"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/experiment"
	"github.com/foalk-inc/udone/internal/files"
	"github.com/foalk-inc/udone/internal/ghpkg"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/offline"
	"github.com/foalk-inc/udone/internal/prerender"
	"github.com/foalk-inc/udone/internal/reach"
	"github.com/foalk-inc/udone/internal/scaffold"
	"github.com/foalk-inc/udone/internal/site"
	"github.com/foalk-inc/udone/internal/tailwind"
	"github.com/foalk-inc/udone/internal/testrun"
	"github.com/foalk-inc/udone/internal/tidy"
	"github.com/foalk-inc/udone/internal/upgrade"
	"github.com/foalk-inc/udone/internal/wasm"
)

// buildGCPercent is the GOGC of udone build: see run.
const buildGCPercent = 400

// The release build sets these with -ldflags -X.
var (
	version = "dev"
	date    = ""
)

// usage is udone's help: the commands in groups, the app's steps first, and
// the flags they all take once.
func usage() string {
	common := flag.NewFlagSet("udone", flag.ContinueOnError)
	commonFlags(common, &config{}, "")
	var flags strings.Builder
	common.SetOutput(&flags)
	common.PrintDefaults()
	return `udone builds React, Preact, Solid and Hono apps without Node.js.

Usage: udone <command> [flags] [DIR]

The app:
  new [flags] DIR      write a new app into DIR (-template react, preact, solid,
                       lit or vanilla)
  dev [flags] [DIR]    serve the app for development
  build [flags] [DIR]  write static files for production
  check [flags] [DIR]  report the app's type errors (-baseline widely: and
                       web features beyond it; -browsers: the browsers it needs)
  fmt [-check] [PATH...]
                       format the app's TypeScript and JavaScript in place, as
                       gofmt formats Go (-check: list what differs, and fail)
  test [flags] [DIR] [FILE...]
                       run the app's tests, or those of each FILE, in a
                       headless browser
                       (-run: only the tests whose names match;
                       -inspect: in a window with DevTools, to debug them;
                       -bench: the benchmarks, in place of the tests)

Look and run:
  shot [flags] [DIR] [ROUTE...]
                       write a PNG of each route, such as / or /milestones,
                       as a headless browser shows it (-build: of dist;
                       -compare: say which differ from earlier shots, and where)

Packages:
  tidy [flags] [DIR]   match package.json and js.lock to the imports
                       (-u also takes the newest versions)

udone itself:
  upgrade              replace udone with the latest release
  stats [on|off|ask]   print the usage statistics udone counts on this machine,
                       or set whether it asks before sending last month's (ask),
                       sends them (on) or counts nothing (off)
  version              print the version

For editors and tools:
  env [flags] [DIR]    print the app as appenv JSON for udonels and other tools,
                       fetching its packages

Flags of every command but fmt, upgrade, stats and version:
` + flags.String() + `
Environment:
  UDONE_CACHE    the cache directory, where -cache is not given
  UDONE_VERSION  the release upgrade installs, in place of the latest
  UDONELS        the udonels that check and dev run, in place of udone's
  UDONE_WASM     a Solid compiler to use in place of the one udone fetches,
                 for developing udone

DIR is the app, the current directory by default. Flags come before it.
An app has a page for each subdomain: index.html, and docs.index.html for
docs.example.com. dev, build and shot take one page, as DIR/docs.index.html,
in place of DIR.
Run "udone <command> -h" for a command's own flags. Docs: https://docs.udone.dev
`
}

// defaultCache is the cache directory where -cache is not given: UDONE_CACHE,
// or udone in the user cache directory.
func defaultCache() string {
	if dir := os.Getenv("UDONE_CACHE"); dir != "" {
		return dir
	}
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "udone")
	}
	return ""
}

// commonFlags defines the flags every command of an app takes on set.
func commonFlags(set *flag.FlagSet, cfg *config, cacheDefault string) {
	set.StringVar(&cfg.cache, "cache", cacheDefault, "cache `directory`, outside the app (default: UDONE_CACHE, or udone in the user cache directory)")
	set.DurationVar(&cfg.minAge, "min-age", 24*time.Hour, "ignore versions published more recently than this; 0 disables")
	set.BoolVar(&cfg.offline, "offline", false, "make no request: use only what the cache holds, and fail naming what it lacks")
	set.BoolVar(&cfg.verbose, "v", false, "also log every request and fetched package")
}

var commands = []string{"new", "dev", "build", "check", "test", "shot", "env", "tidy"}

type config struct {
	command, app, cache, cdn, addr, out, template          string
	baseline, run, base, metafile, coverprofile            string
	page                                                   string // the page of one site, as docs.index.html; "" for every site's
	minAge, timeout                                        time.Duration
	parallel                                               int
	update, verbose, check, browsers, webFeatures, offline bool
	inspect, coverage                                      bool
	tests                                                  []string // the test files udone test names, if any
	fmtArgs                                                []string // udone fmt's: its flags and paths, for udonels fmt
	statsMode                                              string   // the mode udone stats sets, or "" to print
	shot                                                   shotConfig
	bench                                                  benchConfig
}

// benchConfig is what udone test -bench takes.
type benchConfig struct {
	on bool
	testrun.Bench
}

// shotConfig is what udone shot takes.
type shotConfig struct {
	routes        []string
	out           string
	width, height int
	scale         float64
	dark, build   bool
	screens       bool
	compare       string
}

func main() {
	args := os.Args[1:]
	code := cli(args)
	// Counted once the command is done, and after its output any question:
	// never in the middle of dev. A usage error, 2, is no run. Nothing is
	// sent after a command not counted, such as the env that editors run.
	if len(args) > 0 && code != 2 {
		s := newStats()
		_, isOffline := http.DefaultTransport.(offline.Transport)
		if s.count(args[0], code == 0) && !isOffline {
			s.offer(context.Background())
		}
	}
	os.Exit(code)
}

// cli runs the command in args and returns the exit code.
func cli(args []string) int {
	cfg, err := parse(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if cfg.offline {
		// In net/http's default, which every client of udone's goes through:
		// so no request escapes, from code that exists now or is added later.
		http.DefaultTransport = offline.Transport{}
	}
	switch cfg.command {
	case "help":
		fmt.Print(usage())
		return 0
	case "version":
		fmt.Println(versionLine())
		return 0
	case "stats":
		if err := runStats(newStats(), cfg.statsMode, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "udone stats:", err)
			return 1
		}
		return 0
	}

	lookUpMeanwhile(cfg.command)
	level := slog.LevelInfo
	if cfg.verbose && cfg.command != "test" && cfg.command != "shot" { // their -v is about the browser
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cfg.command {
	case "upgrade":
		err = upgradeSelf(ctx, os.Getenv("UDONE_VERSION"))
	case "fmt":
		err = runFmt(ctx, cfg)
	default:
		err = run(ctx, cfg, log)
	}
	if errors.Is(err, errReported) || errors.Is(err, errUdonelsFailed) || errors.Is(err, testrun.ErrFailed) || errors.Is(err, testrun.ErrChanged) {
		return 1 // check, udonels, test or shot has printed what it found or why it failed
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "udone:", err)
		return 1
	}
	return 0
}

// lookUpMeanwhile starts looking up what Go looks up the first time it is
// needed, which takes Windows tens of milliseconds in its registry, so that
// it is ready by then: the local time zone, for the first log line, and for
// dev then the type of each file extension, for the first file the page
// loads by its extension, such as a style sheet or an image. One after the
// other: looked up at once, each takes longer.
func lookUpMeanwhile(command string) {
	go func() {
		_, _ = time.Now().Zone()
		if command == "dev" {
			mime.TypeByExtension(".css")
		}
	}()
}

// errReported is what check returns once it has printed what it found, type
// errors or uses of web features beyond -baseline: the exit status
// says it, as go vet's does.
var errReported = errors.New("check found problems")

// upgradeSelf replaces this binary with the release of wanted, or the latest
// when it is empty.
func upgradeSelf(ctx context.Context, wanted string) error {
	if version == "dev" {
		return errors.New("this udone was built from source; upgrade replaces released binaries only")
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	release := upgrade.Release(wanted)
	replaced, err := upgrade.Run(ctx, upgrade.Options{Release: release, Asset: upgrade.Asset("udone"), Executable: exe})
	if err != nil {
		return err
	}
	if !replaced {
		fmt.Printf("%s is up to date\n", versionLine())
	} else {
		installed, err := exec.CommandContext(ctx, exe, "version").Output()
		if err != nil {
			return fmt.Errorf("the new udone does not run: %w", err)
		}
		fmt.Printf("upgraded from %s to %s", versionLine(), installed)
	}
	// udonels, where udone put it, goes with udone: it reads what this udone
	// says of an app. A release from before udonels has none to take.
	if ls := filepath.Join(filepath.Dir(exe), udonelsName()); fileExists(ls) {
		lsReplaced, err := upgrade.Run(ctx, upgrade.Options{Release: release, Asset: upgrade.Asset("udonels"), Executable: ls})
		switch {
		case errors.Is(err, upgrade.ErrNoAsset):
			fmt.Printf("this release has no udonels; %s is left as it was\n", ls)
		case err != nil:
			if replaced {
				return fmt.Errorf("udone is upgraded, but not udonels: %w", err)
			}
			return fmt.Errorf("udonels: %w", err)
		case lsReplaced:
			fmt.Printf("upgraded %s\n", ls)
		}
	}
	if !replaced {
		return nil
	}
	fmt.Printf("To verify where it was built: gh attestation verify %s --repo %s\n", exe, upgrade.Repo)
	return nil
}

func versionLine() string {
	if date == "" {
		return "udone " + version
	}
	return fmt.Sprintf("udone %s (%s)", version, date)
}

// parse reads the command, its flags and the app directory from args.
func parse(args []string, stderr io.Writer) (config, error) {
	if len(args) == 0 {
		return config{}, errors.New(strings.TrimRight(usage(), "\n"))
	}
	cfg := config{command: args[0]}
	switch cfg.command {
	case "help", "-h", "-help", "--help":
		return config{command: "help"}, nil
	case "version", "-version", "--version":
		return config{command: "version"}, nil
	case "upgrade":
		if len(args) > 1 {
			return config{}, errors.New("udone upgrade takes no arguments; set UDONE_VERSION for a particular version")
		}
		return config{command: "upgrade"}, nil
	case "stats":
		if len(args) > 2 || len(args) == 2 && !slices.Contains([]string{statsOn, statsOff, statsAsk}, args[1]) {
			return config{}, errors.New("usage: udone stats [on|off|ask]")
		}
		return config{command: "stats", statsMode: strings.Join(args[1:], "")}, nil
	}
	if cfg.command == "fmt" {
		cache := defaultCache()
		if cache == "" {
			return config{}, errors.New("no cache directory: set UDONE_CACHE")
		}
		return config{command: "fmt", fmtArgs: args[1:], cache: cache}, nil
	}
	if cfg.command == "update" { // either may be meant
		return config{}, errors.New("udone: there is no update command. Did you mean:\n  udone upgrade   to upgrade udone itself\n  udone tidy -u   to update your app's packages")
	}
	if !slices.Contains(commands, cfg.command) {
		return config{}, fmt.Errorf("udone: unknown command %q\n\n%s", cfg.command, strings.TrimRight(usage(), "\n"))
	}

	cacheDefault := defaultCache()
	// The command's own flags, which its -h lists; the common ones are in
	// udone's help.
	own := flag.NewFlagSet("udone "+cfg.command, flag.ContinueOnError)
	switch cfg.command {
	case "tidy":
		own.BoolVar(&cfg.update, "u", false, "resolve every package again, taking the newest versions package.json allows")
	case "dev":
		own.StringVar(&cfg.addr, "addr", "127.0.0.1:5199", "listen address")
		own.StringVar(&cfg.cdn, "cdn", "https://cdn.jsdelivr.net/npm/", "where the browser loads packages that are not cached")
		own.BoolVar(&cfg.check, "check", true, "print the app's type errors as they change, as udone check finds them")
	case "check":
		own.BoolVar(&cfg.browsers, "browsers", false, "also print the earliest version of each browser that supports every web feature the app uses")
		own.StringVar(&cfg.baseline, "baseline", "", "report each use of a web feature beyond this Baseline, and fail: widely, newly or a year, such as 2024")
	case "test":
		own.StringVar(&cfg.run, "run", "", "run only the tests whose names match this regular expression, in the syntax Go and JavaScript share")
		own.DurationVar(&cfg.timeout, "timeout", time.Minute, "fail a test file that has not finished in this time (0: no limit)")
		own.IntVar(&cfg.parallel, "parallel", 0, "how many test files run at once, each in a page of its own (default: up to 4)")
		own.BoolVar(&cfg.inspect, "inspect", false, "run in a Chrome or Edge window with DevTools open, one file at a time with no timeout, each waiting before its tests until resumed")
		own.BoolVar(&cfg.coverage, "coverage", false, "also count the lines of src the tests run: a summary of each file, and lcov in DIR/coverage/lcov.info")
		own.StringVar(&cfg.coverprofile, "coverprofile", "", "write the lcov of -coverage to this `file`, not DIR/coverage/lcov.info; it implies -coverage")
		own.BoolVar(&cfg.bench.on, "bench", false, "run the benchmarks, one file at a time, and no tests")
		cfg.bench.Time = testrun.Benchtime{D: time.Second}
		own.Var(&cfg.bench.Time, "benchtime", "with -bench: run each benchmark for this long, or this many times, as 100x")
		own.IntVar(&cfg.bench.Count, "count", 1, "with -bench: run each benchmark this many times, a line each, for benchstat")
		own.BoolVar(&cfg.bench.Mem, "benchmem", false, "with -bench: also print the bytes each call allocates")
		own.Float64Var(&cfg.bench.CPUThrottle, "cpu-throttle", 1, "with -bench: slow the CPU this many times, as for a slow phone")
		own.StringVar(&cfg.bench.CPUProfile, "cpuprofile", "", "with -bench: write a CPU profile to this file, for Chrome DevTools")
		own.StringVar(&cfg.bench.Trace, "trace", "", "with -bench: write a trace to this file, for Chrome DevTools or ui.perfetto.dev")
	case "shot":
		own.StringVar(&cfg.shot.out, "o", "", "where the shots go: a directory, or a file ending in .png for one route (default DIR)")
		own.IntVar(&cfg.shot.width, "width", 1280, "the viewport's width, in CSS pixels")
		own.IntVar(&cfg.shot.height, "height", 800, "the viewport's height, in CSS pixels; the shot is of the full page, however tall")
		own.Float64Var(&cfg.shot.scale, "scale", 2, "the device's pixel ratio: a shot is this many times the CSS pixels across")
		own.BoolVar(&cfg.shot.dark, "dark", false, "prefer the dark color scheme (prefers-color-scheme: dark)")
		own.BoolVar(&cfg.shot.build, "build", false, "serve the built output in DIR/dist, as a static host does, not the app as dev serves it")
		own.StringVar(&cfg.shot.compare, "compare", "", "compare each shot with the one of the same name in this directory of earlier shots, say which differ and where, and write NAME.diff.png beside each that does")
		own.BoolVar(&cfg.shot.screens, "screens", false, "shoot each screen a reader scrolls through, from the top or the route's #fragment down, as NAME.1.png, NAME.2.png, …, not the full page")
	case "env":
		own.BoolVar(&cfg.webFeatures, "web-features", false, "fetch web-features too, as udonels check -browsers needs")
	case "build":
		own.StringVar(&cfg.out, "out", "", "output directory (default DIR/dist, and DIR/docs.dist for docs.index.html)")
		own.StringVar(&cfg.base, "base", "/", "the path the output is served at, as /app/; ./ writes URLs relative to index.html")
		own.StringVar(&cfg.metafile, "metafile", "", "also write esbuild's metafile of the app's scripts to this `file`, outside the output, for esbuild's bundle analyzer: the bytes each module takes in each file")
	case "new":
		own.StringVar(&cfg.template, "template", "react", "the app to write: "+strings.Join(scaffold.Templates(), ", "))
	}
	set := flag.NewFlagSet("udone "+cfg.command, flag.ContinueOnError)
	set.SetOutput(stderr)
	commonFlags(set, &cfg, cacheDefault)
	own.VisitAll(func(f *flag.Flag) { set.Var(f.Value, f.Name, f.Usage) })
	set.Usage = func() {
		own.SetOutput(stderr)
		_, _ = fmt.Fprintf(stderr, "Usage: udone %s [flags] %s\n\nFlags:\n", cfg.command, dirArg(cfg.command))
		own.PrintDefaults()
		_, _ = fmt.Fprintln(stderr, "\nIt takes the flags of every command too, -cache, -min-age, -offline and -v:\nsee \"udone help\".")
	}
	if err := set.Parse(args[1:]); err != nil {
		if strings.HasSuffix(err.Error(), "-wasm") {
			return config{}, fmt.Errorf("%w: set UDONE_WASM to use another Solid compiler", err)
		}
		return config{}, err
	}
	// A usage error, as a flag's is, before anything is fetched.
	if _, err := baseline.ParseTarget(cfg.baseline); err != nil {
		return config{}, fmt.Errorf("udone %s: %w", cfg.command, err)
	}
	if cfg.command == "shot" {
		return parseShot(cfg, set.Args())
	}
	if cfg.command == "build" {
		base, err := build.Base(cfg.base)
		if err != nil {
			return config{}, fmt.Errorf("udone build: %w", err)
		}
		cfg.base = base
	}
	if cfg.command == "test" {
		if err := parseBench(&cfg, set); err != nil {
			return config{}, err
		}
		return parseTest(cfg, set.Args())
	}
	if set.NArg() > 1 {
		return config{}, fmt.Errorf("udone %s: one directory at most, and flags before it", cfg.command)
	}
	cfg.app = set.Arg(0)
	if cfg.app == "" {
		if cfg.command == "new" {
			return config{}, errors.New(newUsage())
		}
		cfg.app = "."
	}
	if cfg.command == "dev" || cfg.command == "build" {
		cfg.app, cfg.page = site.Split(cfg.app)
	}
	if cfg.cache == "" {
		return config{}, errors.New("no cache directory: set -cache or UDONE_CACHE")
	}
	return cfg, nil
}

// benchFlags are those of udone test that only -bench uses.
var benchFlags = []string{"benchtime", "count", "benchmem", "cpu-throttle", "cpuprofile", "trace"}

// parseBench checks the flags of udone test about benchmarks, given in set.
func parseBench(cfg *config, set *flag.FlagSet) error {
	given := map[string]bool{}
	set.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if !cfg.bench.on {
		for _, name := range benchFlags {
			if given[name] {
				return fmt.Errorf("udone test: -%s needs -bench", name)
			}
		}
		return nil
	}
	if cfg.coverage || cfg.coverprofile != "" {
		return errors.New("udone test: -coverage counts what the tests run, and -bench runs none")
	}
	if cfg.bench.Count < 1 {
		return errors.New("udone test: -count must be 1 or more")
	}
	if cfg.bench.CPUThrottle < 1 {
		return errors.New("udone test: -cpu-throttle must be 1 or more")
	}
	if !given["timeout"] {
		cfg.timeout = benchTimeout
	}
	return nil
}

// coverProfile is the file udone test writes its coverage to, as cfg says,
// for the app at appDir; "" without -coverage. -coverprofile, as other
// paths given, is relative to the current directory.
func coverProfile(cfg config, appDir string) string {
	switch {
	case cfg.coverprofile != "":
		return cfg.coverprofile
	case cfg.coverage:
		return filepath.Join(appDir, "coverage", "lcov.info")
	}
	return ""
}

// benchTimeout is -timeout's default with -bench, as go test's.
const benchTimeout = 10 * time.Minute

// shoot takes cfg's shots of the app at appDir, served as d says, or, if d
// is nil, of its built output in dist.
func shoot(ctx context.Context, cfg config, appDir, cacheDir string, d *dev.Options) error {
	out := cfg.shot.out
	if out == "" {
		out = appDir
	}
	b, err := browserOptions("shot", cacheDir)
	if err != nil {
		return err
	}
	name := cfg.site()
	if cfg.page == "" {
		names, err := site.Names(os.DirFS(appDir))
		if err != nil {
			return err
		}
		if len(names) > 0 {
			name = names[0] // as dev has it, where there is no apex
		}
	}
	return testrun.Shot(ctx, testrun.ShotOptions{
		Dev: d, Built: filepath.Join(appDir, site.Out(name)), Routes: cfg.shot.routes, Out: out,
		Width: cfg.shot.width, Height: cfg.shot.height, Scale: cfg.shot.scale, Dark: cfg.shot.dark, Screens: cfg.shot.screens,
		Compare: cfg.shot.compare, Browser: b, Verbose: cfg.verbose, Log: os.Stderr,
	})
}

// newUsage is udone new's usage, with what each template is.
func newUsage() string {
	var b strings.Builder
	b.WriteString("usage: udone new [-template NAME] DIR\n\nTemplates:\n")
	for _, name := range scaffold.Templates() {
		fmt.Fprintf(&b, "  %-8s %s\n", name, scaffold.Describe(name))
	}
	b.WriteString("\nTailwind: write @import \"tailwindcss\"; in src/style.css, then udone tidy.")
	return b.String()
}

// otherTemplates names the templates but chosen, as "a, b or c".
func otherTemplates(chosen string) string {
	others := slices.DeleteFunc(scaffold.Templates(), func(name string) bool { return name == chosen })
	if len(others) < 2 {
		return strings.Join(others, "")
	}
	return strings.Join(others[:len(others)-1], ", ") + " or " + others[len(others)-1]
}

// parseTest takes test's arguments, [DIR] [FILE...], where a file is named
// as a test module is and DIR is not. A file in DIR's place, as src/main.ts,
// is not taken for it.
func parseTest(cfg config, args []string) (config, error) {
	cfg.app = "."
	if len(args) > 0 && !compat.IsTestName(args[0]) {
		if info, err := os.Stat(args[0]); err == nil && !info.IsDir() {
			return config{}, fmt.Errorf("udone test: %q is not a test file, named as a_test.ts, a.test.tsx or a.spec.ts", args[0])
		}
		cfg.app, args = args[0], args[1:]
	}
	for _, file := range args {
		if !compat.IsTestName(file) {
			return config{}, fmt.Errorf("udone test: %q is not a test file, named as a_test.ts, a.test.tsx or a.spec.ts; DIR comes first, and only once", file)
		}
	}
	if len(args) > 0 {
		cfg.tests = args
	}
	if cfg.cache == "" {
		return config{}, errors.New("no cache directory: set -cache or UDONE_CACHE")
	}
	return cfg, nil
}

// parseShot takes shot's arguments, [DIR] ROUTE..., where a route starts
// with / and DIR does not, and checks its flags.
func parseShot(cfg config, args []string) (config, error) {
	cfg.app = "."
	if len(args) > 0 && !strings.HasPrefix(args[0], "/") {
		cfg.app, cfg.page = site.Split(args[0])
		args = args[1:]
	}
	for _, route := range args {
		if !strings.HasPrefix(route, "/") {
			return config{}, fmt.Errorf("udone shot: %q is not a route, which starts with /; DIR comes first, and only once", route)
		}
	}
	cfg.shot.routes = args
	if len(cfg.shot.routes) == 0 {
		cfg.shot.routes = []string{"/"}
	}
	switch {
	case cfg.shot.width <= 0 || cfg.shot.height <= 0:
		return config{}, fmt.Errorf("udone shot: -width and -height must be above 0, not %d and %d", cfg.shot.width, cfg.shot.height)
	case cfg.shot.scale <= 0:
		return config{}, fmt.Errorf("udone shot: -scale must be above 0, not %g", cfg.shot.scale)
	case cfg.cache == "":
		return config{}, errors.New("no cache directory: set -cache or UDONE_CACHE")
	}
	return cfg, nil
}

// site is the name of the site of cfg.page, the apex if no page is given.
func (cfg config) site() string {
	name, _ := site.Name(cfg.page)
	return name
}

// sites are the names of the sites build writes: that of cfg.page, or those
// of every page the app at appDir has.
func (cfg config) sites(appDir string) ([]string, error) {
	if cfg.page != "" {
		return []string{cfg.site()}, nil
	}
	names, err := site.Names(os.DirFS(appDir))
	if err != nil {
		return nil, err
	}
	if len(names) > 1 && cfg.out != "" {
		return nil, fmt.Errorf("-out takes the output of one page, and the app has %d: name one, as udone build -out DIR %s", len(names), site.Page(names[1]))
	}
	if len(names) > 1 && cfg.metafile != "" {
		return nil, fmt.Errorf("-metafile takes the scripts of one page, and the app has %d: name one, as udone build -metafile FILE %s", len(names), site.Page(names[1]))
	}
	if len(names) == 0 {
		names = []string{""} // Build says that index.html is missing
	}
	return names, nil
}

// dirArg is how the usage of command names the app's directory.
func dirArg(command string) string {
	switch command {
	case "new":
		return "DIR"
	case "shot":
		return "[DIR] [ROUTE...]"
	case "test":
		return "[DIR] [FILE...]"
	}
	return "[DIR]"
}

// solidCompiler is the module at path, UDONE_WASM's, or else the compiler that
// Solid publishes, which is fetched into cacheDir once an app needs it.
func solidCompiler(ctx context.Context, path, cacheDir string, log *slog.Logger) (*wasm.Helper, error) {
	if path != "" {
		binary, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return wasm.New(ctx, binary, filepath.Join(cacheDir, "wazero"), log), nil
	}
	return wasm.NewPublished(ctx, cacheDir, func(version string) {
		fmt.Fprintf(os.Stderr, "downloading the Solid compiler %s (about 2 MB, once)\n", version)
	}, log), nil
}

func run(ctx context.Context, cfg config, log *slog.Logger) (err error) {
	if cfg.command == "build" && os.Getenv("GOGC") == "" {
		// A build allocates its way through esbuild's parses and exits: a
		// heap up to five times what is live, rather than twice, collects
		// less often for its time. GOGC still decides, if set.
		debug.SetGCPercent(buildGCPercent)
	}
	appDir, err := filepath.Abs(cfg.app)
	if err != nil {
		return err
	}
	if cfg.command == "new" {
		if err := scaffold.Write(appDir, cfg.template, majorMinor(version)); err != nil {
			return err
		}
		fmt.Printf("wrote the %s app in %s\n", cfg.template, appDir)
		fmt.Printf("other templates: -template %s\n", otherTemplates(cfg.template))
		cfg.command = "tidy" // adds what the app imports, at the newest versions
		defer func() {
			if err == nil {
				// One command a line: Windows PowerShell 5.1 has no &&.
				fmt.Printf("next:\n  cd %s\n  udone dev\n", cfg.app)
			}
		}()
	}
	cacheDir, err := filepath.Abs(cfg.cache)
	if err != nil {
		return err
	}
	if cfg.command == "shot" && cfg.shot.build { // dist needs no compiler and no packages
		return shoot(ctx, cfg, appDir, cacheDir, nil)
	}
	// What the cache keeps of one app is named by its directory.
	appSum := sha256.Sum256([]byte(appDir))
	appKey := hex.EncodeToString(appSum[:8])
	h, err := solidCompiler(ctx, os.Getenv("UDONE_WASM"), cacheDir, log)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, h.Close(context.WithoutCancel(ctx))) }()
	client := npm.NewClient(npm.Public, cfg.minAge, log)
	client.UseSolidCompiler(h.Production())

	manifestPath := filepath.Join(appDir, "package.json")
	content, err := os.ReadFile(manifestPath)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s has no package.json: name the app's directory, as udone %s DIR, or make a new app with udone new DIR", appDir, cfg.command)
	}
	if err != nil {
		return err
	}
	if err := checkAppVersion(content, version); err != nil {
		return err
	}
	lockPath := filepath.Join(appDir, "js.lock")
	oldLock, err := os.ReadFile(lockPath)
	if errors.Is(err, fs.ErrNotExist) {
		oldLock = nil
	} else if err != nil {
		return err
	}
	locked := oldLock
	if cfg.update {
		locked = nil
	}
	otherLock := "" // the lock of npm or pnpm that tidy takes the versions of
	if cfg.command == "tidy" && !cfg.update && locked == nil {
		if locked, otherLock, err = npm.OtherLock(appDir); err != nil {
			return err
		}
	}
	declared, err := npm.ParseManifest(content)
	if err != nil {
		return err
	}
	for _, w := range experiment.Warnings(declared.Udone.Experiments) {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	if p := declared.Udone.Prerender; p != nil && string(p) != "null" { // null, as absent
		fmt.Fprintf(os.Stderr, "warning: %s\n", prerenderWarning)
	}
	for _, w := range importmap.PluginWarnings(declared.Udone.Plugins) {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	if slices.Contains([]string{"dev", "build", "check"}, cfg.command) && compat.ExperimentalDecorators(appDir) {
		fmt.Fprintf(os.Stderr, "warning: %s\n", decoratorsWarning)
	}
	git := ghpkg.NewSource(gitHosts(), nil)
	if err := git.UseDefaultNetrc(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	client.EnableGit(git)
	isPkg := declaresExports(content)
	// A package's own shape first: what would keep an app from using it.
	if cfg.command == "check" && isPkg {
		problems, advice, err := ghpkg.Check(appDir)
		if err != nil {
			return err
		}
		for _, p := range problems {
			fmt.Println(p)
		}
		for _, a := range advice {
			fmt.Fprintf(os.Stderr, "warning: %s\n", a)
		}
		if cfg.verbose {
			shipped, err := ghpkg.Committed(ctx, appDir)
			if err != nil {
				return err
			}
			for _, f := range shipped {
				fmt.Fprintf(os.Stderr, "ships %s\n", f)
			}
		}
		if len(problems) > 0 {
			return errReported
		}
	}
	// A zero-dependency package has no js.lock of its own; let check and env
	// answer from an empty lock.
	if locked == nil && len(declared.Reqs()) == 0 && (cfg.command == "check" || cfg.command == "env") && isPkg {
		locked = []byte("{\n  \"version\": \"5\"\n}\n")
	}
	// Read here so that every command says what is wrong with them.
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return err
	}
	// From the plugins, which tidy leaves as they are.
	runtime, err := importmap.Runtime(declared.Udone.Plugins)
	if err != nil {
		return err
	}
	if r := declared.SolidBeforeTwo(); r != "" {
		return fmt.Errorf("package.json: solid-js is %q, Solid 1: udone compiles Solid 2 only, with Solid's own 2.0 compiler, whose code needs Solid 2's runtime; move the app to solid-js 2 and @solidjs/web first (https://docs.udone.dev/from-vite)", r)
	}
	jsxSource := importmap.JSXImportSource(runtime) // for the types
	var development, production compiler
	if cfg.command != "env" && cfg.command != "check" {
		// The pack of one app, as a build keeps its own.
		devPack := filepath.Join(cacheDir, "compiled", appKey+".dev.pack")
		development, err = compilerFor(declared, h, false, devPack)
		if err != nil {
			return err
		}
		production, err = compilerFor(declared, h, true, "")
		if err != nil {
			return err
		}
	}
	var added, removed, turnedOn []string // what tidy changed in package.json
	tools, err := declared.NotLocked(oldLock)
	if err != nil {
		return err
	}
	var leftOut []string // of the tools, those nothing in src uses
	if cfg.command == "tidy" {
		result, err := tidy.Tidy(ctx, development, client, appDir, content, locked, tools)
		if err != nil {
			return err
		}
		content, locked = result.Manifest, result.Lock
		added, removed, turnedOn, leftOut = result.Added, result.Removed, result.TurnedOn, result.LeftOut
		if declared, err = npm.ParseManifest(content); err != nil {
			return err
		}
	} else if leftOut, err = tidy.Unused(appDir, declared, tools); err != nil {
		return err
	}
	// What only style sheets @import is resolved without its dependencies.
	sheetsOnly, err := tidy.SheetsOnly(appDir, declared)
	if err != nil {
		return err
	}
	declared = declared.Without(leftOut).ForSheets(sheetsOnly)
	if err := declared.CheckAliases(); err != nil {
		return err
	}
	frozen := cfg.command != "tidy" // new is tidy by now
	packages, newLock, err := client.Resolve(ctx, declared.Reqs(), locked, frozen)
	if err != nil {
		return err
	}
	if cfg.command == "tidy" {
		for _, w := range tidy.OutsideRanges(locals, packages, declared.JSR()) {
			fmt.Fprintln(os.Stderr, "warning: "+w)
		}
	}
	lockID := importmap.LockID(newLock)
	// Packages from git are compiled as they are unpacked, so their tree is
	// named by what compiled them too.
	treeID := lockID
	if slices.ContainsFunc(packages, npm.IsGit) {
		treeID = compiledTreeID(lockID, h.ID())
	}
	// Nil without the plugin, and for env and check, which compile no styles.
	var pin *tailwind.Pin
	if cfg.command != "env" && cfg.command != "check" {
		releases := tailwind.Releases
		if frozen {
			releases = "" // only tidy pins an executable
		}
		if pin, err = tailwindPin(ctx, releases, declared, packages, appDir); err != nil {
			return err
		}
	}
	tailwindOptions := func(pkgDir string) tailwind.Options {
		return tailwind.Options{
			Pin: pin, Releases: tailwind.Releases, AppDir: appDir, CacheDir: cacheDir, PkgDir: pkgDir, Packages: packages, LockID: lockID,
			Downloading: func(version string) {
				fmt.Fprintf(os.Stderr, "downloading Tailwind %s (about 100 MB, once)\n", version)
			},
		}
	}

	// appEnv fetches the app's packages, and web-features when withWebFeatures,
	// and says what udonels needs to know of the app.
	appEnv := func(ctx context.Context, withWebFeatures bool) (appenv.Env, error) {
		pkgDir := treeDir(cacheDir, treeID)
		if err := client.Fetch(ctx, cacheDir, pkgDir, packages); err != nil {
			return appenv.Env{}, err
		}
		// The types of React and the like are packages of their own.
		if err := client.FetchTypes(ctx, cacheDir, pkgDir, packages); err != nil {
			return appenv.Env{}, err
		}
		env := appenv.Env{
			App: filepath.ToSlash(appDir), Packages: filepath.ToSlash(pkgDir), JSXImportSource: jsxSource,
			Plugins: declared.Udone.Plugins, JSR: declared.JSR(),
		}
		for _, p := range locals {
			env.Locals = append(env.Locals, filepath.ToSlash(p.Dir))
		}
		if withWebFeatures {
			data, err := webFeatures(ctx, client, cacheDir)
			if err != nil {
				return appenv.Env{}, err
			}
			env.WebFeatures = filepath.ToSlash(data)
		}
		return env, nil
	}
	switch cfg.command {
	case "env":
		env, err := appEnv(ctx, cfg.webFeatures)
		if err != nil {
			return err
		}
		return appenv.Write(os.Stdout, env)
	case "check":
		env, err := appEnv(ctx, cfg.browsers || cfg.baseline != "")
		if err != nil {
			return err
		}
		var args []string
		if cfg.browsers {
			args = append(args, "-browsers")
		}
		if cfg.baseline != "" {
			args = append(args, "-baseline", cfg.baseline)
		}
		ls, err := udonels(ctx, cacheDir)
		if err != nil {
			return err
		}
		found, err := runUdonels(ctx, ls, env, args, os.Stdout, os.Stderr)
		if err != nil {
			return err
		}
		if found {
			if note := missingRuntime(runtime, declared); note != "" {
				fmt.Fprintln(os.Stderr, note)
			}
			return errReported
		}
		return nil
	case "build":
		sites, err := cfg.sites(appDir)
		if err != nil {
			return err
		}
		pkgDir := treeDir(cacheDir, treeID)
		if err := client.Fetch(ctx, cacheDir, pkgDir, packages); err != nil {
			return err
		}
		// Left nil, not a nil pointer, without the plugin.
		var styles interface {
			Compile(ctx context.Context, file string, minify bool) ([]byte, error)
		}
		if pin != nil {
			opened, err := tailwind.Open(ctx, tailwindOptions(pkgDir))
			if err != nil {
				return err
			}
			styles = opened
		}
		b, err := prerenderBrowser(ctx, appDir, sites, cacheDir)
		if err != nil {
			return err
		}
		// The last one started, whether or not the build succeeds.
		defer func() { stopPrerenderBrowser(b) }()
		var leftOut []string // of every site
		for i, name := range sites {
			out := cfg.out
			if out == "" {
				out = filepath.Join(appDir, site.Out(name))
			}
			outDir, err := filepath.Abs(out)
			if err != nil {
				return err
			}
			// Lost on the site before: if none can take its place, this site's
			// last build stays as it was.
			if b, err = livePrerenderBrowser(ctx, b, appDir, sites[i:], cacheDir); err != nil {
				return err
			}
			built, err := build.Build(ctx, build.Options{Compiler: production, Styles: styles, AppDir: appDir, Name: name, OutDir: outDir, PkgDir: pkgDir, CacheDir: cacheDir, LockID: lockID, Plugins: declared.Udone.Plugins, Base: cfg.base, Locked: packages, JSR: declared.JSR(), Metafile: cfg.metafile})
			if err != nil {
				return err
			}
			for _, w := range built.Warnings {
				fmt.Fprintf(os.Stderr, "warning: %s\n", w)
			}
			// Lost while the site compiled.
			if b, err = livePrerenderBrowser(ctx, b, appDir, sites[i:], cacheDir); err != nil {
				return err
			}
			if err := prerenderPages(ctx, cfg, reach.Site(os.DirFS(appDir), name), outDir, b, runtime); err != nil {
				return err
			}
			if b != nil && b.Gone() && injectedBrowser() {
				if ctx.Err() != nil { // Ctrl-C ends the browser too
					return ctx.Err()
				}
				return errors.New("prerender: the browser that UDONE_BROWSER names was lost while the pages rendered: it crashed, or closed the connection. Build again, or unset UDONE_BROWSER for udone's default browser")
			}
			sources, err := build.WriteCSP(outDir)
			if err != nil {
				return err
			}
			fmt.Printf("built %s\n", outDir)
			fmt.Printf("Content-Security-Policy: script-src %s (in udone/csp.json)\n", strings.Join(sources, " "))
			if len(built.Evals) > 0 {
				fmt.Printf("to use this policy, add 'unsafe-eval' to script-src, or the page may show but not work: without it, the browser blocks %s\n", strings.Join(built.Evals, ", "))
			}
			if i == 0 {
				leftOut = built.LeftOut
			} else {
				leftOut = slices.DeleteFunc(leftOut, func(file string) bool { return !slices.Contains(built.LeftOut, file) })
			}
		}
		record, err := importmap.Read(filepath.Join(appDir, "js.importmap.json"))
		if err != nil {
			return err
		}
		warn(record.Production.Slow)
		// One page of several does not tell what the others refer to.
		if len(leftOut) > 0 && cfg.page == "" {
			fmt.Println(leftOutNote(leftOut))
		}
		return nil
	case "test", "shot":
		var files []string
		if cfg.command == "test" {
			if files, err = testrun.Find(appDir); err != nil {
				return err
			}
			if len(cfg.tests) > 0 {
				if files, err = testrun.Named(appDir, files, cfg.tests); err != nil {
					return err
				}
			}
			if len(files) == 0 {
				fmt.Println("no test files: tests are the files below src named as a_test.ts, a.test.tsx or a.spec.ts")
				return nil
			}
		}
		// Every package from the cache, so that the page loads nothing from
		// the CDN, and Tailwind reads the packages' style sheets.
		pkgDir := treeDir(cacheDir, treeID)
		if err := client.Fetch(ctx, cacheDir, pkgDir, packages); err != nil {
			return err
		}
		// Left nil, not a nil pointer, without the plugin.
		var watched interface {
			Watch(ctx context.Context, file string, poll bool, built func(css []byte), failed func(error)) error
		}
		if pin != nil {
			// The page and its modules load meanwhile; only the style sheets
			// wait. A download still going when the browser is done is stopped.
			openCtx, cancelOpen := context.WithCancel(ctx)
			opening := tailwind.OpenInBackground(openCtx, tailwindOptions(pkgDir))
			defer opening.Wait()
			defer cancelOpen()
			watched = opening
		}
		served := dev.Options{
			Compiler: development, Production: production, Styles: watched, Tailwind: pin, Fetcher: client, AppDir: appDir, Site: cfg.site(), CacheDir: cacheDir,
			PkgDir: pkgDir, LockID: lockID, Packages: packages, Declared: declared,
			// The server's own log: only what goes wrong, such as a module
			// that does not compile.
			Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
		}
		if cfg.command == "shot" {
			return shoot(ctx, cfg, appDir, cacheDir, &served)
		}
		b, err := browserOptions("test", cacheDir)
		if err != nil {
			return err
		}
		var bench *testrun.Bench
		if cfg.bench.on {
			bench = &cfg.bench.Bench
		}
		b.DevTools = cfg.inspect
		return testrun.Run(ctx, testrun.Options{
			Dev: served, Files: files, Run: cfg.run, Browser: b, Timeout: cfg.timeout, Parallel: cfg.parallel, Inspect: cfg.inspect, Verbose: cfg.verbose,
			Bench: bench, Coverage: coverProfile(cfg, appDir), Out: os.Stdout, Log: os.Stderr,
		})
	case "dev":
		pkgDir := treeDir(cacheDir, treeID)
		if cfg.offline || pin != nil || slices.ContainsFunc(packages, func(p npm.Package) bool { return npm.IsGit(p) || npm.OfJSR(p) }) {
			// Not from -cdn, where the browser would go: from the cache. So
			// too for Tailwind, which reads the packages' style sheets, for
			// packages from a git host, which no CDN has compiled, and for
			// JSR's, since the CDN has only the npm registry's packages.
			if err := client.Fetch(ctx, cacheDir, pkgDir, packages); err != nil {
				return err
			}
		}
		ln, err := net.Listen("tcp", cfg.addr)
		if err != nil {
			return fmt.Errorf("cannot listen at %s; if another program has the port, as another udone dev, stop it, or take another port with -addr, as -addr 127.0.0.1:5200: %w", cfg.addr, err)
		}
		// Left nil, not a nil pointer, without the plugin.
		var watched interface {
			Watch(ctx context.Context, file string, poll bool, built func(css []byte), failed func(error)) error
		}
		if pin != nil {
			// The page and its modules load meanwhile; only the style sheets
			// wait. A download still going when dev ends is stopped.
			openCtx, cancelOpen := context.WithCancel(ctx)
			opening := tailwind.OpenInBackground(openCtx, tailwindOptions(pkgDir))
			defer opening.Wait()
			defer cancelOpen()
			watched = opening
		}
		var checkApp func(context.Context) (dev.Checked, error)
		if cfg.check {
			// Found once: offline, dev warns once, not at every save.
			findUdonels := sync.OnceValues(func() (string, error) { return udonels(ctx, cacheDir) })
			// The browsers are worth a warning, not the type errors: dev checks
			// the types without web-features when it cannot fetch them.
			findFeatures := sync.OnceValue(func() string {
				data, err := webFeatures(ctx, client, cacheDir)
				if err != nil {
					log.Warn("no browsers to print: web-features", "err", err)
					return ""
				}
				return filepath.ToSlash(data)
			})
			checkApp = func(ctx context.Context) (dev.Checked, error) {
				ls, err := findUdonels()
				if err != nil {
					return dev.Checked{}, err
				}
				// No baseline: that is check's, -baseline.
				env, err := appEnv(ctx, false)
				if err != nil {
					return dev.Checked{}, err
				}
				env.WebFeatures = findFeatures()
				return devCheck(ctx, ls, env)
			}
		}
		return dev.Serve(ctx, ln, dev.Options{
			Compiler: development, Production: production, Styles: watched, Tailwind: pin, Fetcher: client, AppDir: appDir, Site: cfg.site(), CacheDir: cacheDir, PkgDir: pkgDir,
			LockID: lockID, Packages: packages, Declared: declared, CDN: cfg.cdn, Log: log,
			Check: checkApp, Out: os.Stdout, WalkCache: filepath.Join(cacheDir, "walks", appKey+".json"), WalkKey: walkKey(h),
		})
	}

	// Only tidy, and new through it, gets this far.
	pkgDir := treeDir(cacheDir, treeID)
	if err := client.Fetch(ctx, cacheDir, pkgDir, packages); err != nil {
		return err
	}
	made, err := importmap.Make(ctx, development, production, appDir, pkgDir, packages, declared.JSR(), declared.Udone.Plugins)
	if err != nil {
		return err
	}
	made.Lock, made.Tailwind = lockID, pin
	// Written only after every package passed its integrity check.
	if err := replace(manifestPath, content); err != nil {
		return err
	}
	// Only now: a failure before leaves package.json as it was.
	for _, name := range added {
		fmt.Printf("added %s\n", name)
	}
	for _, name := range removed {
		fmt.Printf("removed %s\n", name)
	}
	for _, name := range turnedOn {
		fmt.Printf("turned on the %s plugin\n", name)
	}
	if otherLock != "" {
		fmt.Printf("took the versions in %s that fit; delete it once done with Vite\n", otherLock)
	}
	if tools := declared.ViteTools(); len(tools) > 0 {
		fmt.Printf("left out Vite's %s; remove them from package.json once done with Vite\n", strings.Join(tools, ", "))
	}
	if len(leftOut) > 0 {
		fmt.Printf("left out %s: nothing in src uses them\n", strings.Join(leftOut, ", "))
	}
	for _, field := range declared.Gone() {
		fmt.Printf("udone no longer reads %s in package.json; remove it\n", field)
	}
	if writtenByUdone(filepath.Join(appDir, "tsconfig.json")) {
		fmt.Println("tsconfig.json is the one udone 0.4.0 wrote, which udone no longer reads; delete it, and its line in .gitignore")
	}
	if err := replace(lockPath, newLock); err != nil {
		return err
	}
	recordPath := filepath.Join(appDir, "js.importmap.json")
	changed, err := importmap.Write(recordPath, made)
	if err != nil {
		return err
	}
	report(recordPath, changed)
	warn(made.Slow)
	return nil
}

// browserOptions are the browser of command: by default chrome-headless-shell,
// kept in cacheDir, or the Chromium that UDONE_BROWSER puts in its place, by
// its full path or its DevTools endpoint.
// What the user should know of it goes to stderr.
func browserOptions(command, cacheDir string) (browser.Options, error) {
	o := browser.Options{
		CacheDir: cacheDir,
		Notef: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "udone "+command+": "+format+"\n", args...)
		},
	}
	if value := os.Getenv("UDONE_BROWSER"); filepath.IsAbs(value) {
		o.Program = value
	} else if value != "" {
		endpoint, err := browser.ParseEndpoint(value)
		if err != nil {
			return browser.Options{}, err
		}
		o.Endpoint = endpoint
	}
	return o, nil
}

// injectedBrowser reports whether UDONE_BROWSER puts a browser in place of the
// default: build fails without it, where it only warns without the default.
func injectedBrowser() bool { return os.Getenv("UDONE_BROWSER") != "" }

// prerenderWarning is the warning for an app that sets udone.prerender.
const prerenderWarning = "udone.prerender in package.json is no longer needed, and changes nothing: build prerenders the pages the app's links reach from /; remove it"

// prerenderBrowser starts the browser that build renders the pages of sites
// in. It fails if one that UDONE_BROWSER puts in place of the default cannot be
// used: called before anything is written, it leaves the last build as it was.
// nil if no site has a page to render, or, with a warning, if the default
// cannot be used.
func prerenderBrowser(ctx context.Context, appDir string, sites []string, cacheDir string) (*browser.Browser, error) {
	app := os.DirFS(appDir)
	if !slices.ContainsFunc(sites, func(name string) bool { return prerender.HasPage(reach.Site(app, name)) }) {
		return nil, nil
	}
	o, err := browserOptions("build", cacheDir)
	if err != nil {
		return nil, fmt.Errorf("prerender: %w", err)
	}
	b, err := browser.Launch(ctx, o)
	switch {
	case err == nil:
		return b, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case injectedBrowser():
		return nil, fmt.Errorf("prerender: %w", err)
	}
	fmt.Fprintf(os.Stderr, "warning: prerender: no browser to render the pages in, so they are written as they were built: %v\n", err)
	return nil, nil
}

// livePrerenderBrowser is b, which may be nil, or, if b has gone, the one that
// prerenderBrowser starts in its place.
func livePrerenderBrowser(ctx context.Context, b *browser.Browser, appDir string, sites []string, cacheDir string) (*browser.Browser, error) {
	if b == nil || !b.Gone() {
		return b, nil
	}
	stopPrerenderBrowser(b)
	return prerenderBrowser(ctx, appDir, sites, cacheDir)
}

// stopPrerenderBrowser stops b, which may be nil. One that does not stop
// cleanly is worth a warning, not a failed build.
func stopPrerenderBrowser(b *browser.Browser) {
	if b == nil {
		return
	}
	if err := b.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: prerender: the browser did not stop cleanly: %v\n", err)
	}
}

// prerenderPages renders the pages of the site app built into outDir, as cfg
// says, into their HTML, in b, which may be nil (see prerenderBrowser).
func prerenderPages(ctx context.Context, cfg config, app fs.FS, outDir string, b *browser.Browser, runtime string) error {
	o := prerender.Options{App: app, OutDir: outDir, Base: cfg.base, RendersInPlace: importmap.RendersInPlace(runtime), React: runtime == importmap.ReactPlugin, Browser: b}
	start := time.Now()
	rep, err := prerender.Run(ctx, o)
	for _, w := range rep.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	if err != nil {
		return fmt.Errorf("prerender: %w", err)
	}
	if rep.Rendered == 0 {
		return nil
	}
	fmt.Printf("prerendered %d pages in %s\n", rep.Rendered, time.Since(start).Round(time.Millisecond))
	return nil
}

// gitHub is github.com, or, for tests, what UDONE_GITHUB_GIT (the git
// server) and UDONE_GITHUB_ARCHIVE (the archives) point at.
// gitHosts maps hostnames to base URLs for tests via UDONE_GIT_HOSTS
// ("host=url,host2=url2") or UDONE_GITHUB_GIT.
func gitHosts() map[string]string {
	hosts := map[string]string{}
	if v := os.Getenv("UDONE_GITHUB_GIT"); v != "" {
		hosts["github.com"] = v
	}
	if v := os.Getenv("UDONE_GIT_HOSTS"); v != "" {
		for entry := range strings.SplitSeq(v, ",") {
			if host, base, ok := strings.Cut(entry, "="); ok && host != "" && base != "" {
				hosts[host] = base
			}
		}
	}
	return hosts
}

// declaresExports reports whether package.json has "exports", as a package
// does and an app does not.
func declaresExports(content []byte) bool {
	var m struct {
		Exports json.RawMessage `json:"exports"`
	}
	return json.Unmarshal(content, &m) == nil && m.Exports != nil
}

// tailwindPin returns the pin of the Tailwind that the app's plugin runs, or
// nil without the plugin. The one js.importmap.json records is kept as long as
// js.lock has its version.
func tailwindPin(ctx context.Context, releases string, declared npm.Manifest, packages []npm.Package, appDir string) (*tailwind.Pin, error) {
	if !slices.Contains(declared.Udone.Plugins, tailwind.Plugin) {
		return nil, nil
	}
	record, err := importmap.Read(filepath.Join(appDir, "js.importmap.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return tailwind.PinFor(ctx, releases, packages, record.Tailwind)
}

// maxLeftOut is how many of the names build left out it prints.
const maxLeftOut = 8

// leftOutNote says what build left out at the top of the app: the page
// refers to none of it, and none of it is a file asked for by a fixed URL.
func leftOutNote(leftOut []string) string {
	names := strings.Join(leftOut[:min(len(leftOut), maxLeftOut)], ", ")
	if more := len(leftOut) - maxLeftOut; more > 0 {
		names += fmt.Sprintf(" and %d more", more)
	}
	return "left out, as the page does not refer to them: " + names
}

// warn tells the user what in the app makes its page slow.
// decoratorsWarning is for an app whose tsconfig.json turns on
// experimentalDecorators, which udone does not read.
const decoratorsWarning = "tsconfig.json turns on experimentalDecorators, which udone ignores: it compiles decorators as standard (TC39) ones.\n" +
	"  With Lit, add accessor to each property, as @property() accessor count = 0, and delete experimentalDecorators and useDefineForClassFields."

// writtenByUdone reports whether the file at path is a tsconfig.json that
// udone 0.4.0 wrote for the editor, which starts so.
func writtenByUdone(path string) bool {
	content, err := os.ReadFile(path)
	return err == nil && bytes.HasPrefix(content, []byte("// Written by udone"))
}

func warn(slow []importmap.Slow) {
	for _, s := range slow {
		fmt.Fprintf(os.Stderr, "warning: %s\n", s)
	}
}

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// compilerFor picks the TSX compiler for the runtime plugin of m, for
// production or development. With none, TSX only loses its types. With the
// react-refresh plugin the development compiler registers components for Fast
// Refresh. The Solid compiler for development keeps what it compiles in the
// file devPack.
func compilerFor(m npm.Manifest, h *wasm.Helper, production bool, devPack string) (compiler, error) {
	runtime, err := importmap.Runtime(m.Udone.Plugins)
	if err != nil {
		return nil, err
	}
	if runtime == importmap.SolidPlugin {
		if production {
			return h.Production(), nil
		}
		return h.Development(devPack), nil
	}
	return jsx.Compiler{
		ImportSource: importmap.JSXImportSource(runtime),
		Production:   production,
		Refresh:      !production && slices.Contains(m.Udone.Plugins, importmap.ReactRefreshPlugin),
	}, nil
}

// walkKey names what dev's walk of the app depends on beside the app's files:
// this udone, by its executable, and the Solid compiler, which UDONE_WASM may
// change alone. It is empty when the executable cannot be found, so that no
// walk is taken.
func walkKey(h *wasm.Helper) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %d %d %s", exe, info.Size(), info.ModTime().UnixNano(), h.ID())
}

// missingRuntime is a note, for an app with no runtime plugin that declares a
// framework, that its JSX compiles for none until the plugin is on, or empty:
// check compiles nothing, so it is not told as tidy, dev and build are.
func missingRuntime(runtime string, declared npm.Manifest) string {
	if runtime != "" {
		return ""
	}
	for _, name := range slices.Sorted(maps.Keys(declared.Dependencies)) {
		if r := importmap.RuntimeOf(name); r != "" {
			return fmt.Sprintf(`note: package.json declares %s, but no runtime plugin: JSX compiles for a framework only with its plugin, "udone": { "plugins": [%q] }`, name, r)
		}
	}
	return ""
}

// webFeatures fetches web-features into the cache, once, and returns its
// data.json.
func webFeatures(ctx context.Context, client *npm.Client, cacheDir string) (string, error) {
	dir := filepath.Join(cacheDir, "web-features", baseline.Package.Version)
	if err := client.Fetch(ctx, cacheDir, dir, []npm.Package{baseline.Package}); err != nil {
		return "", err
	}
	return filepath.Join(dir, "web-features", "data.json"), nil
}

func fileExists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// treeDir holds the unpacked packages of one lock content, so that a version
// change never collides.
func treeDir(cacheDir, lockID string) string {
	return filepath.Join(cacheDir, "trees", lockID)
}

// compiledTreeID names the tree of a lock with packages compiled on unpack:
// by the lock, the build of udone and the Solid compiler, by its module's ID.
func compiledTreeID(lockID, solidID string) string {
	build := version
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" || s.Key == "vcs.modified" {
				build += " " + s.Value
			}
		}
		for _, dep := range info.Deps {
			if dep.Path == "github.com/evanw/esbuild" {
				build += " " + dep.Version + " " + dep.Sum
			}
		}
	}
	sum := sha256.Sum256([]byte(lockID + "\x00" + build + "\x00" + solidID))
	return hex.EncodeToString(sum[:16])
}

func replace(name string, content []byte) error {
	changed, err := files.Replace(name, content)
	if err != nil {
		return err
	}
	report(name, changed)
	return nil
}

func report(name string, changed bool) {
	if changed {
		fmt.Printf("wrote %s\n", filepath.Base(name))
	} else {
		fmt.Printf("%s unchanged\n", filepath.Base(name))
	}
}
