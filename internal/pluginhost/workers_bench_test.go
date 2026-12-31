package pluginhost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"
)

// napiLoaders are the plugins whose napi-rs loaders make workers that a
// synchronous transform never gives work, with a file of each and the
// corpus of their kind.
var napiLoaders = []struct{ name, plugin, file string }{
	{"solid-napi", "testdata/plugins/solid-napi", "../scaffold/templates/solid/src/Counter.tsx"},
	{"oxc", "testdata/plugins/oxc", "../scaffold/templates/react/src/Counter.tsx"},
}

// BenchmarkStart is a host's start-up, with one page, as start-ms/op, and
// its first transform, cold, as first-ms/op, for each napi-rs loader.
func BenchmarkStart(b *testing.B) {
	for _, l := range napiLoaders {
		source, err := os.ReadFile(l.file)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(l.name, func(b *testing.B) {
			var start, first time.Duration
			n := 0
			for b.Loop() {
				begun := time.Now()
				h := startHost(b, Options{Plugins: []string{l.plugin}, Pages: 1})
				started := time.Now()
				if _, err := h.Transform(b.Context(), "dev", filepath.Base(l.file), string(source)); err != nil {
					b.Fatal(err)
				}
				start += started.Sub(begun)
				first += time.Since(started)
				n++
				if err := h.Close(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(start.Microseconds())/1000/float64(n), "start-ms/op")
			b.ReportMetric(float64(first.Microseconds())/1000/float64(n), "first-ms/op")
		})
	}
}

// reactCorpus is the React files bench/pluginhost compares.
func reactCorpus(b *testing.B) map[string]string {
	b.Helper()
	files := map[string]string{}
	for _, dir := range []string{"../scaffold/templates/react/src", "../../cmd/udone/testdata/popular/shadcn/src",
		"../../cmd/udone/testdata/popular/tanstack-router/src", "../../cmd/udone/testdata/popular/react-router/src",
		"../../demos/react/src", "../../bench/worktree/vite-react/src"} {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !(strings.HasSuffix(p, ".tsx") || strings.HasSuffix(p, ".jsx")) {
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

// BenchmarkWarm is, for each napi-rs loader, one warm transform of each
// file of its corpus in turn, and every file at once, with the host's
// default pages.
func BenchmarkWarm(b *testing.B) {
	for _, l := range napiLoaders {
		corpus := solidCorpus(b)
		if l.name == "oxc" {
			corpus = reactCorpus(b)
		}
		var paths []string
		for p := range corpus {
			paths = append(paths, p)
		}
		h := startHost(b, Options{Plugins: []string{l.plugin}})
		h.opening.Wait()
		batch := func(b *testing.B) {
			var g errgroup.Group
			for _, p := range paths {
				g.Go(func() error {
					_, err := h.Transform(b.Context(), "dev", filepath.Base(p), corpus[p])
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

// BenchmarkFirstUse is the first transform that gives workers work, in a
// host just started with one page, as first-ms/op, and the next as
// next-ms/op, with workers that start when given work and with workers
// started at once: oxc's async transform, on emnapi's async work pool,
// which its loader makes only then, and a thread on a pool made as the
// plugin loads (testdata/threads).
func BenchmarkFirstUse(b *testing.B) {
	source, err := os.ReadFile("../scaffold/templates/react/src/Counter.tsx")
	if err != nil {
		b.Fatal(err)
	}
	for _, k := range []struct{ name, plugin, id, code string }{
		{"oxc-async", "testdata/plugins/oxc-async", "Counter.tsx", string(source)},
		{"threads", "testdata/threads", "a.thread", "abc"},
	} {
		for _, eager := range []bool{false, true} {
			name := k.name + "/lazy"
			if eager {
				name = k.name + "/eager"
			}
			b.Run(name, func(b *testing.B) {
				var first, next time.Duration
				n := 0
				for b.Loop() {
					h := startHost(b, Options{Plugins: []string{k.plugin}, Pages: 1, EagerWorkers: eager})
					for i, d := range []*time.Duration{&first, &next} {
						begun := time.Now()
						if _, err := h.Transform(b.Context(), "build", k.id, k.code); err != nil {
							b.Fatal(i, err)
						}
						*d += time.Since(begun)
					}
					n++
					if err := h.Close(); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(first.Microseconds())/1000/float64(n), "first-ms/op")
				b.ReportMetric(float64(next.Microseconds())/1000/float64(n), "next-ms/op")
			})
		}
	}
}
