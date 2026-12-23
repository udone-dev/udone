// Command worktree measures what a new git worktree costs before its page
// shows in the browser: the time from "git worktree add" to the first content
// in dev, and the disk and files it adds, with udone and with Vite under npm,
// pnpm, Bun and Deno.
//
// The Vite app is bench/worktree/vite-react, the udone app examples/react: the
// same Counter. Every tool starts from files in git, lockfile included.
//
//	go build -o udone.exe ./cmd/udone
//	go run ./bench/worktree -udone udone.exe -wasm target/wasm32-wasip1/release/solid.wasm
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/foalk-inc/udone/bench/internal/browser"
	"github.com/foalk-inc/udone/bench/internal/lab"
)

func main() {
	bin := flag.String("udone", "", "the udone command (go build ./cmd/udone)")
	wasm := flag.String("wasm", "", "solid.wasm")
	chrome := flag.String("chrome", browser.DefaultPath(), "Chrome or Edge")
	runs := flag.Int("n", 5, "runs per tool and cache state")
	many := flag.Int("worktrees", 10, "worktrees made at once, in the last measurement")
	manyRuns := flag.Int("many-runs", 5, "times to make them")
	only := flag.String("only", "", "measure just these tools, separated by commas")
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
	root, err := output(context.Background(), ".", "git", "rev-parse", "--show-toplevel")
	if err != nil {
		log.Fatal(err)
	}
	cfg := config{root: root, bin: *bin, chrome: *chrome, runs: *runs, many: *many, manyRuns: *manyRuns, add: new(sync.Mutex)}
	if err := run(context.Background(), cfg, *only, *jsonPath); err != nil {
		log.Fatal(err)
	}
}

type config struct {
	root, bin, chrome    string // root: of the repository, where the fixtures are
	runs, many, manyRuns int
	add                  *sync.Mutex // orders git worktree add, which cannot run twice at once
}

// tool is one way to get an app running from a worktree.
type tool struct {
	name    string
	fixture string   // directory below bench/worktree, or examples
	files   []string // what goes into git, relative to the fixture
	install []string // empty: nothing to do
	// dev returns the command that serves the worktree at addr.
	dev func(c config, dir, addr, cache string) *exec.Cmd
	// env is what the install and the server need to keep their caches in cache.
	env func(cache string) []string
}

func tools() []tool {
	vite := func(c config, dir, addr, _ string) *exec.Cmd {
		host, port, _ := net.SplitHostPort(addr)
		cmd := exec.Command("node", filepath.Join("node_modules", "vite", "bin", "vite.js"), "--host", host, "--port", port, "--strictPort")
		cmd.Dir = dir
		return cmd
	}
	viteFiles := []string{"package.json", "vite.config.js", "index.html", "src/main.tsx", "src/Counter.tsx", "src/style.css"}
	return []tool{
		{
			name: "udone", fixture: "examples/react",
			files: []string{"package.json", "js.lock", "js.importmap.json", "index.html", "src/main.tsx", "src/Counter.tsx", "src/style.css"},
			dev: func(c config, dir, addr, cache string) *exec.Cmd {
				return exec.Command(c.bin, "dev", "-cache", cache, "-addr", addr, dir)
			},
			env: func(string) []string { return nil },
		},
		{
			name: "vite+npm", fixture: "bench/worktree/vite-react", files: append([]string{"package-lock.json"}, viteFiles...),
			install: []string{"npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund"}, dev: vite,
			env: func(cache string) []string { return []string{"npm_config_cache=" + cache} },
		},
		{
			name: "vite+pnpm", fixture: "bench/worktree/vite-react", files: append([]string{"pnpm-lock.yaml"}, viteFiles...),
			install: []string{"pnpm", "install", "--frozen-lockfile", "--ignore-scripts"}, dev: vite,
			env: func(cache string) []string { return []string{"npm_config_store_dir=" + cache} },
		},
		{
			name: "vite+bun", fixture: "bench/worktree/vite-react", files: append([]string{"bun.lock"}, viteFiles...),
			install: []string{"bun", "install", "--frozen-lockfile", "--ignore-scripts"}, dev: vite,
			env: func(cache string) []string { return []string{"BUN_INSTALL_CACHE_DIR=" + cache} },
		},
		{
			name: "vite+deno", fixture: "bench/worktree/vite-react", files: append([]string{"deno.lock"}, viteFiles...),
			install: []string{"deno", "install", "--frozen"}, dev: vite,
			env: func(cache string) []string { return []string{"DENO_DIR=" + cache} },
		},
	}
}

// result is one worktree, from nothing to its first content.
type result struct {
	Checkout float64 `json:"checkoutMs"`
	Install  float64 `json:"installMs"`
	Server   float64 `json:"serverMs"` // from the start of the command to the first answer
	Page     float64 `json:"pageMs"`   // from the first answer to the first content
	Total    float64 `json:"totalMs"`
	Files    int     `json:"files"`
	Bytes    int64   `json:"bytes"` // that no cache holds, hard links counted once
}

// summary is the medians of a tool in one cache state.
type summary struct {
	Tool   string  `json:"tool"`
	Cache  string  `json:"cache"` // cold or warm
	Runs   int     `json:"runs"`
	Median result  `json:"median"`
	CV     float64 `json:"totalCV"` // percent
	Max    float64 `json:"totalMaxMs"`
}

// many is what making several worktrees at once costs.
type many struct {
	Tool      string  `json:"tool"`
	Worktrees int     `json:"worktrees"`
	TotalMs   float64 `json:"totalMs"`
	Files     int     `json:"files"`
	Bytes     int64   `json:"bytes"`
	Runs      int     `json:"runs"`
	CV        float64 `json:"totalCV"` // percent
	MaxMs     float64 `json:"totalMaxMs"`
	// CacheBytes is what the tool's cache holds, shared by all worktrees.
	CacheBytes int64 `json:"cacheBytes"`
}

type report struct {
	Date     string    `json:"date"`
	Commit   string    `json:"commit"`
	Browser  string    `json:"browser"`
	Machine  string    `json:"machine"`
	Single   []summary `json:"single"`
	AtOnce   []many    `json:"atOnce"`
	Versions []string  `json:"versions"`
}

func run(ctx context.Context, cfg config, only, jsonPath string) error {
	work, err := os.MkdirTemp("", "udone-worktree-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }() // not actionable: a temporary directory

	b, err := browser.Launch(ctx, cfg.chrome)
	if err != nil {
		return err
	}
	defer b.Close()

	rep := report{Date: time.Now().UTC().Format(time.DateOnly), Browser: b.Version, Machine: machine()}
	rep.Commit, _ = output(ctx, cfg.root, "git", "rev-parse", "--short", "HEAD") // not actionable: an unversioned tree reports no commit
	for _, t := range tools() {
		if only != "" && !slices.Contains(strings.Split(only, ","), t.name) {
			continue
		}
		repo, err := commitFixture(ctx, cfg, t, filepath.Join(work, t.name, "repo"))
		if err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
		cache := filepath.Join(work, t.name, "cache")
		var cold, warm []result
		for i := range cfg.runs {
			if err := os.RemoveAll(cache); err != nil {
				return err
			}
			dir := filepath.Join(work, t.name, "wt-cold-"+strconv.Itoa(i))
			r, err := oneWorktree(ctx, cfg, b, t, repo, cache, dir)
			if err == nil {
				r.Files, r.Bytes, err = footprint(dir, cache)
			}
			if err != nil {
				return fmt.Errorf("%s cold: %w", t.name, err)
			}
			cold = append(cold, r)
		}
		// The last cold run filled the cache.
		for i := range cfg.runs {
			dir := filepath.Join(work, t.name, "wt-warm-"+strconv.Itoa(i))
			r, err := oneWorktree(ctx, cfg, b, t, repo, cache, dir)
			if err == nil {
				r.Files, r.Bytes, err = footprint(dir, cache)
			}
			if err != nil {
				return fmt.Errorf("%s warm: %w", t.name, err)
			}
			warm = append(warm, r)
		}
		rep.Single = append(rep.Single, summarize(t.name, "cold", cold), summarize(t.name, "warm", warm))
		m, err := repeatedAtOnce(ctx, cfg, b, t, repo, cache, filepath.Join(work, t.name, "many"))
		if err != nil {
			return fmt.Errorf("%s at once: %w", t.name, err)
		}
		if _, m.CacheBytes, err = footprint(cache, ""); err != nil {
			return err
		}
		rep.AtOnce = append(rep.AtOnce, m)
		fmt.Printf("%-10s done\n", t.name)
	}
	rep.Versions = versions(ctx)
	fmt.Print(rep)
	if jsonPath == "" {
		return nil
	}
	data, err := json.MarshalIndent(rep, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(jsonPath, append(data, '\n'), 0o644)
}

// commitFixture makes a git repository of the tool's files, as a project that
// has been committed would be.
func commitFixture(ctx context.Context, cfg config, t tool, repo string) (string, error) {
	for _, name := range t.files {
		data, err := os.ReadFile(filepath.Join(cfg.root, filepath.FromSlash(t.fixture), filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		dst := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return "", err
		}
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "-A"},
		{"-c", "user.name=bench", "-c", "user.email=bench@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "app"},
	} {
		if _, err := output(ctx, repo, "git", args...); err != nil {
			return "", err
		}
	}
	return repo, nil
}

// oneWorktree adds a worktree and gets its page on screen, timing each step.
// Its files are left for footprint.
func oneWorktree(ctx context.Context, cfg config, b *browser.Browser, t tool, repo, cache, dir string) (result, error) {
	var r result
	begin := time.Now()
	// git does not support worktrees being added at the same time (one reads
	// the other's half-written files), so they are added one by one for every tool.
	cfg.add.Lock()
	_, err := output(ctx, repo, "git", "worktree", "add", "-q", "--detach", dir)
	cfg.add.Unlock()
	if err != nil {
		return r, err
	}
	r.Checkout = ms(time.Since(begin))

	env := append(os.Environ(), t.env(cache)...)
	if len(t.install) > 0 {
		step := time.Now()
		cmd := exec.CommandContext(ctx, t.install[0], t.install[1:]...)
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			return r, fmt.Errorf("%s: %w\n%s", strings.Join(t.install, " "), err, out)
		}
		r.Install = ms(time.Since(step))
	}

	addr, err := freeAddr()
	if err != nil {
		return r, err
	}
	step := time.Now()
	cmd := t.dev(cfg, dir, addr, cache)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return r, err
	}
	defer func() {
		_ = cmd.Process.Kill() // not actionable: it may have exited already
		_ = cmd.Wait()         // not actionable: reports the kill
	}()
	if err := waitServing(ctx, "http://"+addr+"/"); err != nil {
		return r, err
	}
	r.Server = ms(time.Since(step))

	// Load also opens a fresh browser context and waits after the page is
	// ready, for its last requests; neither is the worktree's time.
	s, err := b.Load(ctx, "http://"+addr+"/", browser.Network{BytesPerSecond: -1})
	if err != nil {
		return r, err
	}
	r.Page = s.Ready
	r.Total = r.Checkout + r.Install + r.Server + r.Page
	return r, nil
}

// repeatedAtOnce makes cfg.many worktrees together cfg.manyRuns times, with the
// cache warm, removing them each time, and reports the median time.
func repeatedAtOnce(ctx context.Context, cfg config, b *browser.Browser, t tool, repo, cache, base string) (many, error) {
	var m many
	var totals []float64
	for i := range cfg.manyRuns {
		one, err := atOnce(ctx, cfg, b, t, repo, cache, filepath.Join(base, strconv.Itoa(i)))
		if err != nil {
			return m, err
		}
		m = one
		totals = append(totals, one.TotalMs)
	}
	st := lab.Summarize(totals)
	m.Runs, m.TotalMs, m.CV, m.MaxMs = len(totals), st.Median, st.CV, st.Max
	return m, nil
}

// atOnce makes cfg.many worktrees together, with the cache warm.
func atOnce(ctx context.Context, cfg config, b *browser.Browser, t tool, repo, cache, base string) (many, error) {
	m := many{Tool: t.name, Worktrees: cfg.many}
	begin := time.Now()
	ends := make([]float64, cfg.many) // when each page was ready, in ms from begin
	var g errgroup.Group
	for i := range cfg.many {
		g.Go(func() error {
			start := ms(time.Since(begin))
			r, err := oneWorktree(ctx, cfg, b, t, repo, cache, base+"-"+strconv.Itoa(i))
			ends[i] = start + r.Total
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return m, err
	}
	m.TotalMs = slices.Max(ends)
	for i := range cfg.many {
		// git names a worktree after its directory, so these must differ from run to run.
		dir := base + "-" + strconv.Itoa(i)
		files, bytes, err := footprint(dir, cache)
		if err != nil {
			return m, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return m, err
		}
		m.Files += files
		m.Bytes += bytes
	}
	return m, nil
}

// footprint is the files in dir and their bytes, without those the cache
// holds and counting a file with several links once.
func footprint(dir, cache string) (files int, bytes int64, err error) {
	held := map[[3]uint64]bool{}
	_ = filepath.WalkDir(cache, func(path string, d fs.DirEntry, err error) error { // not actionable: no cache is no files held
		if err == nil && d.Type().IsRegular() {
			if id, ok := fileID(path); ok {
				held[id] = true
			}
		}
		return nil
	})
	seen := map[[3]uint64]bool{}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir && errors.Is(err, fs.ErrNotExist) {
				return nil // a cache the tool never made holds nothing
			}
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		if d.Name() == ".git" || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		if id, ok := fileID(path); ok {
			if held[id] || seen[id] {
				return nil
			}
			seen[id] = true
		}
		bytes += info.Size()
		return nil
	})
	return files, bytes, err
}

func summarize(name, cache string, rs []result) summary {
	col := func(f func(result) float64) float64 {
		v := make([]float64, len(rs))
		for i, r := range rs {
			v[i] = f(r)
		}
		return lab.Summarize(v).Median
	}
	totals := make([]float64, len(rs))
	for i, r := range rs {
		totals[i] = r.Total
	}
	st := lab.Summarize(totals)
	return summary{
		Tool: name, Cache: cache, Runs: len(rs), CV: st.CV, Max: st.Max,
		Median: result{
			Checkout: col(func(r result) float64 { return r.Checkout }),
			Install:  col(func(r result) float64 { return r.Install }),
			Server:   col(func(r result) float64 { return r.Server }),
			Page:     col(func(r result) float64 { return r.Page }),
			Total:    col(func(r result) float64 { return r.Total }),
			Files:    int(col(func(r result) float64 { return float64(r.Files) })),
			Bytes:    int64(col(func(r result) float64 { return float64(r.Bytes) })),
		},
	}
}

func (r report) String() string {
	var w strings.Builder
	fmt.Fprintf(&w, "\n%s, %s, %s\n\n", r.Machine, r.Browser, r.Date)
	fmt.Fprintf(&w, "%-10s %-5s %4s %9s %9s %9s %9s %9s %6s %8s %6s\n", "", "cache", "runs", "checkout", "install", "server", "page", "total", "cv", "files", "MB")
	for _, s := range r.Single {
		m := s.Median
		fmt.Fprintf(&w, "%-10s %-5s %4d %7.0fms %7.0fms %7.0fms %7.0fms %7.0fms %5.1f%% %8d %6.1f\n",
			s.Tool, s.Cache, s.Runs, m.Checkout, m.Install, m.Server, m.Page, m.Total, s.CV, m.Files, float64(m.Bytes)/1e6)
	}
	fmt.Fprintf(&w, "\n%-10s %9s %4s %9s %6s %8s %8s %9s\n", "at once", "worktrees", "runs", "total", "cv", "files", "MB", "cache MB")
	for _, m := range r.AtOnce {
		fmt.Fprintf(&w, "%-10s %9d %4d %7.0fms %5.1f%% %8d %8.1f %9.1f\n", m.Tool, m.Worktrees, m.Runs, m.TotalMs, m.CV, m.Files, float64(m.Bytes)/1e6, float64(m.CacheBytes)/1e6)
	}
	fmt.Fprintf(&w, "\n%s\n", strings.Join(r.Versions, "\n"))
	return w.String()
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// freeAddr returns an address nothing listens on. The listener is closed
// before the server starts, so another process could take the port in between;
// that would fail the run, not skew it.
func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	return addr, ln.Close()
}

// waitServing polls url until it answers.
func waitServing(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close() // not actionable: the body is not read
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s never answered: %w", url, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func versions(ctx context.Context) []string {
	var out []string
	for _, c := range [][]string{{"node", "--version"}, {"npm", "--version"}, {"pnpm", "--version"}, {"bun", "--version"}, {"deno", "--version"}, {"git", "--version"}} {
		v, err := output(ctx, ".", c[0], c[1:]...)
		if err != nil {
			v = errors.Unwrap(err).Error()
		}
		out = append(out, c[0]+" "+v)
	}
	return out
}

func machine() string {
	return fmt.Sprintf("%s/%s, %d cpus", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
}
