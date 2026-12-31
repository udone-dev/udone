#!/usr/bin/env bash
# Builds each app with Chrome twice and with Lightpanda, and compares the HTML.
set -uo pipefail
. experiment/lib.sh
get "lightpanda-$(uname -m)-linux" "$LP" || exit 1
"$LP" version
APPS=(examples/react examples/preact examples/solid examples/go-server/web experiment/probe
  cmd/udone/testdata/popular/tanstack-router cmd/udone/testdata/popular/shadcn cmd/udone/testdata/popular/react-router cmd/udone/testdata/popular/solid web)
{ echo "const words = ["; seq -f '"a word of the big chunk, number %.0f",' 12000; echo "]; export default function Big() { return <p>The big part has {words.length} words</p>; }"; } > experiment/probe/src/Big.tsx
for app in "${APPS[@]}"; do
  name=$(echo "$app" | sed 's/cmd.udone.testdata.//; s/examples.//; s/experiment.//; s/[/]/-/g')
  case "$app" in cmd/* | experiment/*) "$W/udone" tidy "$app" > "$W/logs/$name.tidy" 2>&1 || cat "$W/logs/$name.tidy" ;; esac
  for mode in chrome-1 chrome-2 lp-alone lp-css lp-view; do build "$app" "$name" "$mode"; done
  for mode in chrome-2 lp-alone lp-css lp-view; do
    python3 -I experiment/compare.py "$W/results/$name/chrome-1" "$W/results/$name/$mode" > "$W/logs/$name.diff.$mode"
    head -40 "$W/logs/$name.diff.$mode" | cut -c1-300
  done
done
