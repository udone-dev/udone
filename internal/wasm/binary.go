package wasm

import (
	"slices"

	"github.com/tetratelabs/wazero/api"
)

// The binary format of WebAssembly, as far as it is written and changed here.
// https://webassembly.github.io/spec/core/binary/modules.html

const (
	importSection, functionKind, tableKind, memoryKind = 2, 0, 1, 2
	hasMaximum, sharedWithMaximum                      = 1, 3 // the limits of a memory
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

// unshared is module with the shared memory it imports a plain one, for a
// module that is built for threads and starts none. Any other, one that is no
// module included, is given back as it is.
func unshared(module []byte) []byte {
	at := 8 // after the magic number and the version
	ok := len(module) > at
	next := func() byte {
		if at >= len(module) {
			ok = false
			return 0
		}
		at++
		return module[at-1]
	}
	number := func() int {
		n := 0
		for shift := 0; shift < 35; shift += 7 {
			b := next()
			n |= int(b&0x7f) << shift
			if b < 0x80 {
				break
			}
		}
		return n
	}
	for ok && at < len(module) {
		id, size := next(), number()
		if id != importSection {
			at += size
			continue
		}
		for n := number(); n > 0 && ok; n-- {
			for range 2 { // the names of the module and of what it has
				length := number()
				at += length
			}
			switch next() {
			case functionKind:
				number()
			case tableKind:
				next()
				if next()&hasMaximum != 0 {
					number()
				}
				number()
			case memoryKind:
				if next() != sharedWithMaximum || !ok {
					return module
				}
				changed := slices.Clone(module)
				changed[at-1] = hasMaximum
				return changed
			default: // a global
				at += 2
			}
		}
		break
	}
	return module
}
