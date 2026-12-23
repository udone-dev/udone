package wasm

import (
	"bytes"
	"slices"

	"github.com/tetratelabs/wazero/api"
)

// The binary format of WebAssembly, as far as it is written and changed here.
// https://webassembly.github.io/spec/core/binary/modules.html

const (
	importSection, functionKind, memoryKind = 2, 0, 2
	hasMaximum, sharedWithMaximum           = 1, 3 // the limits of a memory
)

func uleb(n uint32) []byte {
	var b []byte
	for ; n >= 0x80; n >>= 7 {
		b = append(b, byte(n)|0x80)
	}
	return append(b, byte(n))
}

func name(s string) []byte { return append(uleb(uint32(len(s))), s...) }

func section(id byte, parts ...[]byte) []byte {
	body := slices.Concat(parts...)
	return slices.Concat([]byte{id}, uleb(uint32(len(body))), body)
}

// envModule is a module that has functions, which it imports from "napi", and
// a memory of its own beside them: wazero's host modules have no memory.
func envModule(functions []api.FunctionDefinition, minPages uint32) []byte {
	var types, imports, exports []byte
	for i, f := range functions {
		_, called, _ := f.Import()
		index := uleb(uint32(i))
		types = slices.Concat(types, []byte{0x60}, uleb(uint32(len(f.ParamTypes()))), f.ParamTypes(), uleb(uint32(len(f.ResultTypes()))), f.ResultTypes())
		imports = slices.Concat(imports, name("napi"), name(called), []byte{functionKind}, index)
		exports = slices.Concat(exports, name(called), []byte{functionKind}, index)
	}
	count := uleb(uint32(len(functions)))
	return slices.Concat([]byte("\x00asm\x01\x00\x00\x00"),
		section(1, count, types),
		section(importSection, count, imports),
		section(5, []byte{1, hasMaximum}, uleb(minPages), uleb(1<<16)),
		section(7, uleb(uint32(len(functions)+1)), exports, name("memory"), []byte{memoryKind, 0}),
	)
}

// unshared is module with the shared memory it imports as env.memory a plain
// one, for a module that is built for threads and starts none.
func unshared(module []byte) []byte {
	imported := slices.Concat(name("env"), name("memory"), []byte{memoryKind})
	return bytes.Replace(module, append(imported, sharedWithMaximum), append(imported[:len(imported):len(imported)], hasMaximum), 1)
}
