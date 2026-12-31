# Shared by the experiment's scripts. Lightpanda's telemetry is off.
export LIGHTPANDA_DISABLE_TELEMETRY=true
W="${W:-/tmp/lp}"; mkdir -p "$W/results" "$W/logs"
LP="$W/lightpanda"

# The digests GitHub's API gives for the assets of release 1.0.11.
declare -A SUM=(
  [lightpanda-x86_64-linux]=8734662871929c56651670a4ce382d5a08e8aa701db5cff333fff8296a1ec120
  [lightpanda-aarch64-linux]=8b0f4797f8a9f90bcfa8e76b7bf05603395df282cd9fd171df0d522a792de43e
  [lightpanda-x86_64-linux-musl]=4ca13ed80b1c0d5b144405874e17561bc3fac99ed2d8d64458ebc2d591f2e42e
  [lightpanda-aarch64-linux-musl]=268c9038ea8cdc0764a1fd55bbaa036bc22fed42722f7a948cfcaa3af4c9130b
)
get() { # asset, file
  curl -fsSL -o "$2" "https://github.com/lightpanda-io/browser/releases/download/1.0.11/$1" &&
  echo "${SUM[$1]}  $2" | sha256sum -c && chmod +x "$2"
}
lp_start() { # log
  "$LP" serve --host 127.0.0.1 --port 9222 --log-level info ${LP_ARGS:-} > "$1" 2>&1 &
  LP_PID=$!
  for _ in $(seq 100); do curl -fs http://127.0.0.1:9222/json/version > /dev/null && return; sleep 0.05; done
  echo "Lightpanda did not start"; cat "$1"; return 1
}
lp_stop() {
  if kill -0 "$LP_PID" 2> /dev/null; then kill "$LP_PID"; wait "$LP_PID" 2> /dev/null; else wait "$LP_PID"; echo "LIGHTPANDA HAD EXITED: $?"; fi
}
# build APP NAME MODE: builds it with the mode's browser into results/NAME/MODE.
build() {
  local app=$1 name=$2 mode=$3 out="$W/results/$2/$3" log="$W/logs/$2.$3" udone="$W/udone" lp=""
  local -a env=(env -u UDONE_BROWSER)
  case "$mode" in
    chrome*) ;;
    lp-unchanged*) udone="$W/udone-main"; lp=1 ;;
    lp-alone*) lp=1; env+=(UDONE_LP=alone) ;;
    lp-css) lp=1; local LP_ARGS="--load-resources stylesheet"; env+=(UDONE_LP=alone,scripts) ;;
    lp-view*) lp=1; local LP_ARGS="--load-resources stylesheet"; env+=(UDONE_LP=alone,scripts,viewport) ;;
  esac
  if [ -n "$lp" ]; then lp_start "$log.browser"; env+=(UDONE_BROWSER=http://127.0.0.1:9222); fi
  local start code; start=$(date +%s%N)
  timeout 400 "${env[@]}" "$udone" build "$app" > "$log" 2>&1; code=$?
  echo "== $name $mode: exit $code, $((($(date +%s%N) - start) / 1000000)) ms"
  grep -E '^warning: prerender|prerendered|^udone:|rror' "$log" | cut -c1-400 | head -12
  if [ -n "$lp" ]; then lp_stop; fi
  mkdir -p "$out"
  for d in "$app"/dist "$app"/*.dist; do if [ -d "$d" ]; then mv "$d" "$out/"; fi; done
}
