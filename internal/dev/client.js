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

let queue = Promise.resolve();
const proto = location.protocol === "https:" ? "wss:" : "ws:";
const socket = new WebSocket(`${proto}//${location.host}/@udone/ws`);
socket.onmessage = (event) => {
  queue = queue.then(() => apply(JSON.parse(event.data))).catch((e) => showError(String(e)));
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
// is not yet: its content, a route loaded later included, comes after, and
// the page shows its top, as at the top of a #fragment's heading it was at.
// So the client saves where the page was as it goes, and after a reload puts
// it back once the content is long enough. It gives up after a while, or once
// the reader scrolls or types.
const scrollKey = "udone:scroll";
addEventListener("pagehide", () => {
  sessionStorage.setItem(scrollKey, JSON.stringify({ url: location.href, x: scrollX, y: scrollY }));
});
{
  const saved = JSON.parse(sessionStorage.getItem(scrollKey) ?? "null");
  sessionStorage.removeItem(scrollKey);
  const [navigation] = performance.getEntriesByType("navigation");
  if (navigation?.type === "reload" && saved?.url === location.href && (saved.x > 0 || saved.y > 0)) {
    history.scrollRestoration = "manual";
    const inputs = ["wheel", "touchstart", "keydown", "pointerdown"];
    const watcher = new MutationObserver(() => place());
    const stop = () => {
      watcher.disconnect();
      clearTimeout(timer);
      for (const type of inputs) removeEventListener(type, stop, true);
    };
    const place = () => {
      const root = document.documentElement;
      if (root.scrollHeight - innerHeight < saved.y || root.scrollWidth - innerWidth < saved.x) return;
      scrollTo(saved.x, saved.y);
      stop();
    };
    const timer = setTimeout(stop, 5000);
    for (const type of inputs) addEventListener(type, stop, { capture: true, passive: true });
    watcher.observe(document, { childList: true, subtree: true, attributes: true, characterData: true });
    place();
  }
}
