package wasm

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testHelper is a helper of its own with room for instances compile
// instances, closed when the test ends. wasmtest cannot be imported here: it
// imports this package.
func testHelper(tb testing.TB, instances int) *Helper {
	tb.Helper()
	path := os.Getenv("UDONE_WASM")
	if path == "" {
		path = filepath.Join("..", "..", "target", "wasm32-wasip1", "release", "solid.wasm")
	}
	binary, err := os.ReadFile(path)
	require.NoError(tb, err, "build the WASM first (see README), or set UDONE_WASM")
	h := New(context.Background(), binary, filepath.Join("..", "..", "target", "wazero-test"), slog.New(slog.DiscardHandler))
	h.slots = make(chan struct{}, instances)
	tb.Cleanup(func() { assert.NoError(tb, h.Close(context.Background())) })
	return h
}

func TestHelper_Compile_Overlaps(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 2)
	require.NoError(t, h.load())
	held, err := h.acquire(ctx) // a compile in flight
	require.NoError(t, err)
	defer h.release(held, false)

	compiling, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	code, err := h.Compile(compiling, "a.tsx", []byte(`export const a: number = 1;`))

	require.NoError(t, err, "a compile must not wait for another in flight")
	assert.Contains(t, code, "export const a = 1;")
	assert.Len(t, h.all, 2, "the compile ran on an instance of its own")
}

func TestHelper_Compile_AtMostInstances(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 1)
	require.NoError(t, h.load())
	held, err := h.acquire(ctx)
	require.NoError(t, err)

	waiting, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	_, err = h.Compile(waiting, "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorIs(t, err, context.DeadlineExceeded, "with every instance busy, a compile waits")
	h.release(held, false)
	_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	assert.NoError(t, err, "a released instance takes the next compile")
	assert.Len(t, h.all, 1)
}

func TestHelper_Close_WaitsForCompiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 2)
	require.NoError(t, h.load())
	held, err := h.acquire(ctx)
	require.NoError(t, err)
	closed := make(chan error)
	go func() { closed <- h.Close(ctx) }()

	// Close is waiting for the held instance: a new compile is refused.
	assert.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.closed
	}, time.Minute, time.Millisecond)
	_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	assert.ErrorIs(t, err, errClosed)
	status, _, err := held.compile("a.tsx", []byte(`export const a = 1;`), false)
	assert.NoError(t, err, "the compile in flight finishes")
	assert.Equal(t, "ok", status)
	h.release(held, false)
	assert.NoError(t, <-closed)
}
