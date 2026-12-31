package browser

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/foalk-inc/udone/internal/files"
)

// The browser udone starts is chrome-headless-shell from Chrome for Testing:
// the headless build of Chrome, which opens a page several times as fast as
// the full browser does, at one version on every machine. udone pins it, as
// it pins web-features: the version changes with udone, and Chrome for
// Testing publishes no checksums, so the SHA-256 of each platform's zip is
// recorded here, and a zip without it is not unpacked.
const (
	shellVersion = "159.0.8154.59"
	shellBase    = "https://storage.googleapis.com/chrome-for-testing-public"
)

// shellSHA256 is the SHA-256 of chrome-headless-shell-<platform>.zip, by
// Chrome for Testing's name of the platform.
var shellSHA256 = map[string]string{
	"linux-arm64": "d5ab64c278bdc6902aa45101a5b35901436e6f1334c4792a5272a1f1976f1359",
	"linux64":     "175781202ddace36fc99c5f7ea3d610bb43a6e0bebe318ac61fd4480b0d3f693",
	"mac-arm64":   "ecc6d4de24a3b0319fd1c6b7c284d05c6798ce4649c4b74a7d657fd6ad1b4c3b",
	"mac-x64":     "a4d6ed656087e7465f2a72a59878680497b3b1771c38fa10292b576bd0bc6566",
	"win64":       "634e2d077112b1e86f8cdea50aaecd6c47e53c247009fe9c200c54aa281f2ea2",
}

// linuxLoader is what starts chrome-headless-shell on Linux, by GOARCH. A
// system of glibc's may lack it too, as NixOS, which keeps it elsewhere.
var linuxLoader = map[string]string{
	"amd64": "/lib64/ld-linux-x86-64.so.2",
	"arm64": "/lib/ld-linux-aarch64.so.1",
}

// ErrNoBuild is the error of Launch on a platform chrome-headless-shell has
// no build for.
var ErrNoBuild = errors.New("chrome-headless-shell has no build for this platform")

// shellPlatform is Chrome for Testing's name of the platform that runs on
// goos and goarch, whose C library is musl or not. exists reports whether the
// system has a file.
func shellPlatform(goos, goarch string, isMusl bool, exists func(string) bool) (string, error) {
	switch {
	case goos == "linux" && linuxLoader[goarch] != "" && (isMusl || !exists(linuxLoader[goarch])):
		return "", fmt.Errorf("%w, Linux without glibc, such as Alpine: install Chromium and set UDONE_BROWSER to its full path", ErrNoBuild)
	case goos == "linux" && goarch == "amd64":
		return "linux64", nil
	case goos == "linux" && goarch == "arm64":
		return "linux-arm64", nil
	case goos == "darwin" && goarch == "arm64":
		return "mac-arm64", nil
	case goos == "darwin" && goarch == "amd64":
		return "mac-x64", nil
	case goos == "windows" && (goarch == "amd64" || goarch == "arm64"): // Windows on ARM runs x64
		return "win64", nil
	}
	return "", fmt.Errorf("%w, %s/%s: install Chromium and set UDONE_BROWSER to its full path", ErrNoBuild, goos, goarch)
}

// librariesHint is what to do when chrome-headless-shell exits saying that the
// system lacks a library, as bare container images do.
const librariesHint = "this system lacks libraries that Chrome needs: install them (https://docs.udone.dev/testing#libraries), " +
	"or install Chromium and set UDONE_BROWSER to its full path"

// startShell starts the chrome-headless-shell at exe, with args besides
// udone's own.
func startShell(ctx context.Context, exe string, args []string) (*Browser, error) {
	b, err := startBrowser(ctx, exe, args)
	if err != nil && strings.Contains(err.Error(), "error while loading shared libraries") {
		return nil, fmt.Errorf("%w\n%s", err, librariesHint)
	}
	return b, err
}

// shell is where chrome-headless-shell for platform is fetched from and kept.
type shell struct {
	base     string // where Chrome for Testing's builds are, as shellBase
	version  string
	platform string
	sha256   string // of the zip
}

func (s shell) url() string {
	return s.base + "/" + s.version + "/" + s.platform + "/chrome-headless-shell-" + s.platform + ".zip"
}

// executable is the path of the program below dir, where the zip is unpacked.
func (s shell) executable(dir string) string {
	name := "chrome-headless-shell"
	if strings.HasPrefix(s.platform, "win") {
		name += ".exe"
	}
	return filepath.Join(dir, "chrome-headless-shell-"+s.platform, name)
}

// fetch returns the executable in cacheDir, fetching the zip, checking its
// hash and unpacking it the first time. Fetching calls downloading first,
// since it takes a few seconds. With -offline, a shell already in the cache
// is used, and one that is not fails as every other request does.
func (s shell) fetch(ctx context.Context, cacheDir string, downloading func()) (_ string, err error) {
	if cacheDir == "" {
		return "", errors.New("udone needs a cache to keep chrome-headless-shell in")
	}
	dir := filepath.Join(cacheDir, "chrome-headless-shell", s.sha256)
	exe := s.executable(dir)
	if _, err := os.Stat(exe); err == nil {
		return exe, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// Unpacking makes dir whole or not at all, so a dir without the program
	// has lost it since, to an antivirus say: downloading again would not
	// put it back.
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("the chrome-headless-shell in the cache is incomplete: %s has no %s; delete that directory, and udone fetches it again", dir, filepath.Base(exe))
	}
	if downloading != nil {
		downloading()
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	archive, err := s.download(ctx, filepath.Dir(dir))
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, os.Remove(archive)) }()
	if err := unpack(archive, dir); err != nil {
		return "", fmt.Errorf("unpack %s: %w", s.url(), err)
	}
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("%s holds no %s", s.url(), filepath.Base(exe))
	}
	return exe, nil
}

// download writes the zip to a new file in dir, and returns its name if its
// content has the hash.
func (s shell) download(ctx context.Context, dir string) (name string, err error) {
	url := s.url()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s", url, res.Status)
	}
	temp, err := os.CreateTemp(dir, "download-*.zip")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temp.Name()))
		}
	}()
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(temp, hash), res.Body)
	if err = errors.Join(err, temp.Close()); err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != s.sha256 {
		return "", fmt.Errorf("%s has the hash %s, not the pinned %s, so it was not unpacked", url, got, s.sha256)
	}
	return temp.Name(), nil
}

// unpack unpacks the zip archive into dir, which appears only once all of
// it is there. It holds only directories and regular files, all below dir.
func unpack(archive, dir string) (err error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, z.Close()) }()
	temp, err := os.MkdirTemp(filepath.Dir(dir), "unpack-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temp)) }() // gone already when renamed
	for _, f := range z.File {
		if !filepath.IsLocal(f.Name) {
			return fmt.Errorf("%s is outside the archive", f.Name)
		}
		target := filepath.Join(temp, filepath.FromSlash(f.Name))
		mode := f.Mode()
		switch {
		case mode.IsDir():
			err = os.MkdirAll(target, 0o755)
		case mode.IsRegular():
			err = unpackFile(f, target, mode.Perm()|0o600)
		default:
			err = fmt.Errorf("%s is not a file", f.Name)
		}
		if err != nil {
			return err
		}
	}
	return files.MoveDir(temp, dir)
}

func unpackFile(f *zip.File, target string, perm fs.FileMode) (err error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	w, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return errors.Join(err, w.Close())
}
