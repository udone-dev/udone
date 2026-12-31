#!/usr/bin/env bash
# browser.sh <rounds> <samples>
# Builds the web stage of examples/go-server with a browser had in three ways,
# in turn in each round. Each uncached build has a new BuildKit builder, and
# gets everything from the real registries, mirrors and npm, in the time
# measured. The rebuild after a changed source file follows in the same one.
# A download is what the builder's network interface received.
set -euo pipefail
rounds=$1 samples=$2
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
name=browser-bench
: >"$samples"
trap 'docker buildx rm "$name" >/dev/null 2>&1 || true' EXIT

ways=(A B C)
for way in "${ways[@]}"; do
  cp -r examples/go-server/web "$work/$way-first"
  cp -r "$work/$way-first" "$work/$way-source"
  sed -i 's|<h1>Books</h1>|<h1>My books</h1>|' "$work/$way-source/src/App.tsx"
  grep -q 'My books' "$work/$way-source/src/App.tsx"
done
cat >"$work/A.head" <<'EOF'
FROM ghcr.io/udone-dev/udone:0.9-chromium AS web
EOF
cat >"$work/B.head" <<'EOF'
FROM ghcr.io/udone-dev/udone:0.9 AS web
RUN apk add --no-cache chromium
ENV UDONE_BROWSER=/usr/bin/chromium
EOF
cat >"$work/C.head" <<'EOF'
FROM debian:trixie-slim AS web
RUN apt-get update \
	&& apt-get install -y --no-install-recommends ca-certificates chromium-headless-shell \
	&& rm -rf /var/lib/apt/lists/*
COPY --from=ghcr.io/udone-dev/udone:0.9 /usr/local/bin/udone /usr/local/bin/udone
ENV UDONE_BROWSER=/usr/bin/chromium-headless-shell
EOF
for way in "${ways[@]}"; do
  cat "$work/$way.head" - >"$work/$way.Dockerfile" <<'EOF'
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM web AS version
RUN "$UDONE_BROWSER" --version > /version

FROM scratch AS result
COPY --from=web /app/dist/index.html /
COPY --from=version /version /
EOF
done

received() { docker exec "buildx_buildkit_${name}0" cat /sys/class/net/eth0/statistics/rx_bytes; }
fresh() {
  docker buildx rm "$name" >/dev/null 2>&1 || true
  docker buildx create --name "$name" --driver docker-container --bootstrap >/dev/null 2>&1
}
build() { docker buildx build --builder "$name" --progress plain -f "$work/$1.Dockerfile" "${@:3}" "$work/$1-$2" >"$work/log" 2>&1 || { cat "$work/log"; exit 1; }; }
measure() {
  local before start end
  before=$(received) start=$(date +%s%N)
  build "$1" "$2" --target web
  end=$(date +%s%N)
  echo "$1 $2 $(((end - start) / 1000000)) $(($(received) - before))" | tee -a "$samples"
}
check() { # way, app, heading
  rm -rf "$work/out"
  build "$1" "$2" --target result -o "$work/out"
  grep -qF "<h1>$3</h1>" "$work/out/index.html" || { echo "$1 $2 is not prerendered"; exit 1; }
}

fresh # BuildKit's own image is there before the first round
for ((round = 0; round < rounds; round++)); do
  for ((i = 0; i < ${#ways[@]}; i++)); do
    way=${ways[(round + i) % ${#ways[@]}]} # each goes first in turn
    fresh
    measure "$way" first
    measure "$way" source
    check "$way" source 'My books'
    [ "$round" -gt 0 ] || { check "$way" first Books; echo "$way version $(cat "$work/out/version")" | tee -a "$samples"; }
  done
done
