// A worker as emnapi's are: it says "loaded" once it has the module, and
// runs a thread when given "start".
let memory;
let module;
onmessage = ({ data }) => {
  const message = data.__emnapi__;
  if (message?.type === "load") {
    ({ wasmMemory: memory, wasmModule: module } = message.payload);
    postMessage({ __emnapi__: { type: "loaded", payload: {} } });
  } else if (message?.type === "start") {
    const { tid, arg, port, bytes } = message.payload;
    Atomics.store(new Int32Array(memory.buffer), tid, tid); // seen by the page: the memory is shared
    port?.postMessage({ arg: arg.toUpperCase(), bytes: [...new Uint8Array(bytes)], module: module instanceof WebAssembly.Module });
  }
};
