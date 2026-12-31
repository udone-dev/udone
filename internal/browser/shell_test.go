package browser

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/foalk-inc/udone/internal/libc"
	"github.com/foalk-inc/udone/internal/offline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShellPlatform(t *testing.T) {
	tests := map[string]struct {
		goos, goarch string
		files        []string
		musl         bool
		want         string
		wantErr      string
	}{
		"linux":            {goos: "linux", goarch: "amd64", files: []string{"/lib64/ld-linux-x86-64.so.2"}, want: "linux64"},
		"alpine":           {goos: "linux", goarch: "amd64", musl: true, wantErr: "no build for this platform, Linux without glibc, such as Alpine: install Chromium and set UDONE_BROWSER"},
		"mac on ARM":       {goos: "darwin", goarch: "arm64", want: "mac-arm64"},
		"mac on Intel":     {goos: "darwin", goarch: "amd64", want: "mac-x64"},
		"windows":          {goos: "windows", goarch: "amd64", want: "win64"},
		"windows on ARM":   {goos: "windows", goarch: "arm64", want: "win64"},
		"linux on ARM":     {goos: "linux", goarch: "arm64", files: []string{"/lib/ld-linux-aarch64.so.1"}, want: "linux-arm64"},
		"alpine on ARM":    {goos: "linux", goarch: "arm64", musl: true, wantErr: "no build for this platform, Linux without glibc, such as Alpine: install Chromium and set UDONE_BROWSER"},
		"alpine, gcompat":  {goos: "linux", goarch: "arm64", musl: true, files: []string{"/lib/ld-linux-aarch64.so.1"}, wantErr: "no build for this platform, Linux without glibc, such as Alpine"},
		"no loader":        {goos: "linux", goarch: "arm64", wantErr: "no build for this platform, Linux without glibc"},
		"linux on RISC-V":  {goos: "linux", goarch: "riscv64", wantErr: "no build for this platform, linux/riscv64: install Chromium and set UDONE_BROWSER"},
		"another platform": {goos: "freebsd", goarch: "amd64", wantErr: "no build for this platform, freebsd/amd64"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := shellPlatform(tt.goos, tt.goarch, tt.musl, func(name string) bool { return slices.Contains(tt.files, name) })

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestLaunch_MissingLibrary has a chrome-headless-shell in the cache that ends
// as on a system without Chrome's libraries.
func TestLaunch_MissingLibrary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("it runs a shell script")
	}
	platform, err := shellPlatform(runtime.GOOS, runtime.GOARCH, libc.Musl(libc.Shell), exists)
	if err != nil {
		t.Skip(err)
	}
	cache := t.TempDir()
	exe := shell{platform: platform}.executable(filepath.Join(cache, "chrome-headless-shell", shellSHA256[platform]))
	require.NoError(t, os.MkdirAll(filepath.Dir(exe), 0o755))
	const said = "error while loading shared libraries: libnss3.so: cannot open shared object file: No such file or directory"
	require.NoError(t, os.WriteFile(exe, []byte("#!/bin/sh\necho '"+said+"' >&2\nexit 127\n"), 0o755))

	_, udones := Launch(t.Context(), Options{CacheDir: cache})
	_, named := Launch(t.Context(), Options{Program: exe})

	assert.ErrorContains(t, udones, said+"\n"+librariesHint)
	assert.ErrorContains(t, named, said)
	assert.NotContains(t, named.Error(), librariesHint, "the libraries it needs are its own")
}

func TestShellSHA256(t *testing.T) {
	for _, platform := range []string{"linux64", "linux-arm64", "mac-arm64", "mac-x64", "win64"} {
		decoded, err := hex.DecodeString(shellSHA256[platform])

		require.NoError(t, err, platform)
		assert.Len(t, decoded, sha256.Size, platform)
	}
}

// shellZip is a zip as Chrome for Testing's for platform, with the program
// and a file beside it.
func shellZip(t *testing.T, platform string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	dir := "chrome-headless-shell-" + platform + "/"
	_, err := w.Create(dir)
	require.NoError(t, err)
	program := shell{platform: platform}.executable("")
	h := &zip.FileHeader{Name: filepath.ToSlash(program), Method: zip.Deflate}
	h.SetMode(0o755)
	f, err := w.CreateHeader(h)
	require.NoError(t, err)
	_, err = f.Write([]byte("the program"))
	require.NoError(t, err)
	f, err = w.Create(dir + "locales/en-US.pak")
	require.NoError(t, err)
	_, err = f.Write([]byte("strings"))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func sum(content []byte) string {
	s := sha256.Sum256(content)
	return hex.EncodeToString(s[:])
}

// shellServer serves archive as each version's zip for every platform, and
// counts the requests.
func shellServer(t *testing.T, archive []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/159.0.1/linux64/chrome-headless-shell-linux64.zip" {
			http.NotFound(w, r)
			return
		}
		_, err := w.Write(archive)
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestShell_Fetch(t *testing.T) {
	archive := shellZip(t, "linux64")
	server, requests := shellServer(t, archive)
	s := shell{base: server.URL, version: "159.0.1", platform: "linux64", sha256: sum(archive)}
	cache := t.TempDir()
	downloads := 0

	exe, err := s.fetch(t.Context(), cache, func() { downloads++ })

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(cache, "chrome-headless-shell", s.sha256, "chrome-headless-shell-linux64", "chrome-headless-shell"), exe)
	content, err := os.ReadFile(exe)
	require.NoError(t, err)
	assert.Equal(t, "the program", string(content))
	assert.FileExists(t, filepath.Join(filepath.Dir(exe), "locales", "en-US.pak"))
	assert.Equal(t, 1, downloads, "the download is announced")
	entries, err := os.ReadDir(filepath.Join(cache, "chrome-headless-shell"))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the zip and the unpacking are gone")

	again, err := s.fetch(t.Context(), cache, func() { downloads++ })

	require.NoError(t, err)
	assert.Equal(t, exe, again)
	assert.Equal(t, int32(1), requests.Load(), "the second time comes from the cache")
	assert.Equal(t, 1, downloads)
}

func TestShell_Fetch_Executable(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("Windows has no executable bit")
	}
	archive := shellZip(t, "linux64")
	server, _ := shellServer(t, archive)
	s := shell{base: server.URL, version: "159.0.1", platform: "linux64", sha256: sum(archive)}

	exe, err := s.fetch(t.Context(), t.TempDir(), nil)

	require.NoError(t, err)
	info, err := os.Stat(exe)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
}

func TestShell_Fetch_HashMismatch(t *testing.T) {
	archive := shellZip(t, "linux64")
	server, _ := shellServer(t, archive)
	pinned := sum([]byte("another zip"))
	s := shell{base: server.URL, version: "159.0.1", platform: "linux64", sha256: pinned}
	cache := t.TempDir()

	_, err := s.fetch(t.Context(), cache, nil)

	assert.ErrorContains(t, err, "has the hash "+sum(archive)+", not the pinned "+pinned+", so it was not unpacked")
	entries, err := os.ReadDir(filepath.Join(cache, "chrome-headless-shell"))
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing is left in the cache")
}

func TestShell_Fetch_NotFound(t *testing.T) {
	server, _ := shellServer(t, nil)
	s := shell{base: server.URL, version: "158.0.1", platform: "linux64", sha256: sum(nil)}

	_, err := s.fetch(t.Context(), t.TempDir(), nil)

	assert.ErrorContains(t, err, "/158.0.1/linux64/chrome-headless-shell-linux64.zip: 404 Not Found")
}

func TestShell_Fetch_Offline(t *testing.T) {
	archive := shellZip(t, "linux64")
	server, _ := shellServer(t, archive)
	s := shell{base: server.URL, version: "159.0.1", platform: "linux64", sha256: sum(archive)}
	cache := t.TempDir()
	exe, err := s.fetch(t.Context(), cache, nil)
	require.NoError(t, err)
	saved := http.DefaultTransport
	http.DefaultTransport = offline.Transport{}
	defer func() { http.DefaultTransport = saved }()

	cached, err := s.fetch(t.Context(), cache, nil)
	_, missing := s.fetch(t.Context(), t.TempDir(), nil)

	require.NoError(t, err)
	assert.Equal(t, exe, cached, "-offline uses the one in the cache")
	assert.ErrorIs(t, missing, offline.Err)
}

func TestShell_Fetch_Incomplete(t *testing.T) {
	archive := shellZip(t, "linux64")
	server, requests := shellServer(t, archive)
	s := shell{base: server.URL, version: "159.0.1", platform: "linux64", sha256: sum(archive)}
	cache := t.TempDir()
	exe, err := s.fetch(t.Context(), cache, nil)
	require.NoError(t, err)
	require.NoError(t, os.Remove(exe)) // quarantined

	_, err = s.fetch(t.Context(), cache, nil)

	assert.ErrorContains(t, err, "the chrome-headless-shell in the cache is incomplete: "+filepath.Join(cache, "chrome-headless-shell", s.sha256)+" has no chrome-headless-shell; delete that directory")
	assert.Equal(t, int32(1), requests.Load(), "it is not downloaded again")
}

func TestUnpack_Outside(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	_, err := w.Create("../evil")
	require.NoError(t, err)
	require.NoError(t, w.Close())
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	require.NoError(t, os.WriteFile(archive, buf.Bytes(), 0o644))

	err = unpack(archive, filepath.Join(dir, "out"))

	assert.ErrorContains(t, err, "../evil is outside the archive")
	assert.NoDirExists(t, filepath.Join(dir, "out"))
	assert.NoFileExists(t, filepath.Join(filepath.Dir(dir), "evil"))
}
