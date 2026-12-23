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
// docs.dist) and hidden directories.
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

// unformatted is a line for each file of the app's src whose format
// differs, as udonels check prints a type error: the file, from app, and the
// first line that udonels fmt would change. src is what check checks the
// types of, so build output and vendored scripts beside it are left out. A
// file that does not parse is left out, since the type errors name its
// syntax error, and so is one the formatter cannot format, which it says on
// warn, so that the type errors are still printed.
func unformatted(app string, warn io.Writer) ([]string, error) {
	files, err := sourceFiles(filepath.Join(app, "src"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, file := range files {
		src, out, err := formatted(file)
		if errors.Is(err, tsfmt.ErrSyntax) {
			continue
		}
		if err != nil {
			if _, err := fmt.Fprintln(warn, "udonels: not checking the format:", err); err != nil {
				return nil, err
			}
			continue
		}
		if unchanged(src, out) {
			continue
		}
		name := file
		if rel, err := filepath.Rel(app, file); err == nil {
			name = rel
		}
		lines = append(lines, fmt.Sprintf("%s:%d:1: not formatted: udone fmt formats it", filepath.ToSlash(name), firstChangedLine(tsfmt.Normalize(src), out)))
	}
	return lines, nil
}

// firstChangedLine is the number, from 1, of the first line of src that out
// changes.
func firstChangedLine(src, out string) int {
	a, b := strings.Split(src, "\n"), strings.Split(out, "\n")
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i + 1
		}
	}
	return n + 1
}

// unchanged is whether out, the formatted src, differs from src only in
// its encoding: CR LF line endings, as git with core.autocrlf writes them on
// Windows and puts LF back in the repository, or a byte order mark. Those
// are no format to change.
func unchanged(src, out string) bool {
	return out == tsfmt.Normalize(src)
}

// formatted is file's text and the text udonels fmt makes of it.
func formatted(file string) (src, out string, err error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", "", err
	}
	out, err = tsfmt.Format(file, string(b))
	return string(b), out, err
}

// formatFile formats file, writing it unless check, and says whether its
// format differed.
func formatFile(file string, check bool) (bool, error) {
	src, out, err := formatted(file)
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
	info, err := os.Stat(file)
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(file, []byte(out), info.Mode().Perm())
}
