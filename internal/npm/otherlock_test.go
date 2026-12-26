package npm

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOtherLock(t *testing.T) {
	tests := map[string]struct {
		file, content string
		want          map[string]string
	}{
		"npm": {
			file: "package-lock.json",
			content: `{"name":"app","lockfileVersion":3,"packages":{
				"":{"dependencies":{"a":"^1.0.0"}},
				"node_modules/a":{"version":"1.2.0"},
				"node_modules/@s/b":{"version":"2.0.0-rc.1"},
				"node_modules/a/node_modules/@s/b":{"version":"1.0.0"},
				"node_modules/tailwindcss":{"version":"4.2.2"},
				"node_modules/linked":{"resolved":"../linked","link":true}}}`,
			want: map[string]string{"a": "1.2.0", "@s/b": "2.0.0-rc.1"},
		},
		"pnpm": {
			file: "pnpm-lock.yaml",
			content: `---
lockfileVersion: '9.0'

packages:

  pnpm@12.0.0:
    resolution: {integrity: sha512-x}

---
lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      a:
        specifier: ^1.0.0
        version: 1.2.0(@s/b@2.0.0)

packages:

  '@s/b@1.9.0':
    resolution: {integrity: sha512-x}

  '@s/b@1.10.0':
    resolution: {integrity: sha512-x}
    peerDependencies:
      c: '>=1'

  a@1.2.0:
    resolution: {integrity: sha512-x}

  d@file:../d:
    resolution: {directory: ../d, type: directory}

snapshots:

  e@3.0.0: {}
`,
			want: map[string]string{"pnpm": "12.0.0", "@s/b": "1.10.0", "a": "1.2.0"},
		},
		"none": {file: "yarn.lock"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tt.file), []byte(tt.content), 0o600))

			lock, file, err := OtherLock(dir)

			require.NoError(t, err)
			pinned, err := lockedVersions(lock)
			require.NoError(t, err)
			if tt.want == nil {
				assert.Empty(t, file)
				assert.Empty(t, pinned)
				return
			}
			assert.Equal(t, tt.file, file)
			got := map[string]string{}
			for name, p := range pinned {
				got[name] = p.version
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
