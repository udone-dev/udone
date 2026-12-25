package prerender

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/browser/browsertest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRender renders pages whose placeholder moves, and one whose request
// stays open: a page settles if its DOM is still for long enough, as with CSS,
// and what does not says why.
func TestRender(t *testing.T) {
	tests := map[string]struct {
		root    string // what #root holds
		script  string
		quiet   time.Duration
		wantErr string
	}{
		"animated with CSS": {
			root: `<style>@keyframes spin { to { rotate: 1turn } }</style><p style="animation: spin 100ms linear infinite">Loading</p>`,
		},
		"changing every 300 ms": {
			root:   `<p>Loading</p>`,
			script: `setInterval(() => { document.querySelector("p").textContent += "."; }, 300);`,
		},
		"changing every 300 ms, in React": {
			root:    `<p>Loading</p>`,
			script:  `setInterval(() => { document.querySelector("p").textContent += "."; }, 300);`,
			quiet:   reactQuiet,
			wantErr: "not rendered within 15s, waiting for its DOM to stop changing",
		},
		"animated by changing the DOM": {
			root:    `<p>Loading</p>`,
			script:  `setInterval(() => { document.querySelector("p").textContent += "."; }, 100);`,
			wantErr: "not rendered within 15s, waiting for its DOM to stop changing",
		},
		"a request that stays open": {
			root:    `<p>Loading</p>`,
			script:  `fetch("/open");`,
			wantErr: "not rendered within 15s, waiting for requests to end: http://%s/open",
		},
	}
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/open" {
					<-r.Context().Done()
					return
				}
				w.Header().Set("Content-Type", "text/html")
				_, err := io.WriteString(w, `<!doctype html><link rel="icon" href="data:,"><div id="root">`+tt.root+`</div><script>`+tt.script+`</script>`)
				assert.NoError(t, err)
			}))
			defer host.Close()
			// Less than a page has, not to wait for all of that.
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()

			got, err := render(ctx, b, host.URL+"/", []string{"root"}, cmp.Or(tt.quiet, pageQuiet))

			if tt.wantErr != "" {
				require.EqualError(t, err, strings.ReplaceAll(tt.wantErr, "%s", host.Listener.Addr().String()))
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got.rendered.Mounts["root"], "Loading")
		})
	}
}
