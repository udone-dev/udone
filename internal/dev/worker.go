package dev

import (
	"bytes"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/foalk-inc/udone/internal/compat"
)

// workerMark is the query parameter that marks a module a worker runs. A
// browser gives a worker, or a worklet, no import map, so such a module is
// served apart (workers). The mark is put where code names a worker's
// script, by new URL("./w.ts", import.meta.url), as Vite and webpack find
// workers (markWorkers), and on every URL such a module names, so that what
// it imports, statically or by import(), is marked too.
const workerMark = "__udone_worker"

// workerURLs matches new URL() of a string and import.meta.url: the string's
// quote, its value, and the closing quote.
var workerURLs = regexp.MustCompile(`new\s+URL\(\s*(["'])([^"'\\\n]*)(["'])\s*,\s*import\.meta\.url\s*\)`)

// moduleExts are the extensions of the modules a worker's script may be.
var moduleExts = []string{".ts", ".tsx", ".jsx", ".js", ".mjs"}

// markWorkers marks (workerMark) each module that code names by new URL()
// with import.meta.url: a worker's or a worklet's script, as only a module
// that runs apart from the page is named so. What else it names, as an
// image, is left as it is.
func markWorkers(code string) string {
	return workerURLs.ReplaceAllStringFunc(code, func(m string) string {
		sub := workerURLs.FindStringSubmatch(m)
		u := sub[2]
		file, _, _ := strings.Cut(u, "?")
		file, _, _ = strings.Cut(file, "#")
		if strings.Contains(u, "#") || strings.Contains(u, workerMark) || !slices.Contains(moduleExts, path.Ext(file)) {
			return m
		}
		if !strings.HasPrefix(u, "./") && !strings.HasPrefix(u, "../") && !strings.HasPrefix(u, "/") {
			return m
		}
		marked := u + "?" + workerMark
		if strings.Contains(u, "?") {
			marked = u + "&" + workerMark
		}
		return strings.Replace(m, sub[1]+u+sub[3], sub[1]+marked+sub[3], 1)
	})
}

// ownModule reports whether the module at urlPath is the app's own or a
// local package's, which markWorkers marks. A package's file is served as
// published, which the page's import map has the hash of.
func ownModule(urlPath string) bool {
	return strings.HasPrefix(urlPath, "/src/") || strings.HasPrefix(urlPath, "/@udone/local/")
}

// workers serves what next serves, with markWorkers applied to the app's
// own modules, and, for a module a worker runs (marked), each specifier replaced by the
// URL the page's import map gives it, as the page's would be resolved, and
// marked too, after the process shim if the packages need it.
func (s *server) workers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r) // a WebSocket, which takes the connection over
			return
		}
		forWorker := r.URL.Query().Has(workerMark)
		rec := &workerResponse{header: http.Header{}, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		for k, v := range rec.header {
			w.Header()[k] = append(w.Header()[k], v...)
		}
		body := rec.body.Bytes()
		if rec.status == http.StatusOK && strings.HasPrefix(rec.header.Get("Content-Type"), "text/javascript") {
			code := string(body)
			if ownModule(r.URL.Path) {
				code = markWorkers(code)
			}
			if forWorker {
				imports, process := s.imports.forWorkers(s.prefix, "/@udone/")
				var err error
				code, err = compat.RewriteSpecifiers(code, func(specifier string) string {
					return workerURL(imports, r.URL.Path, specifier)
				})
				if err != nil {
					s.log.Error("worker module", "path", r.URL.Path, "err", err)
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				// In each module: a module's imports run before its own
				// code, so the worker's script would set it too late for
				// the packages it imports.
				code = process + code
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
