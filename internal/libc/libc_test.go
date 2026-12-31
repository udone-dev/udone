package libc

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinksMusl(t *testing.T) {
	tests := map[string]struct {
		loader string // of the program; "" for a static one
		want   bool
	}{
		"Alpine":        {loader: "/lib/ld-musl-aarch64.so.1", want: true},
		"Debian":        {loader: "/lib/ld-linux-aarch64.so.1"},
		"static binary": {},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			program := filepath.Join(t.TempDir(), "sh")
			require.NoError(t, os.WriteFile(program, elfFile(t, tt.loader), 0o755))

			assert.Equal(t, tt.want, linksMusl(program))
		})
	}
}

func TestLinksMusl_NotELF(t *testing.T) {
	script := filepath.Join(t.TempDir(), "sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/lib/ld-musl-aarch64.so.1\n"), 0o755))

	assert.False(t, linksMusl(script))
	assert.False(t, linksMusl(filepath.Join(t.TempDir(), "missing")))
}

// elfFile is a program with nothing but the name of its loader, if any.
func elfFile(t *testing.T, loader string) []byte {
	t.Helper()
	h := elf.Header64{
		Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_AARCH64), Version: uint32(elf.EV_CURRENT),
		Phoff: 64, Ehsize: 64, Phentsize: 56, Phnum: 1,
	}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	p := elf.Prog64{Type: uint32(elf.PT_LOAD), Off: 64 + 56}
	if loader != "" {
		p.Type, p.Filesz = uint32(elf.PT_INTERP), uint64(len(loader)+1)
	}
	var buf bytes.Buffer
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, h))
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, p))
	buf.WriteString(loader + "\x00")
	return buf.Bytes()
}
