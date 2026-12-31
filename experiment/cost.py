"""Interleaved rounds of builds with chrome-headless-shell and Lightpanda, each started beforehand and given by endpoint."""
import hashlib, os, pathlib, re, shutil, signal, statistics, subprocess, sys, tempfile, threading, time, urllib.request

W, LP, SHELL = sys.argv[1:4]
LP_ENV = "alone,scripts,viewport"
CHROME_ARGS = ["--headless", "--no-sandbox", "--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-background-networking",
    "--disable-component-update", "--disable-sync", "--disable-background-timer-throttling", "--disable-backgrounding-occluded-windows",
    "--disable-renderer-backgrounding", "--lang=en-US"]

def tree(pid):
    pids, i = [pid], 0
    while i < len(pids):
        try:
            for t in os.listdir(f"/proc/{pids[i]}/task"):
                pids += map(int, open(f"/proc/{pids[i]}/task/{t}/children").read().split())
        except OSError: pass
        i += 1
    return set(pids)

def pss(pid):
    total = 0
    for p in tree(pid):
        try: total += int(re.search(r"^Pss:\s+(\d+)", open(f"/proc/{p}/smaps_rollup").read(), re.M)[1])
        except (OSError, TypeError): pass
    return total / 1024

class Browser:
    def __init__(self, kind, port=9222):
        self.kind, self.port, self.peak, self.live = kind, port, 0, True
        self.profile = tempfile.mkdtemp()
        args = [LP, "serve", "--host", "127.0.0.1", "--port", str(port), "--log-level", "error", "--load-resources", "stylesheet"] if kind == "lightpanda" else \
            [SHELL, *CHROME_ARGS, f"--user-data-dir={self.profile}", f"--remote-debugging-port={port}", "about:blank"]
        self.log = open(f"{W}/logs/{kind}.log", "ab")
        t = time.perf_counter()
        self.p = subprocess.Popen(args, stdout=self.log, stderr=self.log, start_new_session=True)
        while True:
            try: urllib.request.urlopen(f"http://127.0.0.1:{port}/json/version", timeout=1).read(); break
            except OSError:
                if self.p.poll() is not None or time.perf_counter() - t > 20: raise SystemExit(f"{kind} did not start")
                time.sleep(0.002)
        self.ready = (time.perf_counter() - t) * 1000
    def watch(self):
        def run():
            while self.live: self.peak = max(self.peak, pss(self.p.pid)); time.sleep(0.03)
        self.t = threading.Thread(target=run); self.t.start()
    def stop(self):
        self.live = False
        if hasattr(self, "t"): self.t.join()
        exited = self.p.poll()
        try: os.killpg(self.p.pid, signal.SIGTERM)
        except ProcessLookupError: pass
        try: self.p.wait(10)
        except subprocess.TimeoutExpired: os.killpg(self.p.pid, signal.SIGKILL); self.p.wait()
        shutil.rmtree(self.profile, ignore_errors=True)
        return exited

def build(app, kind, port=9222):
    env = {k: v for k, v in os.environ.items() if k not in ("UDONE_BROWSER", "UDONE_LP")}
    if kind != "own":
        env["UDONE_BROWSER"] = f"http://127.0.0.1:{port}"
    if kind == "lightpanda": env["UDONE_LP"] = LP_ENV
    t = time.perf_counter()
    try: r = subprocess.run([f"{W}/udone", "build", app], env=env, capture_output=True, text=True, timeout=300)
    except subprocess.TimeoutExpired: return None, None, "HUNG", ""
    ms = (time.perf_counter() - t) * 1000
    text = r.stdout + r.stderr
    m = re.search(r"prerendered (\d+) pages in (?:(\d+)m)?([\d.]+)(ms|s)\b", text)
    pre = (int(m[2] or 0) * 60000 + float(m[3]) * (1 if m[4] == "ms" else 1000)) if m else None
    out = pathlib.Path(app).parent / "docs.dist" if app.endswith(".html") else pathlib.Path(app) / "dist"
    h = hashlib.sha256()
    for f in sorted(out.rglob("*.html")): h.update(str(f.relative_to(out)).encode() + f.read_bytes())
    note = "; ".join(l[:200] for l in text.splitlines() if "warning: prerender" in l)
    return ms, pre, h.hexdigest()[:10] + f" {m[1] if m else 0} pages", note

def show(name, xs, unit): 
    xs = [x for x in xs if x is not None]
    print(f"  {name}: median {statistics.median(xs):.0f} {unit} ({min(xs):.0f}-{max(xs):.0f}, n={len(xs)})")

print("-- start to ready")
starts = {"chrome": [], "lightpanda": []}
for i in range(21):
    for kind in (list(starts) if i % 2 else list(starts)[::-1]):
        b = Browser(kind); b.stop()
        if i: starts[kind].append(b.ready)
for k, v in starts.items(): show(k, v, "ms")

for app, rounds in (("examples/react", 10), ("web/docs.index.html", 10), (f"{W}/many", 3)):
    print(f"-- {app}, {rounds} rounds", flush=True)
    got = {k: {"build": [], "prerender": [], "peak": [], "html": []} for k in ("chrome", "lightpanda", "own")}
    for i in range(rounds):
        for kind in (list(got) if i % 2 else list(got)[::-1]):
            b = None
            if kind != "own": b = Browser(kind); b.watch()
            ms, pre, html, note = build(app, kind)
            if b:
                exited = b.stop(); got[kind]["peak"].append(b.peak)
                if exited is not None: print(f"  {kind} HAD EXITED: {exited}")
            if note: print(f"  {kind}: {note}")
            for k, v in (("build", ms), ("prerender", pre), ("html", html)): got[kind][k].append(v)
    for kind, g in got.items():
        show(f"{kind}, build", g["build"], "ms"); show(f"{kind}, prerendering", g["prerender"], "ms")
        if g["peak"]: show(f"{kind}, peak memory of the browser (PSS)", g["peak"], "MB")
        print(f"  {kind}, HTML: { {h: g['html'].count(h) for h in set(g['html'])} }", flush=True)

print("-- one Lightpanda for 25 builds of the docs, then 5 of the 200 pages")
b = Browser("lightpanda")
for app, n in (("web/docs.index.html", 25), (f"{W}/many", 5)):
    seen = {}
    for i in range(n):
        ms, pre, html, note = build(app, "lightpanda")
        seen[html] = seen.get(html, 0) + 1
        if note: print("  ", note)
        if i in (0, n // 2, n - 1): print(f"  {app} build {i + 1}: {ms and round(ms)} ms, Lightpanda has {pss(b.p.pid):.0f} MB")
    print(f"  {app}: {seen}", flush=True)
print("  had exited:", b.stop())
log = open(f"{W}/logs/lightpanda.log", errors="replace").read()
print("-- Lightpanda's own log at level error:", len(log.splitlines()), "lines"); print(log[:1500])
