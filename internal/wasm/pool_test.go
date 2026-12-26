package wasm

import (
	"context"
	"errors"
	"log/slog"
	"net"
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
	h := NewPublished(context.Background(), filepath.Join("..", "..", "target", "wazero-test"), func(string) {}, slog.New(slog.DiscardHandler))
	var netErr net.Error
	err := h.load(context.Background())
	if errors.As(err, &netErr) && os.Getenv("CI") == "" { // as wasmtest.Helper, which cannot be imported here
		tb.Skip(err)
	}
	require.NoError(tb, err)
	h.slots = make(chan struct{}, instances)
	tb.Cleanup(func() { assert.NoError(tb, h.Close(context.Background())) })
	return h
}

func TestHelper_Compile_Overlaps(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 2)
	require.NoError(t, h.load(ctx))
	held, err := h.acquire(ctx) // a compile in flight
	require.NoError(t, err)
	defer h.release(held)

	compiling, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	code, err := h.Compile(compiling, "a.tsx", []byte(`export const a: number = 1;`))

	require.NoError(t, err, "a compile must not wait for another in flight")
	assert.Contains(t, code, "export const a = 1;")
	require.Len(t, h.idle, 1)
	assert.NotSame(t, held, h.idle[0], "the compile ran on an instance of its own")
}

func TestHelper_Compile_AtMostInstances(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 1)
	require.NoError(t, h.load(ctx))
	held, err := h.acquire(ctx)
	require.NoError(t, err)

	waiting, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	_, err = h.Compile(waiting, "a.tsx", []byte(`export const a = 1;`))

	assert.ErrorIs(t, err, context.DeadlineExceeded, "with every instance busy, a compile waits")
	h.release(held)
	_, err = h.Compile(ctx, "a.tsx", []byte(`export const a = 1;`))
	assert.NoError(t, err, "a released instance takes the next compile")
	require.Len(t, h.idle, 1)
	assert.Same(t, held, h.idle[0])
}

func TestHelper_Close_WaitsForCompiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) // the first test may compile the WASM
	defer cancel()
	h := testHelper(t, 2)
	require.NoError(t, h.load(ctx))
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
	code, err := h.compileWith(held, "a.tsx", []byte(`export const a = 1;`), development)
	assert.NoError(t, err, "the compile in flight finishes")
	assert.Contains(t, code, "export const a = 1;")
	h.release(held)
	assert.NoError(t, <-closed)
}
