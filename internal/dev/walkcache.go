package dev

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/site"
)

// walkCache keeps the walk of the app at the start of dev in a file, so that
// the next start can take it instead of walking the app again. Without a
// path or key it keeps nothing.
//
// A kept walk is taken only when no file or folder in the app's roots
// (walkRoots) has changed its size, time, kind or where it links, and
// package.json, the entries, the lock and key, which names udone and the
// compiler, are as they were. A file put back with the same size and time
// counts as unchanged, as it does for make and go test. A walk is kept only
// when every file it read is in those roots, and none of them changed within
// racyWindow before the start.
type walkCache struct {
	path     string
	key      string
	cacheDir string // left out of the roots
}

// walkFormat is the version of the file's format, part of its key.
const walkFormat = "3"

// racyWindow is how close to the start of a walk a change may be for the walk
// not to be kept: a file written that soon may change again with no change of
// its time, on a file system that keeps whole seconds, or even seconds as FAT
// does.
const racyWindow = 3 * time.Second

type keptWalk struct {
	Key, Lock, Print string
	Entries          []string
	App              *importmap.App
}

// walkRoots are the folders whose files a kept walk may have read: the app's
// and those of the local packages its package.json declares, which it gives
// too.
func walkRoots(appDir string) ([]string, []localpkg.Package, error) {
	locals, err := localpkg.Read(appDir)
	if err != nil {
		return nil, nil, err
	}
	roots := []string{appDir}
	for _, p := range locals {
		roots = append(roots, p.Dir)
	}
	return roots, locals, nil
}

// leftOut reports whether the file or folder at path stays out of the
// fingerprint of root, one of the app's roots: what is not in root, what a
// walk does not read, and the app's own files that are compared apart or not
// read at all.
func (c walkCache) leftOut(appDir, root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel != "." && !filepath.IsLocal(rel) {
		return true
	}
	rel = filepath.ToSlash(rel)
	switch rel {
	case "dist", "package.json", "index.html", "js.lock", "js.importmap.json":
		if root == appDir {
			return true
		}
	}
	if root == appDir && site.Reserved(rel) {
		return true
	}
	return path == c.cacheDir || slices.ContainsFunc(strings.Split(rel, "/"), func(part string) bool {
		return part == "node_modules" || strings.HasPrefix(part, ".") && part != "."
	})
}

// load returns the kept walk of the app at appDir, if it may be taken, or
// nil and the walk to keep, without its App, once the app is walked: nil
// when it may not be kept.
func (c walkCache) load(appDir, lock string, entries []string) (*importmap.App, *keptWalk) {
	if c.path == "" || c.key == "" {
		return nil, nil
	}
	start := time.Now()
	stamp, newest, err := c.fingerprint(appDir)
	if err != nil {
		return nil, nil
	}
	now := &keptWalk{Key: walkFormat + " " + c.key, Lock: lock, Print: stamp, Entries: entries}
	var kept keptWalk
	if data, err := os.ReadFile(c.path); err == nil && json.Unmarshal(data, &kept) == nil && kept.App != nil &&
		kept.Key == now.Key && kept.Lock == now.Lock && kept.Print == now.Print && slices.Equal(kept.Entries, now.Entries) {
		return kept.App, nil
	}
	if !newest.Before(start.Add(-racyWindow)) {
		return nil, nil
	}
	return nil, now
}

// fingerprint hashes the entries of the app's roots and package.json, and
// gives the newest time of the files among them. Folders count by their
// entries, not their times, which the files left out move too.
func (c walkCache) fingerprint(appDir string) (stamp string, newest time.Time, err error) {
	h := sha256.New()
	manifest, err := os.ReadFile(filepath.Join(appDir, "package.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", newest, err
	}
	sum := sha256.Sum256(manifest)
	h.Write(sum[:])
	roots, _, err := walkRoots(appDir)
	if err != nil {
		return "", newest, err
	}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if c.leftOut(appDir, root, path) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			var size int64
			var mod time.Time
			var link string
			if !d.IsDir() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				size, mod = info.Size(), info.ModTime()
				if mod.After(newest) {
					newest = mod
				}
				if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
					// A link, or a Windows junction: where it points.
					if link, err = os.Readlink(path); err != nil {
						return err
					}
				}
			}
			_, _ = fmt.Fprintf(h, "%s\x00%v\x00%d\x00%d\x00%s\n", path, d.Type(), size, mod.UnixNano(), link)
			return nil
		})
		if err != nil {
			return "", newest, err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), newest, nil
}

// holds reports whether every file of app, walked in appDir, is in the
// fingerprint.
func (c walkCache) holds(appDir string, app *importmap.App) bool {
	if app.Outside {
		return false
	}
	roots, locals, err := walkRoots(appDir)
	if err != nil {
		return false
	}
	for name := range app.Files {
		path := compat.File(appDir, locals, name)
		if !slices.ContainsFunc(roots, func(root string) bool { return !c.leftOut(appDir, root, path) }) {
			return false
		}
	}
	return true
}

// save writes kept to the file.
func (c walkCache) save(kept *keptWalk) error {
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.path)
	f, err := os.CreateTemp(dir, ".walk-*")
	if errors.Is(err, fs.ErrNotExist) {
		if err = os.MkdirAll(dir, 0o755); err == nil {
			f, err = os.CreateTemp(dir, ".walk-*")
		}
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), c.path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
