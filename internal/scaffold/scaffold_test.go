package scaffold

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWrite(t *testing.T) {
	for _, name := range Templates() {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")

			require.NoError(t, Write(dir, name, "0.9"))

			content, err := os.ReadFile(filepath.Join(dir, "package.json"))
			require.NoError(t, err)
			var manifest struct {
				Imports map[string]string `json:"imports"`
				Udone   struct {
					Version string `json:"version"`
				} `json:"udone"`
			}
			require.NoError(t, json.Unmarshal(content, &manifest))
			assert.Equal(t, map[string]string{"#/*": "./src/*"}, manifest.Imports)
			assert.Equal(t, "0.9", manifest.Udone.Version)
			page, err := os.ReadFile(filepath.Join(dir, "index.html"))
			require.NoError(t, err)
			assert.Contains(t, string(page), "<!-- importmap -->")
			script := regexp.MustCompile(`<script type="module" src="/([^"]+)"`).FindStringSubmatch(string(page))
			require.NotNil(t, script, "the page loads a module")
			assert.FileExists(t, filepath.Join(dir, filepath.FromSlash(script[1])))
		})
	}
}

// A udone built from source has no version for the app to state.
func TestWrite_NoVersion(t *testing.T) {
	for _, name := range Templates() {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()

			require.NoError(t, Write(dir, name, ""))

			content, err := os.ReadFile(filepath.Join(dir, "package.json"))
			require.NoError(t, err)
			assert.NotContains(t, string(content), `"version"`)
		})
	}
}

func TestDescribe(t *testing.T) {
	for _, name := range Templates() {
		assert.NotEmpty(t, Describe(name), "udone new's usage says what %s is", name)
	}
}

func TestWrite_Refused(t *testing.T) {
	tests := map[string]struct {
		existing string // a file already in the directory
		template string
		want     string
	}{
		"directory not empty": {existing: "notes.txt", template: "react", want: "is not empty"},
		"a Vite app":          {existing: "vite.config.ts", template: "react", want: "it has vite.config.ts: to move a Vite app, see https://docs.udone.dev/from-vite"},
		"an app":              {existing: "package.json", template: "react", want: "it has package.json: to use udone there, run udone tidy "},
		"unknown template":    {template: "vue", want: `unknown template "vue"; the templates are: lit, preact, react, solid, vanilla`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.existing != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, tt.existing), []byte("mine"), 0o644))
			}

			err := Write(dir, tt.template, "0.9")

			assert.ErrorContains(t, err, tt.want)
			if tt.existing != "" {
				content, err := os.ReadFile(filepath.Join(dir, tt.existing))
				require.NoError(t, err)
				assert.Equal(t, "mine", string(content), "nothing of the user's is overwritten")
			}
		})
	}
}
