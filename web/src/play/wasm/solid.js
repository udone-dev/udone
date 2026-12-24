// The compiler that Solid publishes is built for Node-API: it is given and
// gives JavaScript values, by handles, through functions of its host. This is
// that host in a browser, with the few functions it calls, as
// internal/wasm/napi.go is in Go.

const NULL = 0;
const UNDEFINED = 1;
const TO_NUL = -1; // the length of a text that ends with a zero byte

const OK = 0;
const STRING_EXPECTED = 3;
const BOOLEAN_EXPECTED = 7;

const encoder = new TextEncoder();
const decoder = new TextDecoder();

/** What the compiler threw: a fault of the source, not of the compiler. */
export class SourceError extends Error {}

/** A function of the module, as a value it has a handle of. */
class Callback {
  constructor(index, data) {
    this.index = index;
    this.data = data;
  }
}

function typeOf(value) {
  if (value === undefined) return 0;
  if (value === null) return 1;
  if (value instanceof Callback) return 7;
  return { boolean: 2, number: 3, string: 4 }[typeof value] ?? 6;
}

/**
 * Starts the compiler, and gives the function that compiles one file for
 * development, with Solid's hot reload, as the dev server does.
 */
export async function startSolid(module) {
  // As large as the module asks for: a smaller one is refused when it starts.
  const memory = new WebAssembly.Memory({ initial: 988, maximum: 65536 });
  // Made anew each time: the memory's buffer is another once it has grown.
  const view = () => new DataView(memory.buffer);
  const bytes = () => new Uint8Array(memory.buffer);

  let handles = [];
  let given = []; // the arguments of the call in progress
  let thrown;
  const references = [];

  const add = (value) => handles.push(value) - 1;
  const put = (to, value) => {
    if (to) view().setUint32(to, value, true);
    return OK;
  };
  const putBool = (to, value) => {
    view().setUint8(to, value ? 1 : 0);
    return OK;
  };
  const give = (to, value) => put(to, add(value));
  const text = (at, length) => {
    const all = bytes();
    return decoder.decode(all.subarray(at, length === TO_NUL ? all.indexOf(0, at) : at + length));
  };
  const reset = () => {
    handles = [];
    handles[NULL] = null;
    handles[UNDEFINED] = undefined;
    thrown = undefined;
  };

  const functions = {
    napi_create_function: (_env, _name, _length, callback, data, to) => give(to, new Callback(callback, data)),
    napi_get_global: (_env, to) => give(to, {}),
    napi_create_object: (_env, to) => give(to, {}),
    napi_create_string_utf8: (_env, at, length, to) => give(to, text(at, length)),
    napi_coerce_to_string: (_env, value, to) => give(to, String(handles[value])),
    napi_create_error: (_env, _code, message, to) => give(to, new SourceError(handles[message])),
    napi_throw: (_env, error) => {
      thrown = handles[error];
      return OK;
    },
    napi_is_exception_pending: (_env, to) => putBool(to, thrown !== undefined),
    napi_typeof: (_env, value, to) => put(to, typeOf(handles[value])),
    napi_set_named_property: (_env, object, name, value) => {
      handles[object][text(name, TO_NUL)] = handles[value];
      return OK;
    },
    napi_get_named_property: (_env, object, name, to) => give(to, handles[object][text(name, TO_NUL)]),
    // Each property is eight words, of which the module sets a name, as text
    // or a value, and the property's value.
    napi_define_properties: (_env, object, count, at) => {
      for (let i = 0; i < count; i++) {
        const word = (n) => view().getUint32(at + (i * 8 + n) * 4, true);
        handles[object][word(0) ? text(word(0), TO_NUL) : handles[word(1)]] = handles[word(5)];
      }
      return OK;
    },
    napi_get_value_bool: (_env, value, to) =>
      typeof handles[value] === "boolean" ? putBool(to, handles[value]) : BOOLEAN_EXPECTED,
    // Copies a string, or, with no place to put it, only says how long it is.
    napi_get_value_string_utf8: (_env, value, at, size, to) => {
      if (typeof handles[value] !== "string") return STRING_EXPECTED;
      let encoded = encoder.encode(handles[value]);
      if (at && size) {
        encoded = encoded.subarray(0, size - 1);
        bytes().set(encoded, at);
        view().setUint8(at + encoded.length, 0);
      }
      return put(to, encoded.length);
    },
    napi_get_cb_info: (_env, _info, count, to, self, data) => {
      const room = view().getUint32(count, true);
      for (let i = 0; i < room; i++) put(to + i * 4, i < given.length ? add(given[i]) : UNDEFINED);
      put(count, given.length);
      put(self, UNDEFINED);
      return put(data, 0);
    },
    napi_create_reference: (_env, value, _count, to) => put(to, references.push(handles[value])), // from 1: 0 is none

    // Nothing to do here: every value lives until the next call, and there
    // are no threads and no event loop.
    napi_add_env_cleanup_hook: () => OK,
    napi_set_last_error: () => OK,
    _emnapi_env_ref: () => OK,
    _emnapi_env_check_gc_access: () => OK,
    _emnapi_runtime_keepalive_push: () => OK,
    _emnapi_runtime_keepalive_pop: () => OK,
    _emnapi_ctx_increase_waiting_request_counter: () => OK,
    _emnapi_ctx_decrease_waiting_request_counter: () => OK,
    _emnapi_node_emit_async_init: () => OK,

    random_get: (at, length) => {
      crypto.getRandomValues(bytes().subarray(at, at + length));
      return OK;
    },
    environ_sizes_get: (count, size) => {
      put(count, 0);
      return put(size, 0);
    },
    environ_get: () => OK,
  };

  const imports = { env: { memory } };
  for (const { module: from, name, kind } of WebAssembly.Module.imports(module)) {
    if (kind !== "function") continue;
    imports[from] ??= {};
    imports[from][name] =
      functions[name] ??
      (() => {
        throw new Error(`the Solid compiler asks for ${name}, which the playground does not have`);
      });
  }
  const { exports } = await WebAssembly.instantiate(module, imports);
  reset();
  exports._initialize();
  for (const name of Object.keys(exports).sort()) {
    if (name.startsWith("__napi_register__")) exports[name]();
  }
  const exported = {};
  exports.napi_register_wasm_v1(1, add(exported));

  const transform = (name, source, options) => {
    reset();
    given = [source, options];
    const { index, data } = exported[name];
    const result = exports.__indirect_function_table.get(index)(1, data);
    if (thrown !== undefined) throw thrown;
    return handles[result].code;
  };
  return (filename, source) => {
    const compiled = transform("transform", source, {
      filename,
      dev: true,
      lowerShow: false, // keeps <Show> and its stale-read error
      sourceNames: false,
    });
    return transform("transformRefresh", compiled, {
      filename,
      bundler: "vite", // emits import.meta.hot
      importSource: "solid-js/refresh",
    });
  };
}
