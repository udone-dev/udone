// Command server serves the site on port 8080.
package main

import (
	"io/fs"
	"log"
	"net/http"
	"path"
	"strings"

	"example.com/app/web"
)

func main() {
	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		log.Fatal(err)
	}
	files := http.FileServerFS(dist)
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if _, err := fs.Stat(dist, name); name != "" && err != nil {
			http.ServeFileFS(w, r, dist, "200.html") // a route of the app
			return
		}
		files.ServeHTTP(w, r)
	})
	log.Fatal(http.ListenAndServe(":8080", nil))
}
