package dev

import (
	"bytes"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
)

// workerMark is the query parameter that marks a module a worker imports.
// The browser asks for a worker's script and its static imports with
// Sec-Fetch-Dest: worker, but for what it import()s with script, as a
// page's; the mark on every URL a worker's module names tells those apart,
// and keeps one URL for a module imported both ways.
const workerMark = "__udone_worker"

// forWorker reports whether r asks for a module of a worker.
func forWorker(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Dest") == "worker" || r.URL.Query().Has(workerMark)
}

// workers serves what next serves to a page, but for a worker: a browser
// does not give a worker the page's import map, so each specifier in the
// modules a worker loads is replaced by the URL the map gives it, as the
// page's would be resolved, and marked (workerMark). The worker's script
// itself, which the page names, starts with the process shim if the
// packages need it.
func (s *server) workers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The page and a worker may ask for the same URL, the worker's
		// script, and get different modules: neither takes the other's from
		// the cache.
		w.Header().Add("Vary", "Sec-Fetch-Dest")
		if !forWorker(r) {
			next.ServeHTTP(w, r)
			return
		}
		rec := &workerResponse{header: http.Header{}, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		for k, v := range rec.header {
			w.Header()[k] = append(w.Header()[k], v...)
		}
		body := rec.body.Bytes()
		if rec.status == http.StatusOK && strings.HasPrefix(rec.header.Get("Content-Type"), "text/javascript") {
			imports, process := s.imports.forWorkers(s.prefix, "/@udone/")
			code, err := compat.RewriteSpecifiers(string(body), func(specifier string) string {
				return workerURL(imports, r.URL.Path, specifier)
			})
			if err != nil {
				s.log.Error("worker module", "path", r.URL.Path, "err", err)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if process != "" && !r.URL.Query().Has(workerMark) {
				code = process + "\n" + code
			}
			body = []byte(code)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(body) // not actionable: the worker has gone
	})
}

// workerURL is what specifier, imported by the module at referrer, becomes
// in a worker: resolved as the page's import map would resolve it, then
// marked if it is udone's to serve.
func workerURL(imports map[string]string, referrer, specifier string) string {
	resolved := specifier
	if strings.HasPrefix(specifier, "/") || strings.HasPrefix(specifier, "./") || strings.HasPrefix(specifier, "../") {
		ref, err := url.Parse(specifier)
		if err != nil {
			return specifier
		}
		resolved = (&url.URL{Path: referrer}).ResolveReference(ref).String()
		if to, ok := imports[strings.SplitN(resolved, "?", 2)[0]]; ok {
			resolved = to
		}
	} else if to, ok := imports[specifier]; ok {
		resolved = to
	} else {
		return specifier // a URL, or what the page's map does not have either
	}
	if !strings.HasPrefix(resolved, "/") || strings.HasPrefix(resolved, "//") {
		return resolved // another site's
	}
	if strings.Contains(resolved, "?") {
		return resolved + "&" + workerMark
	}
	return resolved + "?" + workerMark
}

// workerResponse keeps what a handler writes, for workers to change it.
type workerResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *workerResponse) Header() http.Header         { return r.header }
func (r *workerResponse) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *workerResponse) WriteHeader(status int)      { r.status = status }
