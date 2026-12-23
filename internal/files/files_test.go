package files

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplace(t *testing.T) {
	tests := map[string]struct {
		existing    *string
		content     string
		wantChanged bool
	}{
		"new file":          {existing: nil, content: "a", wantChanged: true},
		"same content":      {existing: new("a"), content: "a", wantChanged: false},
		"different content": {existing: new("a"), content: "b", wantChanged: true},
		"emptied":           {existing: new("a"), content: "", wantChanged: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "js.lock")
			if tt.existing != nil {
				require.NoError(t, os.WriteFile(file, []byte(*tt.existing), 0o644))
			}

			changed, err := Replace(file, []byte(tt.content))

			require.NoError(t, err)
			assert.Equal(t, tt.wantChanged, changed)
			got, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.Equal(t, tt.content, string(got))
			left, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Len(t, left, 1, "no temporary file may be left")
		})
	}
}

func TestReplace_MissingDirectory(t *testing.T) {
	_, err := Replace(filepath.Join(t.TempDir(), "nope", "js.lock"), []byte("a"))

	assert.Error(t, err)
}

func TestMoveDir(t *testing.T) {
	t.Run("moves", func(t *testing.T) {
		dir := t.TempDir()
		from, to := filepath.Join(dir, "tmp"), filepath.Join(dir, "tree")
		require.NoError(t, os.MkdirAll(from, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(from, "a.js"), []byte("a"), 0o644))

		require.NoError(t, MoveDir(from, to))
		assert.FileExists(t, filepath.Join(to, "a.js"))
		assert.NoDirExists(t, from)
	})

	t.Run("another made it first", func(t *testing.T) {
		dir := t.TempDir()
		from, to := filepath.Join(dir, "tmp"), filepath.Join(dir, "tree")
		require.NoError(t, os.MkdirAll(from, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(from, "a.js"), []byte("mine"), 0o644))
		require.NoError(t, os.MkdirAll(to, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(to, "a.js"), []byte("theirs"), 0o644))

		require.NoError(t, MoveDir(from, to))
		got, err := os.ReadFile(filepath.Join(to, "a.js"))
		require.NoError(t, err)
		assert.Equal(t, "theirs", string(got))
	})

	// On Windows a folder that holds an open file cannot be renamed, as just
	// after unpacking, while an antivirus scans it.
	t.Run("a file held open for a moment", func(t *testing.T) {
		dir := t.TempDir()
		from, to := filepath.Join(dir, "tmp"), filepath.Join(dir, "tree")
		require.NoError(t, os.MkdirAll(from, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(from, "a.js"), []byte("a"), 0o644))
		f, err := os.Open(filepath.Join(from, "a.js"))
		require.NoError(t, err)
		released := make(chan error, 1)
		go func() {
			time.Sleep(300 * time.Millisecond)
			released <- f.Close()
		}()

		require.NoError(t, MoveDir(from, to))
		require.NoError(t, <-released)
		assert.FileExists(t, filepath.Join(to, "a.js"))
	})
}
