package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/foalk-inc/udone/bench/internal/lab"
)

func TestSize(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), make([]byte, 100), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "index.js"), make([]byte, 2000), 0o644))

	files, bytes, err := size(dir)
	require.NoError(t, err)
	assert.Equal(t, 2, files, "directories are not files")
	assert.Equal(t, int64(2100), bytes)
}

func TestSize_Missing(t *testing.T) {
	_, _, err := size(filepath.Join(t.TempDir(), "dist"))
	assert.Error(t, err, "a build that wrote nothing is a failed build")
}

func TestClearBuildCaches(t *testing.T) {
	cache := t.TempDir()
	for _, dir := range []string{"compiled", "minified", "resolved", "trees", "wazero"} {
		require.NoError(t, os.MkdirAll(filepath.Join(cache, dir, "x"), 0o755))
	}

	require.NoError(t, clearBuildCaches(cache))
	for _, dir := range []string{"compiled", "minified", "resolved"} {
		assert.NoDirExists(t, filepath.Join(cache, dir), "a build cache")
	}
	for _, dir := range []string{"trees", "wazero"} {
		assert.DirExists(t, filepath.Join(cache, dir), "kept, as Vite keeps node_modules")
	}
}

func TestClearBuildCaches_Empty(t *testing.T) {
	assert.NoError(t, clearBuildCaches(filepath.Join(t.TempDir(), "cache")), "the first build has no cache yet")
}

func TestWithPrerender(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(`{"udone":{"plugins":["react"]},"dependencies":{"react":"^19"}}`), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(app, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(app, "src", "main.tsx"), []byte("x"), 0o644))
	dir := filepath.Join(t.TempDir(), "prerender")

	got, err := withPrerender(app, dir, true)

	require.NoError(t, err)
	assert.Equal(t, dir, got)
	manifest, err := os.ReadFile(filepath.Join(dir, "package.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"udone":{"plugins":["react"],"prerender":true},"dependencies":{"react":"^19"}}`, string(manifest))
	assert.FileExists(t, filepath.Join(dir, "src", "main.tsx"))
	original, err := os.ReadFile(filepath.Join(app, "package.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(original), "prerender", "the udone app is left as it is")
}

func TestReport_String(t *testing.T) {
	r := report{
		Machine: "linux/amd64, 4 cpus", Date: "2026-12-10",
		Builds: []build{
			{Tool: "vite", Runs: 10, MedianMs: 812, CV: 4.2, Files: 3, Bytes: 219700},
			{Tool: "udone", Runs: 10, MedianMs: 290, CV: 3.1, Files: 8, Bytes: 10700},
			{Tool: "udone-cached", Runs: 10, MedianMs: 40, CV: 2.5, Files: 8, Bytes: 10700},
		},
		PageLoads: []lab.Report{{Browser: "Chrome/1", Protocol: "h2", RTT: 50, Mbps: 20, Runs: 40, A: "vite", B: "udone"}},
		Versions:  []string{"node v22.14.0"},
	}

	out := r.String()
	assert.Contains(t, out, "vite            10      812ms   4.2%      3     219.7")
	assert.Contains(t, out, "udone           10      290ms   3.1%      8      10.7")
	assert.Contains(t, out, "udone-cached    10       40ms   2.5%      8      10.7")
	assert.Contains(t, out, "h2, rtt 50 ms")
	assert.Contains(t, out, "node v22.14.0")
}
