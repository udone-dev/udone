package pluginhost

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHost_Transform(t *testing.T) {
	cache := browsertest.Cache(t)
	h, err := Start(t.Context(), Options{
		Browser: browser.Options{CacheDir: cache}, Plugins: []string{"testdata/upper"},
		Client: npm.NewClient(npm.Public, 0, slog.New(slog.DiscardHandler)), CacheDir: cache,
	})
	if browsertest.Unreachable(err) || errors.Is(err, browser.ErrNoBuild) {
		t.Skip(err)
	}
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, h.Close()) })

	assert.Equal(t, []string{"upper"}, h.Names())
	assert.True(t, h.Takes("a.UP"))
	assert.False(t, h.Takes("a.tsx"))
	tests := map[string]struct {
		command, id string
		expected    Transformed
	}{
		"dev":           {command: "dev", id: "a.up", expected: Transformed{Code: "ABC dev reached:no", Changed: true}},
		"build":         {command: "build", id: "a.up", expected: Transformed{Code: "ABC build reached:no", Changed: true}},
		"left as it is": {command: "dev", id: "skip.up", expected: Transformed{Code: "abc"}},
		"not taken":     {command: "dev", id: "a.tsx", expected: Transformed{Code: "abc"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := h.Transform(t.Context(), tt.command, tt.id, "abc")
			require.NoError(t, err)
			got.InPage = 0
			assert.Equal(t, tt.expected, got)
		})
	}
	assert.Equal(t, []string{"registry.npmjs.org:443"}, h.Refused())
}

func TestGoRegexp(t *testing.T) {
	tests := map[string]struct {
		source, flags string
		id            string
		expected      bool
	}{
		"matches":           {source: `\.[jt]sx$`, id: "a.tsx", expected: true},
		"case":              {source: `\.tsx$`, id: "a.TSX"},
		"case ignored":      {source: `\.tsx$`, flags: "i", id: "a.TSX", expected: true},
		"no query stripped": {source: `\.vue$`, id: "a.vue?type=style"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			re, err := goRegexp(tt.source, tt.flags)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, re.MatchString(tt.id))
		})
	}
	_, err := goRegexp(`(?<=a)b`, "")
	assert.Error(t, err, "RE2 has no lookbehind")
}
