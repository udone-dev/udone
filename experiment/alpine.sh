#!/bin/bash
# In alpine:3, with the musl build and no Chrome; bash, curl and python3 are this script's own needs.
set -uo pipefail
cd /src
. experiment/lib.sh
LP="$W/lightpanda-musl"
echo "Alpine $(cat /etc/alpine-release), Chrome: $(command -v chromium chrome google-chrome || echo none)"
ldd "$LP" 2>&1 | head -5
for app in examples/react web; do
  name=${app#examples/}
  build "$app" "$name" lp-both-alpine
  for with in chrome-1 lp-both; do
    python3 -I experiment/compare.py "$W/results/$name/$with" "$W/results/$name/lp-both-alpine" | head -20 | cut -c1-300
  done
done
echo "-- with no browser given:"; "$W/udone" build examples/react 2>&1 | grep prerender
