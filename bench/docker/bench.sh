#!/usr/bin/env bash
# Compares the image of examples/go-server built by udone, with prerendering
# and by the small image without, and by Node.js and Vite (node.Dockerfile),
# which do not prerender. The Vite app has the same source, with the packages
# of bench/worktree/vite-react.
#
# Each run starts from a new builder with nothing in it: the web stage alone,
# then, from another new one, the whole image, the whole again after a change
# to one source file, and again after another version of React. A download is
# what the builder's network interface received. Base images come from a
# registry on this machine, so the times have next to none of the network's for
# them: add it from the download. npm's packages come from npm.
#
#	bench.sh <directory of udone-linux-*> <runs> <report.json>
set -euo pipefail

dist=$(cd "$1" && pwd) runs=$2 report=$3
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
name=udone-bench
cleanup() {
  docker buildx rm "$name" || true
  docker rm -f "$name-registry" "$name-server" || true
  docker network rm "$name" || true
  rm -rf "$work"
} >/dev/null 2>&1
trap cleanup EXIT

# The base images, in a registry that stands in for Docker Hub and ghcr.io.
docker network create "$name"
docker run -d --name "$name-registry" --network "$name" -p 127.0.0.1:5000:5000 registry:3
curl --silent --fail --retry 30 --retry-all-errors --retry-delay 1 http://127.0.0.1:5000/v2/
for image in node:26-alpine golang:1.26-alpine; do
  docker buildx imagetools create -t "localhost:5000/library/$image" "docker.io/library/$image"
done
for image in 0.8:Dockerfile 0.8-chromium:chromium.Dockerfile; do
  tag=localhost:5000/udone-dev/udone:${image%%:*}
  docker build -f "docker/${image#*:}" -t "$tag" "$dist"
  docker push "$tag"
done
cat >"$work/buildkitd.toml" <<EOF
[registry."docker.io"]
  mirrors = ["$name-registry:5000"]
[registry."ghcr.io"]
  mirrors = ["$name-registry:5000"]
[registry."$name-registry:5000"]
  http = true
EOF

# The apps: each as it is, with a change to a source file, and with that and
# another version of React.
tools=(udone udone-small node)
for tool in "${tools[@]}"; do
  app=$work/$tool
  mkdir "$app"
  cp -r examples/go-server "$app/first"
  case $tool in
    udone-small) sed -i 's/-chromium//' "$app/first/Dockerfile" ;;
    node)
      cp bench/docker/node.Dockerfile "$app/first/Dockerfile"
      rm "$app"/first/web/js.*
      cp bench/worktree/vite-react/{package.json,package-lock.json,vite.config.js} "$app/first/web/"
      # Vite's names for what udone calls 200.html and /src/.
      sed -i 's/200\.html/index.html/; s|"/src/"|"/assets/"|; \|"/udone/npm/"|d' "$app/first/main.go"
      ;;
  esac
  cp -r "$app/first" "$app/source"
  sed -i 's|<h1>Books</h1>|<h1>My books</h1>|' "$app/source/web/src/App.tsx"
  cp -r "$app/source" "$app/dependency"
  sed -i -E 's/("react(-dom)?": ")\^?19\.3\.1/\119.3.0/' "$app/dependency/web/package.json"
done
for tool in udone udone-small; do
  "$dist/udone-linux-$(go env GOARCH)" tidy "$work/$tool/dependency/web"
done
docker run --rm -v "$work/node/dependency/web:/app" -w /app node:26-alpine npm install --package-lock-only
for tool in "${tools[@]}"; do
  grep -q 'My books' "$work/$tool/dependency/web/src/App.tsx"
  grep -qE '"react-dom(/client)?": "(react-dom@)?19\.3\.0' "$work/$tool"/dependency/web/{js.importmap,package-lock}.json 2>/dev/null
done

received() { docker exec "buildx_buildkit_${name}0" cat /sys/class/net/eth0/statistics/rx_bytes; }
fresh() {
  docker buildx rm "$name" >/dev/null 2>&1 || true
  docker buildx create --name "$name" --driver docker-container --driver-opt "network=$name" \
    --buildkitd-config "$work/buildkitd.toml" --bootstrap >/dev/null 2>&1
}
# measure builds the app $2 of the tool $1 and writes down what the step $3
# took: seconds, and bytes received.
measure() {
  local before start end
  before=$(received) start=$(date +%s%N)
  docker buildx build --builder "$name" --progress plain "${@:4}" "$work/$1/$2" >"$work/log" 2>&1 || { cat "$work/log"; exit 1; }
  end=$(date +%s%N)
  echo "$1 $3 $(((end - start) / 1000000)) $(($(received) - before))" | tee -a "$work/samples"
}

for ((run = 0; run < runs; run++)); do
  for ((i = 0; i < ${#tools[@]}; i++)); do
    tool=${tools[(run + i) % ${#tools[@]}]} # each goes first in turn
    fresh
    measure "$tool" first webStage --target web
    fresh
    measure "$tool" first cold
    measure "$tool" source sourceChange
    measure "$tool" dependency dependencyChange
  done
done

# The images: that they serve the page and the API, and their size.
for tool in "${tools[@]}"; do
  docker buildx build --builder "$name" --load --quiet -t "$name-$tool" "$work/$tool/first"
  docker run -d --name "$name-server" -p 127.0.0.1:8080:8080 "$name-$tool"
  curl --silent --show-error --fail --retry 30 --retry-all-errors --retry-delay 1 http://127.0.0.1:8080/api/books/2 | grep Frankenstein
  curl --silent --show-error --fail http://127.0.0.1:8080/books/2 | grep '<div id="root"></div>'
  prerendered=false
  if curl --silent --show-error --fail http://127.0.0.1:8080/ | grep -q '<h1>Books</h1>'; then prerendered=true; fi
  size=$(docker export "$name-server" | tar -xO server | wc -c)
  docker rm -f "$name-server"
  echo "$tool $prerendered $size $(grep -c . "$work/$tool/first/Dockerfile")" >>"$work/images"
done

jq -n --rawfile samples "$work/samples" --rawfile images "$work/images" --argjson runs "$runs" \
  --arg commit "$(git rev-parse --short HEAD)" '
  def rows($text): $text | split("\n") | map(select(. != "") | split(" "));
  def median: sort | (.[(length - 1) / 2 | floor] + .[length / 2 | floor]) / 2;
  {commit: $commit, runs: $runs, tools: [rows($images)[] as [$tool, $prerendered, $size, $lines] | {
    tool: $tool,
    prerendered: ($prerendered == "true"),
    dockerfileLines: ($lines | tonumber),
    imageBytes: ($size | tonumber),
    steps: [rows($samples) | map(select(.[0] == $tool)) | group_by(.[1])[] | {
      step: .[0][1],
      ms: (map(.[2] | tonumber) | median),
      receivedBytes: (map(.[3] | tonumber) | median),
    }],
  }]}' | tee "$report"
