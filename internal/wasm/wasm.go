// Package wasm runs the Solid compiler, a WebAssembly module, inside wazero.
package wasm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	esbuild "github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/srcmap"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// Helper is the compiled module. Compile talks to long-lived instances, each
// one file at a time, and starts another while all are busy, up to one per CPU
// and at most maxInstances. The instances share the module's machine code;
// each has its own memory.
//
// The module is compiled when Compile is first called, so that a command that
// does not need it, as a build of a React app, does not pay for it.
type Helper struct {
	ctx      context.Context
	read     func(ctx context.Context) ([]byte, error) // gives the module, on first use
	cacheDir string
	log      *slog.Logger
	id       string

	// Set by a loading that succeeded.
	runtime wazero.Runtime
	cache   wazero.CompilationCache
	host    *nodeAPIHost

	slots chan struct{}  // one per compile in flight, as many as there may be instances
	busy  sync.WaitGroup // the compiles in flight, which Close waits for

	mu      sync.Mutex // guards what follows
	closed  bool
	idle    []*instance
	loading *loading // the last one started, or nil
}

// maxInstances is the most compile instances a helper runs at once. Each
// holds the memory the compiler grew to, some tens of MB, while a build
// rarely has more files ready to compile than this.
const maxInstances = 8

// instance is a long-lived compile instance. The module is started in it by
// the first compile it is given, and again after one that failed.
type instance struct{ nodeAPI *nodeAPI }

// errClosed is why a closed helper refuses work.
var errClosed = errors.New("compiler closed")

// New returns the helper for the module binary, whose machine code is cached in
// cacheDir when it is not empty. The module is compiled, and an instance of it
// started, on first Compile. Close releases them.
func New(ctx context.Context, binary []byte, cacheDir string, log *slog.Logger) *Helper {
	sum := sha256.Sum256(binary)
	return newHelper(ctx, hex.EncodeToString(sum[:]), func(context.Context) ([]byte, error) { return binary, nil }, cacheDir, log)
}

func newHelper(ctx context.Context, id string, read func(context.Context) ([]byte, error), cacheDir string, log *slog.Logger) *Helper {
	return &Helper{
		ctx: ctx, read: read, cacheDir: cacheDir, log: log, id: id,
		slots: make(chan struct{}, min(goruntime.GOMAXPROCS(0), maxInstances)),
	}
}

// ID names the module: two helpers with the same ID answer alike.
func (h *Helper) ID() string { return h.id }

// loading is one attempt to have the module ready, which every compile that
// needs it waits for.
type loading struct {
	cancel context.CancelFunc
	done   chan struct{} // closed when it has ended
	err    error         // then
	ended  time.Time     // then
}

// loadAgainAfter is how long a failed load stands for the compiles that need
// it: a walk of an app asks for all its files, one after another, and must
// not wait for a network that is not there once for each. After that it is
// tried again, for a dev server that was without one for a while.
const loadAgainAfter = 5 * time.Second

// load waits for the module to be ready, or for ctx.
func (h *Helper) load(ctx context.Context) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return errClosed
	}
	l := h.loading
	if l == nil || l.failed(loadAgainAfter) {
		of, cancel := context.WithCancel(h.ctx)
		l = &loading{cancel: cancel, done: make(chan struct{})}
		h.loading = l
		go func() {
			defer close(l.done)
			defer cancel()
			l.err = h.compileModule(of)
			l.ended = time.Now()
		}()
	}
	h.mu.Unlock()
	select {
	case <-l.done:
		return l.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// failed reports whether l failed longer ago than that.
func (l *loading) failed(ago time.Duration) bool {
	select {
	case <-l.done:
		return l.err != nil && time.Since(l.ended) > ago
	default:
		return false
	}
}

func (h *Helper) compileModule(ctx context.Context) error {
	binary, err := h.read(ctx)
	if err != nil {
		return err
	}
	start := time.Now()
	// It takes the instructions for threads, which the compiler that Solid
	// publishes is built with, though it starts none here.
	config := wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesThreads)
	err = errors.New("no directory for it")
	if h.cacheDir != "" {
		h.cache, err = wazero.NewCompilationCacheWithDir(h.cacheDir)
		if err == nil {
			if err = h.open(binary, config.WithCompilationCache(h.cache)); err != nil {
				err = errors.Join(err, h.cache.Close(h.ctx))
			}
		}
	}
	if err != nil {
		// The cache is only a cache: a load does not fail because it cannot
		// be read or written. On Windows, writing it fails while another
		// process writes or reads the same entry, since a file that is open
		// cannot be replaced.
		h.log.Debug("wasm cache not used", "error", err)
		h.cache = nil
		if err := h.open(binary, config); err != nil {
			return fmt.Errorf("compile wasm: %w", err)
		}
	}
	h.log.Debug("wasm loaded", "took", time.Since(start).Round(time.Millisecond))
	return nil
}

// open compiles, in a runtime of its own, the module and what its instances
// need of a host, whose machine code is cached beside the module's.
func (h *Helper) open(binary []byte, config wazero.RuntimeConfig) error {
	runtime := wazero.NewRuntimeWithConfig(h.ctx, config)
	module, err := compile(h.ctx, runtime, binary)
	var host *nodeAPIHost
	if err == nil {
		host, err = newNodeAPIHost(h.ctx, runtime, module)
	}
	if err != nil {
		return errors.Join(err, runtime.Close(h.ctx))
	}
	h.runtime, h.host = runtime, host
	return nil
}

// acquire takes an idle compile instance, or starts one if there is none,
// waiting while there are as many compiles in flight as instances may be.
func (h *Helper) acquire(ctx context.Context) (*instance, error) {
	select {
	case h.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		<-h.slots
		return nil, errClosed
	}
	h.busy.Add(1)
	if n := len(h.idle); n > 0 {
		in := h.idle[n-1]
		h.idle = h.idle[:n-1]
		return in, nil
	}
	return &instance{}, nil
}

// release gives back an instance that acquire gave.
func (h *Helper) release(in *instance) {
	h.mu.Lock()
	h.idle = append(h.idle, in)
	h.mu.Unlock()
	h.busy.Done()
	<-h.slots
}

func compile(ctx context.Context, runtime wazero.Runtime, binary []byte) (wazero.CompiledModule, error) {
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		return nil, err
	}
	// wazero lowers each function on its own, so the machine code is made on
	// every CPU.
	return runtime.CompileModule(experimental.WithCompilationWorkers(ctx, goruntime.GOMAXPROCS(0)), unshared(binary))
}

// Close waits for the compiles in flight and releases the runtime, with its
// instances, if it was started; a helper never used has nothing to release.
// Either way it refuses work after.
func (h *Helper) Close(ctx context.Context) error {
	h.mu.Lock()
	h.closed = true
	l := h.loading
	h.mu.Unlock()
	if l != nil {
		l.cancel() // a download, which no one waits for any more
		<-l.done
	}
	h.busy.Wait() // no compile acquires an instance after closed is set
	if h.runtime == nil {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	err := h.runtime.Close(ctx)
	if h.cache != nil {
		err = errors.Join(err, h.cache.Close(ctx))
	}
	return err
}

// Compile turns Solid TSX into browser JavaScript for development: with dev
// checks and the code that hot module replacement needs.
func (h *Helper) Compile(ctx context.Context, name string, source []byte) (string, error) {
	return h.compileSource(ctx, name, source, development)
}

// CompileMapped is Compile whose output carries its source map (see srcmap).
func (h *Helper) CompileMapped(ctx context.Context, name string, source []byte) (string, error) {
	return h.compileSource(ctx, name, source, mapped)
}

// target is what a file is compiled for.
type target int

const (
	development target = iota
	mapped             // development, with the source map
	production
)

// Production compiles for production: no dev checks and no hot module code,
// and the output is minified.
type Production struct{ helper *Helper }

// Production returns the helper as a compiler for production.
func (h *Helper) Production() Production { return Production{h} }

// Compile turns Solid TSX into minified browser JavaScript.
func (p Production) Compile(ctx context.Context, name string, source []byte) (string, error) {
	return p.helper.compileSource(ctx, name, source, production)
}

// CacheKey is all that Compile's output depends on besides the file's name
// and source and the version of esbuild: the module, by the hash of its
// bytes, and the options esbuild minifies its output with. The development
// compiler has none: a dev server compiles each file when it is asked for.
func (p Production) CacheKey() string {
	return fmt.Sprintf("solid %s production %#v", p.helper.id, transformOptions("x.tsx", true))
}

// Development compiles for development, as Helper.Compile does, and keeps
// what it compiles in a pack file, so that the next process, as a dev server
// started again, reads the files it has not changed instead of compiling
// them. An entry is found by a hash of esbuild's version, CacheKey, the
// file's name and its source: all that the output depends on, hot module code
// included. Each file compiled is appended to the pack as it is compiled,
// since a dev server is mostly stopped by force; the pack is read whole on
// first use.
type Development struct {
	helper  *Helper
	pack    string
	esbuild string // the version of esbuild, or "" to keep nothing

	once sync.Once
	mu   sync.Mutex        // guards kept, once once has run, and writes to the pack
	kept map[string]string // by entry
}

// Development returns the helper as a compiler for development that keeps
// what it compiles in the file pack, or nothing if pack is empty or the
// version of esbuild is unknown, as in a test binary.
func (h *Helper) Development(pack string) *Development {
	return &Development{helper: h, pack: pack, esbuild: esbuildVersion()}
}

// CacheKey is all that Compile's output depends on besides the file's name
// and source and the version of esbuild, as Production.CacheKey is.
func (d *Development) CacheKey() string {
	return fmt.Sprintf("solid %s development %#v", d.helper.id, transformOptions("x.tsx", false))
}

// Compile turns Solid TSX into browser JavaScript for development, reading it
// from the pack if it was compiled before. Errors are not kept.
func (d *Development) Compile(ctx context.Context, name string, source []byte) (string, error) {
	if d.pack == "" || d.esbuild == "" {
		return d.helper.Compile(ctx, name, source)
	}
	d.once.Do(d.read)
	entry := d.entry(name, source)
	d.mu.Lock()
	code, ok := d.kept[entry]
	d.mu.Unlock()
	if ok {
		return code, nil
	}
	code, err := d.helper.Compile(ctx, name, source)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.kept[entry]; !ok {
		d.kept[entry] = code
		d.append(entry, code)
	}
	return code, nil
}

// CompileMapped is Compile whose output carries its source map (see srcmap).
// It is not kept.
func (d *Development) CompileMapped(ctx context.Context, name string, source []byte) (string, error) {
	return d.helper.CompileMapped(ctx, name, source)
}

func (d *Development) entry(name string, source []byte) string {
	key := sha256.New()
	key.Write([]byte(d.esbuild + "\x00" + d.CacheKey() + "\x00" + name + "\x00"))
	key.Write(source)
	return hex.EncodeToString(key.Sum(nil))
}

// packHeader starts a pack. Each entry follows it: its key, a space, the
// length of its code in bytes, a space, the sha256 of the code in hex and a
// newline, then the code. Entries appended later win. The hash tells an entry
// whose write was cut short, and then another process appended to, from one
// whole: the length alone would take the next entry's bytes as its code.
const packHeader = "udone dev compiled 2\n"

// packEntry is one entry of a pack, as append writes it.
func packEntry(entry, code string) string {
	sum := sha256.Sum256([]byte(code))
	return fmt.Sprintf("%s %d %s\n%s", entry, len(code), hex.EncodeToString(sum[:]), code)
}

// maxPack is the size past which reading a pack drops its older half: each
// edit of a file appends an entry, and none is removed otherwise.
const maxPack = 64 << 20

// read reads the pack into kept, as far as it can be read. A pack with what
// cannot be read at its end, as a write cut short, or too big is written
// again with what is kept of it, so that what is appended later is read.
func (d *Development) read() {
	d.kept = map[string]string{}
	data, err := os.ReadFile(d.pack)
	if err != nil {
		return
	}
	rest, ok := strings.CutPrefix(string(data), packHeader)
	if !ok {
		d.rewrite(nil)
		return
	}
	type kept struct{ entry, code string }
	var entries []kept
	whole := true
	for rest != "" {
		line, after, ok := strings.Cut(rest, "\n")
		fields := strings.Fields(line)
		if !ok || len(fields) != 3 {
			whole = false
			break
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil || n < 0 || n > len(after) {
			whole = false
			break
		}
		if sum := sha256.Sum256([]byte(after[:n])); hex.EncodeToString(sum[:]) != fields[2] {
			whole = false
			break
		}
		entries = append(entries, kept{fields[0], after[:n]})
		rest = after[n:]
	}
	if len(data) > maxPack {
		whole = false
		// the newest entries, up to half of maxPack
		size, i := 0, len(entries)
		for i > 0 && size+len(entries[i-1].code) <= maxPack/2 {
			i--
			size += len(entries[i].code)
		}
		entries = entries[i:]
	}
	for _, e := range entries {
		d.kept[e.entry] = e.code
	}
	if !whole {
		var b strings.Builder
		for _, e := range entries {
			b.WriteString(packEntry(e.entry, e.code))
		}
		d.rewrite([]byte(b.String()))
	}
}

// rewrite replaces the pack with one of the entries given, as append writes
// them. Failing only costs the next process compiling again.
func (d *Development) rewrite(entries []byte) {
	tmp := d.pack + ".tmp"
	if err := os.WriteFile(tmp, append([]byte(packHeader), entries...), 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, d.pack); err != nil {
		_ = os.Remove(tmp) // not actionable
	}
}

// append writes an entry at the end of the pack, starting it if there is
// none, whole, as rewrite does, so that no process appends to a pack with no
// header, or writes a header after another's entries. One write each, so that
// two processes appending to the pack do not interleave their entries.
// Failing only costs the next process compiling again.
func (d *Development) append(entry, code string) {
	if err := os.MkdirAll(filepath.Dir(d.pack), 0o755); err != nil {
		return
	}
	if _, err := os.Stat(d.pack); errors.Is(err, fs.ErrNotExist) {
		d.rewrite(nil)
	}
	f, err := os.OpenFile(d.pack, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(packEntry(entry, code)) // not actionable, as above
	_ = f.Close()
}

// esbuildVersion is the version of esbuild built into udone, or "" if the
// binary does not say, as a test binary does not, or if it is a local
// directory, which can change.
func esbuildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path != "github.com/evanw/esbuild" {
			continue
		}
		if dep.Replace != nil {
			dep = dep.Replace
		}
		if dep.Sum == "" {
			return ""
		}
		return dep.Version + " " + dep.Sum
	}
	return ""
}

// compileSource sends one file to a compile instance. A file already sent is
// not abandoned on cancellation, since its answer must still be read before
// the instance takes the next file.
func (h *Helper) compileSource(ctx context.Context, name string, source []byte, to target) (string, error) {
	if strings.ContainsAny(name, "\t\n\r") {
		return "", fmt.Errorf("invalid source name %q", name)
	}
	if !utf8.Valid(source) {
		return "", fmt.Errorf("%s: invalid UTF-8", name)
	}
	if err := ctx.Err(); err != nil {
		return "", err // before the module is compiled, which takes seconds
	}
	if err := h.load(ctx); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	in, err := h.acquire(ctx)
	if err != nil {
		return "", err
	}
	body, err := h.compileWith(in, name, source, to)
	h.release(in)
	if err != nil {
		return "", err
	}
	options := transformOptions(name, to == production)
	if to == mapped {
		options.Sourcemap = esbuild.SourceMapExternal
	}
	result := esbuild.Transform(body, options)
	if len(result.Errors) > 0 {
		return "", errors.New(result.Errors[0].Text)
	}
	if to == mapped {
		return srcmap.Attach(string(result.Code), result.Map), nil
	}
	return string(result.Code), nil
}

// compileWith compiles one file on the instance. A thrownError is of the
// file; any other leaves the instance to be started again.
func (h *Helper) compileWith(in *instance, name string, source []byte, to target) (code string, err error) {
	if in.nodeAPI == nil {
		if in.nodeAPI, err = h.host.start(h.ctx); err != nil {
			return "", err
		}
	}
	code, err = in.nodeAPI.compile(h.ctx, name, string(source), to)
	if err != nil && !errors.As(err, new(thrownError)) {
		err = errors.Join(err, in.nodeAPI.close(context.WithoutCancel(h.ctx)))
		in.nodeAPI = nil
	}
	return code, err
}

// transformOptions are the esbuild options that the module's output for name
// is finished with: its types dropped and, for production, minified.
func transformOptions(name string, production bool) esbuild.TransformOptions {
	return esbuild.TransformOptions{
		Loader: esbuild.LoaderTS, Format: esbuild.FormatDefault, Sourcefile: name,
		MinifyWhitespace: production, MinifyIdentifiers: production, MinifySyntax: production,
	}
}
