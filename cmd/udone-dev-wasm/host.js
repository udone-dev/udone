// Runs udone dev in the page that imports this, and shows the app at its own
// paths of the page's origin, as in an iframe. See README.md.

/**
 * @param {Record<string, Uint8Array>} app the app's files, by path, such as "src/main.tsx"
 * @param {(message: string) => void} onEnded is told why, if udone dev ends once it has started
 * @returns {Promise<{ write(name: string, content: Uint8Array | null): void, stop(): void }>}
 *   once the app can be opened. write changes a file, or removes it with null, and the
 *   pages follow; stop makes way for another app
 */
export async function startDev(app, onEnded) {
  const worker = new Worker(new URL("./worker.js", import.meta.url), { type: "module" });
  const pages = new BroadcastChannel("@udone/ws");
  const listening = new AbortController();
  const stop = () => {
    listening.abort();
    pages.close();
    worker.terminate();
  };
  // Now, not once udone dev has started: a page of the app may be open already.
  navigator.serviceWorker.addEventListener("message", ({ data, ports: [port] }) => {
    worker.postMessage({ type: "request", ...data, port }, [port]);
  }, { signal: listening.signal });
  navigator.serviceWorker.startMessages(); // else they wait for this page to have loaded
  let running = false;
  try {
    await new Promise((resolve, reject) => {
      worker.onerror = (event) => reject(new Error(event.message || "the worker did not load"));
      worker.onmessage = ({ data: { type, message } }) => {
        if (type === "update") pages.postMessage(message);
        else if (type === "ready") resolve();
        else if (running) onEnded(message);
        else reject(new Error(message));
      };
      worker.postMessage({ type: "start", app });
    });
    await navigator.serviceWorker.register("/udone-sw.js");
    await navigator.serviceWorker.ready;
  } catch (error) {
    stop();
    throw error;
  }
  running = true;
  return { write: (name, content) => worker.postMessage({ type: "write", name, content }), stop };
}
