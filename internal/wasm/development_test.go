package wasm

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// closedHelper is a helper of the module of that ID that compiles nothing:
// what a Development of it gives comes from its pack.
func closedHelper(tb testing.TB, id string) *Helper {
	tb.Helper()
	h := newHelper(tb.Context(), id, nil, "", slog.New(slog.DiscardHandler))
	require.NoError(tb, h.Close(tb.Context()))
	return h
}

func TestDevelopment_Compile_Kept(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 1)
	pack := filepath.Join(t.TempDir(), "compiled", "app.dev.pack")
	source := []byte(`export default function A(): JSX.Element { return <p>a</p>; }`)
	first := &Development{helper: h, pack: pack, esbuild: "esbuild 1"}
	want, err := first.Compile(ctx, "A.tsx", source)
	require.NoError(t, err)
	require.Contains(t, want, "import.meta.hot")

	tests := map[string]struct {
		helper  *Helper
		esbuild string
		name    string
		source  []byte
		kept    bool
	}{
		"same module, esbuild, file": {helper: closedHelper(t, h.id), esbuild: "esbuild 1", name: "A.tsx", source: source, kept: true},
		"another module":             {helper: closedHelper(t, "another"), esbuild: "esbuild 1", name: "A.tsx", source: source},
		"another esbuild":            {helper: closedHelper(t, h.id), esbuild: "esbuild 2", name: "A.tsx", source: source},
		"another name":               {helper: closedHelper(t, h.id), esbuild: "esbuild 1", name: "B.tsx", source: source},
		"another source":             {helper: closedHelper(t, h.id), esbuild: "esbuild 1", name: "A.tsx", source: append(source, '\n')},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			restarted := &Development{helper: tt.helper, pack: pack, esbuild: tt.esbuild}

			code, err := restarted.Compile(ctx, tt.name, tt.source)

			if !tt.kept {
				assert.ErrorIs(t, err, errClosed, "not kept: compiled again")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want, code)
		})
	}
}

func TestDevelopment_Compile_NotKept(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 1)
	compiles := []byte(`export const a: number = 1;`)
	tests := map[string]struct {
		pack    string
		esbuild string
		source  []byte
	}{
		"no pack":           {esbuild: "esbuild 1", source: compiles},
		"esbuild not known": {pack: filepath.Join(t.TempDir(), "app.dev.pack"), source: compiles},
		"error":             {pack: filepath.Join(t.TempDir(), "app.dev.pack"), esbuild: "esbuild 1", source: []byte(`export default function A() { return <p></q>; }`)},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			d := &Development{helper: h, pack: tt.pack, esbuild: tt.esbuild}

			_, _ = d.Compile(ctx, "a.tsx", tt.source) // the error case fails: either way nothing is kept

			if tt.pack != "" {
				_, err := os.Stat(tt.pack)
				assert.ErrorIs(t, err, os.ErrNotExist, "nothing kept")
			}
			restarted := &Development{helper: closedHelper(t, h.id), pack: tt.pack, esbuild: tt.esbuild}
			_, err := restarted.Compile(ctx, "a.tsx", tt.source)
			assert.ErrorIs(t, err, errClosed, "compiled again")
		})
	}
}

func TestDevelopment_Compile_CutShort(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 1)
	pack := filepath.Join(t.TempDir(), "app.dev.pack")
	a, b := []byte(`export const a = 1;`), []byte(`export const b = 2;`)
	first := &Development{helper: h, pack: pack, esbuild: "esbuild 1"}
	want, err := first.Compile(ctx, "a.tsx", a)
	require.NoError(t, err)
	f, err := os.OpenFile(pack, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = f.WriteString("0123 99\nexport") // a write cut short
	require.NoError(t, err)
	require.NoError(t, f.Close())

	second := &Development{helper: h, pack: pack, esbuild: "esbuild 1"}
	_, err = second.Compile(ctx, "b.tsx", b)
	require.NoError(t, err)

	third := &Development{helper: closedHelper(t, h.id), pack: pack, esbuild: "esbuild 1"}
	code, err := third.Compile(ctx, "a.tsx", a)
	require.NoError(t, err, "what was before the cut is kept")
	assert.Equal(t, want, code)
	_, err = third.Compile(ctx, "b.tsx", b)
	assert.NoError(t, err, "what was appended after the cut is read")
}

// An entry cut short that another process then appended to is not read with
// the next entry's bytes as its code.
func TestDevelopment_Compile_CutShortThenAppended(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 1)
	pack := filepath.Join(t.TempDir(), "app.dev.pack")
	a, b, c := []byte(`export const a = 1;`), []byte(`export const b = 2;`), []byte(`export const c = 3;`)
	first := &Development{helper: h, pack: pack, esbuild: "esbuild 1"}
	_, err := first.Compile(ctx, "a.tsx", a)
	require.NoError(t, err)
	// Another process killed while it appended c, long enough to cover what
	// is appended next.
	f, err := os.OpenFile(pack, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = f.WriteString(first.entry("c.tsx", c) + " 60 " + strings.Repeat("0", 64) + "\nexport")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	_, err = first.Compile(ctx, "b.tsx", b) // first read the pack before the cut
	require.NoError(t, err)

	third := &Development{helper: closedHelper(t, h.id), pack: pack, esbuild: "esbuild 1"}
	_, err = third.Compile(ctx, "c.tsx", c)

	assert.Error(t, err, "c is compiled again, not read from the cut entry")
	_, err = third.Compile(ctx, "a.tsx", a)
	assert.NoError(t, err, "what was before the cut is kept")
}
