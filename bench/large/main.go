// Command large measures how long udone's dev server and Vite's take to show
// the first page of React apps of growing size: from starting the server to
// the whole tree rendered in headless Chrome.
//
// The apps are generated (see bench/internal/app): a tree of components, the
// same source for both tools. Each run starts a new server and loads the page
// in a fresh browser context. Vite keeps the packages it pre-bundles in
// node_modules/.vite; a "first" start removes it, as a new clone or worktree
// has none, and an "again" start keeps it. udone keeps nothing per app.
//
//	go build -o udone ./cmd/udone
//	go run ./bench/large -udone ./udone -wasm solid.wasm
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/foalk-inc/udone/bench/internal/app"
	"github.com/foalk-inc/udone/bench/internal/browser"
	"github.com/foalk-inc/udone/bench/internal/lab"
)

func main() {
	bin := flag.String("udone", "", "the udone command (go build ./cmd/udone)")
	wasm := flag.String("wasm", "", "solid.wasm")
	chrome := flag.String("chrome", browser.DefaultPath(), "Chrome or Edge")
	runs := flag.Int("n", 5, "starts per tool, size and kind")
	sizes := flag.String("modules", "100,1000", "app sizes, in components, separated by commas")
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
	var modules []int
	for _, f := range strings.Split(*sizes, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil {
			log.Fatalf("-modules: %v", err)
		}
		modules = append(modules, n)
	}
	ctx := context.Background()
	root, err := lab.Output(ctx, ".", "git", "rev-parse", "--show-toplevel")
	if err != nil {
		log.Fatal(err)
	}
	rep, err := run(ctx, root, *bin, *chrome, *runs, modules)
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

// result is the starts of one tool, app size and kind.
type result struct {
	Tool    string    `json:"tool"`
	Modules int       `json:"modules"`
	Start   string    `json:"start"` // first or again
	Runs    int       `json:"runs"`
	Server  lab.Stats `json:"serverMs"` // from starting the server until it answers
	Page    lab.Stats `json:"pageMs"`   // from navigating until the tree has rendered
	Total   lab.Stats `json:"totalMs"`
}

type report struct {
	Date     string   `json:"date"`
	Commit   string   `json:"commit,omitempty"`
	Browser  string   `json:"browser"`
	Machine  string   `json:"machine"`
	Results  []result `json:"results"`
	Versions []string `json:"versions"`
}

func run(ctx context.Context, root, bin, chrome string, runs int, modules []int) (report, error) {
	rep := report{Date: time.Now().UTC().Format(time.DateOnly), Machine: lab.Machine()}
	work, err := os.MkdirTemp("", "udone-large-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(work) }() // not actionable: a temporary directory

	b, err := browser.Launch(ctx, chrome)
	if err != nil {
		return rep, err
	}
	defer b.Close()
	rep.Browser = b.Version

	cache := filepath.Join(work, "cache")
	for _, n := range modules {
		udoneApp, viteApp, err := app.Ready(ctx, root, filepath.Join(work, strconv.Itoa(n)), bin, cache, n)
		if err != nil {
			return rep, err
		}
		if len(rep.Versions) == 0 {
			rep.Versions = lab.Versions(ctx, viteApp)
		}
		servers := []struct {
			name string
			dir  string
			cmd  func(port int) *exec.Cmd
		}{
			{"udone", udoneApp, func(port int) *exec.Cmd {
				return exec.CommandContext(ctx, bin, "dev", "-cache", cache, "-addr", fmt.Sprintf("127.0.0.1:%d", port), udoneApp)
			}},
			{"vite", viteApp, func(port int) *exec.Cmd {
				cmd := exec.CommandContext(ctx, "node", lab.Vite, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--strictPort")
				cmd.Dir = viteApp
				return cmd
			}},
		}
		for _, start := range []string{"first", "again"} {
			for _, s := range servers {
				var server, page, total []float64
				// One start first, not counted: it warms the disk cache.
				for i := -1; i < runs; i++ {
					if start == "first" {
						if err := os.RemoveAll(filepath.Join(s.dir, "node_modules", ".vite")); err != nil {
							return rep, err
						}
					}
					sv, pg, err := once(ctx, b, s.cmd)
					if err != nil {
						return rep, fmt.Errorf("%s, %d modules, %s start: %w", s.name, n, start, err)
					}
					if i >= 0 {
						server, page, total = append(server, sv), append(page, pg), append(total, sv+pg)
					}
				}
				rep.Results = append(rep.Results, result{
					Tool: s.name, Modules: n, Start: start, Runs: runs,
					Server: lab.Summarize(server), Page: lab.Summarize(page), Total: lab.Summarize(total),
				})
			}
		}
	}
	return rep, nil
}

// once starts a server, waits for it to answer, and loads its page; it
// returns both times in ms.
func once(ctx context.Context, b *browser.Browser, server func(port int) *exec.Cmd) (serverMs, pageMs float64, err error) {
	port, err := lab.FreePort()
	if err != nil {
		return 0, 0, err
	}
	cmd := server(port)
	begin := time.Now()
	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }() // not actionable: the start is measured
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	if err := lab.Up(ctx, url); err != nil {
		return 0, 0, err
	}
	serverMs = float64(time.Since(begin)) / float64(time.Millisecond)
	s, err := b.Load(ctx, url, browser.Network{BytesPerSecond: -1})
	if err != nil {
		return 0, 0, err
	}
	return serverMs, s.Ready, nil
}

// String is the table the command prints.
func (r report) String() string {
	var w strings.Builder
	fmt.Fprintf(&w, "\n%s, %s, %s\n\n%-6s %8s %-6s %5s %10s %10s %24s\n", r.Machine, r.Browser, r.Date, "tool", "modules", "start", "runs", "server", "page", "total: median [p25 p75]")
	for _, x := range r.Results {
		fmt.Fprintf(&w, "%-6s %8d %-6s %5d %8.0fms %8.0fms %10.0f [%.0f %.0f]\n", x.Tool, x.Modules, x.Start, x.Runs, x.Server.Median, x.Page.Median, x.Total.Median, x.Total.P25, x.Total.P75)
	}
	fmt.Fprintf(&w, "\n%s\n", strings.Join(r.Versions, "\n"))
	return w.String()
}
