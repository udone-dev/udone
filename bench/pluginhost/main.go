// Command pluginhost measures the plugin host of internal/pluginhost, an
// experiment for ADR 0006 (#14, #376): Solid 2 and React compiled by plugins
// in chrome-headless-shell, against udone's built-in compilers on the same
// files. It reports the host's start-up, the time of one transform, cold and
// warm, and whether the outputs are equal; with -diff, it writes each output
// that is not, both ways, to that directory.
//
//	go run ./bench/pluginhost -n 300 -diff out
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/pluginhost"
	"github.com/foalk-inc/udone/internal/wasm"
	"golang.org/x/sync/errgroup"
)

func main() {
	n := flag.Int("n", 300, "warm transforms of each kind")
	diff := flag.String("diff", "", "write outputs that differ to this directory")
	cache := flag.String("cache", defaultCache(), "udone's cache directory")
	only := flag.String("kinds", "solid,react,react-esbuild,react-swc,react-oxc", "the plugins to measure, by kind")
	pages := flag.Int("pages", 0, "pages of the host (0: its default)")
	flag.Parse()
	ctx := context.Background()
	if err := run(ctx, *cache, *n, *diff, strings.Split(*only, ","), *pages); err != nil {
		log.Fatal(err)
	}
}

func defaultCache() string {
	if dir := os.Getenv("UDONE_CACHE"); dir != "" {
		return dir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "udone")
}

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// file is one file of the corpus.
type file struct {
	path   string // from the repository's root
	source []byte
}

// corpus is every .tsx and .jsx file below dirs.
func corpus(dirs ...string) ([]file, error) {
	var files []file
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || (!strings.HasSuffix(p, ".tsx") && !strings.HasSuffix(p, ".jsx")) {
				return err
			}
			source, err := os.ReadFile(p)
			files = append(files, file{filepath.ToSlash(p), source})
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func run(ctx context.Context, cacheDir string, n int, diffDir string, only []string, pages int) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	client := npm.NewClient(npm.Public, 0, log)
	solidFiles, err := corpus("internal/scaffold/templates/solid/src", "web/src")
	if err != nil {
		return err
	}
	reactFiles, err := corpus("internal/scaffold/templates/react/src", "cmd/udone/testdata/popular/shadcn/src",
		"cmd/udone/testdata/popular/tanstack-router/src", "cmd/udone/testdata/popular/react-router/src", "demos/react/src", "bench/worktree/vite-react/src")
	if err != nil {
		return err
	}
	fmt.Printf("corpus: %d Solid files, %d React files\n\n", len(solidFiles), len(reactFiles))

	helper := wasm.NewPublished(ctx, cacheDir, func(string) {}, log)
	defer helper.Close(ctx) //nolint:errcheck // a measurement: the process ends next
	kinds := []struct {
		name     string
		plugin   string
		files    []file
		dev      compiler
		build    compiler
		template string
		final    bool // the plugin gives JavaScript as udone serves it: no esbuild after it
		eager    bool // workers started at once (pluginhost.Options.EagerWorkers)
	}{
		{"solid", "internal/pluginhost/testdata/plugins/solid", solidFiles, helper.Development(""), helper.Production(), "internal/scaffold/templates/solid/", false, false},
		{"solid-napi", "internal/pluginhost/testdata/plugins/solid-napi", solidFiles, helper.Development(""), helper.Production(), "internal/scaffold/templates/solid/", false, false},
		{"solid-napi-eager", "internal/pluginhost/testdata/plugins/solid-napi", solidFiles, helper.Development(""), helper.Production(), "internal/scaffold/templates/solid/", false, true},
		{"react", "internal/pluginhost/testdata/plugins/react", reactFiles,
			jsx.Compiler{ImportSource: "react", Refresh: true}, jsx.Compiler{ImportSource: "react", Production: true}, "internal/scaffold/templates/react/", false, false},
		{"react-esbuild", "internal/pluginhost/testdata/plugins/esbuild", reactFiles,
			jsx.Compiler{ImportSource: "react", Refresh: true}, jsx.Compiler{ImportSource: "react", Production: true}, "internal/scaffold/templates/react/", true, false},
		{"react-swc", "internal/pluginhost/testdata/plugins/swc", reactFiles,
			jsx.Compiler{ImportSource: "react", Refresh: true}, jsx.Compiler{ImportSource: "react", Production: true}, "internal/scaffold/templates/react/", true, false},
		// oxc does not minify: esbuild finishes its output, as it does Babel's.
		{"react-oxc", "internal/pluginhost/testdata/plugins/oxc", reactFiles,
			jsx.Compiler{ImportSource: "react", Refresh: true}, jsx.Compiler{ImportSource: "react", Production: true}, "internal/scaffold/templates/react/", false, false},
	}
	for _, k := range kinds {
		if !slices.Contains(only, k.name) {
			continue
		}
		fmt.Printf("== %s\n", k.name)
		started := time.Now()
		h, err := pluginhost.Start(ctx, pluginhost.Options{
			Browser: browser.Options{CacheDir: cacheDir}, Plugins: []string{k.plugin}, Client: client, CacheDir: cacheDir, Pages: pages, EagerWorkers: k.eager,
		})
		if err != nil {
			return err
		}
		fmt.Printf("host start-up: %v (browser, page, plugin imported; plugin made for dev)\n", time.Since(started).Round(time.Millisecond))
		err = measure(ctx, h, k.name, k.files, k.dev, k.build, k.template, n, diffDir, k.final)
		if refused := h.Refused(); len(refused) > 0 {
			fmt.Printf("the gate refused: %s\n", strings.Join(refused, ", "))
		}
		if e := h.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		fmt.Println()
	}
	return nil
}

func measure(ctx context.Context, h *pluginhost.Host, kind string, files []file, dev, build compiler, template string, n int, diffDir string, final bool) error {
	var finishing time.Duration // of the last viaHost
	viaHost := func(command string, f file) (string, time.Duration, error) {
		t, err := h.Transform(ctx, command, filepath.Base(f.path), string(f.source))
		if err != nil {
			return "", 0, fmt.Errorf("%s: %w", f.path, err)
		}
		if final {
			finishing = 0
			return t.Code, t.InPage, nil
		}
		start := time.Now()
		code, err := pluginhost.Finish(filepath.Base(f.path), t.Code, command == "build")
		finishing = time.Since(start)
		return code, t.InPage, err
	}
	// Cold: the first file of each, the plugin's first transform, and the
	// built-in compiler's first compile in this process.
	f := files[0]
	start := time.Now()
	if _, _, err := viaHost("dev", f); err != nil {
		return err
	}
	coldHost := time.Since(start)
	start = time.Now()
	if _, err := dev.Compile(ctx, filepath.Base(f.path), f.source); err != nil {
		return err
	}
	coldBuiltIn := time.Since(start)
	fmt.Printf("cold, first transform: plugin %v, built-in %v\n", coldHost.Round(time.Microsecond), coldBuiltIn.Round(time.Microsecond))

	// Equality, for dev and build, of every file.
	for _, command := range []string{"dev", "build"} {
		builtIn := dev
		if command == "build" {
			builtIn = build
		}
		equal, templateEqual, templateFiles := 0, 0, 0
		var differ []string
		for _, f := range files {
			got, _, err := viaHost(command, f)
			if err != nil {
				return err
			}
			want, err := builtIn.Compile(ctx, filepath.Base(f.path), f.source)
			if err != nil {
				return fmt.Errorf("%s: %w", f.path, err)
			}
			inTemplate := strings.HasPrefix(f.path, template)
			if inTemplate {
				templateFiles++
			}
			if got == want {
				equal++
				if inTemplate {
					templateEqual++
				}
				continue
			}
			differ = append(differ, f.path)
			if diffDir != "" {
				base := filepath.Join(diffDir, kind, command, strings.ReplaceAll(f.path, "/", "_"))
				if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(base+".plugin.js", []byte(got), 0o644); err != nil {
					return err
				}
				if err := os.WriteFile(base+".builtin.js", []byte(want), 0o644); err != nil {
					return err
				}
			}
		}
		fmt.Printf("%s output equal to built-in: %d of %d files (template: %d of %d)\n", command, equal, len(files), templateEqual, templateFiles)
		if len(differ) > 0 && len(differ) <= 10 {
			fmt.Printf("  differ: %s\n", strings.Join(differ, ", "))
		}
	}

	// All files at once, as esbuild's load step asks for them in a walk of
	// the app: the plugin page runs one at a time, udone's own compilers
	// several.
	all := func(compile func(f file) error) (time.Duration, error) {
		start := time.Now()
		var g errgroup.Group
		for _, f := range files {
			g.Go(func() error { return compile(f) })
		}
		err := g.Wait()
		return time.Since(start), err
	}
	// Five times: the first also starts the built-in compiler's other
	// instances, and the host's other pages.
	for round := range 5 {
		allHost, err := all(func(f file) error { _, _, err := viaHost("dev", f); return err })
		if err != nil {
			return err
		}
		allBuiltIn, err := all(func(f file) error { _, err := dev.Compile(ctx, filepath.Base(f.path), f.source); return err })
		if err != nil {
			return err
		}
		fmt.Printf("all %d files at once (round %d): plugin %v, built-in %v\n", len(files), round+1, allHost.Round(time.Millisecond), allBuiltIn.Round(time.Millisecond))
	}

	// Warm: n transforms, round the corpus, after the passes above.
	var host, inPage, finish, builtIn []time.Duration
	for i := range n {
		f := files[i%len(files)]
		start := time.Now()
		_, page, err := viaHost("dev", f)
		if err != nil {
			return err
		}
		host = append(host, time.Since(start))
		inPage = append(inPage, page)
		finish = append(finish, finishing)
		start = time.Now()
		if _, err := dev.Compile(ctx, filepath.Base(f.path), f.source); err != nil {
			return err
		}
		builtIn = append(builtIn, time.Since(start))
	}
	fmt.Printf("warm dev, %d transforms:\n  plugin, all:       %s\n  of which the hook: %s\n  of which esbuild:  %s\n  built-in:          %s\n", n, stats(host), stats(inPage), stats(finish), stats(builtIn))
	return nil
}

// stats is the median and the 95th percentile of d.
func stats(d []time.Duration) string {
	s := slices.Clone(d)
	slices.Sort(s)
	at := func(q float64) time.Duration { return s[min(len(s)-1, int(q*float64(len(s))))] }
	return fmt.Sprintf("median %v p95 %v", at(0.5).Round(time.Microsecond), at(0.95).Round(time.Microsecond))
}
