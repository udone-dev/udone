package ghpkg

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/wasm/wasmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSpec(t *testing.T) {
	tests := map[string]struct {
		name, declared string
		want           Spec
		wantString     string
		wantErr        string
	}{
		"canonical caret":         {name: "github.com/acme/greet", declared: "git:^1.2.0", want: Spec{Host: "github.com", Path: "acme/greet", Range: "^1.2.0"}, wantString: "git:^1.2.0"},
		"canonical tilde":         {name: "github.com/acme/greet", declared: "git:~1.2.0", want: Spec{Host: "github.com", Path: "acme/greet", Range: "~1.2.0"}, wantString: "git:~1.2.0"},
		"canonical gte":           {name: "github.com/acme/greet", declared: "git:>=1.2.0", want: Spec{Host: "github.com", Path: "acme/greet", Range: ">=1.2.0"}, wantString: "git:>=1.2.0"},
		"canonical star":          {name: "github.com/acme/greet", declared: "git:*", want: Spec{Host: "github.com", Path: "acme/greet", Range: "*"}, wantString: "git:*"},
		"canonical exact num":     {name: "github.com/acme/greet", declared: "git:1.2.0", want: Spec{Host: "github.com", Path: "acme/greet", Range: "1.2.0"}, wantString: "git:1.2.0"},
		"canonical tag":           {name: "github.com/acme/greet", declared: "git:v1.2.0", want: Spec{Host: "github.com", Path: "acme/greet", Tag: "v1.2.0"}, wantString: "git:v1.2.0"},
		"canonical prerelease":    {name: "github.com/acme/greet", declared: "git:v1.2.0-rc.1", want: Spec{Host: "github.com", Path: "acme/greet", Tag: "v1.2.0-rc.1"}, wantString: "git:v1.2.0-rc.1"},
		"gitlab nested":           {name: "gitlab.com/org/team/repo", declared: "git:^1.0.0", want: Spec{Host: "gitlab.com", Path: "org/team/repo", Range: "^1.0.0"}, wantString: "git:^1.0.0"},
		"self-hosted":             {name: "git.example.com/team/internal", declared: "git:v2.0.0", want: Spec{Host: "git.example.com", Path: "team/internal", Tag: "v2.0.0"}, wantString: "git:v2.0.0"},
		"localhost host":          {name: "localhost/team/repo", declared: "git:v1.0.0", want: Spec{Host: "localhost", Path: "team/repo", Tag: "v1.0.0"}, wantString: "git:v1.0.0"},
		"legacy github":           {name: "greet", declared: "github:acme/greet#v1.2.0", wantErr: `"github.com/acme/greet": "git:v1.2.0"`},
		"legacy github matching":  {name: "github.com/acme/greet", declared: "github:acme/greet#v1.2.0", wantErr: `"github.com/acme/greet": "git:v1.2.0"`},
		"legacy git+https":        {name: "greet", declared: "git+https://github.com/acme/greet.git#semver:^1.2.0", wantErr: `"github.com/acme/greet": "git:^1.2.0"`},
		"legacy gitlab":           {name: "gitlab.com/org/team/repo", declared: "gitlab:org/team/repo#semver:^1.0.0", wantErr: `"gitlab.com/org/team/repo": "git:^1.0.0"`},
		"legacy github shorthand": {name: "acme/greet", declared: "github:^1.2.0", wantErr: `"github.com/acme/greet": "git:^1.2.0"`},
		"non-canonical key":       {name: "greet", declared: "git:^1.2.0", wantErr: "canonical host/path name"},
		"trailing .git":           {name: "github.com/acme/greet.git", declared: "git:^1.2.0", wantErr: "canonical host/path name"},
		"traversal":               {name: "github.com/../etc", declared: "git:^1.2.0", wantErr: "canonical host/path name"},
		"branch rejected":         {name: "github.com/acme/greet", declared: "git:main", wantErr: "a branch is not a version"},
		"empty ref":               {name: "github.com/acme/greet", declared: "git:", wantErr: "a branch is not a version"},
		"no hash":                 {name: "github.com/acme/greet", declared: "github:acme/greet", wantErr: `declare a git package as "<host>/<path>": "git:<version>"`},
		"range unread":            {name: "github.com/acme/greet", declared: "git:^1.0.0 || ^2.0.0", wantErr: "only ^x.y.z"},
		"semver range unread":     {name: "github.com/acme/greet", declared: "git:semver:1.x || 2", wantErr: "only ^x.y.z"},
		"npm dependency":          {name: "greet", declared: "^1.2.0", wantErr: `declare a git package as "<host>/<path>": "git:<version>"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := ParseSpec(tt.name, tt.declared)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantString, got.String())
		})
	}
}

func TestSpec_Pick(t *testing.T) {
	tags := map[string]string{
		"v0.9.0": "c09", "v1.0.0": "c100", "v1.1.0": "c110", "v1.1.5": "c115", "v1.2.0-rc.1": "crc",
		"v2.0.0": "c200", "latest": "cl", "v1.3": "c13",
	}
	tests := map[string]struct {
		declared string
		tag      string
		ref      TagRef
		want     string
		wantErr  string
	}{
		"exact tag":               {declared: "git:v1.1.0", tag: "v1.1.0", ref: TagRef{RefSHA: "c110", CommitSHA: "c110"}, want: "1.1.0"},
		"exact numeric":           {declared: "git:1.1.0", tag: "v1.1.0", ref: TagRef{RefSHA: "c110", CommitSHA: "c110"}, want: "1.1.0"},
		"caret: newest of 1":      {declared: "git:^1.0.0", tag: "v1.1.5", ref: TagRef{RefSHA: "c115", CommitSHA: "c115"}, want: "1.1.5"},
		"tilde":                   {declared: "git:~1.0.0", tag: "v1.0.0", ref: TagRef{RefSHA: "c100", CommitSHA: "c100"}, want: "1.0.0"},
		"caret below 1":           {declared: "git:^0.9.0", tag: "v0.9.0", ref: TagRef{RefSHA: "c09", CommitSHA: "c09"}, want: "0.9.0"},
		"any":                     {declared: "git:*", tag: "v2.0.0", ref: TagRef{RefSHA: "c200", CommitSHA: "c200"}, want: "2.0.0"},
		"exact prerelease by tag": {declared: "git:v1.2.0-rc.1", tag: "v1.2.0-rc.1", ref: TagRef{RefSHA: "crc", CommitSHA: "crc"}, want: "1.2.0-rc.1"},
		"no such tag":             {declared: "git:v9.0.0", wantErr: "no tag v9.0.0"},
		"none in range":           {declared: "git:^3.0.0", wantErr: "no tag in the range"},
	}
	tagRefs := make(map[string]TagRef, len(tags))
	for k, v := range tags {
		tagRefs[k] = TagRef{RefSHA: v, CommitSHA: v}
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			spec, err := ParseSpec("github.com/a/b", tt.declared)
			require.NoError(t, err)

			tag, ref, version, err := spec.Pick(tagRefs, "")

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.tag, tag)
			assert.Equal(t, tt.ref, ref)
			assert.Equal(t, tt.want, version)
		})
	}
}

func TestSource_RepoURL(t *testing.T) {
	src := NewSource(map[string]string{"github.com": "http://127.0.0.1:9000/"}, nil)
	assert.Equal(t, "http://127.0.0.1:9000/udone-dev/synctest.git", src.RepoURL(Spec{Host: "github.com", Path: "udone-dev/synctest"}))
	assert.Equal(t, "https://gitlab.com/org/team/repo.git", src.RepoURL(Spec{Host: "gitlab.com", Path: "org/team/repo"}))
	assert.Equal(t, "https://git.example.com/team/internal.git", src.RepoURL(Spec{Host: "git.example.com", Path: "team/internal"}))
}

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

func TestParseRefs(t *testing.T) {
	sha := func(c byte) string { return string(bytes.Repeat([]byte{c}, 40)) }
	body := pkt("# service=git-upload-pack\n") + "0000" +
		pkt(sha('a')+" HEAD\x00multi_ack symref=HEAD:refs/heads/main\n") +
		pkt(sha('b')+" refs/heads/main\n") +
		pkt(sha('c')+" refs/tags/v1.0.0\n") + // an annotated tag's object
		pkt(sha('d')+" refs/tags/v1.0.0^{}\n") + // and its commit
		pkt(sha('e')+" refs/tags/v1.1.0\n") + // a lightweight tag
		"0000"

	tags, err := parseRefs([]byte(body))

	require.NoError(t, err)
	assert.Equal(t, map[string]TagRef{
		"v1.0.0": {RefSHA: sha('c'), CommitSHA: sha('d')},
		"v1.1.0": {RefSHA: sha('e'), CommitSHA: sha('e')},
	}, tags)
}

func TestParseRefs_NotGit(t *testing.T) {
	for _, body := range []string{"<!doctype html>", "0000"} {
		_, err := parseRefs([]byte(body))
		assert.ErrorContains(t, err, "not a git advertisement")
	}
}

type packInput struct {
	typ     objType
	data    []byte
	baseOff int
	baseSHA string
}

func encodePackHeader(typ objType, size int) []byte {
	var out []byte
	b := byte((uint8(typ) << 4) | uint8(size&0x0f))
	size >>= 4
	for size > 0 {
		b |= 0x80
		out = append(out, b)
		b = byte(size & 0x7f)
		size >>= 7
	}
	out = append(out, b)
	return out
}

func encodeOfsDelta(rel int) []byte {
	var chunks []byte
	chunks = append(chunks, byte(rel&0x7f))
	rel >>= 7
	for rel > 0 {
		rel--
		chunks = append(chunks, byte(0x80|(rel&0x7f)))
		rel >>= 7
	}
	slices.Reverse(chunks)
	return chunks
}

func buildPackFromEntries(tb testing.TB, entries []packInput) []byte {
	tb.Helper()
	var buf bytes.Buffer
	buf.WriteString("PACK")
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[0:4], 2)
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(entries)))
	buf.Write(hdr[:])

	offsets := make([]int, len(entries))
	for i, e := range entries {
		offsets[i] = buf.Len()
		rawLen := len(e.data)
		buf.Write(encodePackHeader(e.typ, rawLen))
		switch e.typ {
		case objOfsDelta:
			rel := offsets[i] - offsets[e.baseOff]
			buf.Write(encodeOfsDelta(rel))
		case objRefDelta:
			rawSHA, err := hex.DecodeString(e.baseSHA)
			require.NoError(tb, err)
			buf.Write(rawSHA)
		}
		zw := zlib.NewWriter(&buf)
		_, err := zw.Write(e.data)
		require.NoError(tb, err)
		require.NoError(tb, zw.Close())
	}
	sum := sha1.Sum(buf.Bytes())
	buf.Write(sum[:])
	return buf.Bytes()
}

type treeNode struct {
	mode string
	name string
	sha  string
}

func buildTreeData(tb testing.TB, entries []treeNode) []byte {
	tb.Helper()
	var b bytes.Buffer
	for _, e := range entries {
		b.WriteString(e.mode)
		b.WriteByte(' ')
		b.WriteString(e.name)
		b.WriteByte(0)
		raw, err := hex.DecodeString(e.sha)
		require.NoError(tb, err)
		b.Write(raw)
	}
	return b.Bytes()
}

func buildRepoPack(tb testing.TB, files map[string]string, annotated bool) (pack []byte, wantSHA, commitSHA string) {
	tb.Helper()
	var inputs []packInput

	type dirTree struct {
		dirs  map[string]*dirTree
		files map[string]string // leaf name -> blob sha
	}
	root := &dirTree{dirs: map[string]*dirTree{}, files: map[string]string{}}
	for _, full := range slices.Sorted(maps.Keys(files)) {
		blob := []byte(files[full])
		inputs = append(inputs, packInput{typ: objBlob, data: blob})
		sha := hashObject(objBlob, blob)
		parts := strings.Split(full, "/")
		cur := root
		for _, d := range parts[:len(parts)-1] {
			if cur.dirs[d] == nil {
				cur.dirs[d] = &dirTree{dirs: map[string]*dirTree{}, files: map[string]string{}}
			}
			cur = cur.dirs[d]
		}
		cur.files[parts[len(parts)-1]] = sha
	}

	var emitTree func(t *dirTree) string
	emitTree = func(t *dirTree) string {
		var nodes []treeNode
		for _, name := range slices.Sorted(maps.Keys(t.files)) {
			nodes = append(nodes, treeNode{mode: "100644", name: name, sha: t.files[name]})
		}
		for _, name := range slices.Sorted(maps.Keys(t.dirs)) {
			subSHA := emitTree(t.dirs[name])
			nodes = append(nodes, treeNode{mode: "40000", name: name, sha: subSHA})
		}
		data := buildTreeData(tb, nodes)
		inputs = append(inputs, packInput{typ: objTree, data: data})
		return hashObject(objTree, data)
	}

	rootTreeSHA := emitTree(root)
	commitData := []byte("tree " + rootTreeSHA + "\nauthor A <a@example.com> 0 +0000\ncommitter A <a@example.com> 0 +0000\n\ninit\n")
	inputs = append(inputs, packInput{typ: objCommit, data: commitData})
	commitSHA = hashObject(objCommit, commitData)
	wantSHA = commitSHA

	if annotated {
		tagData := []byte("object " + commitSHA + "\ntype commit\ntag v1.0.0\ntagger A <a@example.com> 0 +0000\n\nrelease\n")
		inputs = append(inputs, packInput{typ: objTag, data: tagData})
		wantSHA = hashObject(objTag, tagData)
	}
	return buildPackFromEntries(tb, inputs), wantSHA, commitSHA
}

func TestSource_FetchPack(t *testing.T) {
	pack, wantSHA, commitSHA := buildRepoPack(t, map[string]string{"package.json": `{"name":"x"}`}, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sideband/acme/greet.git/git-upload-pack":
			var resp bytes.Buffer
			resp.WriteString(pkt("NAK\n"))
			resp.WriteString(pkt("\x02Counting objects: 3, done.\n"))
			resp.WriteString(pkt("\x01" + string(pack)))
			resp.WriteString("0000")
			if _, err := w.Write(resp.Bytes()); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case "/raw/acme/greet.git/git-upload-pack":
			if _, err := w.Write(pack); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case "/err/acme/greet.git/git-upload-pack":
			if _, err := w.Write([]byte(pkt("\x03forbidden object"))); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	src := NewSource(nil, srv.Client())
	gotSideband, err := src.FetchPack(context.Background(), srv.URL+"/sideband/acme/greet.git", wantSHA)
	require.NoError(t, err)
	assert.Equal(t, pack, gotSideband)

	gotRaw, err := src.FetchPack(context.Background(), srv.URL+"/raw/acme/greet.git", wantSHA)
	require.NoError(t, err)
	assert.Equal(t, pack, gotRaw)

	sum, _, _, err := Hash(gotSideband, wantSHA, commitSHA, "")
	require.NoError(t, err)
	assert.Regexp(t, `^h1:[A-Za-z0-9+/]{43}=$`, sum)

	_, err = src.FetchPack(context.Background(), srv.URL+"/err/acme/greet.git", wantSHA)
	assert.ErrorContains(t, err, "forbidden object")
}

func TestHash(t *testing.T) {
	files := map[string]string{"package.json": `{"name":"x"}`, "src/index.ts": "export const x = 1;\n"}
	packAnnotated, wantAnn, commitAnn := buildRepoPack(t, files, true)
	byTag, manifest, _, err := Hash(packAnnotated, wantAnn, commitAnn, "")
	require.NoError(t, err)

	packLight, wantLight, commitLight := buildRepoPack(t, files, false)
	byCommit, _, _, err := Hash(packLight, wantLight, commitLight, "")
	require.NoError(t, err)

	files["src/index.ts"] = "export const x = 2;\n"
	packChanged, wantCh, commitCh := buildRepoPack(t, files, true)
	changed, _, _, err := Hash(packChanged, wantCh, commitCh, "")
	require.NoError(t, err)

	assert.Equal(t, byTag, byCommit)
	assert.Regexp(t, `^h1:[A-Za-z0-9+/]{43}=$`, byTag)
	assert.NotEqual(t, byTag, changed)
	assert.Equal(t, `{"name":"x"}`, string(manifest))

	_, _, _, err = Hash(packAnnotated, wantAnn, strings.Repeat("0", 40), "")
	assert.ErrorContains(t, err, "tag points to")
}

func TestHash_Deltas(t *testing.T) {
	base := []byte(`{"name":"x","v":1}`)
	target := []byte(`{"name":"x","v":2}`)
	delta := []byte{
		byte(len(base)), byte(len(target)), // base & target varints
		0x80 | 0x10, 16, // copy 16 bytes (`{"name":"x","v":`) from offset 0
		2, '2', '}', // insert `2}`
	}
	blobSHA := hashObject(objBlob, target)
	treeData := buildTreeData(t, []treeNode{{mode: "100644", name: "package.json", sha: blobSHA}})
	treeSHA := hashObject(objTree, treeData)
	commitData := []byte("tree " + treeSHA + "\nauthor A <a@example.com> 0 +0000\ncommitter A <a@example.com> 0 +0000\n\ndelta\n")
	commitSHA := hashObject(objCommit, commitData)

	t.Run("OFS_DELTA", func(t *testing.T) {
		pack := buildPackFromEntries(t, []packInput{
			{typ: objBlob, data: base},
			{typ: objOfsDelta, data: delta, baseOff: 0},
			{typ: objTree, data: treeData},
			{typ: objCommit, data: commitData},
		})
		sum, manifest, _, err := Hash(pack, commitSHA, commitSHA, "")
		require.NoError(t, err)
		assert.Regexp(t, `^h1:`, sum)
		assert.Equal(t, target, manifest)
	})

	t.Run("REF_DELTA", func(t *testing.T) {
		baseSHA := hashObject(objBlob, base)
		pack := buildPackFromEntries(t, []packInput{
			{typ: objRefDelta, data: delta, baseSHA: baseSHA},
			{typ: objBlob, data: base},
			{typ: objTree, data: treeData},
			{typ: objCommit, data: commitData},
		})
		sum, manifest, _, err := Hash(pack, commitSHA, commitSHA, "")
		require.NoError(t, err)
		assert.Regexp(t, `^h1:`, sum)
		assert.Equal(t, target, manifest)
	})
}

func TestHash_UnsafePath(t *testing.T) {
	tests := map[string]struct {
		path string
	}{
		"parent traversal":     {path: "../evil"},
		"nested traversal":     {path: "a/../../evil"},
		"unix absolute":        {path: "/etc/passwd"},
		"backslash traversal":  {path: "a\\..\\..\\evil"},
		"windows drive letter": {path: "C:/evil"},
		"leading dot segment":  {path: "./a"},
		"empty path segment":   {path: "a//b"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			pkg := []byte("{}")
			evil := []byte("x")
			treeData := buildTreeData(t, []treeNode{
				{mode: "100644", name: "package.json", sha: hashObject(objBlob, pkg)},
				{mode: "100644", name: tt.path, sha: hashObject(objBlob, evil)},
			})
			commitData := []byte("tree " + hashObject(objTree, treeData) + "\nauthor A <a@example.com> 0 +0000\ncommitter A <a@example.com> 0 +0000\n\nunsafe\n")
			commitSHA := hashObject(objCommit, commitData)
			pack := buildPackFromEntries(t, []packInput{
				{typ: objBlob, data: pkg},
				{typ: objBlob, data: evil},
				{typ: objTree, data: treeData},
				{typ: objCommit, data: commitData},
			})

			_, _, _, err := Hash(pack, commitSHA, commitSHA, "")

			assert.ErrorContains(t, err, "unsafe path")
		})
	}
}

// Symlinks and submodules are skipped: only regular files are unpacked.
func TestUnpack_SkipsSymlinksAndSubmodules(t *testing.T) {
	pkg := []byte("{}")
	target := []byte("../../..")
	treeData := buildTreeData(t, []treeNode{
		{mode: "120000", name: "link", sha: hashObject(objBlob, target)},
		{mode: "100644", name: "package.json", sha: hashObject(objBlob, pkg)},
		{mode: "160000", name: "submod", sha: strings.Repeat("a", 40)},
	})
	commitData := []byte("tree " + hashObject(objTree, treeData) + "\nauthor A <a@example.com> 0 +0000\ncommitter A <a@example.com> 0 +0000\n\nlinks\n")
	commitSHA := hashObject(objCommit, commitData)
	pack := buildPackFromEntries(t, []packInput{
		{typ: objBlob, data: target},
		{typ: objBlob, data: pkg},
		{typ: objTree, data: treeData},
		{typ: objCommit, data: commitData},
	})
	dir := t.TempDir()

	_, err := Unpack(pack, commitSHA, commitSHA, "", dir)

	require.NoError(t, err)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "package.json", entries[0].Name())
}

// A packfile that unpacks to too much fails, by file, in all, or by count.
func TestHash_Limits(t *testing.T) {
	lim := packLimits{file: 10, unpacked: 20, files: 4}
	tests := map[string]struct {
		files   map[string]string
		wantErr string
	}{
		"one file too big":   {files: map[string]string{"package.json": "{}", "big": strings.Repeat("x", 11)}, wantErr: "big exceeds 10 bytes"},
		"too much in all":    {files: map[string]string{"package.json": "{}", "a": "123456789", "b": "123456789", "c": "123456789"}, wantErr: "more than 20 bytes in all"},
		"too many files":     {files: map[string]string{"package.json": "{}", "a": "", "b": "", "c": "", "d": ""}, wantErr: "more than 4 files"},
		"within every limit": {files: map[string]string{"package.json": "{}", "a": "123456789", "b": "123456789"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			pack, wantSHA, commitSHA := buildRepoPack(t, tt.files, false)
			objs, err := parsePack(pack, defaultLimits)
			require.NoError(t, err)
			_, _, err = extractCommitFiles(objs, wantSHA, commitSHA, "", lim)

			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestPrepare(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"package.json": `{
  "name": "greet",
  "exports": {
    ".": "./src/index.ts",
    "./format": { "browser": "./src/format.ts", "default": "./src/format.ts" },
    "./style.css": "./src/style.css"
  }
}
`,
		"src/index.ts":      "import { shout } from \"./format\";\nimport { a } from \"./a.ts\";\nimport type { T } from \"./t\";\nexport const greet = (n: string): string => shout(n) + a;\nexport type { T };\n",
		"src/format.ts":     "export const shout = (s: string) => s.toUpperCase();\n",
		"src/a.ts":          "export * from \"./deep\";\nexport const a = 1;\n",
		"src/deep/index.ts": "export const d = 1;\n",
		"src/t.ts":          "export type T = number;\n",
		"src/text.ts":       "export const text = 'no import from\"./format\" here';\n",
		"src/index_test.ts": "import \"udone:test\";\n",
		"src/style.css":     "body {}\n",
	})

	require.NoError(t, Prepare(t.Context(), dir, nil))

	manifest := readFile(t, dir, "package.json")
	assert.Equal(t, `{
  "name": "greet",
  "exports": {
    ".": {
      "types": "./src/index.ts",
      "default": "./src/index.js"
    },
    "./format": {
      "types": "./src/format.ts",
      "browser": "./src/format.js",
      "default": "./src/format.js"
    },
    "./style.css": "./src/style.css"
  },
  "type": "module"
}
`, manifest)
	index := readFile(t, dir, "src/index.js")
	assert.Contains(t, index, `from "./format.js"`)
	assert.Contains(t, index, `from "./a.js"`)
	assert.NotContains(t, index, `"./t"`, "a type-only import is gone")
	assert.Contains(t, readFile(t, dir, "src/a.js"), `from "./deep/index.js"`)
	assert.Contains(t, readFile(t, dir, "src/text.js"), `"./format"`, "text in a string is left as it is")
	assert.NoFileExists(t, filepath.Join(dir, "src", "index_test.js"))
}

func TestPrepare_Solid(t *testing.T) {
	files := map[string]string{
		"package.json": `{"exports": "./src/x.tsx", "udone": {"plugins": ["solid"]}}`,
		"src/x.tsx":    "export const X = () => <p>hi</p>;\n",
		"src/util.ts":  "export const u = (n: number): number => n;\n",
	}
	compiled := `import{template as t}from"@solidjs/web";import{u}from"./util";export const X=()=>t("<p>hi")();`

	tests := map[string]struct {
		solid   *fakeCompiler
		wantErr string
	}{
		"compiled by the Solid compiler": {solid: &fakeCompiler{out: compiled}},
		"no Solid compiler":              {wantErr: "a Solid package needs the Solid compiler"},
		"the compiler fails":             {solid: &fakeCompiler{err: errors.New("unexpected token")}, wantErr: "unexpected token"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, files)
			var solid Compiler
			if tt.solid != nil {
				solid = tt.solid
			}

			err := Prepare(t.Context(), dir, solid)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			// The compiler's output, with its relative imports naming the .js.
			assert.Equal(t, strings.Replace(compiled, `"./util"`, `"./util.js"`, 1), readFile(t, dir, "src/x.js"))
			// A .ts file has no JSX: esbuild compiles it, as in any package.
			assert.Contains(t, readFile(t, dir, "src/util.js"), "const u = (n) => n;")
		})
	}
}

// The Solid compiler itself: its output, minified, still has its relative
// imports named by the compiled files.
func TestPrepare_SolidCompiler(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"package.json": `{"exports": "./src/x.tsx", "udone": {"plugins": ["solid"]}}`,
		"src/x.tsx":    "import { u } from \"./util\";\nexport const X = (p: { n: number }) => <p>{u(p.n)}</p>;\n",
		"src/util.ts":  "export const u = (n: number): number => n;\n",
	})

	require.NoError(t, Prepare(t.Context(), dir, wasmtest.Helper(t).Production()))

	x := readFile(t, dir, "src/x.js")
	assert.Contains(t, x, `from"@solidjs/web"`, "JSX compiled by Solid")
	assert.Contains(t, x, `from"./util.js"`)
	assert.NotContains(t, x, "<p>{")
}

func TestCheck(t *testing.T) {
	tests := map[string]struct {
		files      map[string]string
		want       []string
		wantAdvice []string
	}{
		"a good package": {
			files: map[string]string{
				"package.json":      `{"exports": {".": {"types": "./src/index.ts", "default": "./src/index.ts"}}, "peerDependencies": {"react": "*"}, "sideEffects": false}`,
				"src/index.ts":      "import { useState } from \"react\";\nimport \"./side\";\nexport { useState };\n",
				"src/side.ts":       "",
				"src/index.test.ts": "import { expect } from \"vitest\";\n",
			},
		},
		"no exports": {
			files: map[string]string{"package.json": `{"sideEffects": false}`},
			want:  []string{`package.json: no "exports"; name the modules the package offers, such as "exports": "./src/index.ts"`},
		},
		"commonjs": {
			files: map[string]string{"package.json": `{"type": "commonjs", "exports": "./x.cjs", "sideEffects": false}`, "x.cjs": "module.exports = 1;\n"},
			want: []string{
				`package.json: "type": "commonjs"; a package is ES modules only`,
				`exports: "./x.cjs" is CommonJS; a package is ES modules only`,
				`x.cjs: CommonJS; a package is ES modules only`,
			},
		},
		"order of conditions": {
			files: map[string]string{"package.json": `{"exports": {"default": "./x.ts", "types": "./x.ts"}, "sideEffects": false}`, "x.ts": ""},
			want: []string{
				"exports[default]: default is not last, so the conditions after it are never picked",
				"exports[types]: types is not first, so TypeScript may pick another condition",
			},
		},
		"what an app resolves and a package does not": {
			files: map[string]string{
				"package.json": `{"exports": "./x.ts", "sideEffects": false}`,
				"x.ts":         "import \"./x.css\";\nimport { a } from \"@/a\";\nimport { b } from \"/src/b\";\nimport c from \"lodash/get\";\nexport default [a, b, c];\n",
			},
			want: []string{
				`x.ts: imports ./x.css; a module imports no style sheet: name it in "exports" and let the app load it`,
				"x.ts: imports @/a, which resolves only in an app; import it by a relative path",
				"x.ts: imports /src/b, which resolves only in an app; import it by a relative path",
				"x.ts: imports lodash, which package.json's dependencies and peerDependencies do not declare",
			},
		},
		"text in a string is no import": {
			files: map[string]string{
				"package.json": `{"exports": "./x.ts", "sideEffects": false}`,
				"x.ts":         "export function send(c: { send?: () => void }) {\n  if (c.send === undefined) throw new TypeError(\"the channel is only to receive from\");\n  return { type: \"sent\" };\n}\n",
			},
		},
		"imports of a module with a variable named module": {
			files: map[string]string{
				"package.json": `{"exports": "./x.ts", "sideEffects": false}`,
				"x.ts":         "import c from \"lodash\";\nconst module = c;\nexport default module;\n",
			},
			want: []string{"x.ts: imports lodash, which package.json's dependencies and peerDependencies do not declare"},
		},
		"relative import escaping package": {
			files: map[string]string{
				"package.json": `{"exports": "./src/x.ts", "sideEffects": false}`,
				"src/x.ts":     "import { u } from \"../../shared/util\";\nexport default u;\n",
			},
			want: []string{
				"src/x.ts: imports ../../shared/util, which escapes the package directory",
			},
		},
		"relative imports resolve as Prepare compiles them": {
			files: map[string]string{
				"package.json":  `{"exports": "./x.ts", "sideEffects": false}`,
				"x.ts":          "import \"./y.js\";\nimport \"./lib\";\nimport \"./data.json\";\nimport \"./missing\";\nimport \"./gone.js\";\n",
				"y.ts":          "",
				"lib/index.tsx": "",
				"data.json":     "{}",
			},
			want: []string{
				"x.ts: imports ./missing, which is not a file of the package",
				"x.ts: imports ./gone.js, which is not a file of the package",
			},
		},
		"advice for the author": {
			files: map[string]string{
				"package.json": `{"exports": {".": "./dist/x.js", "./y": "./dist/y.js", "./z": {"types": "./dist/z.d.ts", "import": {"default": "./dist/z.js"}}}, "files": ["dist"]}`,
				"dist/x.js":    "",
				"dist/y.js":    "",
				"dist/y.d.ts":  "",
				"dist/z.js":    "",
				"dist/z.d.ts":  "",
			},
			wantAdvice: []string{
				`package.json: no "sideEffects"; say false, or list the files that do something on import, so that apps leave out what they do not use`,
				`package.json: "files" is not read; a git package ships every file committed under its directory`,
				`exports[.]: "./dist/x.js" has no types; add a "types" condition before it, or a .d.ts beside it`,
			},
		},
		"sideEffects of another shape": {
			files: map[string]string{
				"package.json": `{"exports": "./x.ts", "sideEffects": "yes"}`,
				"x.ts":         "",
			},
			wantAdvice: []string{`package.json: "sideEffects" is neither true, false nor a list of files, so it is not read`},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, tt.files)

			got, advice, err := Check(dir)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantAdvice, advice)
		})
	}
}

func TestCommitted(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git binary not found in PATH")
	}
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet")
	write(t, repo, map[string]string{
		"README.md":                "",
		"packages/ui/package.json": "{}",
		"packages/ui/src/a b.ts":   "",
		"packages/ui/untracked.ts": "",
	})
	git("add", "README.md", "packages/ui/package.json", "packages/ui/src/a b.ts")
	// A symbolic link and a submodule, in the index only.
	blob := git("hash-object", "-w", "README.md")
	git("update-index", "--add", "--cacheinfo", "120000,"+blob+",packages/ui/link")
	git("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("a", 40)+",packages/ui/sub")

	got, err := Committed(t.Context(), filepath.Join(repo, "packages", "ui"))

	require.NoError(t, err)
	assert.Equal(t, []string{"package.json", "src/a b.ts"}, got)
}

func write(tb testing.TB, dir string, files map[string]string) {
	tb.Helper()
	for name, content := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(tb, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(tb, os.WriteFile(file, []byte(content), 0o644))
	}
}

func readFile(tb testing.TB, dir, name string) string {
	tb.Helper()
	content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	require.NoError(tb, err)
	return string(content)
}

func TestApplyDelta_OverflowRejected(t *testing.T) {
	base := []byte("0123456789")
	tests := map[string]struct {
		delta []byte
	}{
		"copy exceeds target": {
			delta: []byte{10, 2, 0x80 | 0x10, 5}, // targetSize=2, copy=5
		},
		"insert exceeds target": {
			delta: []byte{10, 2, 4, 'a', 'b', 'c', 'd'}, // targetSize=2, insert=4
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := applyDelta(base, tt.delta, 1024)
			assert.ErrorContains(t, err, "exceeds target size")
		})
	}
}

func TestResolvePackEntries_RefDeltaDepthLimit(t *testing.T) {
	// Reverse-ordered REF_DELTA chain of length maxDeltaDepth + 1 (65), each
	// step appending one byte so each level depends on the previous pass.
	cur := []byte("a")
	shas := make([]string, maxDeltaDepth+2)
	deltas := make([][]byte, maxDeltaDepth+2)
	shas[0] = hashObject(objBlob, cur)
	for i := 1; i <= maxDeltaDepth+1; i++ {
		next := append(slices.Clone(cur), 'x')
		deltas[i] = []byte{byte(len(cur)), byte(len(next)), 0x80 | 0x10, byte(len(cur)), 1, 'x'}
		shas[i] = hashObject(objBlob, next)
		cur = next
	}
	entries := make([]rawPackEntry, 0, maxDeltaDepth+2)
	for i := maxDeltaDepth + 1; i >= 1; i-- {
		entries = append(entries, rawPackEntry{typ: objRefDelta, data: deltas[i], baseSHA: shas[i-1]})
	}
	entries = append(entries, rawPackEntry{typ: objBlob, data: []byte("a")})

	_, err := resolvePackEntries(entries, map[int64]int{}, packLimits{file: 1024, unpacked: 1 << 20})
	assert.ErrorContains(t, err, "delta depth exceeds")
}

func TestSpec_Pick_Subdir(t *testing.T) {
	tags := map[string]TagRef{
		"v2.0.0":                    {RefSHA: "croot", CommitSHA: "croot"},
		"packages/ui/v1.0.0":        {RefSHA: "c100", CommitSHA: "c100"},
		"packages/ui/v1.1.0":        {RefSHA: "t110", CommitSHA: "c110"},
		"packages/ui/v1.2.0-rc.1":   {RefSHA: "crc", CommitSHA: "crc"},
		"packages/other/v3.0.0":     {RefSHA: "coth", CommitSHA: "coth"},
		"packages/ui/nested/v9.0.0": {RefSHA: "cnest", CommitSHA: "cnest"},
	}
	tests := map[string]struct {
		declared    string
		subdir      string
		wantTag     string
		wantVersion string
		wantErr     string
	}{
		"range picks subdir tag only": {
			declared: "git:^1.0.0", subdir: "packages/ui", wantTag: "packages/ui/v1.1.0", wantVersion: "1.1.0",
		},
		"exact tag maps to subdir prefix": {
			declared: "git:v1.0.0", subdir: "packages/ui", wantTag: "packages/ui/v1.0.0", wantVersion: "1.0.0",
		},
		"root ignores subdir tags": {
			declared: "git:^1.0.0", subdir: "", wantErr: "no tag in the range",
		},
		"missing subdir tag": {
			declared: "git:v2.0.0", subdir: "packages/ui", wantErr: "no tag packages/ui/v2.0.0",
		},
		"range missing for subdir": {
			declared: "git:^2.0.0", subdir: "packages/ui", wantErr: "no tag packages/ui/<version> in the range",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			spec, err := ParseSpec("github.com/acme/mono/packages/ui", tt.declared)
			require.NoError(t, err)
			tag, _, version, err := spec.Pick(tags, tt.subdir)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTag, tag)
			assert.Equal(t, tt.wantVersion, version)
		})
	}
}

func TestHash_Subdir(t *testing.T) {
	pack, wantSHA, commitSHA := buildRepoPack(t, map[string]string{
		"README.md":                "# monorepo root\n",
		"packages/ui/package.json": `{"name":"github.com/acme/mono/packages/ui","version":"1.0.0"}`,
		"packages/ui/src/index.ts": "export const ui = 1;\n",
		"packages/other/index.ts":  "export const other = 2;\n",
	}, false)

	sum, manifest, _, err := Hash(pack, wantSHA, commitSHA, "packages/ui")
	require.NoError(t, err)
	assert.Contains(t, string(manifest), `"github.com/acme/mono/packages/ui"`)

	outDir := filepath.Join(t.TempDir(), "ui")
	unpackedSum, err := Unpack(pack, wantSHA, commitSHA, "packages/ui", outDir)
	require.NoError(t, err)
	assert.Equal(t, sum, unpackedSum)

	assert.Equal(t, "export const ui = 1;\n", readFile(t, outDir, "src/index.ts"))
	_, err = os.Stat(filepath.Join(outDir, "README.md"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(outDir, "packages"))
	assert.ErrorIs(t, err, os.ErrNotExist)

	_, _, _, err = Hash(pack, wantSHA, commitSHA, "packages/missing")
	assert.ErrorContains(t, err, `subdirectory "packages/missing" not found`)

	_, _, _, err = Hash(pack, wantSHA, commitSHA, "../etc")
	assert.ErrorContains(t, err, `unsafe subdir`)
}
