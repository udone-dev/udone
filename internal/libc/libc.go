// Package libc tells which C library a system's programs use, for the
// programs udone downloads: one built for glibc does not start on Alpine,
// whose library is musl.
package libc

import (
	"bytes"
	"debug/elf"
	"io"
)

// Shell is the program of the system's own to ask Musl about.
const Shell = "/bin/sh"

// Musl reports whether program, one of the system's own, is linked against
// musl. That a loader is installed says less: glibc systems may have musl's,
// and Alpine has glibc's with gcompat.
func Musl(program string) bool {
	f, err := elf.Open(program)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }() // not actionable: only read
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			loader, err := io.ReadAll(p.Open())
			return err == nil && bytes.Contains(loader, []byte("musl"))
		}
	}
	return false
}
