// The service worker that answers for the app what udone dev, in the page of
// host.js, would. It is at the root of the origin, whose every path it takes
// but those of the host.
const host = "/@udone-host/";

// In place of the dev server's socket, which a page cannot open to a worker.
const socket = `class WebSocket {
  static OPEN = 1;
  readyState = 0;
  constructor() {
    new BroadcastChannel("@udone/ws").onmessage = ({ data }) => this.onmessage({ data });
  }
}`.replaceAll("\n", " "); // on one line, which the client's source map counts

addEventListener("install", () => skipWaiting());
addEventListener("activate", (event) => event.waitUntil(clients.claim()));
addEventListener("fetch", (event) => {
  const { origin, pathname, search } = new URL(event.request.url);
  if (origin !== location.origin || pathname.startsWith(host) || event.request.method !== "GET") return;
  event.respondWith(answer(pathname, search, event.request.headers.get("Range") ?? ""));
});

async function answer(pathname, search, range) {
  const windows = await clients.matchAll({ type: "window", includeUncontrolled: true });
  const page = windows.find((client) => new URL(client.url).pathname.startsWith(host));
  if (!page) return new Response("The page that runs udone dev is closed.", { status: 503 });
  const { port1, port2 } = new MessageChannel();
  const answered = new Promise((resolve) => (port1.onmessage = ({ data }) => resolve(data)));
  page.postMessage({ path: pathname + search, range }, [port2]);
  const { status, headers, body } = await answered;
  const client = pathname === "/@udone/client";
  return new Response(client ? new Blob([socket, body]) : body, { status, headers: headers.filter(([name]) => name !== "Content-Length") });
}
