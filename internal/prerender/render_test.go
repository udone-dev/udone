package prerender

import (
	"cmp"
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

// TestRender renders pages whose placeholder moves, whose requests stay open
// or are held, and that throw: a page settles if its DOM is still for long
// enough, as with CSS, and what does not in time is taken as it is then,
// with what it was waited for.
func TestRender(t *testing.T) {
	tests := map[string]struct {
		head      string // what is before #root
		root      string // what #root holds
		script    string
		quiet     time.Duration
		held      string // the path of the requests held
		want      string // in #root
		wantLate  string
		wantThrew string
	}{
		"animated with CSS": {
			root: `<style>@keyframes spin { to { rotate: 1turn } }</style><p style="animation: spin 100ms linear infinite">Loading</p>`,
			want: "Loading",
		},
		"changing every 300 ms": {
			root:   `<p>Loading</p>`,
			script: `setInterval(() => { document.querySelector("p").textContent += "."; }, 300);`,
			want:   "Loading",
		},
		"changing every 300 ms, in React": {
			root:     `<p>Loading</p>`,
			script:   `setInterval(() => { document.querySelector("p").textContent += "."; }, 300);`,
			quiet:    reactQuiet,
			want:     "Loading",
			wantLate: "its DOM to stop changing",
		},
		"animated by changing the DOM": {
			root:     `<p>Loading</p>`,
			script:   `setInterval(() => { document.querySelector("p").textContent += "."; }, 100);`,
			want:     "Loading",
			wantLate: "its DOM to stop changing",
		},
		"a request that stays open": {
			root:     `<p>Loading</p>`,
			script:   `fetch("/open");`,
			want:     "Loading",
			wantLate: "requests to end: http://%s/open",
		},
		"a request held": {
			root:   `<p>Loading</p>`,
			script: `fetch("/open").then(() => { document.querySelector("p").textContent = "Answered"; });`,
			held:   "/open",
			want:   "<p>Loading</p>",
		},
		"a request answered": {
			root:   `<p>Loading</p>`,
			script: `fetch("/data").then((r) => r.text()).then((t) => { document.querySelector("p").textContent = t; });`,
			held:   "/open",
			want:   "<p>Tea</p>",
		},
		"a synchronous request held": {
			root:   `<p>Loading</p>`,
			script: `setTimeout(() => { const x = new XMLHttpRequest(); x.open("GET", "/missing", false); try { x.send(); } catch {} document.querySelector("p").textContent = "Answered " + x.status; }, 10);`,
			held:   "/missing",
			want:   "<p>Answered 404</p>",
		},
		"a request held, preloaded": {
			head:   `<link rel="preload" as="fetch" href="/missing" crossorigin>`,
			root:   `<p>Loading</p>`,
			script: `setTimeout(() => fetch("/missing").then(() => { document.querySelector("p").textContent = "Answered"; }), 100);`,
			held:   "/missing",
			want:   "<p>Loading</p>",
		},
		"a request held, by a service worker's page": {
			root:   `<p>Loading</p>`,
			script: `fetch("/slow"); navigator.serviceWorker.register("/sw.js"); navigator.serviceWorker.addEventListener("controllerchange", () => { document.querySelector("p").textContent = "Claimed"; fetch("/missing").then((r) => { document.querySelector("p").textContent = "Answered " + r.status; }); });`,
			held:   "/missing",
			want:   "<p>Claimed</p>",
		},
		"a worker": {
			root:   `<p>Loading</p>`,
			script: `new Worker("/worker.js").onmessage = (e) => { document.querySelector("p").textContent = e.data; };`,
			want:   "<p>Worked</p>",
		},
		"thrown after drawing": {
			root:      `<p>Loading</p>`,
			script:    `setTimeout(() => { document.querySelector("p").textContent = "Drawn"; throw new Error("broken"); }, 50);`,
			want:      "<p>Drawn</p>",
			wantThrew: "Error: broken",
		},
	}
	scripts := map[string]string{
		// A service worker that takes over the page at once, and answers its
		// requests from the network.
		"/sw.js":     `addEventListener("install", () => skipWaiting()); addEventListener("activate", (e) => e.waitUntil(clients.claim())); addEventListener("fetch", (e) => e.respondWith(fetch(e.request)));`,
		"/worker.js": `postMessage("Worked");`,
	}
	b := browsertest.Launch(t)
	defer func() { assert.NoError(t, b.Stop()) }()
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/open":
					<-r.Context().Done()
					return
				case "/data":
					_, err := io.WriteString(w, "Tea")
					assert.NoError(t, err)
					return
				case "/missing":
					http.NotFound(w, r)
					return
				case "/slow":
					time.Sleep(700 * time.Millisecond)
					return
				case "/sw.js", "/worker.js":
					w.Header().Set("Content-Type", "text/javascript")
					_, err := io.WriteString(w, scripts[r.URL.Path])
					assert.NoError(t, err)
					return
				}
				w.Header().Set("Content-Type", "text/html")
				_, err := io.WriteString(w, `<!doctype html><link rel="icon" href="data:,">`+tt.head+`<div id="root">`+tt.root+`</div><script>`+tt.script+`</script>`)
				assert.NoError(t, err)
			}))
			defer host.Close()
			holds := func(u string) bool { return tt.held != "" && strings.HasSuffix(u, tt.held) }
			start := time.Now()

			// Less than a page has, not to wait for all of that.
			got, err := render(t.Context(), b, host.URL+"/", []string{"root"}, cmp.Or(tt.quiet, pageQuiet), 2*time.Second, holds)

			require.NoError(t, err)
			assert.Contains(t, got.rendered.Mounts["root"], tt.want)
			assert.Equal(t, strings.ReplaceAll(tt.wantLate, "%s", host.Listener.Addr().String()), got.late)
			assert.Equal(t, tt.wantThrew, strings.SplitN(got.threw, "\n", 2)[0])
			if tt.wantLate == "" {
				assert.Less(t, time.Since(start), 2*time.Second, "not waited for the time limit")
			}
		})
	}
}
