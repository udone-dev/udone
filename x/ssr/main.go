// PROTOTYPE, throwaway: see NOTES.md. Run from the repository's root, after
// udone build in each of apps/: go run ./x/ssr [-app react]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
)

// A route's data is {"p": the URL's values, "a0": the first API's answer, …};
// null is a 404.
type route struct {
	app, name, page string
	apis            []string
	sample          string
}

var routes = []route{
	{"react", "list", "/", []string{"/api/books"}, `{"p":{},"a0":[{"id":1,"title":"Kokoro","author":"Natsume Sōseki"}]}`},
	{"react", "book", "/books/{id}", []string{"/api/books/{id}"}, `{"p":{"id":"2"},"a0":{"id":2,"title":"Frankenstein","author":"Mary Shelley"}}`},
	{"react", "shop", "/shop/{id}", []string{"/api/shop/{id}"}, `{"p":{"id":"1"},"a0":{"name":"Kanda","open":true,"shelves":[{"label":"Old","isNew":true,"tags":["a","b"]}]}}`},
	{"react", "stock", "/stock/{id}", []string{"/api/stock/{id}"}, `{"p":{"id":"1"},"a0":{"name":"Ink","stock":9}}`},
	{"react", "order", "/orders/{id}", []string{"/api/orders/{id}"}, `{"p":{"id":"1"},"a0":{"item":"Ink","status":"sent"}}`},
	{"react", "user", "/user/{id}", []string{"/api/user/{id}", "/api/user/{id}/loans"}, `{"p":{"id":"mia"},"a0":{"name":"Mia","role":"guest","bio":"Reads"},"a1":[{"id":1,"title":"Kokoro","author":"x"}]}`},
	{"react", "price", "/price/{id}", []string{"/api/price/{id}"}, `{"p":{"id":"1"},"a0":{"name":"Ink","price":3.5,"stock":9}}`},
	{"react", "today", "/today/{id}", []string{"/api/today/{id}"}, `{"p":{"id":"1"},"a0":{"id":2,"title":"Kokoro","author":"x"}}`},
	{"react", "hard", "/hard/{id}", []string{"/api/hard/{id}"}, `{"p":{"id":"1"},"a0":{"status":"x","by":"y","kind":"z","total":1200,"rate":0.1,"at":"2026-12-31T10:00:00Z","code":"ab"}}`},
	{"react", "sorted", "/sorted/{id}", []string{"/api/sorted/{id}"}, `{"p":{"id":"1"},"a0":[{"id":1,"title":"Kokoro","author":"x"}]}`},
	{"react", "theme", "/theme/{id}", []string{"/api/theme/{id}"}, `{"p":{"id":"1"},"a0":{"id":1,"title":"Kokoro","author":"x"}}`},
	{"solid", "book", "/books/{id}", []string{"/api/books/{id}"}, `{"p":{"id":"1"},"a0":{"id":1,"title":"Kokoro","status":"in","tags":["old"]}}`},
	{"preact", "book", "/books/{id}", []string{"/api/books/{id}"}, `{"p":{"id":"1"},"a0":{"id":1,"title":"Kokoro","status":"in","tags":["old"]}}`},
}

func fill(pattern string, d any) string {
	for k, v := range d.(map[string]any)["p"].(map[string]any) {
		pattern = strings.ReplaceAll(pattern, "{"+k+"}", v.(string))
	}
	return pattern
}

// result is a route's templates: a nil one is left to the app in the browser.
type result struct {
	Name       string
	Head, Body []Node
	Never      []string     // paths whose null the app throws on: then the page is left to it
	Cases      []sampleCase // for other languages to check themselves on
}

type sampleCase struct {
	D          any
	Head, Body string
}

func main() {
	app := flag.String("app", "", "only the routes of this app")
	names := flag.String("routes", "", "only these, by name, with commas")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	cache, _ := os.UserCacheDir()
	b, err := browser.Launch(ctx, browser.Options{CacheDir: filepath.Join(cache, "udone"), Notef: log.Printf})
	if err != nil {
		log.Fatal(err)
	}
	defer b.Stop()
	var results []result
	for _, rt := range routes {
		if *app != "" && rt.app != *app || *names != "" && !slices.Contains(strings.Split(*names, ","), rt.name) {
			continue
		}
		start := time.Now()
		fmt.Printf("\n== %s: %s\n", rt.app, rt.name)
		res, err := templates(ctx, b, rt)
		if err != nil {
			fmt.Println("  error:", err)
			continue
		}
		fmt.Printf("  %v\n", time.Since(start).Round(100*time.Millisecond))
		results = append(results, res)
		if slices.Contains([]string{"book", "price"}, rt.name) {
			for _, ours := range []bool{false, true} {
				seen, err := visit(ctx, b, rt, res, ours)
				if err != nil {
					log.Print(err)
				}
				fmt.Printf("  frames, %s: %s\n", map[bool]string{false: "today", true: "ours "}[ours], seen)
			}
		}
		if rt.app == "react" && rt.name == "book" {
			for _, path := range []string{"/books/3", "/books/99"} {
				w := httptest.NewRecorder()
				bookServer(rt, res).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				_, at, _ := strings.Cut(w.Body.String(), "<title>")
				_, body, _ := strings.Cut(at, ` data-udone-body>`)
				fmt.Printf("  GET %s: %d <title>%.90s … %.120s\n", path, w.Code, at, body)
			}
		}
	}
	out, _ := json.Marshal(results)
	if err := os.WriteFile(filepath.Join(os.TempDir(), "udone-x-ssr-"+*app+*names+".json"), out, 0o644); err != nil {
		log.Fatal(err)
	}
}

func templates(ctx context.Context, b *browser.Browser, rt route) (result, error) {
	probe, err := newRenderer(ctx, b, rt, true)
	if err != nil {
		return result{}, err
	}
	defer probe.close()
	r, err := newRenderer(ctx, b, rt, false) // the app as it is built
	if err != nil {
		return result{}, err
	}
	defer r.close()
	sample := decode([]byte(rt.sample))
	sample.(map[string]any)["now"] = "2026-12-31T10:00:00.000Z"
	in, err := newInference(ctx, probe, sample)
	if err != nil {
		return result{}, err
	}
	res := result{Name: rt.app + " " + rt.name}
	var trees [2][]Node
	for part := range 2 {
		if trees[part], err = in.tree(part); err != nil {
			fmt.Printf("  %s: %v\n", partNames[part], err)
			trees[part] = nil
		}
	}
	probes := probe.count.Load()

	rnd := rand.New(rand.NewPCG(7, 7))
	data := []any{sample}
	for range 200 {
		data = append(data, in.random(sample, "", rnd))
	}
	got := make([][2]string, len(data))
	if err := each(len(data), func(i int) (err error) {
		got[i], _, err = r.render(ctx, data[i], false)
		return err
	}); err != nil {
		return result{}, err
	}
	for part := range 2 {
		same, first := 0, ""
		if trees[part] != nil {
			for i := range data {
				if i-same >= 3 {
					break
				}
				ours, _ := fillTree(trees[part], data[i])
				if normal, err := r.normalize(ctx, ours); err != nil {
					return result{}, err
				} else if normal != got[i][part] {
					// Rule out a page taken too early.
					again, _, err := r.render(ctx, data[i], true)
					if err != nil {
						return result{}, err
					}
					if normal != again[part] {
						if first == "" {
							first = fmt.Sprintf("    data    %s    browser %s\n    ours    %s", encode(data[i]), again[part], normal)
						}
						continue
					}
				}
				same++
			}
			if same == len(data) {
				fmt.Printf("  %s: %d of %d as the browser renders\n", partNames[part], same, len(data))
			}
		}
		if trees[part] == nil || same < len(data) {
			fmt.Printf("  %s: LEFT TO THE APP, in the visitor's browser\n%s\n", partNames[part], first)
			trees[part] = nil
		} else {
			fmt.Printf("    %s\n", show(trees[part]))
		}
	}
	fmt.Printf("  %d renders to find it, %d to check\n", probes, r.count.Load())
	res.Head, res.Body = trees[0], trees[1]
	for _, s := range in.specials {
		if s.bad && s.val == nil {
			res.Never = append(res.Never, s.path)
		}
	}
	for i := range data {
		head, ok := fillTree(res.Head, data[i])
		if !ok {
			head = ""
		}
		body, ok := fillTree(res.Body, data[i])
		if !ok {
			body = ""
		}
		res.Cases = append(res.Cases, sampleCase{data[i], head, body})
	}
	return res, nil
}

var partNames = [2]string{"head", "body"}

func bookServer(rt route, res result) http.Handler {
	books := map[string]string{"3": `{"id":3,"title":"Middlemarch <1871>","author":"George Eliot"}`}
	api := http.NewServeMux()
	api.HandleFunc("GET /api/books/{id}", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := books[r.PathValue("id")]; ok {
			w.Write([]byte(b))
			return
		}
		http.NotFound(w, r)
	})
	mux := http.NewServeMux()
	mux.Handle("GET "+rt.page, pageHandler(rt, res, api))
	return mux
}
