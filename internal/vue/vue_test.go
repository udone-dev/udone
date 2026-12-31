package vue

import (
	"os"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads the compiler from npm")
	}
	lib, err := Download(t.Context())
	require.NoError(t, err)
	compiler, err := New(t.Context(), lib, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(compiler.Close)
	source, err := os.ReadFile("testdata/TodoList.vue")
	require.NoError(t, err)

	tests := map[string]struct {
		dev      bool
		expected []string
		absent   []string
	}{
		"build": {
			expected: []string{`_sfc_main.__scopeId = "data-v-7a1b2c3d"`, "return (_ctx, _cache) =>"},
			absent:   []string{"__VUE_HMR_RUNTIME__"},
		},
		"dev": {
			dev:      true,
			expected: []string{`_sfc_main.__scopeId = "data-v-7a1b2c3d"`, "_sfc_main.render = render", `__VUE_HMR_RUNTIME__.createRecord(_sfc_main.__hmrId, _sfc_main)`},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r, err := compiler.Compile(string(source), "TodoList.vue", "7a1b2c3d", tt.dev)
			require.NoError(t, err)
			assert.Equal(t, "ts", r.Lang)
			js := api.Transform(r.Script, api.TransformOptions{Loader: api.LoaderTS, Format: api.FormatESModule})
			require.Empty(t, js.Errors)
			for _, s := range tt.expected {
				assert.Contains(t, string(js.Code), s)
			}
			for _, s := range tt.absent {
				assert.NotContains(t, string(js.Code), s)
			}
			require.Len(t, r.CSS, 1)
			assert.Contains(t, r.CSS[0], ".todos[data-v-7a1b2c3d]")
			assert.Contains(t, r.CSS[0], "[data-v-7a1b2c3d] .hint")
		})
	}
}
