package wasm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/foalk-inc/udone/internal/offline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRegistry answers every request with an archive that has files.
type fakeRegistry struct {
	files map[string][]byte
	asked int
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
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(&body), Request: req}, nil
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

// A dev server that was without a network goes on once there is one.
func TestNewPublished_Again(t *testing.T) {
	kept := PublishedFile(filepath.Join("..", "..", "target", "wazero-test"))
	testHelper(t, 1)
	module, err := os.ReadFile(kept)
	require.NoError(t, err)
	h := NewPublished(t.Context(), t.TempDir(), func(string) {}, slog.New(slog.DiscardHandler))
	use(t, offline.Transport{})
	_, err = h.Compile(t.Context(), "a.tsx", source)
	require.ErrorIs(t, err, offline.Err)
	use(t, &fakeRegistry{files: map[string][]byte{publishedFile: module}})

	_, err = h.Compile(t.Context(), "a.tsx", source)

	assert.NoError(t, err)
	assert.NoError(t, h.Close(t.Context()))
}
