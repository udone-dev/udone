// Package files writes the files that udone keeps in an app.
package files

import (
	"bytes"
	"os"
	"path/filepath"
	"time"
)

// Replace writes content to name atomically and reports whether it changed
// anything: a file that already holds content is left alone.
func Replace(name string, content []byte) (bool, error) {
	if old, err := os.ReadFile(name); err == nil && bytes.Equal(old, content) {
		return false, nil
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".udone-*")
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	_, werr := f.Write(content)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp, 0o644)
	}
	if werr == nil {
		werr = os.Rename(tmp, name)
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return false, werr
	}
	return true, nil
}

// MoveDir renames the directory from to to. A to that exists afterwards is
// taken to be another udone's copy of the same, made first, and from is left
// for the caller to remove. On Windows a file just written may still be held
// open for a moment, by an antivirus scan or the search indexer, and the
// rename fails until it is let go; it is tried again for up to 5 seconds.
func MoveDir(from, to string) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := os.Rename(from, to)
		if err == nil {
			return nil
		}
		if _, statErr := os.Stat(to); statErr == nil {
			return nil
		}
		if !held(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
