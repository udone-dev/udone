package npm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/foalk-inc/udone/internal/files"
)

const maxPackageFileSize = 128 << 20

// Fetch unpacks the verified packages into pkgDir, once: an existing pkgDir is
// taken to hold them. Archives are kept in cacheDir/tarballs. Packages of types
// are left out, so two versions of one are no conflict.
func (c *Client) Fetch(ctx context.Context, cacheDir, pkgDir string, packages []Package) error {
	c.unpacking.Lock()
	defer c.unpacking.Unlock()
	packages = slices.DeleteFunc(slices.Clone(packages), types)
	seen := map[string]string{}
	for _, p := range packages {
		if other, ok := seen[p.Name]; ok {
			return fmt.Errorf("only one version per name is supported: %s and %s", other, p.ID)
		}
		seen[p.Name] = p.ID
	}
	for _, a := range packages {
		for _, b := range packages {
			if strings.HasPrefix(a.Name, b.Name+"/") {
				return fmt.Errorf("package path conflict: %s and %s cannot share a parent directory", b.ID, a.ID)
			}
		}
	}
	if _, err := os.Stat(pkgDir); err == nil {
		return nil
	}
	tarballDir := filepath.Join(cacheDir, "tarballs")
	if err := os.MkdirAll(tarballDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pkgDir), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(pkgDir), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, p := range packages {
		if IsGit(p) {
			if p.Name == "." || !filepath.IsLocal(p.Name) {
				return fmt.Errorf("unsafe package name %q", p.Name)
			}
			if err := c.fetchGit(ctx, cacheDir, filepath.Join(tmp, filepath.FromSlash(p.Name)), p); err != nil {
				return err
			}
			c.log.Debug("fetched", "package", p.ID)
			continue
		}
		body, err := c.tarball(ctx, tarballDir, p)
		if err != nil {
			return err
		}
		if err := unpack(tmp, p, body); err != nil {
			return err
		}
		c.log.Debug("fetched", "package", p.ID)
	}
	return files.MoveDir(tmp, pkgDir)
}

// FetchTypes adds the packages of types to pkgDir, which Fetch made, as
// pkgDir/@types/<name>, once: an existing pkgDir/@types is taken to hold them.
// Editors read them; the browser never loads them. Of two versions of one name,
// the newest is kept.
func (c *Client) FetchTypes(ctx context.Context, cacheDir, pkgDir string, packages []Package) error {
	c.unpacking.Lock()
	defer c.unpacking.Unlock()
	dir := filepath.Join(pkgDir, "@types")
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	newest := map[string]Package{}
	for _, p := range packages {
		if old, ok := newest[p.Name]; types(p) && (!ok || semver.Compare("v"+p.Version, "v"+old.Version) > 0) {
			newest[p.Name] = p
		}
	}
	if len(newest) == 0 {
		return nil
	}
	tarballDir := filepath.Join(cacheDir, "tarballs")
	if err := os.MkdirAll(tarballDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(pkgDir, ".types-tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, name := range slices.Sorted(maps.Keys(newest)) {
		body, err := c.tarball(ctx, tarballDir, newest[name])
		if err != nil {
			return err
		}
		if err := unpack(tmp, newest[name], body); err != nil {
			return err
		}
		c.log.Debug("fetched", "package", newest[name].ID)
	}
	typesRoot := filepath.Join(tmp, "@types")
	if _, err := os.Stat(typesRoot); errors.Is(err, fs.ErrNotExist) {
		return os.MkdirAll(dir, 0o755)
	}
	// All at once, so that an interrupted run leaves no half of them.
	return files.MoveDir(typesRoot, dir)
}

// types reports whether p is a DefinitelyTyped package, which holds
// declarations only. Imports of types are stripped before the browser sees the
// code, so nothing ever loads one.
func types(p Package) bool {
	return strings.HasPrefix(p.Name, "@types/")
}

// tarball returns p's verified archive, from dir when possible.
func (c *Client) tarball(ctx context.Context, dir string, p Package) ([]byte, error) {
	encoded, ok := strings.CutPrefix(p.Dist.Integrity, "sha512-")
	want, err := base64.StdEncoding.DecodeString(encoded)
	if !ok || err != nil || len(want) != sha512.Size {
		return nil, fmt.Errorf("%s: unsupported integrity %q", p.ID, p.Dist.Integrity)
	}
	file := filepath.Join(dir, hex.EncodeToString(want)+".tgz")
	if body, err := os.ReadFile(file); err == nil && sha512.Sum512(body) == [sha512.Size]byte(want) {
		return body, nil
	}
	body, err := c.get(ctx, p.Dist.Tarball, "application/octet-stream")
	var status statusError
	if errors.As(err, &status) && (status == http.StatusNotFound || status == http.StatusGone) {
		return nil, rebuilt(p, err)
	}
	if err != nil {
		return nil, err
	}
	if sum := sha512.Sum512(body); sum != [sha512.Size]byte(want) {
		return nil, rebuilt(p, fmt.Errorf("%s: integrity mismatch: got sha512-%s, want %q",
			p.ID, base64.StdEncoding.EncodeToString(sum[:]), p.Dist.Integrity))
	}
	f, err := os.CreateTemp(dir, ".tgz-*")
	if err != nil {
		return nil, err
	}
	tmpName := f.Name()
	_, werr := f.Write(body)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return nil, werr
	}
	if err := os.Rename(tmpName, file); err != nil {
		_ = os.Remove(tmpName)
		if existing, rerr := os.ReadFile(file); rerr == nil && sha512.Sum512(existing) == [sha512.Size]byte(want) {
			return body, nil
		}
		return nil, err
	}
	return body, nil
}

// unpack writes p's files into dir/<name>.
func unpack(dir string, p Package, body []byte) error {
	if p.Name == "." || !filepath.IsLocal(p.Name) {
		return fmt.Errorf("unsafe package name %q", p.Name)
	}
	target := filepath.Join(dir, filepath.FromSlash(p.Name))
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()
	tr := tar.NewReader(zr)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg {
			continue // links and directories are never materialised from the archive
		}
		entryName := strings.TrimPrefix(header.Name, "./")
		_, name, _ := strings.Cut(entryName, "/") // drop the "package/" prefix
		name = strings.TrimPrefix(name, "./")
		if name == "." || !filepath.IsLocal(name) {
			return fmt.Errorf("%s: unsafe path %q", p.ID, header.Name)
		}
		file := filepath.Join(target, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxPackageFileSize+1))
		if err != nil {
			return err
		}
		if len(data) > maxPackageFileSize {
			return fmt.Errorf("%s: %s exceeds %d bytes", p.ID, name, maxPackageFileSize)
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			return err
		}
	}
}

// Files serves "name@version/path" of packages from the unpacked tree.
func Files(tree fs.FS, packages []Package) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range packages {
			if rest, ok := strings.CutPrefix(r.URL.Path, p.Name+"@"+p.Version+"/"); ok {
				name := p.Name + "/" + rest
				if info, err := fs.Stat(tree, name); err != nil || info.IsDir() {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				http.ServeFileFS(w, r, tree, name)
				return
			}
		}
		http.NotFound(w, r)
	})
}

// rebuilt adds to err, of the tarball js.lock names for p, how to lock the one
// JSR's registry serves now. npm.jsr.io builds its tarballs from what was
// published to JSR, and may build a version's again, at another URL; nothing
// promises that it keeps serving the old one, with the same content.
func rebuilt(p Package, err error) error {
	if !OfJSR(p) {
		return err
	}
	return fmt.Errorf("%w (npm.jsr.io may have rebuilt the tarball that js.lock names; run udone tidy -u to lock the one it serves now)", err)
}
