// Package wasm runs solid.wasm, the Solid compiler, which is Rust, inside
// wazero.
package wasm

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	binary   []byte
	cacheDir string
	log      *slog.Logger
	id       string

	once    sync.Once
	loadErr error // why the module is not loaded, once once has run
	runtime wazero.Runtime
	cache   wazero.CompilationCache
	module  wazero.CompiledModule
	nodeAPI *nodeAPIHost // for the compiler Solid publishes; nil for the one built here

	slots chan struct{}  // one per compile in flight, as many as there may be instances
	busy  sync.WaitGroup // the compiles in flight, which Close waits for

	mu     sync.Mutex // guards what follows
	closed bool
	all    []*instance // the compile instances started, which Close waits for
	idle   []*instance
}

// maxInstances is the most compile instances a helper runs at once. Each
// holds the memory the compiler grew to, some tens of MB, while a build
// rarely has more files ready to compile than this.
const maxInstances = 8

// instance is a long-lived compile instance: one with Node-API, or else the
// pipes to one that serves.
type instance struct {
	nodeAPI *nodeAPI

	stdin  *io.PipeWriter
	stdout *bufio.Reader
	out    *io.PipeReader // under stdout: closed to stop an instance that failed
	done   chan struct{}  // closed when the instance has exited
}

// errClosed is why a closed helper refuses work.
var errClosed = errors.New("compiler closed")

// New returns the helper for the module binary, nil for none, which it compiles on first
// use, caching the machine code in cacheDir when it is not empty. The compile
// instance is started on first Compile. Close releases them.
func New(ctx context.Context, binary []byte, cacheDir string, log *slog.Logger) *Helper {
	sum := sha256.Sum256(binary)
	return &Helper{
		ctx: ctx, binary: binary, cacheDir: cacheDir, log: log, id: hex.EncodeToString(sum[:]),
		slots: make(chan struct{}, min(goruntime.GOMAXPROCS(0), maxInstances)),
	}
}

// ID names the module: two helpers with the same ID answer alike.
func (h *Helper) ID() string { return h.id }

// load compiles the module, once.
func (h *Helper) load() error {
	h.once.Do(func() { h.loadErr = h.compileModule() })
	return h.loadErr
}

func (h *Helper) compileModule() error {
	if h.binary == nil {
		return errors.New("this udone was built without the Solid compiler: set UDONE_WASM to a solid.wasm")
	}
	start := time.Now()
	if h.cacheDir != "" {
		runtime, cache, module, err := h.compileCached()
		if err == nil {
			h.log.Debug("wasm loaded", "took", time.Since(start).Round(time.Millisecond))
			h.runtime, h.cache, h.module = runtime, cache, module
			return h.readyHost()
		}
		// The cache is only a cache: a load does not fail because it cannot
		// be read or written. On Windows, writing it fails while another
		// process writes or reads the same entry, since a file that is open
		// cannot be replaced.
		h.log.Debug("wasm cache not used", "error", err)
	}
	runtime := wazero.NewRuntimeWithConfig(h.ctx, runtimeConfig())
	module, err := compile(h.ctx, runtime, h.binary)
	if err != nil {
		return errors.Join(fmt.Errorf("compile wasm: %w", err), runtime.Close(h.ctx))
	}
	h.log.Debug("wasm loaded", "took", time.Since(start).Round(time.Millisecond))
	h.runtime, h.module = runtime, module
	return h.readyHost()
}

// readyHost gives the module the host it wants, if that is one with Node-API.
func (h *Helper) readyHost() (err error) {
	if forNodeAPI(h.module) {
		h.nodeAPI, err = newNodeAPIHost(h.ctx, h.runtime, h.module)
	}
	return err
}

// runtimeConfig takes the instructions for threads, which the compiler that
// Solid publishes is built with, though it starts none here.
func runtimeConfig() wazero.RuntimeConfig {
	return wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesThreads)
}

// compileCached compiles the module with its machine code cached in
// cacheDir, reading it from there when it is cached already.
func (h *Helper) compileCached() (wazero.Runtime, wazero.CompilationCache, wazero.CompiledModule, error) {
	cache, err := wazero.NewCompilationCacheWithDir(h.cacheDir)
	if err != nil {
		return nil, nil, nil, err
	}
	runtime := wazero.NewRuntimeWithConfig(h.ctx, runtimeConfig().WithCompilationCache(cache))
	module, err := compile(h.ctx, runtime, h.binary)
	if err != nil {
		return nil, nil, nil, errors.Join(err, runtime.Close(h.ctx), cache.Close(h.ctx))
	}
	return runtime, cache, module, nil
}

// startServe starts a compile instance.
func (h *Helper) startServe() *instance {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	in := &instance{stdin: stdinW, stdout: bufio.NewReader(stdoutR), out: stdoutR, done: make(chan struct{})}
	go func() {
		defer close(in.done)
		// The instance runs until its stdin closes, or the runtime does.
		_, err := h.runtime.InstantiateModule(h.ctx, h.module, wazero.NewModuleConfig().WithName("").
			WithArgs("solid", "serve").WithStdin(stdinR).WithStdout(stdoutW).WithStderr(os.Stderr))
		exited := errors.New("compiler exited")
		if err != nil {
			exited = fmt.Errorf("compiler exited: %w", err)
		}
		stdoutW.CloseWithError(exited)
		stdinR.CloseWithError(exited)
	}()
	return in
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
	in := &instance{done: make(chan struct{})}
	if h.nodeAPI == nil {
		in = h.startServe()
	} else {
		close(in.done) // nothing runs between its calls
	}
	h.all = append(h.all, in)
	return in, nil
}

// release gives back an instance that acquire gave. One that failed is
// stopped, since what it answers next may be the rest of an earlier answer:
// its input ends, and what it still writes fails, so that it exits, and
// Close, which waits for every instance in all, need not wait long.
func (h *Helper) release(in *instance, failed bool) {
	h.mu.Lock()
	switch {
	case failed && h.nodeAPI != nil:
		in.nodeAPI = nil // started again by the next compile it is given
		h.idle = append(h.idle, in)
	case failed:
		err := errors.New("compiler stopped: it failed")
		in.out.CloseWithError(err)
		in.stdin.CloseWithError(err)
	default:
		h.idle = append(h.idle, in)
	}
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

// Close waits for the compiles in flight, stops the compile instances and
// releases the runtime, if they were started; a helper never used has nothing
// to release. Either way it refuses work after. An instance ends at the end of
// its input; it is only stopped by force when ctx is done first, since closing
// the runtime under a running instance races with it.
func (h *Helper) Close(ctx context.Context) error {
	h.once.Do(func() { h.loadErr = errClosed })
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	h.busy.Wait() // no compile acquires an instance after closed is set
	all := h.all
	if h.runtime == nil {
		return nil
	}
	var err error
	for _, in := range all {
		if in.stdin != nil {
			err = errors.Join(err, in.stdin.Close())
		}
	}
	for _, in := range all {
		select {
		case <-in.done:
		case <-ctx.Done():
		}
	}
	err = errors.Join(err, h.runtime.Close(context.WithoutCancel(ctx)))
	for _, in := range all {
		<-in.done
	}
	if h.cache != nil {
		err = errors.Join(err, h.cache.Close(context.WithoutCancel(ctx)))
	}
	return err
}

// Compile turns Solid TSX into browser JavaScript for development: with dev
// checks and the code that hot module replacement needs.
func (h *Helper) Compile(ctx context.Context, name string, source []byte) (string, error) {
	return h.compileSource(ctx, name, source, false)
}

// Production compiles for production: no dev checks and no hot module code,
// and the output is minified.
type Production struct{ helper *Helper }

// Production returns the helper as a compiler for production.
func (h *Helper) Production() Production { return Production{h} }

// Compile turns Solid TSX into minified browser JavaScript.
func (p Production) Compile(ctx context.Context, name string, source []byte) (string, error) {
	return p.helper.compileSource(ctx, name, source, true)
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
func (h *Helper) compileSource(ctx context.Context, name string, source []byte, production bool) (string, error) {
	if strings.ContainsAny(name, "\t\n\r") {
		return "", fmt.Errorf("invalid source name %q", name)
	}
	if !utf8.Valid(source) {
		return "", fmt.Errorf("%s: invalid UTF-8", name)
	}
	if err := ctx.Err(); err != nil {
		return "", err // before the module is compiled, which takes seconds
	}
	if err := h.load(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	in, err := h.acquire(ctx)
	if err != nil {
		return "", err
	}
	body, err := h.compileWith(in, name, source, production)
	h.release(in, err != nil && !errors.As(err, new(thrownError)))
	if err != nil {
		return "", err
	}
	result := esbuild.Transform(body, transformOptions(name, production))
	if len(result.Errors) > 0 {
		return "", errors.New(result.Errors[0].Text)
	}
	return string(result.Code), nil
}

// compileWith compiles one file on the instance. A thrownError is of the
// file; the instance has failed with any other.
func (h *Helper) compileWith(in *instance, name string, source []byte, production bool) (code string, err error) {
	if h.nodeAPI == nil {
		status, body, err := in.compile(name, source, production)
		if err == nil && status != "ok" {
			return "", thrownError{body}
		}
		return body, err
	}
	if in.nodeAPI == nil {
		if in.nodeAPI, err = h.nodeAPI.start(h.ctx); err != nil {
			return "", err
		}
	}
	code, err = in.nodeAPI.compile(h.ctx, name, string(source), production)
	if err != nil && !errors.As(err, new(thrownError)) {
		err = errors.Join(err, in.nodeAPI.close(context.WithoutCancel(h.ctx)))
	}
	return code, err
}

// compile sends one file to the instance and reads its answer: the status,
// "ok" or not, and the code or the error.
func (in *instance) compile(name string, source []byte, production bool) (status, body string, err error) {
	mode := ""
	if production {
		mode = "\tproduction"
	}
	if _, err := fmt.Fprintf(in.stdin, "%s\t%d%s\n%s", name, len(source), mode, source); err != nil {
		return "", "", err
	}
	header, err := in.stdout.ReadString('\n')
	if err != nil {
		return "", "", err
	}
	status, size, _ := strings.Cut(strings.TrimSuffix(header, "\n"), "\t")
	n, err := strconv.Atoi(size)
	if err != nil {
		return "", "", err
	}
	out := make([]byte, n)
	if _, err := io.ReadFull(in.stdout, out); err != nil {
		return "", "", err
	}
	return status, string(out), nil
}

// transformOptions are the esbuild options that the module's output for name
// is finished with: its types dropped and, for production, minified.
func transformOptions(name string, production bool) esbuild.TransformOptions {
	return esbuild.TransformOptions{
		Loader: esbuild.LoaderTS, Format: esbuild.FormatDefault, Sourcefile: name,
		MinifyWhitespace: production, MinifyIdentifiers: production, MinifySyntax: production,
	}
}
