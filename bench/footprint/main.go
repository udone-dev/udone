// Command footprint reports what each tool brings onto the machine for the
// same React counter: the tool itself, the packages installed, their size,
// and how many of them ask to run a script at install.
//
// udone is its one binary and the Solid compiler, and installs nothing into
// the app: the packages go to its cache, and only ever run in the browser.
// Vite needs Node and an install of its packages into node_modules; npm is
// the installer here, with --ignore-scripts as in the other benchmarks, so
// the scripts are counted, not run.
//
//	go build -o udone ./cmd/udone
//	go run ./bench/footprint -udone ./udone -wasm solid.wasm
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/bench/internal/app"
	"github.com/foalk-inc/udone/bench/internal/lab"
)

func main() {
	bin := flag.String("udone", "", "the udone command (go build ./cmd/udone)")
	wasm := flag.String("wasm", "", "solid.wasm")
	commit := flag.String("commit", "", "revision of udone, for the report")
	jsonPath := flag.String("json", "", "write the report here as JSON")
	flag.Parse()
	if *bin == "" || *wasm == "" {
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
	rep, err := run(ctx, root, *bin, *wasm)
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

// tool is what one tool brings.
type tool struct {
	Name           string   `json:"name"`
	ToolBytes      int64    `json:"toolBytes"`      // the programs: udone and its compiler, or node
	Packages       int      `json:"packages"`       // in the lockfile
	InstallFiles   int      `json:"installFiles"`   // written for the app: node_modules, or udone's package tree
	InstallBytes   int64    `json:"installBytes"`   //
	InApp          bool     `json:"inApp"`          // whether the install sits in the app's folder
	InstallScripts []string `json:"installScripts"` // packages that ask to run one
}

type report struct {
	Date     string   `json:"date"`
	Commit   string   `json:"commit,omitempty"`
	Machine  string   `json:"machine"`
	Tools    []tool   `json:"tools"`
	Versions []string `json:"versions"`
}

func run(ctx context.Context, root, bin, wasm string) (report, error) {
	rep := report{Date: time.Now().UTC().Format(time.DateOnly), Machine: lab.Machine()}
	work, err := os.MkdirTemp("", "udone-footprint-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(work) }() // not actionable: a temporary directory
	cache := filepath.Join(work, "cache")
	udoneApp, viteApp, err := app.Ready(ctx, root, work, bin, cache, 0)
	if err != nil {
		return rep, err
	}

	u := tool{Name: "udone", InstallScripts: []string{}}
	for _, f := range []string{bin, wasm} {
		info, err := os.Stat(f)
		if err != nil {
			return rep, err
		}
		u.ToolBytes += info.Size()
	}
	if u.Packages, err = udonePackages(filepath.Join(udoneApp, "js.lock")); err != nil {
		return rep, err
	}
	if u.InstallFiles, u.InstallBytes, err = size(filepath.Join(cache, "trees")); err != nil {
		return rep, err
	}

	v := tool{Name: "vite+npm", InApp: true}
	node, err := exec.LookPath("node")
	if err != nil {
		return rep, err
	}
	info, err := os.Stat(node)
	if err != nil {
		return rep, err
	}
	v.ToolBytes = info.Size()
	if v.Packages, v.InstallScripts, err = npmPackages(filepath.Join(viteApp, "package-lock.json")); err != nil {
		return rep, err
	}
	if v.InstallFiles, v.InstallBytes, err = size(filepath.Join(viteApp, "node_modules")); err != nil {
		return rep, err
	}
	rep.Tools = []tool{u, v}
	rep.Versions = lab.Versions(ctx, viteApp)
	return rep, nil
}

// udonePackages counts the packages in a js.lock.
func udonePackages(lock string) (int, error) {
	data, err := os.ReadFile(lock)
	if err != nil {
		return 0, err
	}
	var l struct {
		NPM map[string]json.RawMessage `json:"npm"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return 0, fmt.Errorf("%s: %w", lock, err)
	}
	return len(l.NPM), nil
}

// npmPackages counts the packages in a package-lock.json, and names those
// that have an install script.
func npmPackages(lock string) (packages int, scripts []string, err error) {
	data, err := os.ReadFile(lock)
	if err != nil {
		return 0, nil, err
	}
	var l struct {
		Packages map[string]struct {
			HasInstallScript bool `json:"hasInstallScript"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return 0, nil, fmt.Errorf("%s: %w", lock, err)
	}
	scripts = []string{}
	for name, p := range l.Packages {
		if name == "" {
			continue // the app itself
		}
		packages++
		if p.HasInstallScript {
			scripts = append(scripts, strings.TrimPrefix(name[strings.LastIndex(name, "node_modules/"):], "node_modules/"))
		}
	}
	slices.Sort(scripts)
	return packages, scripts, nil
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
	fmt.Fprintf(&w, "\n%s, %s\n\n%-9s %10s %9s %8s %11s %7s  %s\n", r.Machine, r.Date, "tool", "tool MB", "packages", "files", "install MB", "in app", "install scripts")
	for _, t := range r.Tools {
		fmt.Fprintf(&w, "%-9s %10.1f %9d %8d %11.1f %7t  %s\n", t.Name, float64(t.ToolBytes)/1e6, t.Packages, t.InstallFiles, float64(t.InstallBytes)/1e6, t.InApp, strings.Join(t.InstallScripts, ", "))
	}
	fmt.Fprintf(&w, "\n%s\n", strings.Join(r.Versions, "\n"))
	return w.String()
}
