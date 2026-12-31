// A plugin whose package starts a thread, as an emnapi module does that runs
// async work: it gives its worker "start" and waits for the work to end.
export default function threads() {
  let worker;
  return {
    name: "threads",
    buildStart() {
      worker = new Worker(new URL("./thread.js", import.meta.url), { type: "module" });
    },
    transform: {
      filter: { id: /\.thread$/ },
      handler() {
        return new Promise((resolve) => {
          worker.onmessage = resolve; // never, with no thread
          setTimeout(() => worker.postMessage({ __emnapi__: { type: "start", payload: { tid: 43 } } }));
        });
      },
    },
  };
}
