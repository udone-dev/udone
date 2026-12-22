// Command build compares production builds of the same React counter by udone
// and by Vite: how long the build takes, what it writes, and how fast the
// result loads in headless Chrome over an emulated network.
//
// One more returning visit comes after a deploy: one component's text is
// changed, each tool builds the app again, and the server swaps the new output
// in at the same URLs between the first visit and the second.
//
// Every load is timed twice: with text gzipped, and with it compressed with
// brotli, which most hosts and CDNs send to a browser.
//
// The udone app is examples/react, the Vite app bench/worktree/vite-react,
// installed with npm before anything is timed. Both outputs hold everything
// the page loads, served by the same server.
//
// Vite keeps nothing between builds but node_modules, so "udone" builds with
// only its package trees kept, the equivalent: what it compiled, minified and
// resolved is removed before each build. "udone-cached" keeps all of it, a
// rebuild of an app that has not changed. "udone-prerender" is "udone" with
// the prerender experiment, which writes the page's first render into its
// HTML; Vite builds as it does by default, with no plugin that does that.
//
// Each load also times when the page answers a click on its first button
// ("interactive"), for prerendered HTML shows content before its scripts
// can answer.
//
//	go build -o udone ./cmd/udone
//	go run ./bench/build -udone ./udone -wasm udone-solid.wasm
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/foalk-inc/udone/bench/internal/app"
	"github.com/foalk-inc/udone/bench/internal/browser"
	"github.com/foalk-inc/udone/bench/internal/lab"
)

func main() {
	bin := flag.String("udone", "", "the udone command (go build ./cmd/udone)")
	wasm := flag.String("wasm", "", "udone-solid.wasm")
	chrome := flag.String("chrome", browser.DefaultPath(), "Chrome or Edge")
	port := flag.Int("port", 8443, "port of the server for the page loads")
	builds := flag.Int("builds", 10, "builds per tool")
	modules := flag.Int("modules", 0, "build a generated app of this many components, not the counter")
	loads := flag.Int("n", 20, "page loads per tool and network")
	commit := flag.String("commit", "", "revision of udone, for the report")
	jsonPath := flag.String("json", "", "write the report here as JSON")
	flag.Parse()
	if *bin == "" || *wasm == "" || *chrome == "" {
		flag.Usage()
		os.Exit(2)
	}
	// udone takes the Solid compiler from UDONE_WASM, in every command run here.
	if err := os.Setenv("UDONE_WASM", *wasm); err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	root, err := lab.Output(ctx, ".", "git", "rev-parse", "--show-toplevel")
	if err != nil {
		log.Fatal(err)
	}
	cfg := config{root: root, bin: *bin, chrome: *chrome, port: *port, builds: *builds, loads: *loads, modules: *modules}
	rep, err := run(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	rep.Commit = *commit
	fmt.Print(rep)
	if *jsonPath == "" {
		return
	}
	data, err := json.MarshalIndent(rep, "", "\t")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*jsonPath, append(data, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
}

type config struct {
	root, bin, chrome   string
	port, builds, loads int
	modules             int // 0: the counter as committed
}

// build is what one tool's production build costs and writes.
type build struct {
	Tool     string  `json:"tool"`
	Runs     int     `json:"runs"`
	MedianMs float64 `json:"medianMs"`
	CV       float64 `json:"cv"` // percent
	Files    int     `json:"files"`
	Bytes    int64   `json:"bytes"` // of the output, packages included
}

type report struct {
	Date      string       `json:"date"`
	Commit    string       `json:"commit,omitempty"`
	Machine   string       `json:"machine"`
	Modules   int          `json:"modules"` // 0: the counter
	Builds    []build      `json:"builds"`
	PageLoads []lab.Report `json:"pageLoads"` // a is vite, b is udone or udone-prerender
	Versions  []string     `json:"versions"`
}

func run(ctx context.Context, cfg config) (report, error) {
	rep := report{Date: time.Now().UTC().Format(time.DateOnly), Machine: lab.Machine()}
	work, err := os.MkdirTemp("", "udone-build-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(work) }() // not actionable: a temporary directory

	cache := filepath.Join(work, "cache")
	udoneApp, viteApp, err := app.Ready(ctx, cfg.root, work, cfg.bin, cache, cfg.modules)
	if err != nil {
		return rep, err
	}
	rep.Modules = cfg.modules
	prerenderApp, err := withPrerender(udoneApp, filepath.Join(work, "udone-prerender-app"))
	if err != nil {
		return rep, err
	}
	site := filepath.Join(work, "site")
	udoneBuild := func(app string) func(out string) *exec.Cmd {
		return func(out string) *exec.Cmd {
			return exec.CommandContext(ctx, cfg.bin, "build", "-cache", cache, "-out", out, "-base", "./", app)
		}
	}
	udone := udoneBuild(udoneApp)
	tools := []struct {
		name string
		cold bool // the build caches are removed before each build
		cmd  func(out string) *exec.Cmd
	}{
		{"vite", false, func(out string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, "node", lab.Vite, "build", "--base", "./", "--outDir", out, "--emptyOutDir", "--logLevel", "warn")
			cmd.Dir = viteApp
			return cmd
		}},
		{"udone", true, udone},
		{"udone-cached", false, udone},
		{"udone-prerender", true, udoneBuild(prerenderApp)},
	}
	for _, t := range tools {
		out := filepath.Join(site, t.name)
		var times []float64
		// One build first, not counted: it warms the disk cache and, for Vite, Node's.
		for i := range cfg.builds + 1 {
			if t.cold {
				if err := clearBuildCaches(cache); err != nil {
					return rep, err
				}
			}
			cmd := t.cmd(out)
			begin := time.Now()
			if b, err := cmd.CombinedOutput(); err != nil {
				return rep, fmt.Errorf("%s build: %w\n%s", t.name, err, b)
			}
			if i > 0 {
				times = append(times, float64(time.Since(begin))/float64(time.Millisecond))
			}
		}
		files, bytes, err := size(out)
		if err != nil {
			return rep, err
		}
		st := lab.Summarize(times)
		rep.Builds = append(rep.Builds, build{Tool: t.name, Runs: len(times), MedianMs: st.Median, CV: st.CV, Files: files, Bytes: bytes})
	}

	// The app changed in one component, built again by vite and udone into
	// next, as a deploy would: for the returning visit after a change.
	next := filepath.Join(work, "next")
	// A host revalidates the page by its date, which counts seconds: the new
	// page must be at least a second newer than the one it replaces.
	time.Sleep(time.Second)
	for _, a := range []string{viteApp, udoneApp} {
		if err := app.Change(a, cfg.modules); err != nil {
			return rep, err
		}
	}
	for _, t := range tools {
		if t.name == "udone-cached" || t.name == "udone-prerender" {
			continue // the same output as udone's, or not loaded after a deploy
		}
		if b, err := t.cmd(filepath.Join(next, t.name)).CombinedOutput(); err != nil {
			return rep, fmt.Errorf("%s build after a change: %w\n%s", t.name, err, b)
		}
	}

	cert, trust, err := lab.Certificate()
	if err != nil {
		return rep, err
	}
	b, err := browser.Launch(ctx, cfg.chrome, trust)
	if err != nil {
		return rep, err
	}
	defer b.Close()
	url := func(name string) lab.Variant {
		return lab.Variant{Name: name, URL: fmt.Sprintf("https://127.0.0.1:%d/%s/index.html", cfg.port, name)}
	}
	// The connections the outputs load over.
	networks := []lab.Network{
		{RTT: 50, Mbps: 20, Interactive: true},
		{RTT: 100, Mbps: 20, Interactive: true},
		{RTT: 100, Mbps: 20, HTTP1: true, Interactive: true},
		{RTT: 0, Mbps: 0, Interactive: true},
		{RTT: 50, Mbps: 20, Repeat: true, Interactive: true},
	}
	// compare loads each udone output against Vite's on srv, then closes it.
	compare := func(srv *http.Server, n lab.Network, udones ...string) error {
		defer func() {
			_ = srv.Close() // not actionable: the next network starts its own server
		}()
		for _, udone := range udones {
			r, err := lab.Compare(ctx, b, url("vite"), url(udone), cfg.loads, n)
			if err != nil {
				return err
			}
			rep.PageLoads = append(rep.PageLoads, r)
		}
		return nil
	}
	// Gzip first, then every network again with brotli.
	for _, br := range []bool{false, true} {
		for _, n := range networks {
			n.Brotli = br
			// The protocol is the server's, so each network has its own.
			srv, err := lab.Serve(site, "", cfg.port, n.HTTP1, n.Brotli, cert)
			if err != nil {
				return rep, err
			}
			if err := compare(srv, n, "udone", "udone-prerender"); err != nil {
				return rep, err
			}
		}
		// The returning visit again, but the second load comes after the deploy
		// of the changed app, at the same URLs and with the same headers.
		srv, deploy, err := lab.ServeDeploy(site, next, cfg.port, false, br, cert)
		if err != nil {
			return rep, err
		}
		if err := compare(srv, lab.Network{RTT: 50, Mbps: 20, Brotli: br, Repeat: true, Deploy: deploy, Interactive: true}, "udone"); err != nil {
			return rep, err
		}
	}
	rep.Versions = lab.Versions(ctx, viteApp)
	return rep, nil
}

// withPrerender copies the udone app into dir with the prerender experiment
// turned on in its package.json, and returns dir.
func withPrerender(udoneApp, dir string) (string, error) {
	if err := os.CopyFS(dir, os.DirFS(udoneApp)); err != nil {
		return "", err
	}
	manifest := filepath.Join(dir, "package.json")
	content, err := os.ReadFile(manifest)
	if err != nil {
		return "", err
	}
	var m map[string]any
	if err := json.Unmarshal(content, &m); err != nil {
		return "", err
	}
	settings, _ := m["udone"].(map[string]any)
	if settings == nil {
		settings = map[string]any{}
		m["udone"] = settings
	}
	settings["experiments"] = []string{"prerender"}
	content, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	return dir, os.WriteFile(manifest, append(content, '\n'), 0o644)
}

// clearBuildCaches removes from the cache what only builds keep there: the
// modules compiled, the package files minified and the lock resolved. The
// package trees stay, as Vite's node_modules does, and so does the compiled
// compiler (wazero), which is udone's own install rather than the app's.
func clearBuildCaches(cache string) error {
	for _, dir := range []string{"compiled", "minified", "resolved"} {
		if err := os.RemoveAll(filepath.Join(cache, dir)); err != nil {
			return err
		}
	}
	return nil
}

// size is the files below dir and their bytes.
func size(dir string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		bytes += info.Size()
		return nil
	})
	return files, bytes, err
}

// String is the table the command prints.
func (r report) String() string {
	var w strings.Builder
	fmt.Fprintf(&w, "\n%s, %s\n\n%-12s %5s %10s %6s %6s %9s\n", r.Machine, r.Date, "build", "runs", "median", "cv", "files", "kB")
	for _, b := range r.Builds {
		fmt.Fprintf(&w, "%-12s %5d %8.0fms %5.1f%% %6d %9.1f\n", b.Tool, b.Runs, b.MedianMs, b.CV, b.Files, float64(b.Bytes)/1000)
	}
	for _, p := range r.PageLoads {
		fmt.Fprintf(&w, "\n%s", p)
	}
	fmt.Fprintf(&w, "\n%s\n", strings.Join(r.Versions, "\n"))
	return w.String()
}
