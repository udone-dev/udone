package viteenv

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnv_Module(t *testing.T) {
	app := t.TempDir()
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(app, name), []byte(content), 0o644))
	}
	write(".env", "# settings\nVITE_API=https://a.example\nVITE_NAME='Ada # not a comment'\nSECRET=hidden\nexport VITE_LOCAL=no\n")
	write(".env.local", "VITE_LOCAL=yes\n")
	write(".env.production", `VITE_API="https://b.example"`+"\n")
	write(".env.development", "VITE_API=https://dev.example # a comment\n")
	t.Setenv("VITE_FROM_ENV", "set")
	tests := map[string]struct {
		mode string
		code string
		want string
	}{
		"a file's value":             {mode: "development", code: `f(import.meta.env.VITE_API);`, want: `f("https://dev.example");`},
		"the mode's file wins":       {mode: "production", code: `f(import.meta.env.VITE_API);`, want: `f("https://b.example");`},
		"a local file wins":          {mode: "development", code: `f(import.meta.env.VITE_LOCAL);`, want: `f("yes");`},
		"quoted as written":          {mode: "development", code: `f(import.meta.env.VITE_NAME);`, want: `f("Ada # not a comment");`},
		"from the environment":       {mode: "development", code: `f(import.meta.env.VITE_FROM_ENV);`, want: `f("set");`},
		"the mode":                   {mode: "production", code: `f(import.meta.env.MODE, import.meta.env.DEV, import.meta.env.PROD);`, want: `f("production", false, true);`},
		"no VITE_ prefix, not there": {mode: "development", code: `f(import.meta.env.SECRET);`, want: "SECRET"},
		"in a string, left as it is": {mode: "development", code: `f("import.meta.env");`, want: `f("import.meta.env");`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			env, err := New(app, tt.mode, "/")
			require.NoError(t, err)

			got, err := env.Module("src/main.ts", tt.code)

			require.NoError(t, err)
			assert.Contains(t, got, tt.want)
			assert.NotContains(t, got, "hidden", "a variable without the prefix never reaches the page")
		})
	}
}

func TestNew_BaseURL(t *testing.T) {
	env, err := New(t.TempDir(), "production", "/app/")
	require.NoError(t, err)

	got, err := env.Module("src/main.ts", `f(import.meta.env.BASE_URL, import.meta.env);`)

	require.NoError(t, err)
	assert.Contains(t, got, `f("/app/", define_import_meta_env_default)`)
	assert.Contains(t, got, `BASE_URL: "/app/"`)
}

func TestNew_BadFile(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, ".env"), []byte("VITE_A=1\nnot a line\n"), 0o644))

	_, err := New(app, "development", "/")

	assert.ErrorContains(t, err, ".env: line 2 is not NAME=value")
}

// Notepad may save a .env file with a byte order mark, which is not part of
// the first name.
func TestNew_ByteOrderMark(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, ".env"), append([]byte{0xEF, 0xBB, 0xBF}, "VITE_A=1\r\nVITE_B=2\r\n"...), 0o644))
	env, err := New(app, "development", "/")
	require.NoError(t, err)

	got, err := env.Module("src/main.ts", `f(import.meta.env.VITE_A, import.meta.env.VITE_B);`)

	require.NoError(t, err)
	assert.Contains(t, got, `f("1", "2");`)
}

func TestNew_NonIdentAndEscapes(t *testing.T) {
	app := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(app, ".env"), []byte(
		"VITE_FOO-BAR=ignored-as-ident\n"+
			"VITE_QUOTED=\"hello # not comment\" # trailing\n"+
			"VITE_PATH=\"C:\\\\new\\\\dir\"\n",
	), 0o644))
	env, err := New(app, "development", "/")
	require.NoError(t, err)

	got, err := env.Module("src/main.ts", `f(import.meta.env.VITE_QUOTED, import.meta.env.VITE_PATH);`)

	require.NoError(t, err)
	assert.Contains(t, got, `"hello # not comment"`)
	assert.Contains(t, got, `C:\\new\\dir`)
}
