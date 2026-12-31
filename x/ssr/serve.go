package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
)

// takeOver is the same in every page, so one hash in the policy allows it. It
// answers the app's first requests from the page, and shows the app in place
// of the first HTML once both are the same, or a second later.
const takeOver = `<script>(() => {
  const data = JSON.parse(document.getElementById("udone-data").textContent), f = window.fetch;
  window.fetch = (u, o) => {
    const p = typeof u === "string" && !o ? new URL(u, location.href) : null, d = p && p.origin === location.origin && data[p.pathname + p.search];
    if (!d) return f(u, o);
    delete data[p.pathname + p.search];
    return Promise.resolve(new Response(d.status === 200 ? JSON.stringify(d.body) : "", {status: d.status, headers: {"content-type": "application/json"}}));
  };
  const first = document.querySelector("[data-udone-body]"), root = document.getElementById("root");
  if (!first) return;
  const html = first.innerHTML;
  const swap = () => { o.disconnect(); clearTimeout(t); first.remove(); root.removeAttribute("style"); document.querySelectorAll("[data-udone-first]").forEach((m) => m.remove()); };
  const o = new MutationObserver(() => { if (root.innerHTML === html) swap(); });
  o.observe(root, {subtree: true, childList: true, attributes: true, characterData: true});
  const t = setTimeout(swap, 1000);
})()</script>`

// pageHandler asks the server's own API, as the visitor, and fills the page.
func pageHandler(rt route, res result, api http.Handler) http.Handler {
	shell, err := os.ReadFile(distOf(rt.app) + "/200.html")
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		params := map[string]any{} // and the time, below
		if strings.Contains(rt.page, "{id}") {
			params["id"] = q.PathValue("id")
		}
		d := map[string]any{"p": params, "now": time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
		type answer struct {
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body,omitempty"`
		}
		answers := map[string]answer{}
		status := http.StatusOK
		for i, p := range rt.apis {
			path := fill(p, d)
			sub := q.Clone(q.Context()) // with the visitor's cookies
			sub.URL.Path = path
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, sub)
			d[fmt.Sprint("a", i)] = nil
			a := answer{Status: rec.Code}
			if rec.Code == http.StatusOK {
				a.Body = bytes.TrimSpace(rec.Body.Bytes())
				d[fmt.Sprint("a", i)] = decode(a.Body)
			} else if i == 0 {
				status = rec.Code
			}
			answers[path] = a
		}
		page, res := string(shell), res
		for _, p := range res.Never {
			if isNull(d, strings.Split(p, ".")) {
				res = result{}
			}
		}
		head, ok := fillTree(res.Head, d)
		if res.Head != nil && ok {
			from, to := strings.Index(page, "<title>"), strings.Index(page, "</title>")+len("</title>")
			page = page[:from] + strings.ReplaceAll(head, "<meta", "<meta data-udone-first") + page[to:]
		}
		root := `<div id="root"></div>`
		if body, ok := fillTree(res.Body, d); res.Body != nil && ok {
			// Two of the id: a rule for it applies to both, and a script that
			// looks for it gets the first in the page, the app's.
			root = `<div id="root" style="position:absolute;visibility:hidden;width:100%"></div><div id="root" data-udone-body>` + body + `</div>`
		}
		data, err := json.Marshal(answers) // with < as \u003c
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		root += `<script type="application/json" id="udone-data">` + string(data) + `</script>` + takeOver
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprint(w, strings.Replace(page, `<div id="root"></div>`, root, 1))
	})
}

const frames = `(() => { const seen = window.__seen = []; const look = () => { const t = document.body ? document.body.innerText.replace(/\s+/g, " ").trim() : ""; if (!seen.length || seen.at(-1)[1] !== t) seen.push([Math.round(performance.now()), t]); requestAnimationFrame(look); }; requestAnimationFrame(look); })()`

// visit opens the page as a visitor whose requests take 80 ms for data and 20
// for files, and gives what the frames showed.
func visit(ctx context.Context, b *browser.Browser, rt route, res result, ours bool) (string, error) {
	d := decode([]byte(rt.sample))
	api := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.Write(encode(d.(map[string]any)["a0"]))
	})
	shell, _ := os.ReadFile(distOf(rt.app) + "/200.html")
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.HandleFunc("/", func(w http.ResponseWriter, q *http.Request) {
		if strings.HasPrefix(q.URL.Path, "/src/") || strings.HasPrefix(q.URL.Path, "/udone/") {
			time.Sleep(20 * time.Millisecond)
			http.ServeFile(w, q, filepath.Join(distOf(rt.app), filepath.FromSlash(q.URL.Path)))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(shell)
	})
	if ours {
		mux.Handle("GET "+rt.page, pageHandler(rt, res, api))
	}
	s := httptest.NewServer(mux)
	defer s.Close()
	p, err := b.Open(ctx, s.URL+fill(rt.page, d), frames, func(string, json.RawMessage) {})
	if err != nil {
		return "", err
	}
	defer p.Close()
	time.Sleep(1300 * time.Millisecond)
	var got struct {
		Seen [][2]any
		Left bool
	}
	if err := p.Eval(ctx, `({seen: __seen, left: !!document.querySelector("[data-udone-body]") || document.getElementById("root").hasAttribute("style")})`, &got); err != nil {
		return "", err
	}
	var out []string
	for _, x := range got.Seen {
		out = append(out, fmt.Sprintf("%vms %q", x[0], x[1]))
	}
	if got.Left {
		out = append(out, "THE FIRST HTML IS STILL THERE")
	}
	return strings.Join(out, " -> "), nil
}

// isNull reports whether a value at path, in any item of its lists, is null.
func isNull(v any, path []string) bool {
	if len(path) == 0 {
		return v == nil
	}
	switch v := v.(type) {
	case map[string]any:
		return isNull(v[path[0]], path[1:])
	case []any:
		for _, item := range v {
			if isNull(item, path[1:]) {
				return true
			}
		}
	}
	return false
}
