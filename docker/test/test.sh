#!/usr/bin/env bash
# Builds both images from the udone-linux-* in the directory $1, and with them
# the Dockerfiles that the docs show (web/src/docs/docker) around small apps,
# and that of examples/go-server. Then it runs those and checks what they
# serve. It pushes nothing.
set -euo pipefail

dist=$(cd "$1" && pwd)
cd "$(dirname "$0")/../.."
docs=web/src/docs/docker
work=$(mktemp -d)
containers=()
trap 'docker rm -f "${containers[@]}" >/dev/null; rm -rf "$work"' EXIT

fail() {
  echo "::error::$*"
  cat "$work/head" "$work/body"
  exit 1
}

# get asks for the path $2 of the server at port $1, which must answer with
# the status $3.
get() {
  local status
  status=$(curl --silent --retry 30 --retry-all-errors --retry-delay 1 --max-time 10 \
    --dump-header "$work/head" --output "$work/body" --write-out '%{http_code}' "http://127.0.0.1:$1$2") || true
  [ "$status" = "$3" ] || fail "$2 has the status $status, not $3"
}
has() { grep -qF -- "$1" "$work/body" || fail "the page lacks $1"; }
cached() { grep -qi '^cache-control:.*immutable' "$work/head"; }
# hashed checks that browsers keep the files that the page just got from port
# $1 names, and no missing one.
hashed() {
  local file files
  files=$(grep -oE '/(src|udone/npm)/[^"]+\.js' "$work/body" | sort -u)
  grep -q ^/src/ <<<"$files" && grep -q ^/udone/npm/ <<<"$files" || fail "the page names no files to check"
  for file in $files; do
    get "$1" "$file" 200
    cached || fail "$file is not kept"
  done
  for file in /src/missing.js /udone/npm/missing.js; do
    get "$1" "$file" 404
    ! cached || fail "the 404 of $file is kept"
  done
}

# The images have the names by which the docs' Dockerfiles take them.
image() { grep -o 'ghcr\.io[^ ]*' "$docs/$1"; }
docker build -f docker/Dockerfile -t "$(image go.Dockerfile)" "$dist"
docker build -f docker/chromium.Dockerfile -t "$(image web.Dockerfile)" "$dist"
for name in go.Dockerfile web.Dockerfile; do
  docker run --rm --entrypoint sh "$(image "$name")" -c 'udone new -template solid /app && udone build /app && test -f /app/dist/index.html' 2>&1 | tee "$work/log"
  ! grep -q 'downloading chrome' "$work/log" || { echo "::error::$name downloads a browser, though it has one or cannot start one"; exit 1; }
done

cp -r examples/react "$work/web"
cp docker/test/main.tsx "$work/web/src/main.tsx"
cp "$docs/nginx.conf" "$work/web/"
docker build -f "$docs/web.Dockerfile" -t udone-test-web "$work/web"

docker build -f "$docs/go.Dockerfile" -t udone-test-go examples/go-server
docker build -t udone-test-example examples/go-server

echo "nginx, with prerendered pages"
containers+=("$(docker run -d -p 127.0.0.1:8081:80 udone-test-web)")
get 8081 / 200
has '<h1>Home</h1>'
hashed 8081
get 8081 /about 200
has '<h1>About</h1>'
get 8081 /users/123 200
has '<div id="root"></div>'
! cached || fail "a page is kept"

echo "examples/go-server"
containers+=("$(docker run -d -p 127.0.0.1:8083:8080 udone-test-example)")
get 8083 / 200
has '<h1>Books</h1>'
hashed 8083
get 8083 /books/2 200
has '<div id="root"></div>'
! cached || fail "a page is kept"
get 8083 /api/books/2 200
has '"Frankenstein"'
get 8083 /api/missing 404

echo "a Go server, in a stage without a browser"
containers+=("$(docker run -d -p 127.0.0.1:8082:8080 udone-test-go /server)")
get 8082 / 200
has '<div id="root"></div>'
get 8082 "$(grep -oE -m1 '/src/[^"]+\.js' "$work/body" | head -1)" 200
get 8082 /users/123 200
has '<div id="root"></div>'
