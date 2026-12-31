// A plugin whose package uses threads as an emnapi module does: it makes a
// pool of workers as it loads, gives each "load", with the module and the
// shared memory, and waits for "loaded"; when there is work it gives a
// worker "start" and waits for the answer. What the file's name says:
//
//   a.thread           one thread, sent a port and a buffer it transfers
//   many.thread        every worker of the pool at once
//   terminated.thread  a worker that is ended before it is given work
//   spin.thread        a thread the page waits for without yielding, as
//                      emnapi's locks do on a page, which cannot Atomics.wait
//   broken.thread      a worker whose script throws as it starts
//   missing.thread     a worker whose script is not there
const module = new WebAssembly.Module(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0]));
const memory = new WebAssembly.Memory({ initial: 1, maximum: 1, shared: true });
const shared = new Int32Array(memory.buffer);
let loaded = 0; // "loaded" heard, of all workers

function spawn(name = "thread.js") {
  const worker = new Worker(new URL(`./${name}`, import.meta.url), { type: "module" });
  const ready = new Promise((resolve, reject) => {
    worker.addEventListener("message", (e) => {
      if (e.data?.__emnapi__?.type !== "loaded") return;
      loaded++;
      resolve(worker);
    });
    worker.onerror = (e) => reject(new Error(`worker error: ${e.message}`));
  });
  worker.postMessage({ __emnapi__: { type: "load", payload: { wasmModule: module, wasmMemory: memory } } });
  return ready;
}

let nextTid = 43;

/** Starts a thread on worker with arg, and gives what it answers. */
function start(worker, arg) {
  const tid = nextTid++;
  const { port1, port2 } = new MessageChannel();
  const bytes = new Uint8Array([1, 2, 3]).buffer;
  const answer = new Promise((resolve) => (port1.onmessage = (e) => resolve(e.data)));
  worker.postMessage({ __emnapi__: { type: "start", payload: { tid, arg, port: port2, bytes } } }, [port2, bytes]);
  const detached = bytes.byteLength === 0; // as postMessage leaves it, at once
  return answer.then((a) => ({ ...a, detached, shared: Atomics.load(shared, tid) === tid }));
}

export default function threads() {
  let pool;
  return {
    name: "threads",
    async buildStart() {
      pool = await Promise.all([spawn(), spawn(), spawn(), spawn()]);
    },
    transform: {
      filter: { id: /\.thread$/ },
      async handler(code, id) {
        switch (id) {
          case "a.thread":
            return JSON.stringify({ ...(await start(pool[0], code)), loaded });
          case "many.thread":
            return JSON.stringify((await Promise.all(pool.map((w, i) => start(w, `${code}${i}`)))).map((a) => a.arg));
          case "spin.thread": {
            const worker = await spawn();
            const tid = nextTid++;
            worker.postMessage({ __emnapi__: { type: "start", payload: { tid, arg: code } } });
            const begun = performance.now();
            while (Atomics.load(shared, tid) !== tid && performance.now() - begun < 1000); // the page's thread held
            const held = Atomics.load(shared, tid) === tid;
            for (let i = 0; i < 100 && Atomics.load(shared, tid) !== tid; i++) await new Promise((r) => setTimeout(r, 20));
            return JSON.stringify({ held, yielded: Atomics.load(shared, tid) === tid });
          }
          case "terminated.thread": {
            const worker = await spawn();
            worker.terminate();
            worker.postMessage({ __emnapi__: { type: "start", payload: { tid: 0, arg: code } } });
            return "ended";
          }
          case "broken.thread":
            return JSON.stringify(await start(await spawn("broken.js"), code));
          case "missing.thread":
            return JSON.stringify(await start(await spawn("missing.js"), code));
        }
      },
    },
  };
}
