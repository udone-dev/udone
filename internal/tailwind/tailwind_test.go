package tailwind

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/foalk-inc/udone/internal/npm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUses(t *testing.T) {
	tests := map[string]struct {
		css  string
		want bool
	}{
		"the framework":           {css: `@import "tailwindcss";`, want: true},
		"single quotes":           {css: `@import 'tailwindcss';`, want: true},
		"a part of it":            {css: `@import "tailwindcss/theme.css" layer(theme);`, want: true},
		"url()":                   {css: `@import url("tailwindcss");`, want: true},
		"url() unquoted":          {css: `@import url(tailwindcss);`, want: true},
		"in upper case":           {css: `@IMPORT "tailwindcss";`},
		"@reference in a comment": {css: `/* @reference "./app.css"; */`},
		"borrowed to @apply":      {css: `@reference "./app.css"; a { @apply underline; }`, want: true},
		"no space":                {css: `@import"tailwindcss";`, want: true},
		"plain CSS":               {css: `body { margin: 0 }`},
		"another package":         {css: `@import "tailwindcss-animate";`},
		"only in a comment":       {css: `/* @import "tailwindcss"; */`},
		"after a comment":         {css: "/* theme */\n@import \"tailwindcss\";", want: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, uses([]byte(tt.css)))
		})
	}
}

func locked(version string) []npm.Package {
	return []npm.Package{{Name: "tailwindcss", Version: version}}
}

func TestPinFor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v4.1.0/sha256sums.txt" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("aa  ./tailwindcss-linux-x64\nbb  ./tailwindcss-windows-x64.exe\n"))
	}))
	t.Cleanup(server.Close)

	pin, err := PinFor(t.Context(), server.URL, locked("4.1.0"), &Pin{Version: "4.0.0"})

	require.NoError(t, err)
	assert.Equal(t, &Pin{Version: "4.1.0", SHA256: map[string]string{
		"tailwindcss-linux-x64": "aa", "tailwindcss-windows-x64.exe": "bb",
	}}, pin)
}

// The recorded hashes are what is trusted, so the release is not asked again.
func TestPinFor_Recorded(t *testing.T) {
	recorded := &Pin{Version: "4.1.0", SHA256: map[string]string{"tailwindcss-linux-x64": "aa"}}

	pin, err := PinFor(t.Context(), "http://unused.invalid", locked("4.1.0"), recorded)

	require.NoError(t, err)
	assert.Same(t, recorded, pin)
}

// dev and build ask no release, so that they run only what tidy recorded.
func TestPinFor_NotRecorded(t *testing.T) {
	tests := map[string]*Pin{
		"nothing recorded":  nil,
		"another version's": {Version: "4.0.0"},
	}
	for name, recorded := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := PinFor(t.Context(), "", locked("4.1.0"), recorded)

			assert.ErrorContains(t, err, "run udone tidy")
		})
	}
}

func TestPinFor_Refused(t *testing.T) {
	tests := map[string]struct {
		packages []npm.Package
		want     string
	}{
		"not a dependency": {want: `"tailwindcss": "^4"`},
		"an older major":   {packages: locked("3.4.0"), want: "runs Tailwind 4"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := PinFor(t.Context(), "http://unused.invalid", tt.packages, nil)

			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func mustAsset(t *testing.T) string {
	t.Helper()
	name, err := asset()
	require.NoError(t, err)
	return name
}

// release serves content as this system's executable.
func release(t *testing.T, content string) (url string, pin *Pin) {
	t.Helper()
	name := mustAsset(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v4.1.0/"+name {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(server.Close)
	sum := sha256.Sum256([]byte(content))
	return server.URL, &Pin{Version: "4.1.0", SHA256: map[string]string{name: hex.EncodeToString(sum[:])}}
}

func write(t *testing.T, name, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
	require.NoError(t, os.WriteFile(name, []byte(content), 0o644))
}

func TestOpen(t *testing.T) {
	url, pin := release(t, "the executable")
	pkgDir, cacheDir := t.TempDir(), t.TempDir()
	write(t, filepath.Join(pkgDir, "@scope", "animate", "package.json"), "{}")
	write(t, filepath.Join(pkgDir, "@scope", "animate", "dist", "animate.css"), "a {}")
	write(t, filepath.Join(pkgDir, "@scope", "animate", "plugin.js"), "run()")
	downloads := 0
	o := Options{Pin: pin, Releases: url, CacheDir: cacheDir, PkgDir: pkgDir, LockID: "lock", Downloading: func(string) { downloads++ }}

	c, err := Open(t.Context(), o)
	require.NoError(t, err)
	_, err = Open(t.Context(), o)
	require.NoError(t, err)

	got, err := os.ReadFile(c.executable)
	require.NoError(t, err)
	assert.Equal(t, "the executable", string(got))
	assert.Equal(t, 1, downloads, "the second time it is in the cache")
	assert.FileExists(t, filepath.Join(c.modules, "@scope", "animate", "package.json"))
	assert.FileExists(t, filepath.Join(c.modules, "@scope", "animate", "dist", "animate.css"))
	assert.NoFileExists(t, filepath.Join(c.modules, "@scope", "animate", "plugin.js"), "no package code can be run")
}

// A package's sheet is copied with the files it names by a relative url()
// named by packageScheme, as js.importmap.json names them, for PackageURLs.
func TestOpen_PackageURLs(t *testing.T) {
	url, pin := release(t, "the executable")
	pkgDir := t.TempDir()
	write(t, filepath.Join(pkgDir, "@scope", "font", "package.json"), "{}")
	write(t, filepath.Join(pkgDir, "@scope", "font", "files", "a.woff2"), "font")
	write(t, filepath.Join(pkgDir, "@scope", "font", "files", "a b.woff2"), "font")
	write(t, filepath.Join(pkgDir, "@scope", "font", "index.css"), `@import "./more.css";
@import url(./more.css) layer(base);
/* url(./files/a.woff2) */
@font-face { src: url(./files/a.woff2) format("woff2"), url('./files/a.woff2?#iefix'), url("./files/missing.woff2"), url("./files/a b.woff2"), url(data:font/woff2;base64,AA), url(/abs.woff2), url(https://cdn.example/a.woff2) }`)
	packages := []npm.Package{{Name: "@scope/font", Version: "5.0.0"}}

	c, err := Open(t.Context(), Options{Pin: pin, Releases: url, CacheDir: t.TempDir(), PkgDir: pkgDir, Packages: packages, LockID: "lock"})

	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(c.modules, "@scope", "font", "index.css"))
	require.NoError(t, err)
	assert.Equal(t, `@import "./more.css";
@import url(./more.css) layer(base);
/* url(./files/a.woff2) */
@font-face { src: url("udone-package:@scope/font@5.0.0/files/a.woff2") format("woff2"), url("udone-package:@scope/font@5.0.0/files/a.woff2?#iefix"), url("./files/missing.woff2"), url("./files/a b.woff2"), url(data:font/woff2;base64,AA), url(/abs.woff2), url(https://cdn.example/a.woff2) }`, string(got))
}

func TestPackageURLs(t *testing.T) {
	css := []byte(`@font-face{src:url(udone-package:@scope/font@5.0.0/files/a.woff2)format("woff2"),url("udone-package:@scope/font@5.0.0/files/a.woff2?#iefix")}`)

	got, err := PackageURLs(css, func(file string) (string, error) { return "/npm/" + file, nil })

	require.NoError(t, err)
	assert.Equal(t, `@font-face{src:url(/npm/@scope/font@5.0.0/files/a.woff2)format("woff2"),url("/npm/@scope/font@5.0.0/files/a.woff2?#iefix")}`, string(got))
}

func TestPackageURLs_Error(t *testing.T) {
	css := []byte(`a{background:url(udone-package:x@1.0.0/a.png)}b{background:url(udone-package:x@1.0.0/b.png)}`)

	got, err := PackageURLs(css, func(file string) (string, error) { return "", errors.New("no " + file) })

	assert.EqualError(t, err, "no x@1.0.0/a.png", "the first")
	assert.Equal(t, string(css), string(got))
}

func TestOpen_WrongHash(t *testing.T) {
	url, pin := release(t, "the executable")
	name := mustAsset(t)
	pin.SHA256[name] = hex.EncodeToString(make([]byte, sha256.Size))
	cacheDir := t.TempDir()

	_, err := Open(t.Context(), Options{Pin: pin, Releases: url, CacheDir: cacheDir, PkgDir: t.TempDir(), LockID: "lock"})

	assert.ErrorContains(t, err, "so it was not run")
	left, err := os.ReadDir(filepath.Join(cacheDir, "tailwind", pin.SHA256[name]))
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestOpen_HashFromRecordIsChecked(t *testing.T) {
	pin := &Pin{Version: "4.1.0", SHA256: map[string]string{mustAsset(t): "../../elsewhere"}}

	_, err := Open(t.Context(), Options{Pin: pin, CacheDir: t.TempDir()})

	assert.ErrorContains(t, err, "not a SHA-256")
}

func TestUsesFile(t *testing.T) {
	tw := &fstest.MapFile{Data: []byte(`@import "tailwindcss";`)}
	tests := map[string]struct {
		files map[string]string
		want  bool
	}{
		"itself":                    {files: map[string]string{"src/a.css": `@import "tailwindcss";`}, want: true},
		"plain":                     {files: map[string]string{"src/a.css": `p {}`}},
		"through ./":                {files: map[string]string{"src/a.css": `@import "./tw.css";`}, want: true},
		"through ../":               {files: map[string]string{"src/a.css": `@import "../src/tw.css";`}, want: true},
		"through /, the app's root": {files: map[string]string{"src/a.css": `@import "/src/tw.css";`}, want: true},
		"through url()":             {files: map[string]string{"src/a.css": `@import url("./tw.css") layer(base);`}, want: true},
		"through two sheets":        {files: map[string]string{"src/a.css": `@import './b.css';`, "src/b.css": `@import "./tw.css";`}, want: true},
		"with a query":              {files: map[string]string{"src/a.css": `@import "./tw.css?v=1";`}, want: true},
		"to a plain sheet":          {files: map[string]string{"src/a.css": `@import "./b.css";`, "src/b.css": `p {}`}},
		"in a comment":              {files: map[string]string{"src/a.css": `/* @import "./tw.css"; */`}},
		"to a missing sheet":        {files: map[string]string{"src/a.css": `@import "./gone.css"; @import "./tw.css";`}, want: true},
		"in a cycle":                {files: map[string]string{"src/a.css": `@import "./b.css";`, "src/b.css": `@import "./a.css";`}},
		"to another site":           {files: map[string]string{"src/a.css": `@import "//cdn.example/tw.css";`}},
		"to a package's sheet":      {files: map[string]string{"src/a.css": `@import "modern-normalize";`}},
		"out of the app":            {files: map[string]string{"src/a.css": `@import "../../tw.css";`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := fstest.MapFS{"src/tw.css": tw, "tw.css": tw}
			for name, content := range tt.files {
				app[name] = &fstest.MapFile{Data: []byte(content)}
			}

			got, err := UsesFile(app, "src/a.css")

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUsesFile_Missing(t *testing.T) {
	_, err := UsesFile(fstest.MapFS{}, "src/a.css")

	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// A sheet it cannot tell about is an error, not one that has no Tailwind.
func TestUsesFile_StatError(t *testing.T) {
	app := fakeStatErrFS{
		MapFS: fstest.MapFS{
			"src/a.css":  {Data: []byte(`@import "./tw.css";`)},
			"src/tw.css": {Data: []byte(`@import "tailwindcss";`)},
		},
		name: "src/tw.css",
		err:  fs.ErrPermission,
	}

	_, err := UsesFile(app, "src/a.css")

	assert.ErrorIs(t, err, fs.ErrPermission)
}

// fakeStatErrFS is app with the file name there, but err from Stat of it.
type fakeStatErrFS struct {
	fstest.MapFS
	name string
	err  error
}

var _ fs.StatFS = fakeStatErrFS{}

func (f fakeStatErrFS) Stat(name string) (fs.FileInfo, error) {
	if name == f.name {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: f.err}
	}
	return f.MapFS.Stat(name)
}

func TestSheets(t *testing.T) {
	tests := map[string]struct {
		app  fs.FS
		want []string
	}{
		"linked or imported, all under src": {
			app: fstest.MapFS{
				"src/app.css":        {Data: []byte(`@import "tailwindcss";`)},
				"src/parts/more.css": {Data: []byte(`@reference "../app.css";`)},
				"src/plain.css":      {Data: []byte(`p {}`)},
				"src/index.css":      {Data: []byte(`@import "./app.css";`)},
				"src/main.ts":        {Data: []byte(`@import "tailwindcss";`)},
				"other/x.css":        {Data: []byte(`@import "tailwindcss";`)},
				"src/.old/theme.css": {Data: []byte(`@import "tailwindcss";`)},
				"src/.#app.css":      {Data: []byte(`@import "tailwindcss";`)},
			},
			want: []string{"src/app.css", "src/index.css", "src/parts/more.css"},
		},
		"no src": {app: fstest.MapFS{"index.html": {}}},
		"a file gone as it is read": {
			app:  gone{fstest.MapFS{"src/a.css": {}, "src/b.css": {Data: []byte(`@import "tailwindcss";`)}}, "src/a.css"},
			want: []string{"src/b.css"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Sheets(tt.app)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// gone is app with the file name listed but not there to open, as when an
// editor removes it during a walk.
type gone struct {
	fstest.MapFS
	name string
}

func (g gone) Open(name string) (fs.File, error) {
	if name == g.name {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return g.MapFS.Open(name)
}

func (g gone) ReadFile(name string) ([]byte, error) {
	if name == g.name {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return g.MapFS.ReadFile(name)
}

func TestFollow(t *testing.T) {
	output := filepath.Join(t.TempDir(), "out.css")
	require.NoError(t, os.WriteFile(output, []byte(".flex{display:flex}"), 0o644))
	// What Tailwind 4.3.5 printed in watch mode: the first build, a build of
	// a broken sheet, and one after it was fixed.
	stderr := strings.Join([]string{
		"\x1b[3m\x1b[1m\x1b[34m≈\x1b[39m\x1b[22m\x1b[23m tailwindcss \x1b[34mv4.3.5\x1b[39m",
		"",
		"Done in 89ms",
		"Error:",
		"┌",
		"│ Error: Cannot apply unknown utility class `nonexistent-class`",
		"└",
		"Done in 7s",
		"Done in 66ms",
	}, "\n")
	var got []string
	built := func(css []byte) { got = append(got, "built "+string(css)) }
	failed := func(err error) { got = append(got, "failed "+err.Error()) }

	err := follow(strings.NewReader(stderr), "src/app.css", output, built, failed)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"built .flex{display:flex}",
		"failed tailwindcss src/app.css: Error: Cannot apply unknown utility class `nonexistent-class`",
		"built .flex{display:flex}",
	}, got)
}

func TestFollow_FirstBuildFails(t *testing.T) {
	output := filepath.Join(t.TempDir(), "out.css") // never written
	var errs []error

	err := follow(strings.NewReader("│ Error: ENOENT: no such file or directory\nDone in 6s\n"), "src/app.css", output,
		func([]byte) { t.Error("built, with no CSS") }, func(err error) { errs = append(errs, err) })

	require.NoError(t, err)
	require.Len(t, errs, 1)
	assert.ErrorContains(t, errs[0], "ENOENT")
}

func TestAssetFor(t *testing.T) {
	tests := map[string]struct {
		goos, goarch string
		musl         bool
		want         string
		wantErr      bool
	}{
		"Windows":         {goos: "windows", goarch: "amd64", want: "tailwindcss-windows-x64.exe"},
		"Windows on ARM":  {goos: "windows", goarch: "arm64", want: "tailwindcss-windows-x64.exe"},
		"Windows, 32-bit": {goos: "windows", goarch: "386", wantErr: true},
		"macOS on Intel":  {goos: "darwin", goarch: "amd64", want: "tailwindcss-macos-x64"},
		"macOS on ARM":    {goos: "darwin", goarch: "arm64", want: "tailwindcss-macos-arm64"},
		"Linux":           {goos: "linux", goarch: "amd64", want: "tailwindcss-linux-x64"},
		"Linux with musl": {goos: "linux", goarch: "arm64", musl: true, want: "tailwindcss-linux-arm64-musl"},
		"Linux on RISC-V": {goos: "linux", goarch: "riscv64", wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := assetFor(tt.goos, tt.goarch, tt.musl)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A line longer than a bufio.Scanner takes does not stop the reading: what
// Tailwind prints after it, and the builds, still come.
func TestFollow_LongLine(t *testing.T) {
	output := filepath.Join(t.TempDir(), "out.css")
	require.NoError(t, os.WriteFile(output, []byte(".ok{}"), 0o644))
	stderr := "│ " + strings.Repeat("a", 128*1024) + "\nDone in 5ms\nDone in 5ms\n"
	var got []string
	built := func(css []byte) { got = append(got, "built "+string(css)) }
	failed := func(err error) { got = append(got, "failed") }

	err := follow(strings.NewReader(stderr), "src/app.css", output, built, failed)

	require.NoError(t, err)
	assert.Equal(t, []string{"failed", "built .ok{}"}, got)
}

func TestImportURLs(t *testing.T) {
	tests := map[string]struct {
		css  string
		want []string
	}{
		"each way of writing it": {
			css:  `@import "a.css"; @import 'b.css'; @import url("c.css"); @import url('d.css'); @import url(e.css);`,
			want: []string{"a.css", "b.css", "c.css", "d.css", "e.css"},
		},
		"with a layer after it": {css: `@import "pkg/x.css" layer(base);`, want: []string{"pkg/x.css"}},
		"in a comment":          {css: `/* @import "a.css"; */ @import "b.css";`, want: []string{"b.css"}},
		"empty":                 {css: `@import ""; @import url("");`, want: []string{"", ""}},
		"in upper case":         {css: `@IMPORT "a.css";`},
		"none":                  {css: `a { color: red }`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, at := range ImportURLs([]byte(tt.css)) {
				got = append(got, tt.css[at[0]:at[1]])
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
