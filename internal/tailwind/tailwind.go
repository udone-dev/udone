// Package tailwind is the tailwind plugin: it runs Tailwind's standalone
// executable on the app's style sheets, so that Tailwind works without Node.js.
//
// The executable is the one released with the tailwindcss version in js.lock.
// js.importmap.json pins its hash, and nothing else is run. It reads style
// sheets from the locked packages but none of their JavaScript, so a package
// cannot have code of its own run through @plugin or @config.
package tailwind

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/npm"
)

// Plugin is the name package.json enables Tailwind by.
const Plugin = "tailwind"

// Features are the web features Tailwind's output uses, by their keys in
// web-features, whatever the app writes: Tailwind 4 asks for Chrome 111,
// Safari 16.4 and Firefox 128, the versions these need.
var Features = []string{"css.at-rules.layer", "css.at-rules.property", "css.types.color.color-mix", "css.types.color.oklch"}

// Releases is where Tailwind publishes its executables.
const Releases = "https://github.com/tailwindlabs/tailwindcss/releases/download"

// Pin names the executables of one Tailwind release by their hashes.
type Pin struct {
	Version string            `json:"version"`
	SHA256  map[string]string `json:"sha256"` // by file name, one for each system
}

// reference is how a style sheet that only borrows from another, to @apply
// its classes, says so.
var reference = regexp.MustCompile(`@reference\s*["']`)

var comments = regexp.MustCompile(`(?s)/\*.*?\*/`)

// uses reports whether a style sheet, by its own content, is one that
// Tailwind has to compile: it @imports tailwindcss, or a part of it, or says
// @reference. UsesFile also follows its @imports.
func uses(css []byte) bool {
	for _, at := range ImportURLs(css) {
		if url := string(css[at[0]:at[1]]); url == "tailwindcss" || strings.HasPrefix(url, "tailwindcss/") {
			return true
		}
	}
	return reference.Match(comments.ReplaceAll(css, nil))
}

// urlToken finds each url() in a style sheet, its URL in one of the groups:
// url("a"), url('a') or url(a).
var urlToken = regexp.MustCompile(`url\(\s*(?:"([^"]*)"|'([^']*)'|([^"'\s)]+))\s*\)`)

// importRule finds the URL of each @import in a style sheet, in one of the
// groups: urlToken's, "a" or 'a'.
var importRule = regexp.MustCompile(`@import\s*(?:` + urlToken.String() + `|"([^"]*)"|'([^']*)')`)

// blankComments is css with its comments blanked out, so that an offset in
// it is the same in css.
func blankComments(css []byte) []byte {
	return comments.ReplaceAllFunc(css, func(c []byte) []byte {
		return bytes.Repeat([]byte(" "), len(c))
	})
}

// matchedGroup gives the offsets of the URL in m, a match of urlToken or
// importRule: its first group that matched.
func matchedGroup(m []int) (start, end int) {
	for g := 2; g < len(m); g += 2 {
		if m[g] >= 0 {
			return m[g], m[g+1]
		}
	}
	return -1, -1
}

// ImportURLs finds the URL of each @import in css, but in a comment, as the
// offsets of each in css: every reader of @import in udone reads it so.
func ImportURLs(css []byte) [][2]int {
	return importURLs(blankComments(css))
}

// importURLs is ImportURLs of a sheet with its comments blanked out.
func importURLs(blank []byte) [][2]int {
	var urls [][2]int
	for _, m := range importRule.FindAllSubmatchIndex(blank, -1) {
		if start, end := matchedGroup(m); start >= 0 {
			urls = append(urls, [2]int{start, end})
		}
	}
	return urls
}

// UsesFile reports whether the style sheet name in app is one that Tailwind
// has to compile: it uses Tailwind itself, or it @imports a sheet of the
// app's that does, as Tailwind inlines a local @import when it compiles the
// sheet. name is slash-separated, from app's root, as fs.FS names files; so
// is an import that starts with "/".
func UsesFile(app fs.FS, name string) (bool, error) {
	return usesFile(app, name, map[string]bool{})
}

func usesFile(app fs.FS, name string, seen map[string]bool) (bool, error) {
	seen[name] = true
	content, err := fs.ReadFile(app, name)
	if err != nil {
		return false, err
	}
	if uses(content) {
		return true, nil
	}
	for _, url := range ImportURLs(content) {
		imported, ok := local(name, string(content[url[0]:url[1]]))
		if !ok || seen[imported] {
			continue
		}
		info, err := fs.Stat(app, imported)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Tailwind, or the browser, reports it
		}
		if err != nil {
			return false, err
		}
		if info.IsDir() {
			continue // Tailwind, or the browser, reports it
		}
		found, err := usesFile(app, imported, seen)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Tailwind, or the browser, reports it
		}
		if err != nil || found {
			return found, err
		}
	}
	return false, nil
}

// local resolves url, which the sheet from names in an @import, to a file of
// the app, if it is one: a relative URL or one that starts with "/". A
// package, such as "tailwindcss", or another site is not.
func local(from, url string) (string, bool) {
	url, _, _ = strings.Cut(url, "?")
	url, _, _ = strings.Cut(url, "#")
	var name string
	switch {
	case strings.HasPrefix(url, "//"):
		return "", false
	case strings.HasPrefix(url, "/"):
		name = path.Clean(strings.TrimPrefix(url, "/"))
	case strings.HasPrefix(url, "./"), strings.HasPrefix(url, "../"):
		name = path.Join(path.Dir(from), url)
	default:
		return "", false
	}
	return name, name != "." && fs.ValidPath(name)
}

// WalkSheets calls fn for each .css file under src in app, skipping dotfiles
// and dotdirs.
func WalkSheets(app fs.FS, fn func(name string) error) error {
	if _, err := fs.Stat(app, "src"); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fs.WalkDir(app, "src", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case strings.HasPrefix(entry.Name(), ".") && entry.IsDir():
			return fs.SkipDir
		case strings.HasPrefix(entry.Name(), ".") || entry.IsDir() || path.Ext(name) != ".css":
			return nil
		}
		return fn(name)
	})
}

// Sheets lists the style sheets under src in app that Tailwind has to
// compile, named from app. All of them count, since a page may link one that
// no module imports. Like build, it leaves out names that start with a dot,
// and a file that goes away as it is read, as an editor's do while saving.
func Sheets(app fs.FS) ([]string, error) {
	var names []string
	err := WalkSheets(app, func(name string) error {
		found, err := UsesFile(app, name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if found {
			names = append(names, name)
		}
		return err
	})
	return names, err
}

// TrackedSheets returns the set of style sheets under src that Tailwind compiles
// directly or that are local @import partials of such a sheet.
func TrackedSheets(app fs.FS) (map[string]bool, error) {
	sheets, err := Sheets(app)
	return Partials(app, sheets), err
}

// Partials returns the set of sheets, of app, and the local @import partials
// of each.
func Partials(app fs.FS, sheets []string) map[string]bool {
	tracked := map[string]bool{}
	var markImports func(name string)
	markImports = func(name string) {
		if tracked[name] {
			return
		}
		tracked[name] = true
		content, err := fs.ReadFile(app, name)
		if err != nil {
			return
		}
		for _, url := range ImportURLs(content) {
			if imported, ok := local(name, string(content[url[0]:url[1]])); ok {
				markImports(imported)
			}
		}
	}
	for _, name := range sheets {
		markImports(name)
	}
	return tracked
}

// NotEnabled is the error for a style sheet that Tailwind has to compile in an
// app without the plugin, whose page would otherwise be silently unstyled.
func NotEnabled(file string) error {
	return fmt.Errorf("%s uses Tailwind; run udone tidy, which turns on the %q plugin", file, Plugin)
}

// PinFor returns the pin of the tailwindcss version that packages hold:
// recorded if it is of that version, else one made from the checksums the
// release at releases publishes. With releases empty nothing is asked, and a
// missing pin is an error: dev and build run only what tidy recorded.
func PinFor(ctx context.Context, releases string, packages []npm.Package, recorded *Pin) (*Pin, error) {
	version := ""
	for _, p := range packages {
		if p.Name == "tailwindcss" {
			version = p.Version
		}
	}
	if version == "" {
		return nil, errors.New(`the tailwind plugin needs tailwindcss: add "tailwindcss": "^4" to devDependencies in package.json and run udone tidy`)
	}
	if !strings.HasPrefix(version, "4.") {
		return nil, fmt.Errorf("the tailwind plugin runs Tailwind 4, and js.lock has tailwindcss %s", version)
	}
	if recorded != nil && recorded.Version == version {
		return recorded, nil
	}
	if releases == "" {
		return nil, fmt.Errorf("js.importmap.json does not pin tailwindcss %s; run udone tidy", version)
	}
	body, err := get(ctx, releases+"/v"+version+"/sha256sums.txt")
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }() // not actionable: only read
	sums, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return nil, err
	}
	pin := &Pin{Version: version, SHA256: map[string]string{}}
	for line := range strings.Lines(string(sums)) {
		if fields := strings.Fields(line); len(fields) == 2 {
			pin.SHA256[strings.TrimPrefix(fields[1], "./")] = fields[0]
		}
	}
	if len(pin.SHA256) == 0 {
		return nil, fmt.Errorf("tailwindcss %s: its release lists no checksums", version)
	}
	return pin, nil
}

// asset is the name of the executable for this system.
func asset() (string, error) {
	return assetFor(runtime.GOOS, runtime.GOARCH, musl("/bin/sh"))
}

// assetFor is the name of the executable for goos and goarch, whose C
// library is musl or not, so that every system's answer can be tested on any.
func assetFor(goos, goarch string, isMusl bool) (string, error) {
	if goos == "windows" {
		if goarch != "amd64" && goarch != "arm64" {
			return "", fmt.Errorf("tailwindcss has no executable for %s/%s", goos, goarch)
		}
		return "tailwindcss-windows-x64.exe", nil // Windows on ARM runs it too
	}
	var arch string
	switch goarch {
	case "amd64":
		arch = "x64"
	case "arm64":
		arch = "arm64"
	default:
		return "", fmt.Errorf("tailwindcss has no executable for %s/%s", goos, goarch)
	}
	if goos == "darwin" {
		return "tailwindcss-macos-" + arch, nil
	}
	if isMusl {
		arch += "-musl"
	}
	return "tailwindcss-" + goos + "-" + arch, nil
}

// musl reports whether program, one of the system's own, is linked against
// musl. That the musl loader is installed says less: glibc systems may have it.
func musl(program string) bool {
	f, err := elf.Open(program)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }() // not actionable: only read
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			loader, err := io.ReadAll(p.Open())
			return err == nil && bytes.Contains(loader, []byte("musl"))
		}
	}
	return false
}

// Compiler compiles an app's style sheets.
type Compiler struct {
	executable string
	appDir     string
	modules    string // the style sheets of the locked packages
}

// Options say where Open finds what it needs.
type Options struct {
	Pin      *Pin
	Releases string
	AppDir   string
	CacheDir string
	PkgDir   string        // the unpacked packages of the lock
	Packages []npm.Package // the packages of the lock, in PkgDir by name
	LockID   string
	// Downloading is told the version before the executable is downloaded,
	// which takes a while.
	Downloading func(version string)
}

// Open makes ready the executable that the pin names, downloading it into the
// cache the first time.
func Open(ctx context.Context, o Options) (*Compiler, error) {
	if o.CacheDir == "" {
		return nil, errors.New("the tailwind plugin needs a cache to keep Tailwind in")
	}
	name, err := asset()
	if err != nil {
		return nil, err
	}
	want := o.Pin.SHA256[name]
	if want == "" {
		return nil, fmt.Errorf("tailwindcss %s has no executable pinned for this system (%s)", o.Pin.Version, name)
	}
	if decoded, err := hex.DecodeString(want); err != nil || len(decoded) != sha256.Size {
		return nil, fmt.Errorf("js.importmap.json: %q is not a SHA-256", want) // it names a directory below
	}
	executable := filepath.Join(o.CacheDir, "tailwind", want, name)
	if _, err := os.Stat(executable); errors.Is(err, fs.ErrNotExist) {
		if o.Downloading != nil {
			o.Downloading(o.Pin.Version)
		}
		if err := download(ctx, o.Releases+"/v"+o.Pin.Version+"/"+name, executable, want); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	// v2: the copies name the files their url()s name by packageScheme.
	modules := filepath.Join(o.CacheDir, "tailwind", "styles", "v2", o.LockID)
	if err := styles(o.PkgDir, o.Packages, modules); err != nil {
		return nil, err
	}
	return &Compiler{executable: executable, appDir: o.AppDir, modules: modules}, nil
}

// download writes url to name, which appears only if the content has the hash.
func download(ctx context.Context, url, name, want string) (err error) {
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }() // not actionable: only read
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(name), "download-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temp.Name()))
		}
	}()
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(temp, hash), body)
	if err = errors.Join(err, temp.Close()); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("%s has the hash %s, not the pinned %s, so it was not run", url, got, want)
	}
	if err := os.Chmod(temp.Name(), 0o755); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), name); err != nil {
		// Another udone may have put it there first, and be running it.
		if _, missing := os.Stat(name); missing != nil {
			return err
		}
		return os.Remove(temp.Name())
	}
	return nil
}

func get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close() // not actionable: the status is the error
		return nil, fmt.Errorf("download %s: %s", url, res.Status)
	}
	return res.Body, nil
}

// styles copies the style sheets of the packages in pkgDir to dir, with the
// package.json files that say where they are. It is done once for a lock.
// Tailwind runs a .js file that @plugin names, but not a .css file that holds
// JavaScript, so what is copied cannot be run.
//
// Tailwind inlines a package's sheet that an app's sheet @imports, and
// leaves its url()s as written, relative to a file that is not in the
// output. So each sheet is copied with the url()s that name a file of the
// packages by a relative URL, such as a font, naming it by packageScheme
// instead, for PackageURLs to point at the file where dev or build serves it.
func styles(pkgDir string, packages []npm.Package, dir string) (err error) {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(dir), "styles-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temp)) }() // gone already when renamed
	tree := os.DirFS(pkgDir)
	err = fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || (entry.Name() != "package.json" && !strings.HasSuffix(name, ".css")) {
			return err
		}
		content, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".css") {
			content = schemeURLs(tree, packages, name, content)
		}
		target := filepath.Join(temp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
	if err != nil {
		return err
	}
	if err := os.Rename(temp, dir); err != nil {
		// Another udone may have made it first.
		if _, missing := os.Stat(dir); missing != nil {
			return err
		}
	}
	return nil
}

// packageScheme starts the URL by which a package's sheet that styles copied
// names a file of the packages: the file as js.importmap.json names it,
// name@version/path.
const packageScheme = "udone-package:"

// schemeURLs is css, the sheet name of the package tree, with each url()
// that names a file of a package in tree by a relative URL, but in an
// @import, naming it by packageScheme. A URL whose file is not there stays as
// it is, for the browser not to find either, and so does one that schemeURL
// would not find whole.
func schemeURLs(tree fs.FS, packages []npm.Package, name string, css []byte) []byte {
	blank := blankComments(css)
	imports := map[int]bool{} // where the URL of each @import starts
	for _, at := range importURLs(blank) {
		imports[at[0]] = true
	}
	var out []byte
	last := 0
	for _, m := range urlToken.FindAllSubmatchIndex(blank, -1) {
		start, end := matchedGroup(m)
		if imports[start] {
			continue
		}
		url := string(css[start:end])
		file, suffix := url, ""
		if i := strings.IndexAny(url, "?#"); i >= 0 {
			file, suffix = url[:i], url[i:] // a font's query, as in font.eot?#iefix
		}
		if file == "" || strings.HasPrefix(file, "/") || strings.Contains(file, ":") || strings.ContainsAny(url, `"'\`) {
			continue
		}
		target := path.Join(path.Dir(name), file)
		if !fs.ValidPath(target) {
			continue
		}
		if info, err := fs.Stat(tree, target); err != nil || !info.Mode().IsRegular() {
			continue
		}
		versioned, ok := npm.VersionedFile(packages, target)
		scheme := packageScheme + versioned
		if !ok || schemeURL.FindString(scheme) != scheme {
			continue // as a space or a parenthesis in a file's name, which PackageURLs would not read back
		}
		out = append(append(out, css[last:m[0]]...), `url("`+scheme+suffix+`")`...)
		last = m[1]
	}
	if out == nil {
		return css
	}
	return append(out, css[last:]...)
}

// schemeURL finds what styles named by packageScheme in what Tailwind made,
// the file in its group: up to a query, a fragment or the URL's end.
var schemeURL = regexp.MustCompile(regexp.QuoteMeta(packageScheme) + `([^"'\s)?#]+)`)

// PackageURLs is css, as Tailwind made it, with each URL of a package's file
// that a package's sheet it inlined names, such as a font, the URL that url
// gives the file, named as js.importmap.json names it. The error is url's
// first.
func PackageURLs(css []byte, url func(file string) (string, error)) ([]byte, error) {
	var err error
	out := schemeURL.ReplaceAllFunc(css, func(m []byte) []byte {
		to, e := url(string(m[len(packageScheme):]))
		if e != nil {
			err = cmp.Or(err, e)
			return m
		}
		return []byte(to)
	})
	return out, err
}

// command runs Tailwind on the app.
func (c *Compiler) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.executable, args...)
	cmd.Dir = c.appDir // where it looks for the classes in use
	cmd.Env = append(os.Environ(), "NODE_PATH="+c.modules)
	return cmd
}

// Compile returns the CSS that Tailwind makes of the style sheet, a file of
// the app, with the classes its source files use.
func (c *Compiler) Compile(ctx context.Context, file string, minify bool) ([]byte, error) {
	args := []string{"--input", file}
	if minify {
		args = append(args, "--minify")
	}
	cmd := c.command(ctx, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("tailwindcss %s: %w\n%s", file, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return stdout.Bytes(), nil
}

// Watch runs Tailwind on the style sheet, a file of the app, in its watch
// mode until ctx is done: Tailwind notices itself when the app's files
// change, and builds again. Watch calls built with the CSS after each build
// and failed with the error of each that fails, in which case Tailwind keeps
// the CSS of the last. With poll, Tailwind looks for changes by polling, for
// file systems that do not report them.
func (c *Compiler) Watch(ctx context.Context, file string, poll bool, built func(css []byte), failed func(error)) (err error) {
	dir, err := os.MkdirTemp("", "udone-tailwind-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	output := filepath.Join(dir, "out.css")
	args := []string{"--input", file, "--output", output, "--watch"}
	if poll {
		args = append(args, "--poll")
	}
	cmd := c.command(ctx, args...)
	// Tailwind stops watching when its input closes, so it does not outlive
	// udone, however that ends.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = 5 * time.Second // then it is killed
	if err := cmd.Start(); err != nil {
		return err
	}
	err = errors.Join(follow(stderr, file, output, built, failed), cmd.Wait())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("tailwindcss %s stopped: %w", file, err)
}

// follow reads what Tailwind in watch mode prints, until it ends. Tailwind
// prints "Done in" after each build, after the error if it failed; on success
// the CSS is in output.
func follow(stderr io.Reader, file, output string, built func(css []byte), failed func(error)) error {
	// Not a bufio.Scanner, which stops at a line too long for it: what
	// Tailwind prints then fills the pipe, and it waits for a reader.
	r := bufio.NewReader(stderr)
	var report []string // what Tailwind said since the last build
	for {
		raw, err := r.ReadString('\n')
		line := strings.TrimSpace(escapes.ReplaceAllString(raw, ""))
		switch {
		case strings.HasPrefix(line, "Done in "):
			if len(report) > 0 {
				failed(fmt.Errorf("tailwindcss %s: %s", file, strings.Join(report, "\n")))
				report = nil
			} else if css, err := os.ReadFile(output); err != nil {
				failed(err)
			} else {
				built(css)
			}
		case line == "" || line == "Error:" || line == "┌" || line == "└" || strings.HasPrefix(line, "≈ tailwindcss"):
			// the frame of an error, and the banner
		default:
			report = append(report, strings.TrimSpace(strings.TrimPrefix(line, "│")))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// escapes are the colours Tailwind may print.
var escapes = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// Opening is a Compiler that is made ready in the background, so that a first
// download of Tailwind does not hold up what does not need it.
type Opening struct {
	done chan struct{}
	c    *Compiler
	err  error
}

// OpenInBackground starts to Open with o, until ctx is done.
func OpenInBackground(ctx context.Context, o Options) *Opening {
	op := &Opening{done: make(chan struct{})}
	go func() {
		defer close(op.done)
		op.c, op.err = Open(ctx, o)
	}()
	return op
}

// Wait waits for the background Open to end, as it does once its ctx is done.
func (op *Opening) Wait() {
	<-op.done
}

// Watch waits for the Compiler to be ready, then watches as its Watch does.
func (op *Opening) Watch(ctx context.Context, file string, poll bool, built func(css []byte), failed func(error)) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-op.done:
	}
	if op.err != nil {
		return op.err
	}
	return op.c.Watch(ctx, file, poll, built, failed)
}
