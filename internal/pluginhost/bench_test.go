package pluginhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/npm"
	"golang.org/x/sync/errgroup"
)

// startHost starts a host with o, and udone's cache, or skips tb. It closes
// when tb ends.
func startHost(tb testing.TB, o Options) *Host {
	tb.Helper()
	cache := browsertest.Cache(tb)
	o.Browser.CacheDir, o.CacheDir = cache, cache
	o.Client = npm.NewClient(npm.Public, 0, slog.New(slog.DiscardHandler))
	h, err := Start(tb.Context(), o)
	if browsertest.Unreachable(err) || errors.Is(err, browser.ErrNoBuild) {
		tb.Skip(err)
	}
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if err := h.Close(); err != nil {
			tb.Error(err)
		}
	})
	return h
}

// BenchmarkProtocol is the cost of the protocol alone, the plugins aside: a
// call that does nothing, and one that sends code of a size and gets it back.
func BenchmarkProtocol(b *testing.B) {
	h := startHost(b, Options{Plugins: []string{"testdata/upper"}})
	pg := <-h.idle
	call := func(b *testing.B, fn string, args ...any) {
		values := make([]map[string]any, len(args))
		for i, a := range args {
			values[i] = map[string]any{"value": a}
		}
		var out struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		err := pg.p.Call(b.Context(), "Runtime.callFunctionOn", map[string]any{
			"objectId": pg.transform, "functionDeclaration": fn,
			"arguments": values, "awaitPromise": true, "returnByValue": true,
		}, &out)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.Run("nothing", func(b *testing.B) {
		for b.Loop() {
			call(b, "function () { return null; }")
		}
	})
	var corpus []string
	for _, code := range solidCorpus(b) {
		corpus = append(corpus, code)
	}
	for name, fn := range map[string]string{
		"echo-corpus":       "function (code) { return { code, ms: 0 }; }",
		"echo-corpus-async": "async function (code) { await null; return { code, ms: 0 }; }",
		"echo-corpus-big":   "function (code) { return { code: code + code.slice(0, code.length / 3), ms: 0 }; }",
	} {
		b.Run(name, func(b *testing.B) {
			i := 0
			for b.Loop() {
				call(b, fn, corpus[i%len(corpus)])
				i++
			}
		})
	}
	for _, kb := range []int{1, 4, 16, 64} {
		code := strings.Repeat("const a = \"x\";\n", kb*1024/15)
		b.Run(fmt.Sprintf("echo-%dKB", kb), func(b *testing.B) {
			b.SetBytes(int64(len(code)) * 2)
			for b.Loop() {
				call(b, "function (code) { return { code, ms: 0 }; }", code)
			}
		})
	}
}

// solidCorpus is the Solid files bench/pluginhost compares.
func solidCorpus(b *testing.B) map[string]string {
	b.Helper()
	files := map[string]string{}
	for _, dir := range []string{"../scaffold/templates/solid/src", "../../web/src"} {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tsx") {
				return err
			}
			content, err := os.ReadFile(p)
			files[p] = string(content)
			return err
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	return files
}

// BenchmarkTransform is one warm transform of each file of the Solid corpus
// in turn, with the time the hook took in the page as hook-ms/op.
func BenchmarkTransform(b *testing.B) {
	h := startHost(b, Options{Plugins: []string{"testdata/plugins/solid"}})
	corpus := solidCorpus(b)
	type file struct{ id, code string }
	var files []file
	for p, code := range corpus {
		files = append(files, file{filepath.Base(p), code})
	}
	for _, f := range files { // warm
		if _, err := h.Transform(b.Context(), "dev", f.id, f.code); err != nil {
			b.Fatal(err)
		}
	}
	var hook, in, out float64
	i := 0
	for b.Loop() {
		f := files[i%len(files)]
		i++
		t, err := h.Transform(b.Context(), "dev", f.id, f.code)
		if err != nil {
			b.Fatal(err)
		}
		hook += float64(t.InPage.Microseconds()) / 1000
		in += float64(len(f.code)) / 1024
		out += float64(len(t.Code)) / 1024
	}
	b.ReportMetric(hook/float64(i), "hook-ms/op")

	b.ReportMetric(in/float64(i), "in-KB/op")
	b.ReportMetric(out/float64(i), "out-KB/op")
}

// BenchmarkBatch is every file of the Solid corpus at once, as dev's first
// walk and build ask for them, with as many pages as it says: one op is the
// whole corpus.
func BenchmarkBatch(b *testing.B) {
	corpus := solidCorpus(b)
	for _, pages := range []int{1, 2, 4, 8} {
		b.Run(fmt.Sprintf("pages=%d", pages), func(b *testing.B) {
			h := startHost(b, Options{Plugins: []string{"testdata/plugins/solid"}, Pages: pages})
			var hooks atomic.Int64
			batch := func() {
				var g errgroup.Group
				for p, code := range corpus {
					g.Go(func() error {
						t, err := h.Transform(b.Context(), "dev", filepath.Base(p), code)
						hooks.Add(int64(t.InPage))
						return err
					})
				}
				if err := g.Wait(); err != nil {
					b.Fatal(err)
				}
			}
			h.opening.Wait()
			for range 3 { // every page warm
				batch()
			}
			hooks.Store(0)
			n := 0
			for b.Loop() {
				batch()
				n++
			}
			b.ReportMetric(float64(hooks.Load())/1e6/float64(n), "hooks-ms/op")
		})
	}
}

// BenchmarkDispatch is a transform whose hook does next to nothing, of 4 KB:
// against Protocol/echo-4KB, what the page's dispatch to the hook costs.
func BenchmarkDispatch(b *testing.B) {
	h := startHost(b, Options{Plugins: []string{"testdata/upper"}})
	code := strings.Repeat("const a = \"x\";\n", 4*1024/15)
	for b.Loop() {
		if _, err := h.Transform(b.Context(), "dev", "a.up", code); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMarshal is the Go side of one call with 4 KB of code: the message
// encoded, and a reply of the same size decoded, as call and cdp do it.
func BenchmarkMarshal(b *testing.B) {
	code := strings.Repeat("const a = \"x\";\n", 4*1024/15)
	reply, err := json.Marshal(map[string]any{"id": 1, "result": map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"code": code, "ms": 1.5}}}})
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		values := []map[string]any{{"value": 0}, {"value": "dev"}, {"value": code}, {"value": "a.tsx"}}
		if _, err := json.Marshal(map[string]any{"id": 1, "method": "Runtime.callFunctionOn", "sessionId": "S", "params": map[string]any{
			"objectId": "o", "functionDeclaration": "function (...args) { return this(...args); }",
			"arguments": values, "awaitPromise": true, "returnByValue": true,
		}}); err != nil {
			b.Fatal(err)
		}
		var r struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(reply, &r); err != nil {
			b.Fatal(err)
		}
		var out struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		if err := json.Unmarshal(r.Result, &out); err != nil {
			b.Fatal(err)
		}
		var v struct {
			Code string  `json:"code"`
			MS   float64 `json:"ms"`
		}
		if err := json.Unmarshal(out.Result.Value, &v); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLoader is Solid's compiler with the plugin's own Node-API shim,
// against the loader napi-rs generated, unchanged, with workers that start
// when given work, which Solid's never are, and with workers that start at
// once: one warm transform of each file in turn, and every file at once,
// with the host's default pages.
func BenchmarkLoader(b *testing.B) {
	corpus := solidCorpus(b)
	for _, l := range []struct {
		name    string
		plugin  string
		eager  bool
	}{
		{"shim", "testdata/plugins/solid", false},
		{"napi", "testdata/plugins/solid-napi", false},
		{"napi-eager", "testdata/plugins/solid-napi", true},
	} {
		h := startHost(b, Options{Plugins: []string{l.plugin}, EagerWorkers: l.eager})
		h.opening.Wait()
		batch := func(b *testing.B) {
			var g errgroup.Group
			for p, code := range corpus {
				g.Go(func() error {
					_, err := h.Transform(b.Context(), "dev", filepath.Base(p), code)
					return err
				})
			}
			if err := g.Wait(); err != nil {
				b.Fatal(err)
			}
		}
		for range 3 { // every page warm
			batch(b)
		}
		b.Run("transform/"+l.name, func(b *testing.B) {
			var paths []string
			for p := range corpus {
				paths = append(paths, p)
			}
			i := 0
			for b.Loop() {
				p := paths[i%len(paths)]
				i++
				if _, err := h.Transform(b.Context(), "dev", filepath.Base(p), corpus[p]); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("batch/"+l.name, func(b *testing.B) {
			for b.Loop() {
				batch(b)
			}
		})
		if err := h.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
