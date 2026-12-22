package browser

import (
	"errors"
	"os/exec"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHasDisplay(t *testing.T) {
	tests := map[string]struct {
		goos    string
		env     map[string]string
		wantErr bool
	}{
		"windows":             {goos: "windows"},
		"macOS":               {goos: "darwin"},
		"X11":                 {goos: "linux", env: map[string]string{"DISPLAY": ":0"}},
		"Wayland":             {goos: "linux", env: map[string]string{"WAYLAND_DISPLAY": "wayland-0"}},
		"Linux, as on CI":     {goos: "linux", wantErr: true},
		"FreeBSD without X11": {goos: "freebsd", wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := hasDisplay(tt.goos, func(key string) string { return tt.env[key] })

			if !tt.wantErr {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, "there is no display here (neither DISPLAY nor WAYLAND_DISPLAY is set)")
			assert.ErrorContains(t, err, "set UDONE_BROWSER", "what to do instead")
		})
	}
}

func TestFindChrome(t *testing.T) {
	env := map[string]string{
		"ProgramFiles":      `C:\Program Files`,
		"ProgramFiles(x86)": `C:\Program Files (x86)`,
		"LocalAppData":      `C:\Users\a\AppData\Local`,
	}
	tests := map[string]struct {
		goos      string
		installed []string // files that exist
		onPath    []string
		want      string
	}{
		"Chrome on Windows": {
			goos: "windows", installed: []string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Google\Chrome\Application\chrome.exe`},
			want: `C:\Program Files\Google\Chrome\Application\chrome.exe`,
		},
		"Edge on Windows, when there is no Chrome": {
			goos: "windows", installed: []string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`},
			want: `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		},
		"Chrome installed for the user": {
			goos: "windows", installed: []string{`C:\Users\a\AppData\Local\Google\Chrome\Application\chrome.exe`},
			want: `C:\Users\a\AppData\Local\Google\Chrome\Application\chrome.exe`,
		},
		"Chrome on macOS": {
			goos: "darwin", installed: []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
			want: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		},
		"Chromium on Linux": {goos: "linux", onPath: []string{"chromium"}, want: "/usr/bin/chromium"},
		"Chrome on Linux, first": {
			goos: "linux", onPath: []string{"chromium", "google-chrome"}, want: "/usr/bin/google-chrome",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := findChrome(tt.goos, func(key string) string { return env[key] },
				func(name string) bool { return slices.Contains(tt.installed, name) },
				func(name string) (string, error) {
					if slices.Contains(tt.onPath, name) {
						return "/usr/bin/" + name, nil
					}
					return "", exec.ErrNotFound
				})

			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFindChrome_None(t *testing.T) {
	_, err := findChrome("windows", func(string) string { return `C:\Program Files` },
		func(string) bool { return false },
		func(string) (string, error) { return "", errors.New("not found") })

	assert.ErrorContains(t, err, "-inspect needs Chrome, Chromium or Edge installed")
	assert.ErrorContains(t, err, "chrome-headless-shell, which udone downloads, has none", "why not the browser udone has")
	assert.ErrorContains(t, err, `C:\Program Files\Google\Chrome\Application\chrome.exe`, "where it looked")
	assert.ErrorContains(t, err, "set UDONE_BROWSER")
}
