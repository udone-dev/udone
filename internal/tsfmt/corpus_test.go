package tsfmt

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorpus formats every TypeScript and JavaScript file below
// TSFMT_CORPUS, a directory, and fails on any it cannot format or whose
// format is not stable. With TSFMT_OUT, it writes each changed file there.
func TestCorpus(t *testing.T) {
	root := os.Getenv("TSFMT_CORPUS")
	if root == "" {
		t.Skip("TSFMT_CORPUS names no directory")
	}
	out := os.Getenv("TSFMT_OUT")
	var files, changed, lines int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(path) {
		case ".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs":
		default:
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		once, err := Format(path, string(src))
		if err != nil {
			if !strings.Contains(err.Error(), ErrSyntax.Error()) {
				t.Errorf("%v", err)
			}
			return nil
		}
		twice, err := Format(path, once)
		if err != nil {
			t.Errorf("second pass: %v", err)
			return nil
		}
		if twice != once {
			t.Errorf("%s: not stable", path)
		}
		if once != strings.ReplaceAll(string(src), "\r\n", "\n") {
			changed++
			lines += diffLines(string(src), once)
			if out != "" {
				rel, _ := filepath.Rel(root, path)
				dst := filepath.Join(out, rel)
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				return os.WriteFile(dst, []byte(once), 0o644)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d files, %d changed, %d lines differ", files, changed, lines)
}

// diffLines counts the lines of a that are not the line of b at the same
// place: a rough size of the change, since Format moves no line.
func diffLines(a, b string) int {
	x := strings.Split(strings.ReplaceAll(a, "\r\n", "\n"), "\n")
	y := strings.Split(b, "\n")
	n := 0
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			n++
		}
	}
	return n + max(len(x), len(y)) - min(len(x), len(y))
}
