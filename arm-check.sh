b() { echo "=== $1${2:+ + $2}"; docker run --rm -v "$PWD/udone-bin:/usr/local/bin/udone" "$1" sh -c "${2:-:} >/dev/null 2>&1; udone new -template react /a >/dev/null; udone build /a 2>&1 | cut -c1-600; grep -c '<h1>' /a/dist/index.html; exe=\$(ls /root/.cache/udone/chrome-headless-shell/*/*/chrome-headless-shell 2>/dev/null); [ -z \"\$exe\" ] || ldd \$exe | grep 'not found'"; }
libs='apt-get update && apt-get install -y --no-install-recommends'
b debian:stable-slim
b ubuntu:24.04
b golang:1.26
b node:26
b alpine:3
b debian:stable-slim "$libs libnss3 libatk-bridge2.0-0 libdbus-1-3 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 libxkbcommon0 libasound2t64 libatspi2.0-0 libglib2.0-0t64"
b alpine:3 "apk add gcompat"
true
