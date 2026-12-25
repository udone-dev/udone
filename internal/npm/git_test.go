package npm

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/foalk-inc/udone/internal/ghpkg"
)

const gitLock = `{
  "version": "5",
  "git": {
    "github.com/acme/greet@git:v1.0.0": {
      "version": "1.0.0",
      "repo": "https://github.com/acme/greet.git",
      "tag": "v1.0.0",
      "commit": "1000000000000000000000000000000000000001",
      "hash": "h1:caOGQlPuBmA1S7QfQgUJgrWodWlyO4CHE31rIRA23Ao="
    }
  }
}
`

// A frozen resolve of a locked git dependency reads js.lock alone: no
// source, no resolver, and the lock comes back as it was.
func TestClient_Resolve_GitFrozen(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))

	packages, lock, err := client.Resolve(ctx, []string{"github.com/acme/greet@git:v1.0.0"}, []byte(gitLock), true)

	require.NoError(t, err)
	assert.Equal(t, gitLock, string(lock))
	require.Len(t, packages, 1)
	assert.Equal(t, "github.com/acme/greet@1.0.0", packages[0].ID)
	assert.Equal(t, "h1:caOGQlPuBmA1S7QfQgUJgrWodWlyO4CHE31rIRA23Ao=", packages[0].Dist.Integrity)
	assert.True(t, IsGit(packages[0]))
}

// A lock that an editor reformatted is read as udone wrote it.
func TestClient_Resolve_GitReformatted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))
	var compact bytes.Buffer
	require.NoError(t, json.Compact(&compact, []byte(gitLock)))

	_, lock, err := client.Resolve(ctx, []string{"github.com/acme/greet@git:v1.0.0"}, compact.Bytes(), true)

	require.NoError(t, err)
	assert.Equal(t, gitLock, string(lock))
}

func TestClient_Resolve_GitFrozenMismatch(t *testing.T) {
	tests := map[string]struct {
		reqs    []string
		wantErr string
	}{
		"another range":       {reqs: []string{"github.com/acme/greet@git:v1.1.0"}, wantErr: "run udone tidy"},
		"no longer declared":  {reqs: nil, wantErr: "which package.json does not"},
		"declared under name": {reqs: []string{"hello@github:acme/greet#v1.0.0", "github.com/acme/greet@git:v1.0.0"}, wantErr: "js.lock has no hello@"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))

			_, _, err := client.Resolve(ctx, tt.reqs, []byte(gitLock), true)

			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// Without EnableGit a git dependency that is not locked is an error that
// says so.
func TestClient_Resolve_GitNotEnabled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))

	_, _, err := client.Resolve(ctx, []string{"github.com/acme/greet@git:v1.0.0"}, nil, false)

	assert.ErrorContains(t, err, "EnableGit")
}

// TestClient_Resolve_GitFrozenWithStaleNPM ensures that removing the last npm
// dependency from a project with a git dependency still fails frozen resolve
// when js.lock has stale npm specifiers.
func TestClient_Resolve_GitFrozenWithStaleNPM(t *testing.T) {
	staleLock := `{
  "version": "5",
  "specifiers": {
    "npm:foo@^1.0.0": "1.0.0"
  },
  "npm": {
    "foo@1.0.0": {}
  },
  "git": {
    "github.com/acme/greet@git:v1.0.0": {
      "version": "1.0.0",
      "repo": "https://github.com/acme/greet.git",
      "tag": "v1.0.0",
      "commit": "1000000000000000000000000000000000000001",
      "hash": "h1:caOGQlPuBmA1S7QfQgUJgrWodWlyO4CHE31rIRA23Ao="
    }
  }
}
`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))

	_, _, err := client.Resolve(ctx, []string{"github.com/acme/greet@git:v1.0.0"}, []byte(staleLock), true)

	assert.ErrorContains(t, err, `no longer declared: ["npm:foo@^1.0.0"]`)
}

func testSingleFilePack(tb testing.TB, filename, content string) (pack []byte, commitSHA string) {
	tb.Helper()
	return testMultiFilePack(tb, map[string]string{filename: content}, time.Unix(0, 0))
}

func TestClient_Resolve_GitRejectsAliasAndNameMismatch(t *testing.T) {
	pack, commit := testSingleFilePack(t, "package.json", `{"name":"wrong-name","exports":"./index.js"}`)
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/acme/greet.git/info/refs":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			if _, err := w.Write([]byte(pkt("# service=git-upload-pack\n") + "0000" + pkt(commit+" refs/tags/v1.0.0\n") + "0000")); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case "/acme/greet.git/git-upload-pack":
			var resp bytes.Buffer
			resp.WriteString(pkt("NAK\n"))
			resp.WriteString(pkt("\x01" + string(pack)))
			resp.WriteString("0000")
			if _, err := w.Write(resp.Bytes()); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	tests := map[string]struct {
		req     string
		wantErr string
	}{
		"alias":         {req: "greet@github:acme/greet#v1.0.0", wantErr: `"github.com/acme/greet": "git:v1.0.0"`},
		"name mismatch": {req: "github.com/acme/greet@git:v1.0.0", wantErr: `declares "name": "wrong-name", want "github.com/acme/greet"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))
			client.EnableGit(ghpkg.NewSource(map[string]string{"github.com": srv.URL}, srv.Client()))

			_, _, err := client.Resolve(ctx, []string{tt.req}, nil, false)

			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestClient_Fetch_PathConflict(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))
	tree := t.TempDir() + "/tree"

	err := client.Fetch(ctx, t.TempDir(), tree, []Package{
		{ID: "github.com@1.0.0", Name: "github.com", Version: "1.0.0"},
		{ID: "github.com/acme/greet@1.0.0", Name: "github.com/acme/greet", Version: "1.0.0", Dist: struct {
			Tarball   string `json:"tarball"`
			Integrity string `json:"integrity"`
		}{Integrity: "h1:abc="}},
	})

	assert.ErrorContains(t, err, "package path conflict")
}

func testMultiFilePack(tb testing.TB, files map[string]string, committed time.Time) (pack []byte, commitSHA string) {
	tb.Helper()
	type treeItem struct {
		mode string
		name string
		sha  string
	}
	type dirNode struct {
		subdirs map[string]*dirNode
		files   map[string][]byte
	}
	root := &dirNode{subdirs: map[string]*dirNode{}, files: map[string][]byte{}}
	for p, content := range files {
		parts := strings.Split(p, "/")
		cur := root
		for _, seg := range parts[:len(parts)-1] {
			if cur.subdirs[seg] == nil {
				cur.subdirs[seg] = &dirNode{subdirs: map[string]*dirNode{}, files: map[string][]byte{}}
			}
			cur = cur.subdirs[seg]
		}
		cur.files[parts[len(parts)-1]] = []byte(content)
	}

	type rawObj struct {
		typ  uint8
		data []byte
	}
	var objs []rawObj
	hashObj := func(typ uint8, data []byte) string {
		names := map[uint8]string{1: "commit", 2: "tree", 3: "blob"}
		h := sha1.New()
		h.Write([]byte(names[typ] + " " + fmt.Sprintf("%d", len(data)) + "\x00"))
		h.Write(data)
		return hex.EncodeToString(h.Sum(nil))
	}
	var buildTree func(n *dirNode) string
	buildTree = func(n *dirNode) string {
		var items []treeItem
		for name, content := range n.files {
			objs = append(objs, rawObj{typ: 3, data: content})
			items = append(items, treeItem{mode: "100644", name: name, sha: hashObj(3, content)})
		}
		for name, sub := range n.subdirs {
			items = append(items, treeItem{mode: "40000", name: name, sha: buildTree(sub)})
		}
		slices.SortFunc(items, func(a, b treeItem) int {
			ka, kb := a.name, b.name
			if a.mode == "40000" {
				ka += "/"
			}
			if b.mode == "40000" {
				kb += "/"
			}
			return strings.Compare(ka, kb)
		})
		var buf bytes.Buffer
		for _, it := range items {
			buf.WriteString(it.mode + " " + it.name)
			buf.WriteByte(0)
			raw, err := hex.DecodeString(it.sha)
			require.NoError(tb, err)
			buf.Write(raw)
		}
		data := buf.Bytes()
		objs = append(objs, rawObj{typ: 2, data: data})
		return hashObj(2, data)
	}
	treeSHA := buildTree(root)
	commitData := []byte(fmt.Sprintf("tree %s\nauthor A <a@example.com> 0 +0000\ncommitter A <a@example.com> %d +0000\n\ninit\n", treeSHA, committed.Unix()))
	commitSHA = hashObj(1, commitData)
	objs = append(objs, rawObj{typ: 1, data: commitData})

	var buf bytes.Buffer
	buf.WriteString("PACK")
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[0:4], 2)
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(objs)))
	buf.Write(hdr[:])
	for _, o := range objs {
		sz := len(o.data)
		b := (o.typ << 4) | byte(sz&0x0f)
		sz >>= 4
		for sz > 0 {
			buf.WriteByte(b | 0x80)
			b = byte(sz & 0x7f)
			sz >>= 7
		}
		buf.WriteByte(b)
		zw := zlib.NewWriter(&buf)
		_, err := zw.Write(o.data)
		require.NoError(tb, err)
		require.NoError(tb, zw.Close())
	}
	sum := sha1.Sum(buf.Bytes())
	buf.Write(sum[:])
	return buf.Bytes(), commitSHA
}

func TestClient_ResolveAndFetch_GitMonorepoSubdirs(t *testing.T) {
	pack, commit := testMultiFilePack(t, map[string]string{
		"packages/a/package.json": `{"name":"github.com/acme/mono/packages/a","version":"1.0.0","exports":"./index.js"}`,
		"packages/a/index.js":     "export const a = 1;\n",
		"packages/b/package.json": `{"name":"github.com/acme/mono/packages/b","version":"2.0.0","exports":"./index.js"}`,
		"packages/b/index.js":     "export const b = 2;\n",
	}, time.Unix(0, 0))
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/acme/mono.git/info/refs":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			body := pkt("# service=git-upload-pack\n") + "0000" +
				pkt(commit+" refs/tags/packages/a/v1.0.0\n") +
				pkt(commit+" refs/tags/packages/b/v2.0.0\n") + "0000"
			if _, err := w.Write([]byte(body)); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case "/acme/mono.git/git-upload-pack":
			var resp bytes.Buffer
			resp.WriteString(pkt("NAK\n"))
			resp.WriteString(pkt("\x01" + string(pack)))
			resp.WriteString("0000")
			if _, err := w.Write(resp.Bytes()); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))
	client.EnableGit(ghpkg.NewSource(map[string]string{"github.com": srv.URL}, srv.Client()))

	reqs := []string{
		"github.com/acme/mono/packages/a@git:^1.0.0",
		"github.com/acme/mono/packages/b@git:^2.0.0",
	}
	pkgs, lock, err := client.Resolve(ctx, reqs, nil, false)
	require.NoError(t, err)
	require.Len(t, pkgs, 2)
	assert.Equal(t, "packages/a", pkgs[0].Git.Subdir)
	assert.Equal(t, "packages/b", pkgs[1].Git.Subdir)
	assert.Contains(t, string(lock), `"subdir": "packages/a"`)
	assert.Contains(t, string(lock), `"subdir": "packages/b"`)

	// Frozen resolve succeeds from lock without hitting network.
	frozenPkgs, _, err := client.Resolve(ctx, reqs, lock, true)
	require.NoError(t, err)
	assert.Equal(t, pkgs, frozenPkgs)

	// Fetch unpacks both sibling packages cleanly into pkgDir.
	cacheDir := t.TempDir()
	pkgDir := filepath.Join(t.TempDir(), "pkgs")
	require.NoError(t, client.Fetch(ctx, cacheDir, pkgDir, frozenPkgs))

	gotA, err := os.ReadFile(filepath.Join(pkgDir, "github.com", "acme", "mono", "packages", "a", "index.js"))
	require.NoError(t, err)
	assert.Equal(t, "export const a = 1;\n", string(gotA))

	gotB, err := os.ReadFile(filepath.Join(pkgDir, "github.com", "acme", "mono", "packages", "b", "index.js"))
	require.NoError(t, err)
	assert.Equal(t, "export const b = 2;\n", string(gotB))

	// Tampering with subdir in js.lock fails hash check on fetch.
	tampered := bytes.ReplaceAll(lock, []byte(`"subdir": "packages/a"`), []byte(`"subdir": "packages/b"`))
	tamperedPkgs, _, err := client.Resolve(ctx, reqs, tampered, true)
	require.NoError(t, err)
	err = client.Fetch(ctx, t.TempDir(), filepath.Join(t.TempDir(), "tampered"), tamperedPkgs)
	assert.ErrorContains(t, err, "are not those js.lock recorded")
}

func TestClient_Resolve_GitMinAge(t *testing.T) {
	manifest := func(v string) map[string]string {
		return map[string]string{
			"package.json": `{"name":"github.com/acme/greet","version":"` + v + `","exports":"./index.js"}`,
			"index.js":     "export const v = \"" + v + "\";\n",
		}
	}
	oldPack, oldCommit := testMultiFilePack(t, manifest("1.0.0"), time.Now().Add(-48*time.Hour))
	newPack, newCommit := testMultiFilePack(t, manifest("1.1.0"), time.Now())
	packs := map[string][]byte{oldCommit: oldPack, newCommit: newPack}
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		switch r.URL.Path {
		case "/acme/greet.git/info/refs":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			body = []byte(pkt("# service=git-upload-pack\n") + "0000" +
				pkt(oldCommit+" refs/tags/v1.0.0\n") + pkt(newCommit+" refs/tags/v1.1.0\n") + "0000")
		case "/acme/greet.git/git-upload-pack":
			req, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			_, rest, _ := strings.Cut(string(req), "want ")
			body = []byte(pkt("NAK\n") + pkt("\x01"+string(packs[rest[:40]])) + "0000")
		default:
			http.NotFound(w, r)
			return
		}
		_, err := w.Write(body)
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)

	tests := map[string]struct {
		req         string
		minAge      time.Duration
		wantVersion string
		wantErr     string
	}{
		"newest too new: the one before": {req: "git:^1.0.0", minAge: 24 * time.Hour, wantVersion: "1.0.0"},
		"min-age 0: the newest":          {req: "git:^1.0.0", minAge: 0, wantVersion: "1.1.0"},
		"only tag in range too new": {
			req: "git:^1.1.0", minAge: 24 * time.Hour,
			wantErr: "no tag in the range, but for v1.1.0, made less than -min-age 24h0m0s ago",
		},
		"pinned tag too new": {
			req: "git:v1.1.0", minAge: 24 * time.Hour,
			wantErr: "github.com/acme/greet: v1.1.0 made less than -min-age 24h0m0s ago",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			client := NewClient(Registries{}, tt.minAge, slog.New(slog.DiscardHandler))
			client.EnableGit(ghpkg.NewSource(map[string]string{"github.com": srv.URL}, srv.Client()))

			pkgs, _, err := client.Resolve(ctx, []string{"github.com/acme/greet@" + tt.req}, nil, false)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, pkgs, 1)
			assert.Equal(t, tt.wantVersion, pkgs[0].Version)
		})
	}
}
