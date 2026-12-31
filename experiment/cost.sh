#!/usr/bin/env bash
# What each browser costs to build with, interleaved, then whether Lightpanda is steady.
set -uo pipefail
. experiment/lib.sh
get "lightpanda-$(uname -m)-linux" "$LP" || exit 1
nproc; free -m | sed -n 2p
# The docs ask GitHub for the latest release: the same answer each time, from the page itself.
sed -i 's|^const api = .*|const api = `data:application/json,{"tag_name":"v0.9.0"}`;|' web/src/docs/release.ts
# A site of 200 pages.
mkdir -p $W/many/src && cp examples/react/{package.json,js.lock,js.importmap.json,index.html} $W/many/ && cp examples/react/src/style.css $W/many/src/
cat > $W/many/src/main.tsx <<'T'
import { createRoot } from "react-dom/client";
import "./style.css";
const n = Number(location.pathname.split("/")[2] ?? 0);
createRoot(document.getElementById("root")!).render(
  <><h1>Page {n}</h1><ul>{Array.from({ length: 200 }, (_, i) => <li key={i}><a href={`/p/${i + 1}`}>Page {i + 1} of {n}</a></li>)}</ul></>,
);
T
"$W/udone" build examples/react; "$W/udone" build web/docs.index.html; "$W/udone" tidy "$W/many"
SHELL_EXE=$(find ~/.cache -name chrome-headless-shell -type f | head -1)
echo "-- size"
zip=$(curl -sI "https://storage.googleapis.com/chrome-for-testing-public/159.0.8154.59/linux64/chrome-headless-shell-linux64.zip" | tr -d '\r' | awk 'tolower($1)=="content-length:"{print $2}')
echo "chrome-headless-shell: download $zip, on disk $(du -sb "$(dirname "$SHELL_EXE")" | cut -f1)"
echo "lightpanda: raw $(stat -c %s "$LP"), gzip -9 $(gzip -9c "$LP" | wc -c), zstd -19 $(zstd -19 -qc "$LP" | wc -c)"
python3 -I experiment/cost.py "$W" "$LP" "$SHELL_EXE"
