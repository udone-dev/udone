#!/usr/bin/env bash
# Builds the image from the udone-linux-* in the directory $1, and with it the
# Dockerfiles that the docs show (web/src/docs/docker) around small apps,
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
# the status $3. What follows goes to curl.
get() {
  local status
  status=$(curl --silent --retry 30 --retry-all-errors --retry-delay 1 --max-time 10 \
    --dump-header "$work/head" --output "$work/body" --write-out '%{http_code}' "${@:4}" "http://127.0.0.1:$1$2") || true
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

# without_browser checks that the build in $work/log had no browser, and did
# not download one, which it could not start.
without_browser() {
  grep -q 'no browser to render' "$work/log" || { echo "::error::$1 does not say that it has no browser"; exit 1; }
  ! grep -q 'downloading chrome' "$work/log" || { echo "::error::$1 downloads a browser it cannot start"; exit 1; }
}

# The image has the name by which the Dockerfiles take it.
image=$(grep -oh 'ghcr\.io[^ ]*' "$docs"/*.Dockerfile examples/go-server/Dockerfile | sort -u)
docker build -f docker/Dockerfile -t "$image" "$dist"
# With gcompat, Alpine has glibc's loader, and still cannot start Chrome.
docker run --rm --entrypoint sh "$image" -c 'apk add --no-cache gcompat && udone new -template solid /app && udone build /app && test -f /app/dist/index.html' 2>&1 | tee "$work/log"
without_browser "$image"

# Debian lacks libraries of Chrome's: udone says so, and those that the docs
# name are enough.
docker run --rm -v "$dist:/dist:ro" -v "$PWD/$docs/libraries.sh:/libraries.sh:ro" debian:stable-slim sh -ec '
  udone=/dist/udone-linux-$(dpkg --print-architecture)
  $udone new -template react /app
  $udone build /app 2>&1 | tee /log
  grep "this system lacks libraries that Chrome needs" /log
  sh -e /libraries.sh
  $udone build /app
  grep "<h1>" /app/dist/index.html'

cp -r examples/react "$work/web"
cp docker/test/main.tsx "$work/web/src/main.tsx"
cp "$docs/nginx.conf" "$work/web/"
docker build -f "$docs/web.Dockerfile" -t udone-test-web "$work/web"
docker run --rm "$(docker build -q --target frontend -f "$docs/web.Dockerfile" "$work/web")" chromium-headless-shell --version

docker build --no-cache -f "$docs/site.Dockerfile" -t udone-test-site "$work/web" 2>&1 | tee "$work/log"
without_browser site.Dockerfile
docker build --no-cache -f "$docs/go.Dockerfile" -t udone-test-go examples/go-server 2>&1 | tee "$work/log"
without_browser go.Dockerfile
for stage in "$image" "$(docker build -q --target frontend -f "$docs/web.Dockerfile" "$work/web")" udone-test-go; do
  docker run --rm --entrypoint sh "$stage" -ec '
    udone new -template react /tailwind && cd /tailwind
    echo "@import \"tailwindcss\";" > src/tailwind.css
    echo "import \"./tailwind.css\";" >> src/main.tsx
    udone tidy && udone build
    grep -rq "tailwindcss v" dist'
done
docker build -t udone-test-example examples/go-server

echo "nginx, with prerendered pages"
containers+=("$(docker run -d -p 127.0.0.1:8081:80 udone-test-web)")
get 8081 / 200
has '<h1>Home</h1>'
script=$(grep -oE -m1 '/src/[^"]+\.js' "$work/body" | head -1)
hashed 8081
get 8081 "$script" 200 --compressed
grep -qi '^content-encoding: gzip' "$work/head" || fail "$script is not compressed"
get 8081 /about 200
has '<h1>About</h1>'
get 8081 /users/123 200
has '<div id="root"></div>'
! cached || fail "a page is kept"

echo "nginx, without prerendering"
containers+=("$(docker run -d -p 127.0.0.1:8084:80 udone-test-site)")
get 8084 / 200
has '<div id="root"></div>'
hashed 8084
get 8084 /users/123 200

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
