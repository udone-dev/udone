package dev

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
	"github.com/foalk-inc/udone/internal/npm/npmtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An app with no page for the apex has its first site where a host names none.
func TestServe_SitesNoApex(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"docs.index.html": `<title>docs</title><!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"play.index.html": `<title>play</title><!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"src/main.ts":     `console.log(1);`,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	logged := &lockedBuffer{}
	cache := t.TempDir()
	go func() {
		_ = Serve(ctx, ln, Options{
			Compiler: jsx.Compiler{}, Production: jsx.Compiler{Production: true}, Fetcher: npmtest.Client(t, ""), AppDir: app, CacheDir: cache,
			LockID: "lock-1", Packages: []npm.Package{}, CDN: "https://cdn.test/npm/", Log: slog.New(slog.NewTextHandler(logged, nil)),
		})
	}()

	status, _, body := testGet(t, ctx, "http://"+ln.Addr().String()+"/")

	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "<title>docs</title>")
	assert.Contains(t, logged.String(), "http://play.localhost:", "the other site is told of too")
}

// lockedBuffer is a log the server writes while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// One server serves each site by the host of the request, and the one asked
// for where the host names none.
func TestServe_Sites(t *testing.T) {
	tests := map[string]struct {
		site, host, path string
		want             string
		status           int
	}{
		"localhost is the apex":            {host: "localhost", path: "/", want: "<title>apex</title>", status: http.StatusOK},
		"an address is the apex":           {host: "127.0.0.1", path: "/", want: "<title>apex</title>", status: http.StatusOK},
		"a subdomain":                      {host: "docs.localhost", path: "/", want: "<title>docs</title>", status: http.StatusOK},
		"a route of a subdomain":           {host: "docs.localhost", path: "/guide/start", want: "<title>docs</title>", status: http.StatusOK},
		"a subdomain with no page":         {host: "blog.localhost", path: "/", want: "<title>apex</title>", status: http.StatusOK},
		"one site alone, at localhost":     {site: "docs", host: "localhost", path: "/", want: "<title>docs</title>", status: http.StatusOK},
		"a file every site shares":         {host: "docs.localhost", path: "/robots.txt", want: "shared", status: http.StatusOK},
		"a file of its own":                {host: "docs.localhost", path: "/ads.txt", want: "of docs", status: http.StatusOK},
		"the shared one, for the apex":     {host: "localhost", path: "/ads.txt", want: "of all", status: http.StatusOK},
		"what the site's page links":       {host: "docs.localhost", path: "/docs.svg", want: "<svg/>", status: http.StatusOK},
		"what another site's page links":   {host: "localhost", path: "/docs.svg", want: "not served", status: http.StatusNotFound},
		"the page is not a file of itself": {host: "localhost", path: "/docs.index.html", status: http.StatusNotFound},
		"a module they share":              {host: "docs.localhost", path: "/src/main.ts", want: "console.log", status: http.StatusOK},
	}
	app := apptest.App(t, map[string]string{
		"index.html":      `<title>apex</title><!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"docs.index.html": `<title>docs</title><link rel="icon" href="/docs.svg"><!-- importmap --><script type="module" src="/src/main.ts"></script>`,
		"docs.svg":        `<svg/>`, "robots.txt": "shared", "ads.txt": "of all", "docs.ads.txt": "of docs",
		"src/main.ts": `console.log(1);`,
	})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	bases := map[string]string{}
	logs := map[string]*lockedBuffer{}
	for _, name := range []string{"", "docs"} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		logged := &lockedBuffer{}
		bases[name], logs[name] = ln.Addr().String(), logged
		cache := t.TempDir()
		go func() {
			_ = Serve(ctx, ln, Options{
				Compiler: jsx.Compiler{}, Production: jsx.Compiler{Production: true}, Fetcher: npmtest.Client(t, ""), AppDir: app, Site: name, CacheDir: cache,
				LockID: "lock-1", Packages: []npm.Package{}, CDN: "https://cdn.test/npm/", Log: slog.New(slog.NewTextHandler(logged, nil)),
			})
		}()
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			addr := bases[tt.site]
			_, port, err := net.SplitHostPort(addr)
			require.NoError(t, err)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+tt.path, nil)
			require.NoError(t, err)
			req.Host = tt.host + ":" + port

			res, err := http.DefaultClient.Do(req)

			require.NoError(t, err)
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			assert.Equal(t, tt.status, res.StatusCode, string(body))
			assert.Contains(t, string(body), tt.want)
		})
	}
	_, port, err := net.SplitHostPort(bases[""])
	require.NoError(t, err)
	assert.Contains(t, logs[""].String(), "http://docs.localhost:"+port+"/", "where the other sites are")
	assert.Equal(t, 1, strings.Count(logs["docs"].String(), "msg=ready"), "one site alone has one address")
}
