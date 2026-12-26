// Runs udone dev in the page that imports this, and shows the app at its own
// paths of the page's origin, as in an iframe. See README.md.

/**
 * @param {Record<string, Uint8Array>} app the app's files, by path, such as "src/main.tsx"
 * @param {(message: string) => void} onFailed is told why udone dev ended
 * @returns {Promise<{ write(name: string, content: Uint8Array | null): void }>} once the
 *   app can be opened; write changes a file, or removes it with null, and the pages follow
 */
export async function startDev(app, onFailed) {
  const worker = new Worker(new URL("./worker.js", import.meta.url), { type: "module" });
  const pages = new BroadcastChannel("@udone/ws");
  const ready = new Promise((resolve, reject) => {
    worker.onerror = (event) => reject(new Error(event.message || "the worker did not load"));
    worker.onmessage = ({ data }) => {
      if (data.type === "ready") resolve();
      if (data.type === "update") pages.postMessage(data.message);
      if (data.type === "failed") {
        reject(new Error(data.message));
        onFailed(data.message);
      }
    };
  });
  worker.postMessage({ type: "start", app });
  await ready;
  navigator.serviceWorker.addEventListener("message", ({ data, ports: [port] }) => {
    worker.postMessage({ type: "request", path: data.path, port }, [port]);
  });
  navigator.serviceWorker.startMessages(); // else they wait for the page to have loaded
  await navigator.serviceWorker.register("/udone-sw.js");
  await navigator.serviceWorker.ready;
  return { write: (name, content) => worker.postMessage({ type: "write", name, content }) };
}
