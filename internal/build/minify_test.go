package build

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testMinifySource = `/*! a | MIT */ "use strict"; if (process.env.NODE_ENV !== "production") { exports.debug = true; } exports.answer = 42;`

// fakeTree stands for a package file in the tree: it counts the reads of it.
type fakeTree struct {
	source []byte
	reads  int
}

func (f *fakeTree) read() ([]byte, error) {
	f.reads++
	return f.source, nil
}

// minifyFile minifies a@1.0.0/index.js, with the hash hash, as one build
// does: with a minifier of its own, which keeps what it minified at the end.
func minifyFile(t *testing.T, m *minifier, hash string, tree *fakeTree) string {
	t.Helper()
	code, legal, err := m.packageFile("a@1.0.0/index.js", hash, api.FormatCommonJS, true, tree.read)
	require.NoError(t, err)
	assert.Equal(t, []string{"/*! a | MIT */"}, legal, "the legal comments, apart from the code")
	m.keep()
	return string(code)
}

func TestMinifier_PackageFile(t *testing.T) {
	uncached, _, err := (&minifier{}).packageFile("a@1.0.0/index.js", "sha384-a", api.FormatCommonJS, true, (&fakeTree{source: []byte(testMinifySource)}).read)
	require.NoError(t, err)
	pack := filepath.Join(t.TempDir(), "minified", "app.pack")

	code := minifyFile(t, &minifier{pack: pack, esbuild: "v1"}, "sha384-a", &fakeTree{source: []byte(testMinifySource)})

	assert.Equal(t, string(uncached), code, "keeping it changes nothing")
	assert.FileExists(t, pack)
}

func TestMinifier_PackageFile_FoldsBranches(t *testing.T) {
	const nodeEnv = `if (process.env.NODE_ENV !== "production") { exports.dropped = 1; } exports.kept = 1;`
	const solidServer = `if (typeof __SOLID_SERVER_COMPONENTS__ !== "undefined" && __SOLID_SERVER_COMPONENTS__) { exports.dropped = 1; } exports.kept = 1;`
	tests := map[string]struct {
		plugins        []string
		source         string
		serverCodeKept bool
	}{
		"development code":                   {source: nodeEnv},
		"Solid server components with solid": {plugins: []string{"solid"}, source: solidServer},
		"Solid server components without":    {source: solidServer, serverCodeKept: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m := &minifier{define: importmap.Defines(tt.plugins)}

			code, _, err := m.packageFile("a@1.0.0/index.js", "sha384-a", api.FormatCommonJS, true, (&fakeTree{source: []byte(tt.source)}).read)

			require.NoError(t, err)
			assert.Contains(t, string(code), "kept")
			assert.Equal(t, tt.serverCodeKept, strings.Contains(string(code), "dropped"), "a branch only a server runs folds only when the app's runtime says so")
		})
	}
}

func TestMinifier_PackageFile_Kept(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "app.pack")
	first := minifyFile(t, &minifier{pack: pack, esbuild: "v1"}, "sha384-a", &fakeTree{source: []byte(testMinifySource)})
	changed := []byte(`exports.answer = 43;`)
	tests := map[string]struct {
		m         *minifier
		hash      string
		wantReads int
	}{
		"same file and hash": {m: &minifier{pack: pack, esbuild: "v1"}, hash: "sha384-a", wantReads: 0},
		"another hash":       {m: &minifier{pack: pack, esbuild: "v1"}, hash: "sha384-b", wantReads: 1},
		"another esbuild":    {m: &minifier{pack: pack, esbuild: "v2"}, hash: "sha384-a", wantReads: 1},
		"no esbuild":         {m: &minifier{pack: pack}, hash: "sha384-a", wantReads: 1},
		"no pack":            {m: &minifier{esbuild: "v1"}, hash: "sha384-a", wantReads: 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tree := &fakeTree{source: changed}

			code, legal, err := tt.m.packageFile("a@1.0.0/index.js", tt.hash, api.FormatCommonJS, true, tree.read)

			require.NoError(t, err)
			assert.Equal(t, tt.wantReads, tree.reads)
			if tt.wantReads == 0 {
				assert.Equal(t, first, string(code), "the pack's code, minified from the file with that hash")
				assert.Equal(t, []string{"/*! a | MIT */"}, legal, "and its legal comments")
			} else {
				assert.Contains(t, string(code), "43", "minified from the file in the tree")
			}
		})
	}
}

func TestMinifier_PackageFile_OtherFormat(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "app.pack")
	minifyFile(t, &minifier{pack: pack, esbuild: "v1"}, "sha384-a", &fakeTree{source: []byte(testMinifySource)})

	tests := map[string]struct {
		format     api.Format
		whitespace bool
	}{
		"another format":     {format: api.FormatESModule, whitespace: true},
		"whitespace left in": {format: api.FormatCommonJS, whitespace: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tree := &fakeTree{source: []byte(testMinifySource)}

			_, _, err := (&minifier{pack: pack, esbuild: "v1"}).packageFile("a@1.0.0/index.js", "sha384-a", tt.format, tt.whitespace, tree.read)

			require.NoError(t, err)
			assert.Equal(t, 1, tree.reads, "other options are another entry")
		})
	}
}

// What the tree fails to give, such as a file that does not have its hash,
// is not minified, and not kept.
func TestMinifier_PackageFile_SourceError(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "app.pack")
	m := &minifier{pack: pack, esbuild: "v1"}

	_, _, err := m.packageFile("a@1.0.0/index.js", "sha384-a", api.FormatCommonJS, true, func() ([]byte, error) {
		return nil, errors.New("does not match")
	})
	m.keep()

	assert.ErrorContains(t, err, "does not match")
	assert.NoFileExists(t, pack)
}

func TestMinifier_PackageFile_NotScript(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "app.pack")
	m := &minifier{pack: pack, esbuild: "v1"}
	tree := &fakeTree{source: []byte(`{"a": 1}`)}

	code, _, err := m.packageFile("a@1.0.0/data.json", "sha384-a", api.FormatESModule, true, tree.read)
	m.keep()

	require.NoError(t, err)
	assert.Equal(t, `{"a": 1}`, string(code), "copied as it is")
	assert.NoFileExists(t, pack, "the tree has it as it is")
}

func TestMinifier_Minify(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "app.pack")
	m := &minifier{pack: pack, esbuild: "v1"}
	first, _, err := m.minify("a@1.0.0/index.js", []byte(testMinifySource), api.FormatESModule)
	require.NoError(t, err)
	m.keep()
	tests := map[string]struct {
		source string
		kept   bool
	}{
		"same source":    {source: testMinifySource, kept: true},
		"another source": {source: testMinifySource + " ", kept: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			again := &minifier{pack: pack, esbuild: "v1"}

			code, _, err := again.minify("a@1.0.0/index.js", []byte(tt.source), api.FormatESModule)

			require.NoError(t, err)
			assert.Equal(t, string(first), string(code))
			assert.Equal(t, !tt.kept, again.minified)
		})
	}
}

func TestMinifier_Keep(t *testing.T) {
	tests := map[string]struct {
		second    []string // the hashes the second build minifies
		wantReads int      // of B's in the third
	}{
		"nothing minified keeps the pack": {second: []string{"sha384-a"}, wantReads: 0},
		"a new file drops what is unused": {second: []string{"sha384-a", "sha384-c"}, wantReads: 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			pack := filepath.Join(t.TempDir(), "app.pack")
			build := func(hashes ...string) int {
				m, tree := &minifier{pack: pack, esbuild: "v1"}, &fakeTree{source: []byte(testMinifySource)}
				for _, hash := range hashes {
					_, _, err := m.packageFile("a@1.0.0/index.js", hash, api.FormatCommonJS, true, tree.read)
					require.NoError(t, err)
				}
				m.keep()
				return tree.reads
			}
			build("sha384-a", "sha384-b")
			build(tt.second...)

			reads := build("sha384-a", "sha384-b")

			assert.Equal(t, tt.wantReads, reads)
		})
	}
}

func TestMinifier_PackageFile_BrokenPack(t *testing.T) {
	dir := t.TempDir()
	whole := filepath.Join(dir, "whole.pack")
	want := minifyFile(t, &minifier{pack: whole, esbuild: "v1"}, "sha384-a", &fakeTree{source: []byte(testMinifySource)})
	data, err := os.ReadFile(whole)
	require.NoError(t, err)
	changed := append([]byte(nil), data...)
	changed[len(changed)-2] ^= 1 // a byte of the code
	header := len(minifiedHeader) + 1 + 64 + 1
	tests := map[string][]byte{
		"a byte changed": changed,
		"cut short":      data[:len(data)-1],
		"another header": append([]byte("udone minified 1"), data[len(minifiedHeader):]...),
		"no hash":        append([]byte(minifiedHeader+"\n"), data[header:]...),
		"no length":      withHash(minifiedHeader, "abc\nfirst"),
		"too long":       withHash(minifiedHeader, "abc 99\nfirst"),
		"empty":          {},
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			pack := filepath.Join(dir, name+".pack")
			require.NoError(t, os.WriteFile(pack, content, 0o644))
			tree := &fakeTree{source: []byte(testMinifySource)}

			code := minifyFile(t, &minifier{pack: pack, esbuild: "v1"}, "sha384-a", tree)

			assert.Equal(t, 1, tree.reads, "a pack that is not whole is not read")
			assert.Equal(t, want, code)
			assert.NotNil(t, readPack(pack, minifiedHeader), "written again whole")
		})
	}
}

// withHash is a pack of body, with header and its hash.
func withHash(header, body string) []byte {
	sum := sha256.Sum256([]byte(body))
	return []byte(header + " " + hex.EncodeToString(sum[:]) + "\n" + body)
}

// hostedTree is a tree of one package file, which the record made names,
// and a pack that keeps it minified, as hostPackages first wrote them.
func hostedTree(t *testing.T) (file, pack string, made *importmap.Map, first *hostedPackages) {
	t.Helper()
	tree := t.TempDir()
	file = filepath.Join(tree, "a", "index.js")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
	require.NoError(t, os.WriteFile(file, []byte(`export const answer = 42;`), 0o644))
	made = &importmap.Map{
		Imports:   map[string]string{"a": "a@1.0.0/index.js"},
		Integrity: map[string]string{"a@1.0.0/index.js": importmap.Integrity([]byte(`export const answer = 42;`))},
	}
	pack = filepath.Join(t.TempDir(), "app.pack")
	m := &minifier{pack: pack, esbuild: "v1"}
	first, err := hostPackages(t.Context(), tree, m, made, nil)
	require.NoError(t, err)
	m.keep()
	return file, pack, made, first
}

// A file in the tree that changed after the pack kept it minified does not
// reach the output: the pack's code is that of the file the record names.
func TestHostPackages_Kept(t *testing.T) {
	file, pack, made, first := hostedTree(t)
	require.NoError(t, os.WriteFile(file, []byte(`export const answer = 43;`), 0o644))

	again, err := hostPackages(t.Context(), filepath.Dir(filepath.Dir(file)), &minifier{pack: pack, esbuild: "v1"}, made, nil)

	require.NoError(t, err)
	assert.Equal(t, first.codes, again.codes)
	assert.Equal(t, first.dir, again.dir)
}

func TestHostPackages_Kept_OtherHash(t *testing.T) {
	file, pack, made, _ := hostedTree(t)
	made.Integrity["a@1.0.0/index.js"] = importmap.Integrity([]byte(`export const answer = 43;`))

	_, err := hostPackages(t.Context(), filepath.Dir(filepath.Dir(file)), &minifier{pack: pack, esbuild: "v1"}, made, nil)

	assert.ErrorContains(t, err, "a@1.0.0/index.js in the cache does not match js.importmap.json", "another hash reads the file, which must have it")
}
