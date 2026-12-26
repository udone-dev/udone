package browser

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/foalk-inc/udone/internal/offline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActivePort(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string
		ok      bool
	}{
		"written":           {content: "53111\n/devtools/browser/0d6c\n", want: "ws://127.0.0.1:53111/devtools/browser/0d6c", ok: true},
		"with CRLF":         {content: "53111\r\n/devtools/browser/0d6c\r\n", want: "ws://127.0.0.1:53111/devtools/browser/0d6c", ok: true},
		"being written":     {content: "53111\n"},
		"empty":             {content: ""},
		"not a port":        {content: "x\n/devtools/browser/0d6c\n"},
		"not the browser's": {content: "53111\n/devtools/page/0d6c\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := activePort(tt.content)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBrowserArgs(t *testing.T) {
	got := browserArgs("/tmp/p", []string{"--no-sandbox"})

	assert.Contains(t, got, "--user-data-dir=/tmp/p")
	assert.Contains(t, got, "--autoplay-policy=no-user-gesture-required")
	assert.Contains(t, got, "--disable-background-timer-throttling")
	assert.Contains(t, got, "--lang=en-US")
	assert.Equal(t, []string{"--no-sandbox", "about:blank"}, got[len(got)-2:], "extra come last, before the page")
}

func TestPrefix(t *testing.T) {
	p := &prefix{max: 5}

	n, err := p.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	n, err = p.Write([]byte("defgh"))
	require.NoError(t, err)
	assert.Equal(t, 5, n, "all of it is taken")

	assert.Equal(t, "abcde", p.String())
}

// TestLaunch_Program starts the browser at a path, as UDONE_BROWSER gives it,
// with no cache to keep one in.
func TestLaunch_Program(t *testing.T) {
	cache := os.Getenv("UDONE_CACHE")
	if cache == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			t.Skip(err)
		}
		cache = filepath.Join(dir, "udone")
	}
	exe, err := fetchShell(t.Context(), Options{CacheDir: cache})
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, offline.Err) || errors.Is(err, ErrNoBuild) {
		t.Skip(err)
	}
	require.NoError(t, err)

	b, err := Launch(t.Context(), Options{Program: exe})
	require.NoError(t, err)

	require.NoError(t, b.Stop())

	_, err = os.Stat(b.profile)
	assert.ErrorIs(t, err, os.ErrNotExist, "the profile is removed")
	assert.NotNil(t, b.cmd.ProcessState, "it has ended: by itself, or killed where the machine is slow")
}

func TestEnd(t *testing.T) {
	denied := errors.New("access is denied")
	tests := map[string]struct {
		closes  time.Duration // when the process ends by itself; 0 for never
		kill    error
		killed  bool
		wantErr error
	}{
		"closes when asked":                {closes: time.Second},
		"is killed":                        {killed: true},
		"ends as it is being killed":       {closes: browserStopTimeout + time.Second, kill: denied, killed: true},
		"neither closes nor can be killed": {kill: denied, killed: true, wantErr: denied},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				exited := make(chan struct{})
				if tt.closes > 0 {
					time.AfterFunc(tt.closes, func() { close(exited) })
				}
				killed := false

				err := end(exited, func() error {
					killed = true
					if tt.kill == nil {
						close(exited)
					}
					return tt.kill
				})

				assert.Equal(t, tt.wantErr, err)
				assert.Equal(t, tt.killed, killed)
			})
		})
	}
}
