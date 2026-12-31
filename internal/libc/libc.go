// Package libc tells which C library a system's programs use, for the
// programs udone downloads: one built for glibc does not start on Alpine,
// whose library is musl.
package libc

import (
	"bytes"
	"debug/elf"
	"io"
)

// Musl reports whether the system's C library is musl, by what its shell is
// linked against. That a loader is installed says less: glibc systems may have
// musl's, and Alpine has glibc's with gcompat.
func Musl() bool { return linksMusl("/bin/sh") }

// linksMusl reports whether program is linked against musl.
func linksMusl(program string) bool {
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
