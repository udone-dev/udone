package dev

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
)

// workerPrefix is where the bundles of the app's workers are, each by the
// name of its script, as /@udone/worker/src/w.ts.
const workerPrefix = "/@udone/worker/"

// pointWorkers points the workers that code, the module at name, starts at
// their bundles. A script that is not there keeps its URL, which answers 404.
func (s *server) pointWorkers(name, code string) string {
	return compat.PointWorkers(name, code, func(file string) (string, bool) {
		return workerPrefix + file, s.isWorker(file)
	})
}

// isWorker reports whether the app file at name can be a worker's script.
func (s *server) isWorker(name string) bool {
	if !strings.HasPrefix(name, "src/") || compat.IsTest(name) {
		return false
	}
	info, err := fs.Stat(s.app, name)
	return err == nil && !info.IsDir()
}

// worker serves the bundle of a worker's script, made anew for each request:
// an edit of any module it holds reloads the page, which starts it again.
func (s *server) worker(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), workerPrefix)
	if !s.isWorker(name) {
		http.NotFound(w, r)
		return
	}
	if s.fetch != nil {
		if err := s.fetch(r.Context()); err != nil {
			s.log.Error("worker", "file", name, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	made, err := s.workers.Bundle(r.Context(), name)
	if r.Context().Err() != nil {
		return // the page gave up on it
	}
	if err != nil {
		s.log.Error("worker", "file", name, "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, warning := range made.Warnings {
		s.log.Warn(warning)
	}
	code := made.Code
	if s.tests != nil {
		if code, err = wrapWorkerPrelude(code, r.URL.Query()); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	module(w, code)
}

// workerModule is what a worker's bundle holds of the app's module at name,
// compiled as code: what the page gets, but for its own URL, which stays the
// module's.
func (s *server) workerModule(name, code string) (string, error) {
	code, err := s.module(name, code)
	if err != nil {
		return "", err
	}
	s.note(name, code)
	return compat.OwnURL(s.pointWorkers(name, code), "/"+name)
}
