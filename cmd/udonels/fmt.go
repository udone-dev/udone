package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/foalk-inc/udone/internal/tsfmt"
)

// newFileMode is the mode os.WriteFile gives a file it creates. formatFile
// rewrites a file that exists, which keeps its own mode.
const newFileMode = 0o644

// extensions are those of the files udonels fmt formats.
var extensions = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}

// format runs udonels fmt: it formats the TypeScript and JavaScript files of
// each directory args name, or the files they name, in place; with -check,
// it lists those whose format differs instead, and fails if any does. It
// needs nothing of udone env: formatting resolves no package.
func format(args []string, stdout, stderr io.Writer) (int, error) {
	set := flag.NewFlagSet("udonels fmt", flag.ContinueOnError)
	set.SetOutput(stderr)
	check := set.Bool("check", false, "list the files whose format differs, change none, and fail if any differs")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return exitFailed, err
	}
	paths := set.Args()
	if len(paths) == 0 {
		paths = []string{"."}
	}
	var files []string
	for _, path := range paths {
		found, err := sourceFiles(path)
		if err != nil {
			return exitFailed, err
		}
		files = append(files, found...)
	}
	differ, failed := false, false
	for _, file := range files {
		changed, err := formatFile(file, *check)
		switch {
		case err != nil:
			if _, err := fmt.Fprintln(stderr, err); err != nil {
				return exitFailed, err
			}
			failed = true
		case changed && *check:
			if _, err := fmt.Fprintln(stdout, filepath.ToSlash(file)); err != nil {
				return exitFailed, err
			}
			differ = true
		}
	}
	switch {
	case failed:
		return exitFailed, nil // each file has said why
	case differ:
		return exitFound, nil
	}
	return 0, nil
}

// sourceFiles is path, if it is a file, or else the files below it that
// udonels fmt formats, leaving out node_modules, built output (dist,
// docs.dist), hidden directories and files, as Emacs's .#a.ts, and links.
func sourceFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	var files []string
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != path && (name == "node_modules" || name == "dist" || strings.HasSuffix(name, ".dist") || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, ".") {
			return nil
		}
		for _, ext := range extensions {
			if strings.HasSuffix(name, ext) {
				files = append(files, p)
				break
			}
		}
		return nil
	})
	return files, err
}

// unchanged is whether out, the formatted src, differs from src only in
// its encoding: CR LF line endings, as git with core.autocrlf writes them on
// Windows and puts LF back in the repository, or a byte order mark. Those
// are no format to change.
func unchanged(src, out string) bool {
	return out == tsfmt.Normalize(src)
}

// formatFile formats file, writing it unless check, and says whether its
// format differed.
func formatFile(file string, check bool) (bool, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return false, err
	}
	src := string(b)
	out, err := tsfmt.Format(file, src)
	if err != nil {
		return false, err
	}
	if unchanged(src, out) {
		return false, nil
	}
	if check {
		return true, nil
	}
	if strings.HasPrefix(src, "\uFEFF") {
		out = "\uFEFF" + out // as the file's editor saved it
	}
	return true, os.WriteFile(file, []byte(out), newFileMode)
}
