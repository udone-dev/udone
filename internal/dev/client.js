// HMR client of the dev server. It follows internal/hot's hot.js, in the
// same module, whose createHotContext and update it uses.

function showError(message) {
  let box = document.getElementById("udone-error");
  if (!message) return box?.remove();
  if (!box) {
    box = document.createElement("pre");
    box.id = "udone-error";
    box.style.cssText =
      "position:fixed;inset:auto 0 0 0;margin:0;padding:12px;background:#300;color:#fdd;white-space:pre-wrap";
    document.body.append(box);
  }
  box.textContent = message;
}

let seq = 0;

async function apply({ type, id, message }) {
  if (type === "error") return showError(message);
  showError();
  if (type === "css") {
    let linked = false;
    for (const link of document.querySelectorAll('link[rel="stylesheet"]:not([data-udone-old])')) {
      if (!link.getAttribute("href")) continue;
      if (new URL(link.href).pathname !== id) continue;
      linked = true;
      // The old sheet stays until the new one has loaded, so that the page
      // does not flash unstyled while it is compiled.
      const next = link.cloneNode();
      next.href = `${id}?t=${Date.now()}-${++seq}`;
      // It replaces every sheet before it: one still loading when this one
      // was added would otherwise stay.
      next.onload = () => {
        for (const old of document.querySelectorAll("link[data-udone-old]")) {
          const earlier = old.compareDocumentPosition(next) & Node.DOCUMENT_POSITION_FOLLOWING;
          if (earlier && new URL(old.href).pathname === id) old.remove();
        }
      };
      next.onerror = () => {
        next.remove();
        delete link.dataset.udoneOld;
      };
      link.dataset.udoneOld = "";
      link.after(next);
    }
    // A sheet that another sheet @imports has no link of its own to swap.
    if (!linked && [...document.styleSheets].some((sheet) => imports(sheet, id))) location.reload();
    return;
  }
  if (type !== "update" || !(await update(id, `${id}?t=${Date.now()}-${++seq}`))) return location.reload();
  console.log(`[udone] updated ${id}`);
}

// imports tells whether sheet @imports, at any depth, the sheet at path.
function imports(sheet, path) {
  let rules;
  try {
    rules = sheet.cssRules;
  } catch {
    return false; // another origin's
  }
  for (const rule of rules) {
    if (!(rule instanceof CSSImportRule) || !rule.styleSheet) continue;
    if (rule.styleSheet.href && new URL(rule.styleSheet.href).pathname === path) return true;
    if (imports(rule.styleSheet, path)) return true;
  }
  return false;
}

// The page's errors also go to the terminal dev runs in, each once: what
// nothing caught, and what console.error is given, as a framework's
// diagnostics are.
const told = new Set();
const untold = []; // until the socket opens
function tell(what, values) {
  const text = asText(values);
  if (text.startsWith("ResizeObserver loop")) return; // no fault of the page's
  const message = `${what}: ${text}`.slice(0, 4000);
  if (told.has(message)) return;
  told.add(message);
  untold.push(JSON.stringify({ id: location.pathname, message }));
  sendUntold();
}
function sendUntold() {
  while (socket.readyState === WebSocket.OPEN && untold.length > 0) socket.send(untold.shift());
}

// asText is what the console shows of values, the first of which may be a
// format, as "%s is not a function".
function asText([first, ...rest]) {
  const one = (v) => {
    if (v instanceof Error) {
      const stack = v.stack ?? "";
      return stack.includes(v.message) ? stack : `${v}\n${stack}`; // Firefox and Safari leave the message out
    }
    if (typeof v !== "object" || v === null) return String(v);
    try {
      return JSON.stringify(v) ?? String(v);
    } catch {
      return Object.prototype.toString.call(v); // a cycle, or a DOM node's
    }
  };
  if (typeof first === "string") {
    first = first.replace(/%[sdifoOc%]/g, (at) => {
      if (at === "%%") return "%";
      if (rest.length === 0) return at;
      const v = rest.shift();
      return at === "%c" ? "" : one(v);
    });
  }
  // A module's URL as its path in the app.
  return [first, ...rest].map(one).join(" ").replaceAll(location.origin + "/", "").replace(/\?t=[\d-]+/g, "");
}

let queue = Promise.resolve();
const proto = location.protocol === "https:" ? "wss:" : "ws:";
const socket = new WebSocket(`${proto}//${location.host}/@udone/ws`);
socket.onmessage = (event) => {
  queue = queue.then(() => apply(JSON.parse(event.data))).catch((e) => {
    showError(String(e));
    tell("threw", [e]); // as a module that throws when it is updated
  });
};
socket.onopen = sendUntold;
addEventListener("error", (e) => tell("threw", [e.error ?? e.message]));
addEventListener("unhandledrejection", (e) => tell("left a promise rejected", [e.reason]));
const consoleError = console.error;
console.error = (...values) => {
  consoleError.apply(console, values);
  tell("logged an error", values);
};
// A server that stops and comes back has not seen the modules this page
// runs, so the page reloads once it is back.
socket.onclose = async () => {
  for (;;) {
    await new Promise((resolve) => setTimeout(resolve, 1000));
    try {
      await fetch("/@udone/client", { cache: "no-store" });
      break;
    } catch {
      // not back yet
    }
  }
  location.reload();
};

// After a reload, the browser puts the page back where it was only if the
// page is that long once it has loaded. An app that renders in the browser
// is not: its content, a route loaded later included, comes after, and the
// page shows its top, even when the reader was at a #heading. So the client
// saves where the page was as it goes, and after a reload puts it back once
// the page can scroll that far, checking each frame: content that renders,
// and a sheet, a font or an image that loads, all change that. With a
// #fragment whose element is shown, where the page was is how far that
// element was from the top of the window, so that an edit above it, which
// moves it, keeps the reader by it; if it is gone or hidden, as when the edit
// renamed it, the page goes back to where it was. It keeps the page there
// while what renders moves it, until that has not changed for a moment, and
// after a while scrolls as far as the page goes, as when the edit made it
// shorter. Once the reader scrolls or types, it stops.
const scrollKey = "udone:scroll";
// fragment is the shown element the URL's #fragment names, or null.
const fragment = () => {
  let at;
  try {
    at = document.getElementById(decodeURIComponent(location.hash.slice(1)));
  } catch {
    return null; // not a fragment decodeURIComponent reads
  }
  return at && at.getClientRects().length > 0 ? at : null;
};
addEventListener("pagehide", () => {
  const at = fragment();
  try {
    sessionStorage.setItem(
      scrollKey,
      JSON.stringify({ url: location.href, x: scrollX, y: scrollY, fragmentTop: at ? at.getBoundingClientRect().top : null }),
    );
  } catch {
    // no storage here, as in a sandboxed frame: nothing is put back
  }
});
{
  let saved = null;
  try {
    saved = JSON.parse(sessionStorage.getItem(scrollKey) ?? "null");
    sessionStorage.removeItem(scrollKey);
  } catch {
    // no storage here, or what it holds is not the client's
  }
  const [navigation] = performance.getEntriesByType("navigation");
  if (navigation?.type === "reload" && saved?.url === location.href && (saved.x > 0 || saved.y > 0)) {
    const root = document.documentElement;
    const inputs = ["wheel", "touchstart", "keydown", "pointerdown"];
    const until = performance.now() + 5000;
    let frame;
    let placed = null; // the y the page was last put at, and when
    let placedAt = 0;
    const stop = () => {
      cancelAnimationFrame(frame);
      for (const type of inputs) removeEventListener(type, stop, true);
    };
    const y = () => {
      const at = saved.fragmentTop == null ? null : fragment();
      return at ? scrollY + at.getBoundingClientRect().top - saved.fragmentTop : saved.y;
    };
    // A pixel short counts as far enough: a position may be fractional when
    // zoomed, while the page's size is in whole pixels.
    const check = () => {
      const now = performance.now();
      const to = y();
      const far = root.scrollHeight - root.clientHeight >= to - 1 && root.scrollWidth - root.clientWidth >= saved.x - 1;
      if (far || now >= until) {
        if (placed === null || Math.abs(to - placed) > 1) {
          scrollTo({ left: saved.x, top: to, behavior: "instant" });
          placed = to;
          placedAt = now;
        }
        if (now >= until || now - placedAt >= 500) return stop();
      }
      frame = requestAnimationFrame(check);
    };
    for (const type of inputs) addEventListener(type, stop, { capture: true, passive: true });
    check();
  }
}
