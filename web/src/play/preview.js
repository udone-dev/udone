// The preview of the playground: a sandboxed srcdoc iframe that shows a build.
// It stays alive across edits, as `udone dev`'s page does, and takes the
// updates of the next build in place (see Hot in internal/play), so React and
// the other packages are not fetched and run again. It loads the build's HTML
// anew where it cannot: before its page is ready, after it threw, when the
// build is not the next of the one it shows, or when its page asks to.
//
// Plain JavaScript, so that the playground benchmark (bench/playground) runs
// it as it is, as it does compiler.worker.js.

/**
 * @typedef {{ type: "update" | "css", id: string, url?: string, css?: string }} Update
 * @typedef {{ base: number, updates: Update[] }} Hot
 * @typedef {{ html?: string, build?: number, hot?: Hot }} Build
 * @typedef {{ source: string, type: string, build?: number, [key: string]: unknown }} PreviewMessage
 */

/**
 * @param {(message: PreviewMessage) => void} [onMessage] receives what the
 *   preview's page posts: console, error, ready, updated and reload.
 */
export function createPreview(onMessage) {
  /** @type {HTMLIFrameElement | null} */
  let frame = null;
  let html = "";
  let shown = 0; // the build the page shows, or will once it loads
  let ready = false; // the page has run its modules and threw nothing since
  let latest = 0;

  const load = () => {
    ready = false;
    shown = latest;
    if (frame) frame.srcdoc = html;
  };

  /** @param {MessageEvent} event */
  const listen = (event) => {
    if (!frame || event.source !== frame.contentWindow) return;
    const data = event.data;
    if (!data || data.source !== "udone-play") return;
    if (data.type === "ready" && data.build === shown) ready = true;
    else if (data.type === "error") ready = false;
    else if (data.type === "reload") load();
    onMessage?.(data);
  };
  window.addEventListener("message", listen);

  return {
    /**
     * Shows the iframe the preview draws in, which loads the last build.
     * @param {HTMLIFrameElement} el
     */
    attach(el) {
      frame = el;
      load();
    },
    /**
     * Shows build, in place if the page can take it.
     * @param {Build} build
     * @returns {"updated" | "loaded"}
     */
    show(build) {
      html = build.html ?? "";
      latest = build.build ?? 0;
      if (frame && ready && build.hot && build.hot.base === shown) {
        shown = latest;
        if (build.hot.updates.length > 0) {
          frame.contentWindow?.postMessage({ source: "udone-play-host", updates: build.hot.updates }, "*");
        }
        return "updated";
      }
      load();
      return "loaded";
    },
    /** Loads the last build anew. */
    reload: load,
    /** Shows nothing, until the next build. */
    clear() {
      html = "";
      latest = 0;
      load();
    },
    dispose() {
      window.removeEventListener("message", listen);
    },
  };
}
