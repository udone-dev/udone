package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
)

func decode(b []byte) (v any) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		panic(err)
	}
	return v
}

func encode(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func sortedKeys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

const workers = 6

func each(n int, f func(int) error) error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)
	for i := range n {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			errs[i] = f(i)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// worker is a page kept open, with a server of its own that answers with the
// data being rendered.
type worker struct {
	probing bool
	page    *browser.Page
	srv     *httptest.Server
	mu      sync.Mutex
	html    string
	api     map[string]any
}

type renderer struct {
	rt      route
	probing bool
	shell   string
	idle    chan *worker
	count   atomic.Int64
	ids     atomic.Int64
}

func distOf(app string) string { return "x/ssr/apps/" + app + "/dist" }

func newRenderer(ctx context.Context, b *browser.Browser, rt route, probing bool) (*renderer, error) {
	shell, err := os.ReadFile(distOf(rt.app) + "/200.html")
	if err != nil {
		return nil, err
	}
	html := string(shell)
	if probing { // the scripts are not as built
		html = regexp.MustCompile(` integrity="[^"]*"`).ReplaceAllString(html, "")
	}
	r := &renderer{rt: rt, probing: probing, shell: html, idle: make(chan *worker, workers)}
	for range workers {
		w := &worker{probing: probing}
		w.srv = httptest.NewServer(w.handler(rt.app))
		if w.page, err = b.Open(ctx, "about:blank", "", func(string, json.RawMessage) {}); err != nil {
			return nil, err
		}
		r.idle <- w
	}
	return r, nil
}

func (r *renderer) close() {
	for range workers {
		w := <-r.idle
		w.page.Close()
		w.srv.Close()
	}
}

func (k *worker) handler(app string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		k.mu.Lock()
		html, api := k.html, k.api
		k.mu.Unlock()
		switch {
		case strings.HasPrefix(q.URL.Path, "/api/"):
			if v := api[q.URL.Path]; v != nil {
				w.Header().Set("Content-Type", "application/json")
				w.Write(encode(v))
				return
			}
			http.NotFound(w, q)
		case strings.HasPrefix(q.URL.Path, "/src/"), strings.HasPrefix(q.URL.Path, "/udone/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			file := filepath.Join(distOf(app), filepath.FromSlash(q.URL.Path))
			if k.probing && strings.HasSuffix(file, ".js") && !framework.MatchString(q.URL.Path) {
				src, err := os.ReadFile(file)
				if err != nil {
					http.NotFound(w, q)
					return
				}
				w.Header().Set("Content-Type", "text/javascript")
				fmt.Fprint(w, instrument(q.URL.Path, string(src)))
				return
			}
			http.ServeFile(w, q, file)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, html)
		}
	})
}

// watch says when the page has its answers and has settled. The page's clock
// stands at the data's "now".
const watch = `<script>(() => { const w = window.__w = {id: %d, t: performance.now(), open: 0, done: 0, threw: false};
  const D = window.__date = Date, now = window.__now = D.parse(%q); window.Date = class extends D { constructor(...a) { a.length ? super(...a) : super(now); } static now() { return now; } };
  new MutationObserver(() => { w.t = performance.now(); }).observe(document, {subtree:true, childList:true, attributes:true, characterData:true});
  addEventListener("error", (e) => { w.threw = String(e.error?.stack || e.message); }, true); addEventListener("unhandledrejection", (e) => { w.threw = String(e.reason?.stack || e.reason); });
  document.addEventListener("readystatechange", () => { w.own ??= new Set(document.head.querySelectorAll("meta")); });
  const f = window.fetch; window.fetch = async (...a) => { w.open++; try { const r = await f(...a); const b = await r.arrayBuffer(); return new Response(b, r); } finally { w.open--; w.done++; w.t = performance.now(); } };
})()</script>`

const collect = `(() => { const w = window.__w; if (!w || w.id !== %d || w.open > 0 || !(w.done >= %d || w.threw) || performance.now() - w.t < %d) return null;
  const track = window.__track || null;
  if (w.threw) return {threw: w.threw, track};
  const t = document.createElement("div"); t.textContent = document.querySelector("head > title")?.textContent ?? "";
  return {track, head: "<title>" + t.innerHTML + "</title>" + [...document.head.querySelectorAll("meta")].filter((m) => !w.own.has(m)).map((m) => m.outerHTML).join(""), body: document.getElementById("root").innerHTML}; })()`

var errThrew = errors.New("the app threw")

// heard is what track heard in one render.
type heard struct {
	Compared [][3]any
	Ops      map[string]struct {
		Of string
		Op Op
	}
	Unsafe  map[string]string // why, by mark
	Visitor map[string]bool
}

// render gives the head and body of the page with the data d, and what the
// app did with it, if r is probing.
func (r *renderer) render(ctx context.Context, d any, patient bool) ([2]string, *heard, error) {
	r.count.Add(1)
	w := <-r.idle
	defer func() { r.idle <- w }()
	id := r.ids.Add(1)
	api := map[string]any{}
	for i, p := range r.rt.apis {
		api[fill(p, d)] = d.(map[string]any)[fmt.Sprint("a", i)]
	}
	now, _ := d.(map[string]any)["now"].(string)
	if mark.MatchString(now) {
		now = "2026-12-31T00:00:00Z"
	}
	script := fmt.Sprintf(watch, id, now)
	if r.probing {
		script += track
	}
	w.mu.Lock()
	w.api = api
	w.html = strings.Replace(r.shell, "<head>", "<head>"+script, 1)
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.page.Navigate(ctx, w.srv.URL+fill(r.rt.page, d)); err != nil {
		return [2]string{}, nil, err
	}
	quiet := 35
	if patient {
		quiet = 400
	}
	for {
		var got *struct {
			Head, Body string
			Threw      string
			Track      *heard
		}
		if err := w.page.Eval(ctx, fmt.Sprintf(collect, id, len(r.rt.apis), quiet), &got); err != nil {
			return [2]string{}, nil, fmt.Errorf("%s: %w", encode(d), err)
		}
		if got != nil {
			if got.Threw != "" {
				if os.Getenv("SSR_DEBUG") != "" {
					fmt.Println("    threw:", got.Threw)
				}
				return [2]string{}, got.Track, errThrew
			}
			return [2]string{got.Head, got.Body}, got.Track, nil
		}
		time.Sleep(8 * time.Millisecond)
	}
}

// normalize writes html as the browser does, whose quotes in text differ.
func (r *renderer) normalize(ctx context.Context, html string) (out string, err error) {
	w := <-r.idle
	defer func() { r.idle <- w }()
	arg, _ := json.Marshal(html)
	err = w.page.Eval(ctx, `(() => { const d = document.implementation.createHTMLDocument().createElement("div"); d.innerHTML = `+string(arg)+`; return d.innerHTML; })()`, &out)
	return out, err
}
