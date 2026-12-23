package wasm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/experimental/table"
)

// The compiler that Solid publishes, @solidjs/compiler-wasm32-wasi, is built
// for Node-API: it is given and gives JavaScript values, by handles, through
// functions of its host such as napi_get_named_property. This is that host,
// without JavaScript: the few functions its transforms call, on Go values
// (ADR 0019). https://nodejs.org/api/n-api.html says what each does; those
// that start with _emnapi are of emnapi, which its build uses.

// A JavaScript value is, in Go, undefined{}, nil for null, a bool, a float64,
// a string, or one of these.
type (
	undefined struct{}
	object    map[string]any
	array     []any
	thrown    struct{ message string } // an Error
	function  struct{ callback, data uint32 }
)

// Handles that every call starts with.
const (
	nullHandle = iota
	undefinedHandle
)

// The statuses of Node-API that are given here.
const (
	statusOK              = 0
	statusStringExpected  = 3
	statusBooleanExpected = 7
	statusArrayExpected   = 8
)

// nodeAPI is one instance of the module and the values it has handles of. It
// runs one call at a time.
type nodeAPI struct {
	module, env api.Module
	memory      api.Memory
	handles     []any
	references  []any
	arguments   []any // of the call in progress
	exception   any   // thrown and not caught, or nil
	exported    object
}

type nodeAPIKey struct{}

// hostFunction does one function of Node-API: the arguments are the module's,
// the env first, which there is one of.
type hostFunction func(n *nodeAPI, arg []uint64) uint64

var hostFunctions = map[string]hostFunction{
	"napi_create_function":    createFunction,
	"_emnapi_create_function": createFunction,
	"napi_get_undefined":      func(n *nodeAPI, arg []uint64) uint64 { return n.put(arg[1], undefinedHandle) },
	"napi_get_global":         func(n *nodeAPI, arg []uint64) uint64 { return n.give(arg[1], object{}) },
	"napi_get_boolean":        func(n *nodeAPI, arg []uint64) uint64 { return n.give(arg[2], uint32(arg[1]) != 0) },
	"napi_create_object":      func(n *nodeAPI, arg []uint64) uint64 { return n.give(arg[1], object{}) },
	"napi_create_array_with_length": func(n *nodeAPI, arg []uint64) uint64 {
		return n.give(arg[2], make(array, uint32(arg[1])))
	},
	"napi_create_uint32":      func(n *nodeAPI, arg []uint64) uint64 { return n.give(arg[2], float64(uint32(arg[1]))) },
	"napi_create_string_utf8": func(n *nodeAPI, arg []uint64) uint64 { return n.give(arg[3], n.text(arg[1], arg[2])) },
	"napi_coerce_to_string":   func(n *nodeAPI, arg []uint64) uint64 { return n.give(arg[2], fmt.Sprint(n.value(arg[1]))) },
	"napi_create_error": func(n *nodeAPI, arg []uint64) uint64 {
		return n.give(arg[3], thrown{fmt.Sprint(n.value(arg[2]))})
	},
	"napi_throw": func(n *nodeAPI, arg []uint64) uint64 {
		n.exception = n.value(arg[1])
		return statusOK
	},
	"napi_throw_error": func(n *nodeAPI, arg []uint64) uint64 {
		n.exception = thrown{n.text(arg[2], toNUL)}
		return statusOK
	},
	"napi_is_exception_pending": func(n *nodeAPI, arg []uint64) uint64 { return n.putBool(arg[1], n.exception != nil) },
	"napi_get_and_clear_last_exception": func(n *nodeAPI, arg []uint64) uint64 {
		e := n.exception
		n.exception = nil
		return n.give(arg[1], e)
	},
	"napi_is_error": func(n *nodeAPI, arg []uint64) uint64 {
		_, ok := n.value(arg[1]).(thrown)
		return n.putBool(arg[2], ok)
	},
	"napi_typeof": func(n *nodeAPI, arg []uint64) uint64 { return n.put(arg[2], typeOf(n.value(arg[1]))) },
	"napi_set_named_property": func(n *nodeAPI, arg []uint64) uint64 {
		n.object(arg[1])[n.text(arg[2], toNUL)] = n.value(arg[3])
		return statusOK
	},
	"napi_get_named_property": func(n *nodeAPI, arg []uint64) uint64 {
		return n.give(arg[3], property(n.object(arg[1]), n.text(arg[2], toNUL)))
	},
	"napi_has_own_property": func(n *nodeAPI, arg []uint64) uint64 {
		_, ok := n.object(arg[1])[fmt.Sprint(n.value(arg[2]))]
		return n.putBool(arg[3], ok)
	},
	"napi_define_properties": defineProperties,
	"napi_get_array_length": func(n *nodeAPI, arg []uint64) uint64 {
		a, ok := n.value(arg[1]).(array)
		if !ok {
			return statusArrayExpected
		}
		return n.put(arg[2], uint32(len(a)))
	},
	"napi_get_element": func(n *nodeAPI, arg []uint64) uint64 {
		a, ok := n.value(arg[1]).(array)
		if !ok {
			return statusArrayExpected
		}
		return n.give(arg[3], a[uint32(arg[2])])
	},
	"napi_set_element": func(n *nodeAPI, arg []uint64) uint64 {
		a, ok := n.value(arg[1]).(array)
		if !ok {
			return statusArrayExpected
		}
		a[uint32(arg[2])] = n.value(arg[3])
		return statusOK
	},
	"napi_get_value_bool": func(n *nodeAPI, arg []uint64) uint64 {
		b, ok := n.value(arg[1]).(bool)
		if !ok {
			return statusBooleanExpected
		}
		return n.putBool(arg[2], b)
	},
	"napi_get_value_string_utf8": getString,
	"napi_get_cb_info":           getArguments,
	"napi_create_reference": func(n *nodeAPI, arg []uint64) uint64 {
		n.references = append(n.references, n.value(arg[1]))
		return n.put(arg[3], uint32(len(n.references))) // from 1: 0 is none
	},
	"napi_get_reference_value": func(n *nodeAPI, arg []uint64) uint64 {
		return n.give(arg[2], n.references[uint32(arg[1])-1])
	},
	"_emnapi_is_main_runtime_thread": func(*nodeAPI, []uint64) uint64 { return 1 },
	"_emnapi_get_now": func(*nodeAPI, []uint64) uint64 {
		return api.EncodeF64(float64(time.Now().UnixMicro()) / 1000)
	},
}

// hostNothing are the functions that have nothing to do here: every value
// lives until the next call, and there are no threads and no event loop.
var hostNothing = []string{
	"napi_open_handle_scope", "napi_close_handle_scope", "_emnapi_open_handle_scope", "_emnapi_close_handle_scope",
	"napi_add_env_cleanup_hook", "napi_remove_env_cleanup_hook", "napi_set_last_error", "napi_delete_reference", "napi_reference_unref",
	"_emnapi_env_ref", "_emnapi_env_unref", "_emnapi_env_check_gc_access", "_emnapi_is_main_browser_thread", "_emnapi_worker_ref",
	"_emnapi_runtime_keepalive_push", "_emnapi_runtime_keepalive_pop",
	"_emnapi_ctx_increase_waiting_request_counter", "_emnapi_ctx_decrease_waiting_request_counter",
	"_emnapi_node_emit_async_init", "_emnapi_node_emit_async_destroy", "emnapi_is_node_binding_available",
}

func createFunction(n *nodeAPI, arg []uint64) uint64 {
	return n.give(arg[5], function{callback: uint32(arg[3]), data: uint32(arg[4])})
}

// defineProperties reads napi_property_descriptor: eight words, of which the
// module sets a name, as text or a value, and the property's value.
func defineProperties(n *nodeAPI, arg []uint64) uint64 {
	const name, nameValue, value, words = 0, 1, 5, 8
	o := n.object(arg[1])
	for i := range uint32(arg[2]) {
		word := func(w uint32) uint64 {
			v, _ := n.memory.ReadUint32Le(uint32(arg[3]) + (i*words+w)*4)
			return uint64(v)
		}
		key := fmt.Sprint(n.value(word(nameValue)))
		if word(name) != 0 {
			key = n.text(word(name), toNUL)
		}
		o[key] = n.value(word(value))
	}
	return statusOK
}

// getString copies a string to the module, or, with no place to put it, only
// says how long it is.
func getString(n *nodeAPI, arg []uint64) uint64 {
	s, ok := n.value(arg[1]).(string)
	if !ok {
		return statusStringExpected
	}
	to, size := uint32(arg[2]), uint32(arg[3])
	if to != 0 && size > 0 {
		s = s[:min(len(s), int(size)-1)]
		n.memory.WriteString(to, s)
		n.memory.WriteByte(to+uint32(len(s)), 0)
	}
	return n.put(arg[4], uint32(len(s)))
}

// getArguments gives a function the arguments of its call, undefined for
// those missing.
func getArguments(n *nodeAPI, arg []uint64) uint64 {
	count, to, this, data := arg[2], uint32(arg[3]), arg[4], arg[5]
	room, _ := n.memory.ReadUint32Le(uint32(count))
	for i := range room {
		h := uint32(undefinedHandle)
		if int(i) < len(n.arguments) {
			h = n.add(n.arguments[i])
		}
		n.put(uint64(to+i*4), h)
	}
	n.put(count, uint32(len(n.arguments)))
	n.put(this, undefinedHandle)
	return n.put(data, 0)
}

func typeOf(v any) uint32 {
	switch v.(type) {
	case undefined:
		return 0
	case nil:
		return 1
	case bool:
		return 2
	case float64:
		return 3
	case string:
		return 4
	case function:
		return 7
	}
	return 6 // an object
}

func property(o object, name string) any {
	if v, ok := o[name]; ok {
		return v
	}
	return undefined{}
}

// add gives v a handle, which lives until the next call.
func (n *nodeAPI) add(v any) uint32 {
	n.handles = append(n.handles, v)
	return uint32(len(n.handles) - 1)
}

func (n *nodeAPI) value(handle uint64) any { return n.handles[uint32(handle)] }

// object is the object of a handle. The module asks what a value is first.
func (n *nodeAPI) object(handle uint64) object { return n.value(handle).(object) }

// put writes v where the module wants it, if it does.
func (n *nodeAPI) put(to uint64, v uint32) uint64 {
	if uint32(to) != 0 {
		n.memory.WriteUint32Le(uint32(to), v)
	}
	return statusOK
}

func (n *nodeAPI) putBool(to uint64, v bool) uint64 {
	b := byte(0)
	if v {
		b = 1
	}
	n.memory.WriteByte(uint32(to), b)
	return statusOK
}

// give writes a new handle of v where the module wants it.
func (n *nodeAPI) give(to uint64, v any) uint64 { return n.put(to, n.add(v)) }

// toNUL is the length of a text that ends with a zero byte.
const toNUL = math.MaxUint32

func (n *nodeAPI) text(at, length uint64) string {
	from, size := uint32(at), uint32(length)
	if size == toNUL {
		size = 0
		for {
			b, ok := n.memory.ReadByte(from + size)
			if !ok || b == 0 {
				break
			}
			size++
		}
	}
	b, _ := n.memory.Read(from, size)
	return string(b)
}

// nodeAPIHost is what the instances of a module share: the host functions,
// and the module "env" that has them beside a memory, as the module imports
// them.
type nodeAPIHost struct {
	runtime  wazero.Runtime
	compiler wazero.CompiledModule
	env      wazero.CompiledModule
}

// forNodeAPI reports whether module wants a host with Node-API.
func forNodeAPI(module wazero.CompiledModule) bool {
	return slices.ContainsFunc(module.ImportedFunctions(), func(f api.FunctionDefinition) bool {
		from, _, _ := f.Import()
		return from == "env"
	})
}

// newNodeAPIHost readies runtime for instances of compiler. A function the
// module imports that is not one here fails only if it is called.
func newNodeAPIHost(ctx context.Context, runtime wazero.Runtime, compiler wazero.CompiledModule) (*nodeAPIHost, error) {
	imported := map[string][]api.FunctionDefinition{}
	for _, f := range compiler.ImportedFunctions() {
		from, _, _ := f.Import()
		imported[from] = append(imported[from], f)
	}
	for from, as := range map[string]string{"env": "napi", "emnapi": "emnapi"} {
		b := runtime.NewHostModuleBuilder(as)
		for _, f := range imported[from] {
			_, name, _ := f.Import()
			do, gives := hostFunctions[name], len(f.ResultTypes()) > 0
			nothing := slices.Contains(hostNothing, name)
			b.NewFunctionBuilder().WithGoFunction(api.GoFunc(func(ctx context.Context, stack []uint64) {
				result := uint64(statusOK)
				switch {
				case do != nil:
					result = do(ctx.Value(nodeAPIKey{}).(*nodeAPI), stack)
				case !nothing:
					panic(fmt.Errorf("the Solid compiler asks for %s, which udone does not have", name))
				}
				if gives {
					stack[0] = result
				}
			}), f.ParamTypes(), f.ResultTypes()).Export(name)
		}
		if _, err := b.Instantiate(ctx); err != nil {
			return nil, err
		}
	}
	memory := compiler.ImportedMemories()
	if len(memory) != 1 {
		return nil, fmt.Errorf("the Solid compiler imports %d memories, not one", len(memory))
	}
	env, err := runtime.CompileModule(ctx, envModule(imported["env"], memory[0].Min()))
	if err != nil {
		return nil, err
	}
	return &nodeAPIHost{runtime: runtime, compiler: compiler, env: env}, nil
}

// start makes an instance, and has the module say what it exports.
func (h *nodeAPIHost) start(ctx context.Context) (n *nodeAPI, err error) {
	n = &nodeAPI{exported: object{}}
	ctx = context.WithValue(ctx, nodeAPIKey{}, n)
	unnamed := wazero.NewModuleConfig().WithName("") // as many as there are instances
	if n.env, err = h.runtime.InstantiateModule(ctx, h.env, unnamed); err != nil {
		return nil, err
	}
	n.memory = n.env.Memory()
	n.reset()
	resolving := experimental.WithImportResolver(ctx, func(name string) api.Module {
		if name == "env" {
			return n.env
		}
		return nil // the runtime's
	})
	n.module, err = h.runtime.InstantiateModule(resolving, h.compiler, unnamed.WithStartFunctions("_initialize").WithSysWalltime().WithSysNanotime())
	if err != nil {
		return nil, errors.Join(err, n.env.Close(ctx))
	}
	for _, name := range slices.Sorted(maps.Keys(h.compiler.ExportedFunctions())) {
		if strings.HasPrefix(name, "__napi_register__") {
			if _, err := n.module.ExportedFunction(name).Call(ctx); err != nil {
				return nil, errors.Join(err, n.close(ctx))
			}
		}
	}
	if _, err := n.module.ExportedFunction("napi_register_wasm_v1").Call(ctx, 1, uint64(n.add(n.exported))); err != nil {
		return nil, errors.Join(err, n.close(ctx))
	}
	return n, nil
}

func (n *nodeAPI) close(ctx context.Context) error {
	return errors.Join(n.module.Close(ctx), n.env.Close(ctx))
}

func (n *nodeAPI) reset() {
	clear(n.handles) // for the collector: a source is large
	n.handles = append(n.handles[:0], nil, undefined{})
	n.exception = nil
}

// thrownError is what the compiler threw: a fault of the source.
type thrownError struct{ message string }

func (e thrownError) Error() string { return e.message }

// call calls a function the module exports. An error other than a
// thrownError leaves the instance unusable.
func (n *nodeAPI) call(ctx context.Context, name string, arguments ...any) (any, error) {
	f, ok := n.exported[name].(function)
	if !ok {
		return nil, fmt.Errorf("the Solid compiler has no %s", name)
	}
	n.reset()
	n.arguments = arguments
	i32 := api.ValueTypeI32
	callback := table.LookupFunction(n.module, 0, f.callback, []api.ValueType{i32, i32}, []api.ValueType{i32})
	result, err := callback.Call(context.WithValue(ctx, nodeAPIKey{}, n), 1, uint64(f.data))
	if err != nil {
		return nil, err
	}
	switch e := n.exception.(type) {
	case nil:
		return n.value(result[0]), nil
	case thrown:
		return nil, thrownError(e)
	default:
		return nil, thrownError{fmt.Sprint(e)}
	}
}

// compile compiles one file, as Solid's plugin for Vite has it done: for
// development with the module code that hot replacement needs.
func (n *nodeAPI) compile(ctx context.Context, name, source string, production bool) (string, error) {
	compiled, err := n.transform(ctx, "transform", source, object{
		"filename": name, "dev": !production,
		"lowerShow":   production, // dev builds keep <Show> and its stale-read error
		"sourceNames": false,
	})
	if err != nil || production {
		return compiled, err
	}
	return n.transform(ctx, "transformRefresh", compiled, object{
		"filename": name, "bundler": "vite", // emits import.meta.hot
		"importSource": "solid-js/refresh",
	})
}

func (n *nodeAPI) transform(ctx context.Context, function, source string, options object) (string, error) {
	result, err := n.call(ctx, function, source, options)
	if err != nil {
		return "", err
	}
	if o, ok := result.(object); ok {
		if code, ok := o["code"].(string); ok {
			return code, nil
		}
	}
	return "", fmt.Errorf("the Solid compiler's %s gave no code", function)
}
