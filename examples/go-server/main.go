// Command go-server serves a web page and the API it uses.
package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strconv"
)

//go:embed all:web/dist
var web embed.FS

type book struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Author string `json:"author"`
}

var books = []book{
	{1, "Kokoro", "Natsume Sōseki"},
	{2, "Frankenstein", "Mary Shelley"},
	{3, "Middlemarch", "George Eliot"},
}

func main() {
	dist, err := fs.Sub(web, "web/dist")
	if err != nil {
		log.Fatal(err)
	}
	files := http.FileServerFS(dist)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/books", listBooks)
	mux.HandleFunc("GET /api/books/{id}", getBook)
	mux.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/src/", keep(files))
	mux.Handle("/udone/npm/", keep(files))
	mux.Handle("/", pages(dist, files))

	log.Fatal(http.ListenAndServe(":8080", mux))
}

func listBooks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, books)
}

func getBook(w http.ResponseWriter, r *http.Request) {
	for _, b := range books {
		if strconv.Itoa(b.ID) == r.PathValue("id") {
			writeJSON(w, b)
			return
		}
	}
	http.NotFound(w, r)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print(err)
	}
}

// keep has browsers keep the files for good: a changed file gets a new name.
// For a missing one, the file server takes the header out.
func keep(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		files.ServeHTTP(w, r)
	})
}

// pages answers a path that has no file, such as /books/2, with 200.html, in
// which the app shows the page.
func pages(dist fs.FS, files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(dist, path.Join(".", r.URL.Path)); err != nil {
			http.ServeFileFS(w, r, dist, "200.html")
			return
		}
		files.ServeHTTP(w, r)
	})
}
