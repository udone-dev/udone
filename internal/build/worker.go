package build

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"sync"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/reach"
)

// workerMark starts a string that stands for the URL of a worker's bundle in
// the module that starts it, until the bundle, and so its name, is made: the
// directory of that module, built, then a | and the worker's script.
const workerMark = "udone-worker:"

// workerMarked is a string workerMark starts, as esbuild prints it.
var workerMarked = regexp.MustCompile(`"` + workerMark + `([^"|]*)\|([^"]*)"`)

// workerBuilds bundles the app's workers for the output.
type workerBuilds struct {
	bundler importmap.WorkerBundler
	env     rewriter
	files   *compat.Resolver

	names    map[string]string // by script, the file its bundle is written as
	stack    []string          // the scripts being bundled, each started by the one before
	out      map[string]string // the bundles, by the file each is written as
	legal    map[string][]string
	warnings []string

	mu   sync.Mutex // guards refs: esbuild loads modules at once
	refs []string   // the files of the app the workers name by URL
}

func newWorkerBuilds(bundler importmap.WorkerBundler, env rewriter, files *compat.Resolver) *workerBuilds {
	return &workerBuilds{
		bundler: bundler, env: env, files: files,
		names: map[string]string{}, out: map[string]string{}, legal: map[string][]string{},
	}
}

// mark marks the workers that code, the module of the app at name, starts,
// for finish to name. A script that is not there is left as it is.
func (w *workerBuilds) mark(name, code string) string {
	return compat.PointWorkers(name, code, func(file string) (string, bool) {
		if !strings.HasPrefix(file, "src/") || compat.IsTest(file) {
			return "", false
		}
		if info, err := fs.Stat(w.env.app, file); err != nil || info.IsDir() {
			return "", false
		}
		return workerMark + path.Dir(builtName(name)) + "|" + file, true
	})
}

// finish bundles the workers marked in code and gives each its URL.
func (w *workerBuilds) finish(ctx context.Context, code string) (string, error) {
	var failed error
	code = workerMarked.ReplaceAllStringFunc(code, func(found string) string {
		m := workerMarked.FindStringSubmatch(found)
		out, err := w.build(ctx, m[2])
		if err != nil && failed == nil {
			failed = err
		}
		return `"` + relativeURL(m[1], out) + `"`
	})
	return code, failed
}

// build bundles the worker's script at name, once, and returns the file its
// bundle is written as, named by its content like the app's own.
func (w *workerBuilds) build(ctx context.Context, name string) (string, error) {
	if out, ok := w.names[name]; ok {
		return out, nil
	}
	for _, starting := range w.stack {
		if starting == name {
			return "", fmt.Errorf("%s starts itself as a worker, through new URL(): start it by self.location.href", name)
		}
	}
	w.stack = append(w.stack, name)
	defer func() { w.stack = w.stack[:len(w.stack)-1] }()
	dir := path.Dir(builtName(name))
	bundler := w.bundler
	bundler.Module = func(module, code string) (string, error) { return w.module(dir, module, code) }
	made, err := bundler.Bundle(ctx, name)
	if err != nil {
		return "", fmt.Errorf("worker %s: %w", name, err)
	}
	w.warnings = append(w.warnings, made.Warnings...)
	code, err := w.finish(ctx, made.Code)
	if err != nil {
		return "", err
	}
	out := contentName(strings.TrimSuffix(name, path.Ext(name))+".js", code)
	w.names[name], w.out[out] = out, code
	if comments := legalComments([]byte(made.Legal)); len(comments) > 0 {
		w.legal[out] = comments
	}
	return out, nil
}

// module is what a worker's bundle in dir holds of the app's module at name,
// compiled as code: what the page's bundle does of its own.
func (w *workerBuilds) module(dir, name, code string) (string, error) {
	code, err := w.env.Module(name, code)
	if err == nil {
		code, err = compat.Rewrite(w.files, name, code, false)
	}
	if err != nil {
		return "", err
	}
	code = w.mark(name, code)
	files, patterns := reach.Module(builtName(name), code)
	for _, pattern := range patterns {
		matched, err := reach.Glob(w.env.app, pattern)
		if err != nil {
			return "", err
		}
		files = append(files, matched...)
	}
	w.mu.Lock()
	w.refs = append(w.refs, files...)
	w.mu.Unlock()
	return compat.OwnURL(code, relativeURL(dir, builtName(name)))
}
