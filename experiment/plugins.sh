#!/usr/bin/env bash
# The plugin host of draft #701 (0447522), unchanged, with Chrome and with Lightpanda.
set -uo pipefail
. experiment/lib.sh
get "lightpanda-$(uname -m)-linux" "$LP" || exit 1
git worktree add -q "$W/host" 0447522 || exit 1
mkdir "$W/host/cmd/features" && cp experiment/features.go.txt "$W/host/cmd/features/main.go"
(cd "$W/host" && CGO_ENABLED=0 go build -o "$W/udone-host" ./cmd/udone && CGO_ENABLED=0 go build -o "$W/features" ./cmd/features) || exit 1
P="$W/host/internal/pluginhost/testdata/plugins"
for app in solid react; do
  for mode in chrome lightpanda; do
    unset UDONE_BROWSER
    if [ $mode = lightpanda ]; then lp_start "$W/logs/plugins.$app"; export UDONE_BROWSER=http://127.0.0.1:9222; fi
    echo "== examples/$app with the $app plugin in $mode"
    UDONE_PLUGIN_HOST="$P/$app" timeout 120 "$W/udone-host" build "$W/host/examples/$app" 2>&1 | cut -c1-600; echo "exit ${PIPESTATUS[0]}"
    if [ $mode = lightpanda ]; then lp_stop; fi
    mkdir -p "$W/results/plugin-$app" && mv "$W/host/examples/$app/dist" "$W/results/plugin-$app/$mode"
  done
  python3 -I experiment/compare.py "$W/results/plugin-$app/chrome" "$W/results/plugin-$app/lightpanda" | head -20
done
unset UDONE_BROWSER
echo "== features in chrome"; timeout 100 "$W/features"
LP_ARGS="--load-resources worker" lp_start "$W/logs/features"
echo "== features in lightpanda, workers on"; timeout 100 "$W/features" http://127.0.0.1:9222; lp_stop
