// Command udonels holds what udone does with TypeScript's own compiler,
// which it embeds: udone check runs it, and so does udone dev to print the
// type errors, an editor runs it with no command as its language server,
// udonels doc prints a package's types and JSDoc, and udonels fmt, which
// udone fmt runs, formats the app's files. It is a binary of its own
// so that udone stays small for those who never check a type. It resolves
// nothing itself: udone says what the app is, its packages included, as
// appenv's JSON.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/foalk-inc/udone/internal/appenv"
	"github.com/foalk-inc/udone/internal/baseline"
	"github.com/foalk-inc/udone/internal/check"
)

const usage = `udonels holds what udone does with TypeScript's compiler. udone runs it.

Usage:
  udonels [DIR]                serve an editor TypeScript's language server for
                               the app, over standard input and output
  udonels check [flags] [DIR]  print the app's type errors (-baseline widely: and
                               web features beyond it; -browsers: the browsers it needs;
                               -runs-in: the same in a sentence, as udone dev prints it;
                               -fmt: and the files whose format udonels fmt would change)
  udonels doc [flags] PACKAGE [SYMBOL]
                               print a package's types and JSDoc, or one export's,
                               in full (a member after a dot, as Box.get)
  udonels fmt [-check] [PATH...]
                               format the TypeScript and JavaScript files below each
                               directory, or each file, in place (-check: list those
                               whose format differs, and fail); udone fmt runs it
  udonels version              print the release it is of, which udone compares with its own

Run as udone check, it gets the app from udone on its standard input (-env -).
Run by itself, it asks udone env, from UDONE or else the PATH.
`

const envFlagUsage = `"-": the app as udone env writes it, on the standard input, as udone check gives it. Default: ask udone env`

// version is the release, set when it is built for one, as udone's is.
var version = "dev"

// Exit statuses: what check or fmt -check found, as go vet's, and a
// failure to check.
const (
	exitFound  = 1
	exitFailed = 2
)

func main() {
	exit, err := cli(os.Args[1:], os.Stdin, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "udonels:", err)
	}
	os.Exit(exit)
}

// cli runs the command in args and returns the exit status, with the error
// that made it fail, if any.
func cli(args []string, stdin io.Reader, stdout io.Writer) (int, error) {
	if len(args) > 0 && args[0] == "version" {
		if _, err := fmt.Fprintln(stdout, "udonels", version); err != nil {
			return exitFailed, err
		}
		return 0, nil
	}
	if len(args) > 0 && args[0] == "doc" {
		return doc(args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "fmt" {
		return format(args[1:], stdout, os.Stderr)
	}
	if len(args) == 0 || args[0] != "check" {
		return serve(args, stdin, stdout) // what an editor starts
	}
	set := flag.NewFlagSet("udonels check", flag.ContinueOnError)
	set.SetOutput(os.Stderr) // the flags' own messages
	browsers := set.Bool("browsers", false, "also print the earliest version of each browser that supports every web feature the app uses")
	formatToo := set.Bool("fmt", false, "also report each file of src whose format udonels fmt would change, at the first line it would")
	runsIn := set.Bool("runs-in", false, `also print, as the last line, the browsers that run the app, as "Runs in Chrome 111, Safari 16.4", as udone dev prints them`)
	baselineFlag := set.String("baseline", "", "report each use of a web feature beyond this Baseline, and fail: widely, newly or a year, such as 2024")
	envFile := set.String("env", "", envFlagUsage)
	if err := set.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return exitFailed, err
	}
	if set.NArg() > 1 {
		return exitFailed, errors.New("check: one directory at most, and flags before it")
	}
	dir := set.Arg(0)
	if dir == "" {
		dir = "."
	}
	target, err := baseline.ParseTarget(*baselineFlag)
	if err != nil {
		return exitFailed, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	env, err := readEnv(ctx, *envFile, dir, *browsers || *runsIn || target != nil, stdin, os.Stderr)
	if err != nil {
		return exitFailed, err
	}
	found, err := run(ctx, env, target, *browsers, *runsIn, *formatToo, stdout)
	switch {
	case err != nil:
		return exitFailed, err
	case found:
		return exitFound, nil
	}
	return 0, nil
}

// doc prints the documentation of a package, or of one of its exports, in the
// app at the current directory. The app comes from udone env.
func doc(args []string, stdin io.Reader, stdout io.Writer) (int, error) {
	set := flag.NewFlagSet("udonels doc", flag.ContinueOnError)
	set.SetOutput(os.Stderr) // the flags' own messages
	envFile := set.String("env", "", envFlagUsage)
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return exitFailed, err
	}
	if set.NArg() < 1 || set.NArg() > 2 {
		return exitFailed, errors.New("doc: a package and at most one symbol, after the flags")
	}
	dir := "."
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	env, err := readEnv(ctx, *envFile, dir, false, stdin, os.Stderr)
	if err != nil {
		return exitFailed, err
	}
	text, err := check.Doc(ctx, check.Config{
		AppDir: env.App, PkgDir: env.Packages, JSXImportSource: env.JSXImportSource,
		Plugins: env.Plugins, JSR: env.JSR,
	}, set.Arg(0), set.Arg(1))
	if err != nil {
		return exitFailed, err
	}
	if _, err := io.WriteString(stdout, text); err != nil {
		return exitFailed, err
	}
	return 0, nil
}

// serve serves the language server for the app at the directory args name,
// or the current one, until the editor ends it, as gopls does with no command.
// The app comes from udone env.
func serve(args []string, stdin io.Reader, stdout io.Writer) (int, error) {
	set := flag.NewFlagSet("udonels", flag.ContinueOnError)
	set.SetOutput(os.Stderr)
	set.Bool("stdio", true, "talk over standard input and output, the only way it talks; for editors that pass it")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return exitFailed, err
	}
	if set.NArg() > 1 {
		return exitFailed, errors.New(strings.TrimRight(usage, "\n"))
	}
	dir := set.Arg(0)
	if dir == "" {
		dir = "."
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return exitFailed, fmt.Errorf("%q is neither a command nor the app's directory\n\n%s", dir, strings.TrimRight(usage, "\n"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// With web-features, for the Baseline in hovers. Without it, as when it
	// cannot be fetched, the server still serves the types.
	env, err := readEnv(ctx, "", dir, true, stdin, io.Discard)
	if err != nil && ctx.Err() == nil {
		env, err = readEnv(ctx, "", dir, false, stdin, os.Stderr)
	}
	if err != nil {
		return exitFailed, err
	}
	var features *baseline.Data
	if env.WebFeatures != "" {
		if features, err = baseline.Load(env.WebFeatures); err != nil {
			fmt.Fprintln(os.Stderr, "udonels: no Baseline in hovers:", err)
		}
	}
	err = check.Serve(ctx, check.Config{
		AppDir: env.App, PkgDir: env.Packages, JSXImportSource: env.JSXImportSource,
		Locals: env.Locals, Plugins: env.Plugins, JSR: env.JSR, Features: features,
	}, stdin, stdout, os.Stderr)
	if err != nil {
		return exitFailed, err
	}
	return 0, nil
}

// readEnv is the app at dir as udone describes it: on stdin when file is
// "-", or else from udone env, whose messages go to stderr.
func readEnv(ctx context.Context, file, dir string, webFeatures bool, stdin io.Reader, stderr io.Writer) (appenv.Env, error) {
	switch file {
	case "-":
		return appenv.Read(stdin)
	case "":
	default:
		return appenv.Env{}, fmt.Errorf(`-env takes "-", for the standard input, not %q`, file)
	}
	udone := os.Getenv("UDONE")
	if udone == "" {
		udone = "udone"
		if exe, err := os.Executable(); err == nil {
			beside := filepath.Join(filepath.Dir(exe), "udone")
			if filepath.Ext(exe) == ".exe" {
				beside += ".exe"
			}
			if info, err := os.Stat(beside); err == nil && !info.IsDir() {
				udone = beside
			}
		}
	}
	args := []string{"env"}
	if webFeatures {
		args = append(args, "-web-features")
	}
	cmd := exec.CommandContext(ctx, udone, append(args, "--", dir)...)
	cmd.Stderr = stderr // never stdout, which is the editor's in the server
	out, err := cmd.Output()
	if err != nil {
		return appenv.Env{}, fmt.Errorf("udone env: %w", err)
	}
	return appenv.Read(strings.NewReader(string(out)))
}

// run checks the app and prints what it found, with the uses beyond target
// when it is not nil, then the browsers it needs, as a table when browsers
// and as a sentence when runsIn; found is whether it found anything to fix.
func run(ctx context.Context, env appenv.Env, target *baseline.Target, browsers, runsIn, formatToo bool, stdout io.Writer) (found bool, err error) {
	var data *baseline.Data
	if target != nil || browsers || runsIn {
		if env.WebFeatures == "" {
			return false, errors.New("udone did not fetch web-features: run udone env with -web-features")
		}
		if data, err = baseline.Load(env.WebFeatures); err != nil {
			return false, err
		}
	}
	result, err := check.Check(ctx, check.Config{
		AppDir: env.App, PkgDir: env.Packages, JSXImportSource: env.JSXImportSource,
		Locals: env.Locals, Plugins: env.Plugins, JSR: env.JSR, Features: data,
	})
	if err != nil {
		return false, err
	}
	lines := result.Errors
	if target != nil {
		lines = append(lines, data.Violations(*target, result.Uses)...)
	}
	if formatToo {
		differ, err := unformatted(env.App, os.Stderr)
		if err != nil {
			return false, err
		}
		lines = append(lines, differ...)
	}
	var out strings.Builder
	for _, line := range lines {
		out.WriteString(line + "\n")
	}
	if _, err := io.WriteString(stdout, out.String()); err != nil {
		return false, err
	}
	if browsers || runsIn {
		reqs, err := data.Requirements(append(result.Uses, result.Needs...))
		if err != nil {
			return false, err
		}
		if browsers {
			if err := printRequirements(stdout, reqs); err != nil {
				return false, err
			}
		}
		if runsIn {
			if _, err := fmt.Fprintln(stdout, baseline.RunsIn(reqs)); err != nil {
				return false, err
			}
		}
	}
	return len(lines) > 0, nil
}

// printRequirements writes a table of the earliest version of each browser
// that the app needs, with the feature that needs it.
func printRequirements(w io.Writer, reqs []baseline.Requirement) error {
	var table strings.Builder
	for _, r := range reqs {
		version, by := r.Version, ""
		switch {
		case r.By == nil:
			version = "any"
		case version == "":
			version = "none"
		}
		if r.By != nil {
			by = "\t" + r.By.Title() + "\t" + r.By.Pos()
		}
		table.WriteString(r.Name + "\t" + version + by + "\n")
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := io.WriteString(tw, table.String()); err != nil {
		return err
	}
	return tw.Flush()
}
