// PROTOTYPE, throwaway. Question: can a page be rendered per request, with no
// JavaScript on the server, from a template made of what a browser renders at
// build? Run: go run ./internal/ssrproto [-serve]
//
// Each route is rendered with marked data (a hole is found where a mark shows),
// each boolean both ways and each list with 0, 1 and 2 items (the differences
// are the ifs and ranges). The template is then checked: Go and the browser
// render the same other data, and a route on which they differ is refused.
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"math/rand/v2"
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

const dist = "internal/ssrproto/app/dist"

type route struct {
	name, page, api string
	sample          string
}

var routes = []route{
	{"list", "/", "/api/books", `[{"id":1,"title":"Kokoro","author":"Natsume Sōseki"},{"id":2,"title":"Frankenstein","author":"Mary Shelley"}]`},
	{"book", "/books/2", "/api/books/2", `{"id":2,"title":"Frankenstein","author":"Mary Shelley"}`},
	{"shop", "/shop/1", "/api/shop/1", `{"name":"Kanda","open":true,"shelves":[{"label":"Old","isNew":true,"tags":["a","b"]}]}`},
	{"price", "/price/1", "/api/price/1", `{"name":"Ink","price":3.5,"stock":9}`},
	{"order, sample not paid", "/orders/1", "/api/orders/1", `{"item":"Ink","status":"sent"}`},
	{"order, sample paid", "/orders/1", "/api/orders/1", `{"item":"Ink","status":"paid"}`},
}

// ---- rendering in the browser

type answer struct {
	status int
	body   []byte
	delay  time.Duration
}

type renderer struct {
	b     *browser.Browser
	count atomic.Int64
}

func static(w http.ResponseWriter, r *http.Request, shell []byte) {
	if _, err := os.Stat(filepath.Join(dist, filepath.FromSlash(r.URL.Path))); err == nil && r.URL.Path != "/" {
		http.ServeFile(w, r, filepath.Join(dist, filepath.FromSlash(r.URL.Path)))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(shell)
}

const watch = `(() => { const w = window.__w = {t: performance.now(), open: 0, done: 0};
  new MutationObserver(() => { w.t = performance.now(); }).observe(document, {subtree:true, childList:true, attributes:true, characterData:true});
  const f = window.fetch; window.fetch = async (...a) => { w.open++; try { const r = await f(...a); const b = await r.arrayBuffer(); return new Response(b, r); } finally { w.open--; w.done++; w.t = performance.now(); } };
})()`

// root renders page with the API answering a, and gives #root's HTML.
func (r *renderer) root(ctx context.Context, rt route, a answer) (string, error) {
	r.count.Add(1)
	shell, err := os.ReadFile(dist + "/200.html")
	if err != nil {
		return "", err
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasPrefix(q.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(a.status)
			w.Write(a.body)
			return
		}
		static(w, q, shell)
	}))
	defer s.Close()
	p, err := r.b.Open(ctx, s.URL+rt.page, watch, func(string, json.RawMessage) {})
	if err != nil {
		return "", err
	}
	defer p.Close()
	for {
		var html string
		err := p.Eval(ctx, `window.__w && __w.done > 0 && __w.open === 0 && performance.now() - __w.t > 60 ? document.getElementById("root").innerHTML : ""`, &html)
		if err != nil || html != "" {
			return html, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
}

func decode(b []byte) (v any) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		log.Fatal(err)
	}
	return v
}

func encode(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

// ---- marked data

type shape struct {
	leaves []string // strings and numbers, by path: shelves[*].label
	bools  []string
	arrays []string
}

func (s *shape) walk(v any, path string) {
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(keys(v)) {
			s.walk(v[k], path+"."+k)
		}
	case []any:
		s.arrays = append(s.arrays, path)
		if len(v) > 0 {
			s.walk(v[0], path+"[*]")
		}
	case bool:
		s.bools = append(s.bools, path)
	default:
		s.leaves = append(s.leaves, path)
	}
}

func keys(m map[string]any) func(func(string) bool) {
	return func(y func(string) bool) {
		for k := range m {
			if !y(k) {
				return
			}
		}
	}
}

// marked gives data of v's shape: marks for leaves, true for booleans but
// that at off, one item in each list but that at list, which has n.
func (s *shape) marked(v any, path string, idx int, off, list string, n int) any {
	switch v := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, c := range v {
			m[k] = s.marked(c, path+"."+k, idx, off, list, n)
		}
		return m
	case []any:
		count := 1
		if path == list {
			count = n
		}
		out := []any{}
		for i := range count {
			out = append(out, s.marked(v[0], path+"[*]", idx*3+i, off, list, n))
		}
		return out
	case bool:
		return path != off
	case json.Number:
		return json.Number(fmt.Sprintf("8%03d%02d7", slices.Index(s.leaves, path), idx))
	default:
		return fmt.Sprintf("zq%03d%02dz", slices.Index(s.leaves, path), idx)
	}
}

var mark = regexp.MustCompile(`zq(\d{3})(\d\d)z|8(\d{3})(\d\d)7`)

func canonical(h string) string {
	return mark.ReplaceAllStringFunc(h, func(m string) string {
		if m[0] == 'z' {
			return m[:5] + "00z"
		}
		return m[:4] + "007"
	})
}

// ---- from differences to a template

type edit struct {
	s, e  int
	path  string
	loop  bool
	other string // what an if shows otherwise
}

// diff gives the span of a that b has other for, cut where a tag or mark is
// not split.
func diff(a, b string) (s, e int, other string) {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	q := 0
	for q < len(a)-p && q < len(b)-p && a[len(a)-1-q] == b[len(b)-1-q] {
		q++
	}
	inTag := func(i int) bool { return strings.LastIndexByte(a[:i], '<') > strings.LastIndexByte(a[:i], '>') }
	long := a
	if len(b) > len(a) {
		long = b
	}
	if (p == len(a)-q || p == len(b)-q) && inTag(p) { // only inserted: slide it back to its tag's start
		n := len(long) - q - p
		for k := 0; p-k >= 0; k++ {
			if long[p-k] == '<' {
				return p - k, len(a) - q - k, b[p-k : len(b)-q-k]
			}
			if p-k == 0 || long[p-k-1] != long[p-k-1+n] {
				break
			}
		}
	}
	if strings.ContainsAny(a[p:len(a)-q]+b[p:len(b)-q], "<>") {
		if inTag(p) {
			p = strings.LastIndexByte(a[:p], '<')
		}
		if inTag(len(a) - q) {
			q -= strings.IndexByte(a[len(a)-q:], '>') + 1
		}
	}
	for _, m := range mark.FindAllStringIndex(a, -1) {
		if m[0] < p && p < m[1] {
			p = m[0]
		}
		if end := len(a) - q; m[0] < end && end < m[1] {
			q = len(a) - m[1]
		}
	}
	return p, len(a) - q, b[p : len(b)-q]
}

type scope struct{ path, name string }

func (s *shape) expr(path string, in []scope) string {
	for _, sc := range slices.Backward(in) {
		if rest, ok := strings.CutPrefix(path, sc.path+"[*]"); ok {
			return sc.name + rest
		}
	}
	if path == "" {
		return "$.D"
	}
	return "$.D" + path
}

func (s *shape) holes(h string, in []scope) string {
	return mark.ReplaceAllStringFunc(h, func(m string) string {
		var i int
		fmt.Sscanf(strings.TrimLeft(m, "zq8")[:3], "%d", &i)
		if m[0] == '8' {
			fmt.Sscanf(m[1:4], "%d", &i)
		}
		return "{{" + s.expr(s.leaves[i], in) + "}}"
	})
}

func (s *shape) build(h string, lo, hi int, edits []edit, in []scope) (string, error) {
	var out strings.Builder
	for len(edits) > 0 {
		x := edits[0]
		var inner []edit
		i := 1
		for ; i < len(edits) && edits[i].s < x.e; i++ {
			if edits[i].e > x.e {
				return "", fmt.Errorf("%s and %s change overlapping HTML", x.path, edits[i].path)
			}
			inner = append(inner, edits[i])
		}
		out.WriteString(s.holes(h[lo:x.s], in))
		sub := in
		if x.loop {
			sub = append(slices.Clone(in), scope{x.path, fmt.Sprintf("$v%d", len(in))})
			fmt.Fprintf(&out, "{{range %s := %s}}", sub[len(sub)-1].name, s.expr(x.path, in))
		} else {
			fmt.Fprintf(&out, "{{if %s}}", s.expr(x.path, in))
		}
		body, err := s.build(h, x.s, x.e, inner, sub)
		if err != nil {
			return "", err
		}
		out.WriteString(body)
		if x.other != "" {
			out.WriteString("{{else}}" + s.holes(x.other, in))
		}
		out.WriteString("{{end}}")
		lo, edits = x.e, edits[i:]
	}
	out.WriteString(s.holes(h[lo:hi], in))
	return out.String(), nil
}

func (r *renderer) infer(ctx context.Context, rt route) (string, error) {
	sample := decode([]byte(rt.sample))
	s := &shape{}
	s.walk(sample, "")
	type probe struct {
		off, list string
		n         int
	}
	probes := []probe{{off: "-", list: "-"}}
	for _, b := range s.bools {
		probes = append(probes, probe{off: b, list: "-"})
	}
	for _, a := range s.arrays {
		probes = append(probes, probe{"-", a, 0}, probe{"-", a, 2})
	}
	html := make([]string, len(probes))
	if err := each(len(probes), func(i int) (err error) {
		p := probes[i]
		html[i], err = r.root(ctx, rt, answer{status: 200, body: encode(s.marked(sample, "", 0, p.off, p.list, p.n))})
		html[i] = canonical(html[i])
		return err
	}); err != nil {
		return "", err
	}
	base := html[0]
	var edits []edit
	for i, p := range probes[1:] {
		h := html[i+1]
		if h == base {
			continue
		}
		switch {
		case p.list == "-":
			a, e, other := diff(base, h)
			edits = append(edits, edit{a, e, p.off, false, other})
		case p.n == 2:
			// The second item is what h has more; the first is just before it,
			// as canonical marks make both the same.
			a, _, more := diff(base, h)
			if a < len(more) || base[a-len(more):a] != more {
				if a+len(more) > len(base) || base[a:a+len(more)] != more {
					return "", fmt.Errorf("%s: a second item adds something other than the first", p.list)
				}
				a += len(more)
			}
			edits = append(edits, edit{a - len(more), a, p.list, true, ""})
		default:
			// With no items: more than the item gone means an if around it.
			if a, e, other := diff(base, h); other != "" {
				edits = append(edits, edit{a, e, p.list, false, other})
			}
		}
	}
	slices.SortStableFunc(edits, func(a, b edit) int {
		return cmp.Or(cmp.Compare(a.s, b.s), cmp.Compare(b.e, a.e), cmp.Compare(len(a.path), len(b.path)))
	})
	return s.build(base, 0, len(base), edits, nil)
}

func each(n int, f func(int) error) error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i := range n {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			errs[i] = f(i)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// ---- the check

var words = []string{"Kokoro", "", "<b>&amp;\"'</b>", "日本語 テキスト", "a b/c?d=1&e#f%20", "{{.}}", "javascript:alert(1)"}
var numbers = []string{"0", "1", "3", "-5", "42", "3.5", "1234567"}

func random(v any, r *rand.Rand, n *int) any {
	switch v := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for _, k := range slices.Sorted(keys(v)) {
			m[k] = random(v[k], r, n)
		}
		return m
	case []any:
		out := []any{}
		for range r.IntN(4) {
			out = append(out, random(v[0], r, n))
		}
		return out
	case bool:
		return r.IntN(2) == 0
	case json.Number:
		return json.Number(numbers[r.IntN(len(numbers))])
	default:
		*n++ // unlike the others, as React keys have to be
		return fmt.Sprint(words[r.IntN(len(words))], *n)
	}
}

func (r *renderer) check(ctx context.Context, rt route, t *template.Template) (same, total int, first string, err error) {
	sample := decode([]byte(rt.sample))
	data := []any{sample}
	rnd := rand.New(rand.NewPCG(1, 2))
	n := 0
	for range 24 {
		data = append(data, random(sample, rnd, &n))
	}
	page, err := r.b.Open(ctx, "about:blank", "", func(string, json.RawMessage) {})
	if err != nil {
		return 0, 0, "", err
	}
	defer page.Close()
	var mu sync.Mutex
	err = each(len(data), func(i int) error {
		body := encode(data[i])
		want, err := r.root(ctx, rt, answer{status: 200, body: body})
		if err != nil {
			return err
		}
		var b strings.Builder
		if err := t.Execute(&b, map[string]any{"D": decode(body)}); err != nil {
			return err
		}
		var got string // as the browser writes it, whose quotes in text differ
		if err := page.Eval(ctx, `(() => { const d = document.implementation.createHTMLDocument().createElement("div"); d.innerHTML = `+string(encodeJS(b.String()))+`; return d.innerHTML; })()`, &got); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		total++
		if got == want {
			same++
		} else if first == "" {
			first = fmt.Sprintf("data    %s  browser %s\n  go      %s", body, want, got)
		}
		return nil
	})
	return same, total, first, err
}

func encodeJS(s string) []byte { b, _ := json.Marshal(s); return b }

// ---- serving

// inline has the app's first request for the page's data answered from the page.
const inline = `<script type="application/json" id="udone-data">{{.D}}</script><script>(() => { const f = fetch, api = {{.API}}; let d = document.getElementById("udone-data").textContent; window.fetch = (u, o) => { if (d && !o && new URL(u, location.href).pathname === api) { const r = new Response(d, {headers: {"content-type": "application/json"}}); d = ""; return Promise.resolve(r); } return f(u, o); }; })()</script>`

func pageTemplate(root string, withData bool) *template.Template {
	shell, err := os.ReadFile(dist + "/200.html")
	if err != nil {
		log.Fatal(err)
	}
	fill := `<div id="root">` + root + `</div>`
	if withData {
		fill += inline
	}
	return template.Must(template.New("page").Parse(strings.Replace(string(shell), `<div id="root"></div>`, fill, 1)))
}

const frames = `(() => { const seen = window.__seen = []; const look = () => { const r = document.getElementById("root"); const t = r ? r.innerText.replace(/\s+/g, " ") : "(no root)"; if (!seen.length || seen.at(-1)[1] !== t) seen.push([Math.round(performance.now()), t]); requestAnimationFrame(look); }; requestAnimationFrame(look); })()`

// watchLoad opens the page as a visitor whose API takes 80 ms, and says what
// each frame showed.
func watchLoad(ctx context.Context, b *browser.Browser, rt route, t *template.Template) (string, error) {
	shell, _ := os.ReadFile(dist + "/200.html")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch {
		case strings.HasPrefix(q.URL.Path, "/api/"):
			time.Sleep(80 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, rt.sample)
		case t != nil && q.URL.Path == rt.page:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := t.Execute(w, map[string]any{"D": decode([]byte(rt.sample)), "API": rt.api}); err != nil {
				log.Print(err)
			}
		default:
			time.Sleep(20 * time.Millisecond) // scripts come over a network
			static(w, q, shell)
		}
	}))
	defer s.Close()
	p, err := b.Open(ctx, s.URL+rt.page, frames, func(string, json.RawMessage) {})
	if err != nil {
		return "", err
	}
	defer p.Close()
	time.Sleep(700 * time.Millisecond)
	var seen [][2]any
	if err := p.Eval(ctx, "__seen", &seen); err != nil {
		return "", err
	}
	var out []string
	for _, x := range seen {
		out = append(out, fmt.Sprintf("%vms %q", x[0], x[1]))
	}
	return strings.Join(out, " -> "), nil
}

func main() {
	serve := flag.Bool("serve", false, "then serve the pages on :8090")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	cache, _ := os.UserCacheDir()
	b, err := browser.Launch(ctx, browser.Options{CacheDir: filepath.Join(cache, "udone"), Notef: log.Printf})
	if err != nil {
		log.Fatal(err)
	}
	defer b.Stop()
	r := &renderer{b: b}
	good := map[string]string{}
	for _, rt := range routes {
		start, before := time.Now(), r.count.Load()
		fmt.Printf("\n== %s\n", rt.name)
		root, err := r.infer(ctx, rt)
		if err != nil {
			fmt.Println("  refused:", err)
			continue
		}
		probes, took := r.count.Load()-before, time.Since(start)
		fmt.Printf("  template (%d renders, %v)\n  %s\n", probes, took.Round(time.Millisecond), root)
		t, err := template.New("root").Parse(root)
		if err != nil {
			fmt.Println("  refused:", err)
			continue
		}
		same, total, first, err := r.check(ctx, rt, t)
		if err != nil {
			fmt.Println("  refused:", err)
			continue
		}
		fmt.Printf("  check: %d of %d the same as the browser (%v in all)\n", same, total, time.Since(start).Round(time.Millisecond))
		if same < total {
			fmt.Printf("  refused, as on:\n  %s\n", first)
			continue
		}
		good[rt.name] = root
	}

	for _, rt := range routes[:2] {
		root, ok := good[rt.name]
		if !ok {
			continue
		}
		fmt.Printf("\n== what a visitor's frames show: %s\n", rt.name)
		for _, c := range []struct {
			name string
			t    *template.Template
		}{{"now", nil}, {"template", pageTemplate(root, false)}, {"template and data", pageTemplate(root, true)}} {
			seen, err := watchLoad(ctx, b, rt, c.t)
			fmt.Printf("  %-18s %s %v\n", c.name, seen, errOr(err))
		}
		t, d := pageTemplate(root, true), []byte(rt.sample)
		n, start := 0, time.Now()
		for ; time.Since(start) < time.Second; n++ {
			if err := t.Execute(io.Discard, map[string]any{"D": decode(d), "API": rt.api}); err != nil {
				log.Fatal(err)
			}
		}
		fmt.Printf("  Go fills it in %v\n", (time.Second / time.Duration(n)).Round(time.Microsecond))
	}
	start := time.Now()
	for range 10 {
		if _, err := r.root(ctx, routes[1], answer{status: 200, body: []byte(routes[1].sample)}); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("\nFor comparison, one render in the running browser: %v, 60 ms of it waiting for quiet\n", (time.Since(start) / 10).Round(time.Millisecond))

	if *serve {
		shell, _ := os.ReadFile(dist + "/200.html")
		log.Print("http://localhost:8090")
		log.Fatal(http.ListenAndServe("localhost:8090", http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			for _, rt := range routes {
				if q.URL.Path == rt.api {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, rt.sample)
					return
				}
				if root, ok := good[rt.name]; ok && q.URL.Path == rt.page {
					pageTemplate(root, true).Execute(w, map[string]any{"D": decode([]byte(rt.sample)), "API": rt.api})
					return
				}
			}
			static(w, q, shell)
		})))
	}
}

func errOr(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
