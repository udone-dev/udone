// Command hmr measures how long an edit takes to show in the browser with
// udone's dev server and with Vite's, on the same React counter.
//
// Both servers run at once, each with its page open in headless Chrome. Each
// run edits the component (a new word in its heading) and then the
// stylesheet (a new color), alternating the tools, and times from the write
// until the page shows the change. Before each edit the counter has been
// clicked once; whether it still shows 1 afterwards tells if the edit kept
// the page's state or reloaded it.
//
// With -modules, both edit a generated app of that many components instead
// (see bench/internal/app): the label of the last component, a leaf of the
// tree, and the color of all of them.
//
//	go build -o udone ./cmd/udone
//	go run ./bench/hmr -udone ./udone -wasm solid.wasm
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	runs := flag.Int("n", 20, "edits of each kind per tool")
	modules := flag.Int("modules", 0, "edit a generated app of this many components instead of the counter")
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
	rep, err := run(ctx, root, *bin, *chrome, *runs, *modules)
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

// result is one kind of edit with one tool.
type result struct {
	Tool string    `json:"tool"`
	Edit string    `json:"edit"` // component or css
	Runs int       `json:"runs"`
	Ms   lab.Stats `json:"ms"`
	Kept int       `json:"kept"` // runs after which the button still showed its one click
}

type report struct {
	Date     string   `json:"date"`
	Commit   string   `json:"commit,omitempty"`
	Modules  int      `json:"modules,omitempty"` // of the generated app; 0 for the counter
	Browser  string   `json:"browser"`
	Machine  string   `json:"machine"`
	Results  []result `json:"results"`
	Versions []string `json:"versions"`
}

// tool is a dev server with its app and its page.
type tool struct {
	name string
	dir  string // the app
	url  string
	cmd  *exec.Cmd
	page *browser.Page
	app  target
}

// target is the component the edits change, and how the page shows it.
type target struct {
	file string // below the app
	// edit puts mark in the component's source, in place of the last one.
	edit func(src []byte, mark string) []byte
	// shown is a script that tells whether the page shows mark.
	shown func(mark string) string
	// button is a script for the component's button, and clicked the text
	// it shows after one click on a page just loaded.
	button, clicked string
	// class is what the edits of the style sheet color.
	class string
}

var heading = regexp.MustCompile(`<h1>\{props\.title\}[^<]*</h1>`)

// label is the label of a generated component, as its source writes it.
var label = regexp.MustCompile(`\{props\.label \?\? "(C\d+)[^"]*"\}`)

// counter is the component of the React counter.
var counter = target{
	file: filepath.Join("src", "Counter.tsx"),
	edit: func(src []byte, mark string) []byte {
		return heading.ReplaceAll(src, []byte("<h1>{props.title} "+mark+"</h1>"))
	},
	shown: func(mark string) string {
		return fmt.Sprintf(`document.querySelector('h1')?.textContent.includes(%q)`, mark)
	},
	button:  `document.querySelector('button')`,
	clicked: "count: 1",
	class:   "counter",
}

// generated is the last component of a generated app of n: a leaf, whose
// count starts at n-1.
func generated(n int) target {
	name := fmt.Sprintf("C%d", n-1)
	button := fmt.Sprintf(`[...document.querySelectorAll('button')].find((b) => /^%s\b/.test(b.textContent))`, name)
	return target{
		file: filepath.Join("src", "c", name+".tsx"),
		edit: func(src []byte, mark string) []byte {
			return label.ReplaceAll(src, []byte(`{props.label ?? "${1} `+mark+`"}`))
		},
		shown: func(mark string) string {
			return fmt.Sprintf(`(%s)?.textContent.includes(%q)`, button, mark)
		},
		button:  button,
		clicked: fmt.Sprintf(": %d", n),
		class:   "c",
	}
}

func run(ctx context.Context, root, bin, chrome string, runs, modules int) (report, error) {
	rep := report{Date: time.Now().UTC().Format(time.DateOnly), Machine: lab.Machine(), Modules: modules}
	work, err := os.MkdirTemp("", "udone-hmr-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(work) }() // not actionable: a temporary directory

	cache := filepath.Join(work, "cache")
	udoneApp, viteApp, err := app.Ready(ctx, root, work, bin, cache, modules)
	if err != nil {
		return rep, err
	}
	edited := counter
	if modules > 0 {
		edited = generated(modules)
	}
	udone := &tool{name: "udone", dir: udoneApp, app: edited}
	vite := &tool{name: "vite", dir: viteApp, app: edited}

	var ports [2]int
	for i := range ports {
		if ports[i], err = lab.FreePort(); err != nil {
			return rep, err
		}
	}
	udoneAddr := fmt.Sprintf("127.0.0.1:%d", ports[0])
	udone.url = "http://" + udoneAddr + "/"
	udone.cmd = exec.CommandContext(ctx, bin, "dev", "-cache", cache, "-addr", udoneAddr, udone.dir)
	vite.url = fmt.Sprintf("http://127.0.0.1:%d/", ports[1])
	vite.cmd = exec.CommandContext(ctx, "node", lab.Vite,
		"--host", "127.0.0.1", "--port", strconv.Itoa(ports[1]), "--strictPort")
	vite.cmd.Dir = vite.dir
	tools := []*tool{udone, vite}
	for _, t := range tools {
		if err := t.cmd.Start(); err != nil {
			return rep, err
		}
		defer func() { _ = t.cmd.Process.Kill(); _ = t.cmd.Wait() }() // not actionable: the run is over
		if err := lab.Up(ctx, t.url); err != nil {
			return rep, fmt.Errorf("%s: %w", t.name, err)
		}
	}

	b, err := browser.Launch(ctx, chrome)
	if err != nil {
		return rep, err
	}
	defer b.Close()
	rep.Browser = b.Version
	for _, t := range tools {
		if t.page, err = b.Open(ctx, t.url); err != nil {
			return rep, fmt.Errorf("%s: %w", t.name, err)
		}
		defer t.page.Close()
	}

	times := map[string][]float64{}
	kept := map[string]int{}
	// One edit of each kind first, not counted: the first compile is slow.
	for i := -1; i < runs; i++ {
		order := tools
		if i%2 != 0 {
			order = []*tool{vite, udone}
		}
		for _, t := range order {
			for _, edit := range []string{"component", "css"} {
				ms, still, err := t.edit(ctx, edit, i)
				if err != nil {
					return rep, fmt.Errorf("%s %s edit %d: %w", t.name, edit, i, err)
				}
				if i < 0 {
					continue
				}
				key := t.name + " " + edit
				times[key] = append(times[key], ms)
				if still {
					kept[key]++
				}
			}
		}
	}
	for _, t := range tools {
		for _, edit := range []string{"component", "css"} {
			key := t.name + " " + edit
			rep.Results = append(rep.Results, result{Tool: t.name, Edit: edit, Runs: len(times[key]), Ms: lab.Summarize(times[key]), Kept: kept[key]})
		}
	}
	rep.Versions = lab.Versions(ctx, vite.dir)
	return rep, nil
}

// edit makes edit number i of the kind given and waits until the page shows
// it. It returns the milliseconds that took, and whether the counter kept
// its count.
func (t *tool) edit(ctx context.Context, kind string, i int) (ms float64, kept bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// The count to keep: one click's, on a page that may have reloaded.
	button, clicked := t.app.button, t.app.clicked
	if err := t.page.Wait(ctx, button); err != nil {
		return 0, false, err
	}
	if v, err := t.page.Eval(ctx, `(`+button+`).textContent`); err != nil {
		return 0, false, err
	} else if !strings.Contains(v, clicked) {
		if _, err := t.page.Eval(ctx, `(`+button+`).click()`); err != nil {
			return 0, false, err
		}
		if err := t.page.Wait(ctx, fmt.Sprintf(`(%s).textContent.includes(%q)`, button, clicked)); err != nil {
			return 0, false, err
		}
	}
	// A new mark each time, never one the page already shows.
	mark := fmt.Sprintf("mark%d", i+1000)
	var file, cond string
	var change func([]byte) []byte
	switch kind {
	case "component":
		file = filepath.Join(t.dir, t.app.file)
		cond = t.app.shown(mark)
		change = func(b []byte) []byte { return t.app.edit(b, mark) }
	case "css":
		file = filepath.Join(t.dir, "src", "style.css")
		color := fmt.Sprintf("rgb(%d, 59, 143)", (i+1000)%256)
		class := "." + t.app.class
		cond = fmt.Sprintf(`document.querySelector(%[1]q) && getComputedStyle(document.querySelector(%[1]q)).color === %[2]q`, class, color)
		change = func([]byte) []byte { return []byte(class + " { font-family: system-ui; color: " + color + "; }\n") }
	default:
		return 0, false, errors.New("no edit " + kind)
	}
	src, err := os.ReadFile(file)
	if err != nil {
		return 0, false, err
	}
	next := change(src)
	if string(next) == string(src) {
		return 0, false, fmt.Errorf("the edit changes nothing in %s", file)
	}
	begin := time.Now()
	if err := os.WriteFile(file, next, 0o644); err != nil {
		return 0, false, err
	}
	if err := t.page.Wait(ctx, cond); err != nil {
		return 0, false, fmt.Errorf("the page never showed it: %w", err)
	}
	ms = float64(time.Since(begin)) / float64(time.Millisecond)
	v, err := t.page.Eval(ctx, `(`+button+`)?.textContent ?? ''`)
	if err != nil {
		return 0, false, err
	}
	// Let both servers settle, and the next write get a later mtime.
	time.Sleep(300 * time.Millisecond)
	return ms, strings.Contains(v, clicked), nil
}

// String is the table the command prints.
func (r report) String() string {
	var w strings.Builder
	app := "the counter"
	if r.Modules > 0 {
		app = fmt.Sprintf("%d components", r.Modules)
	}
	fmt.Fprintf(&w, "\n%s; %s, %s, %s\n\n%-6s %-10s %5s %24s %8s\n", app, r.Machine, r.Browser, r.Date, "tool", "edit", "runs", "ms: median [p25 p75] max", "kept")
	for _, x := range r.Results {
		fmt.Fprintf(&w, "%-6s %-10s %5d %10.0f [%.0f %.0f] %.0f %5d/%d\n", x.Tool, x.Edit, x.Runs, x.Ms.Median, x.Ms.P25, x.Ms.P75, x.Ms.Max, x.Kept, x.Runs)
	}
	fmt.Fprintf(&w, "\n%s\n", strings.Join(r.Versions, "\n"))
	return w.String()
}
