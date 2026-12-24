package wasm

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/foalk-inc/udone/internal/offline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRegistry answers every request with an archive that has files, or with
// status.
type fakeRegistry struct {
	files  map[string][]byte
	status int // 0 for 200
	asked  int
}

var _ http.RoundTripper = (*fakeRegistry)(nil)

func (f *fakeRegistry) RoundTrip(req *http.Request) (*http.Response, error) {
	f.asked++
	var body bytes.Buffer
	zipped := gzip.NewWriter(&body)
	archive := tar.NewWriter(zipped)
	for name, content := range f.files {
		if err := archive.WriteHeader(&tar.Header{Name: name, Size: int64(len(content)), Mode: 0o644}); err != nil {
			return nil, err
		}
		if _, err := archive.Write(content); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := zipped.Close(); err != nil {
		return nil, err
	}
	status := cmp.Or(f.status, http.StatusOK)
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(&body), Request: req}, nil
}

// use puts transport in place of net/http's default, as -offline does.
func use(t *testing.T, transport http.RoundTripper) {
	t.Helper()
	before := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = before })
}

var source = []byte("export const a = 1;")

func TestNewPublished(t *testing.T) {
	kept := PublishedFile(filepath.Join("..", "..", "target", "wazero-test"))
	testHelper(t, 1) // which has it there, or skips the test
	module, err := os.ReadFile(kept)
	require.NoError(t, err)
	registry := &fakeRegistry{files: map[string][]byte{"package/package.json": []byte("{}"), publishedFile: module}}
	use(t, registry)
	cacheDir := t.TempDir()
	said := 0
	compile := func() error {
		h := NewPublished(t.Context(), cacheDir, func(string) { said++ }, slog.New(slog.DiscardHandler))
		_, err := h.Compile(t.Context(), "a.tsx", source)
		require.NoError(t, h.Close(t.Context()))
		return err
	}

	require.NoError(t, compile())
	assert.Equal(t, 1, registry.asked, "it is not in the cache")
	require.NoError(t, compile())
	assert.Equal(t, 1, registry.asked, "it is now")
	require.NoError(t, os.WriteFile(PublishedFile(cacheDir), module[:len(module)/2], 0o644))
	require.NoError(t, compile())
	assert.Equal(t, 2, registry.asked, "what is there is not it")
	assert.Equal(t, 2, said, "each download is told of")
}

func TestNewPublished_Refused(t *testing.T) {
	tests := map[string]struct {
		transport http.RoundTripper
		wantErr   string
	}{
		"another file":           {transport: &fakeRegistry{files: map[string][]byte{publishedFile: []byte("\x00asm")}}, wantErr: "is not the file udone knows by its hash"},
		"no such file":           {transport: &fakeRegistry{files: map[string][]byte{"package/a": nil}}, wantErr: publishedFile},
		"offline, never fetched": {transport: offline.Transport{}, wantErr: "udone is offline, and this is not in the cache"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			use(t, tt.transport)
			cacheDir := t.TempDir()
			h := NewPublished(t.Context(), cacheDir, func(string) {}, slog.New(slog.DiscardHandler))

			_, err := h.Compile(t.Context(), "a.tsx", source)

			assert.ErrorContains(t, err, "the Solid compiler: ")
			assert.ErrorContains(t, err, tt.wantErr)
			assert.NoFileExists(t, PublishedFile(cacheDir))
			assert.NoError(t, h.Close(t.Context()))
		})
	}
}

// waitingTransport answers nothing until the request is cancelled.
type waitingTransport struct{ asked chan struct{} }

var _ http.RoundTripper = (*waitingTransport)(nil)

func (w *waitingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w.asked <- struct{}{}
	<-req.Context().Done()
	return nil, req.Context().Err()
}

// Every file of an app needs the compiler: that there is none is found out
// once for them all, and again after a while, for a dev server.
func TestHelper_load_Again(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tries := 0
		h := newHelper(t.Context(), "x", func(context.Context) ([]byte, error) {
			tries++
			time.Sleep(30 * time.Second)
			return nil, errors.New("no network")
		}, "", slog.New(slog.DiscardHandler))
		start := time.Now()
		var wg sync.WaitGroup
		for range 200 {
			wg.Go(func() { assert.EqualError(t, h.load(t.Context()), "no network") })
		}
		wg.Wait()
		assert.EqualError(t, h.load(t.Context()), "no network", "one that comes just after")
		assert.Equal(t, 1, tries)
		assert.Equal(t, 30*time.Second, time.Since(start))

		time.Sleep(loadAgainAfter + time.Second)
		require.Error(t, h.load(t.Context()))
		assert.Equal(t, 2, tries, "tried again after a while")
		require.NoError(t, h.Close(t.Context()))
	})
}

// Neither a compile that is cancelled nor Close waits for a download that
// stalls.
func TestNewPublished_Stalled(t *testing.T) {
	stalled := &waitingTransport{asked: make(chan struct{}, 1)}
	use(t, stalled)
	h := NewPublished(t.Context(), t.TempDir(), func(string) {}, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	compiled := make(chan error)
	go func() {
		_, err := h.Compile(ctx, "a.tsx", source)
		compiled <- err
	}()
	<-stalled.asked

	cancel()

	assert.ErrorIs(t, <-compiled, context.Canceled)
	assert.NoError(t, h.Close(t.Context()))
	_, err := h.Compile(t.Context(), "a.tsx", source)
	assert.ErrorIs(t, err, errClosed)
}

// A connection that is cut, or a registry in trouble, is asked again.
func TestDownload_Again(t *testing.T) {
	tests := map[string]struct {
		status int
		want   int // requests
	}{
		"in trouble": {status: http.StatusBadGateway, want: downloadAttempts},
		"not there":  {status: http.StatusNotFound, want: 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := &fakeRegistry{status: tt.status}
				use(t, registry)

				_, err := download(t.Context())

				assert.ErrorContains(t, err, http.StatusText(tt.status))
				assert.Equal(t, tt.want, registry.asked)
			})
		})
	}
}
