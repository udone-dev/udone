other=arm64; [ "$(uname -m)" = aarch64 ] && other=amd64
docker buildx create --name c --driver docker-container --use --bootstrap >/dev/null 2>&1
b() { echo "=== $1"; shift; docker buildx build --progress plain "$@" >log 2>&1; code=$?; tail -22 log; echo "RESULT exit $code"; }
docs=web/src/docs/docker
mkdir d
cat >d/direct <<'EOF'
FROM --platform=$BUILDPLATFORM debian:stable-slim
COPY --from=ghcr.io/udone-dev/udone:0.9 /usr/local/bin/udone /usr/local/bin/udone
RUN uname -m; od -An -tx1 -j18 -N2 /usr/local/bin/udone; udone version
EOF
cat >d/named <<'EOF'
FROM --platform=$BUILDPLATFORM ghcr.io/udone-dev/udone:0.9 AS udone
FROM --platform=$BUILDPLATFORM debian:stable-slim
COPY --from=udone /usr/local/bin/udone /usr/local/bin/udone
RUN uname -m; od -An -tx1 -j18 -N2 /usr/local/bin/udone; udone version
EOF
b "direct, for $other" --platform linux/$other -f d/direct d
b "named, for $other" --platform linux/$other -f d/named d
web() { b "$1" "${@:2}" --platform linux/$other --target frontend -f $docs/web.Dockerfile examples/react; }
web "docs web.Dockerfile, published image, for $other"
web "again"
web "--no-cache" --no-cache
# Tailwind in the web stage, and in the Go one, with and without libstdc++.
cat >d/app <<'EOF'
RUN udone new -template react /tw && cd /tw && echo '@import "tailwindcss";' >src/tw.css && sed -i '1i import "./tw.css";' src/main.tsx && udone tidy && udone build && find dist -name '*.css' | xargs head -c 60
EOF
{ sed '/^WORKDIR/,$d' $docs/web.Dockerfile; cat d/app; } >d/web
{ sed '/^WORKDIR/,$d' $docs/go.Dockerfile; cat d/app; } >d/go
{ sed '/^WORKDIR/,$d' $docs/go.Dockerfile; echo 'RUN apk add --no-cache libstdc++'; cat d/app; } >d/gostd
for f in web go gostd; do b "tailwind $f" -f d/$f d; done
