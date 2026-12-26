# A Go server with a React page

Run it, and open http://127.0.0.1:8080/:

```sh
udone build web
go run .
```

While you work on the page, keep the server running, and open
http://127.0.0.1:5199/ instead:

```sh
udone dev web
```

Build the image, and run it:

```sh
docker build -t go-server .
docker run --rm -p 8080:8080 go-server
```
