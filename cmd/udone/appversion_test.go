package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckAppVersion(t *testing.T) {
	const form = `: write the oldest udone the app works with as major.minor, such as "0.9"`
	tests := map[string]struct {
		manifest string
		running  string
		wantErr  string // none if empty
	}{
		"no udone field":           {manifest: `{}`, running: "0.9.0"},
		"no version":               {manifest: `{"udone":{"plugins":["react"]}}`, running: "0.9.0"},
		"the same":                 {manifest: `{"udone":{"version":"0.9"}}`, running: "0.9.0"},
		"a later patch":            {manifest: `{"udone":{"version":"0.9"}}`, running: "0.9.3"},
		"a release candidate":      {manifest: `{"udone":{"version":"1.0"}}`, running: "1.0.0-rc.1"},
		"a newer udone":            {manifest: `{"udone":{"version":"0.9"}}`, running: "0.10.0"},
		"a newer major":            {manifest: `{"udone":{"version":"0.9"}}`, running: "1.0.0"},
		"built from source":        {manifest: `{"udone":{"version":"9.0"}}`, running: "dev"},
		"an older udone":           {manifest: `{"udone":{"version":"0.10"}}`, running: "0.9.2", wantErr: "the app needs udone 0.10 or later, by udone.version in package.json, and this is udone 0.9.2: run udone upgrade"},
		"an older major":           {manifest: `{"udone":{"version":"1.0"}}`, running: "0.12.0", wantErr: "the app needs udone 1.0 or later, by udone.version in package.json, and this is udone 0.12.0: run udone upgrade"},
		"other fields unread":      {manifest: `{"udone":{"version":"1.0","plugins":{}}}`, running: "0.9.0", wantErr: "the app needs udone 1.0 or later, by udone.version in package.json, and this is udone 0.9.0: run udone upgrade"},
		"with a patch":             {manifest: `{"udone":{"version":"0.9.0"}}`, running: "0.9.0", wantErr: `package.json: udone.version is "0.9.0"` + form},
		"major only":               {manifest: `{"udone":{"version":"1"}}`, running: "1.0.0", wantErr: `package.json: udone.version is "1"` + form},
		"a range":                  {manifest: `{"udone":{"version":"^0.9"}}`, running: "0.9.0", wantErr: `package.json: udone.version is "^0.9"` + form},
		"a leading v":              {manifest: `{"udone":{"version":"v0.9"}}`, running: "0.9.0", wantErr: `package.json: udone.version is "v0.9"` + form},
		"a number":                 {manifest: `{"udone":{"version":0.10}}`, running: "0.9.0", wantErr: `package.json: udone.version is 0.10` + form},
		"empty":                    {manifest: `{"udone":{"version":""}}`, running: "0.9.0", wantErr: `package.json: udone.version is ""` + form},
		"wrong, built from source": {manifest: `{"udone":{"version":"next"}}`, running: "dev", wantErr: `package.json: udone.version is "next"` + form},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := checkAppVersion([]byte(tt.manifest), tt.running)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}

// Every command that reads the app stops, and writes nothing in it.
func TestRun_OlderThanTheApp(t *testing.T) {
	released := version
	version = "0.9.0"
	t.Cleanup(func() { version = released })
	for _, command := range commands {
		if command == "new" { // it writes an app
			continue
		}
		t.Run(command, func(t *testing.T) {
			app := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(app, "package.json"), []byte(`{"udone":{"version":"0.10"}}`), 0o644))

			err := run(t.Context(), config{command: command, app: app, cache: t.TempDir()}, slog.New(slog.DiscardHandler))

			assert.ErrorContains(t, err, "the app needs udone 0.10 or later")
			entries, err := os.ReadDir(app)
			require.NoError(t, err)
			assert.Len(t, entries, 1)
		})
	}
}
