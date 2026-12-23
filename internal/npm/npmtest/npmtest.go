// Package npmtest serves packages and registry documents to tests.
package npmtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/foalk-inc/udone/internal/npm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Client resolves against registry with no age limit.
// registry stands for JSR's registry too, which serves other names.
func Client(tb testing.TB, registry string) *npm.Client {
	tb.Helper()
	registries := npm.Registries{NPM: registry, JSR: registry}
	return npm.NewClient(registries, 0, slog.New(slog.DiscardHandler))
}

// archive is an npm style tarball: every file below "package/".
func archive(tb testing.TB, files map[string]string) []byte {
	tb.Helper()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	for name, content := range files {
		require.NoError(tb, tw.WriteHeader(&tar.Header{
			Name: "package/" + name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg,
		}))
		_, err := tw.Write([]byte(content))
		require.NoError(tb, err)
	}
	require.NoError(tb, tw.Close())
	require.NoError(tb, zw.Close())
	return out.Bytes()
}

// Package serves files as a package and reports how often it was downloaded.
func Package(tb testing.TB, name, version string, files map[string]string) (npm.Package, *atomic.Int32) {
	tb.Helper()
	body := archive(tb, files)
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downloads.Add(1)
		_, err := w.Write(body)
		assert.NoError(tb, err)
	}))
	tb.Cleanup(server.Close)
	sum := sha512.Sum512(body)
	p := npm.Package{ID: name + "@" + version, Name: name, Version: version}
	p.Dist.Tarball = server.URL
	p.Dist.Integrity = "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
	return p, &downloads
}

// Registry serves registry documents and returns its URL: name -> published
// versions, oldest first. deps lists the dependencies of a "name@version".
// The archives it names, below its URL as a registry's are, are never served.
func Registry(tb testing.TB, published map[string][]string, deps map[string]map[string]string) string {
	tb.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		versions, ok := published[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		all := map[string]any{}
		for _, version := range versions {
			all[version] = map[string]any{
				"version":      version,
				"dependencies": deps[name+"@"+version],
				"dist": map[string]any{
					"tarball":   "http://" + r.Host + "/" + name + ".tgz",
					"integrity": "sha512-z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg==",
				},
			}
		}
		assert.NoError(tb, json.NewEncoder(w).Encode(map[string]any{
			"name": name, "versions": all,
			"dist-tags": map[string]string{"latest": versions[len(versions)-1]},
		}))
	}))
	tb.Cleanup(server.Close)
	return server.URL + "/"
}
