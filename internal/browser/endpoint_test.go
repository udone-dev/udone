package browser_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/foalk-inc/udone/internal/browser"
	"github.com/foalk-inc/udone/internal/offline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseEndpoint(t *testing.T) {
	tests := map[string]struct {
		value   string
		want    string
		wantErr string
	}{
		"websocket":      {value: "ws://127.0.0.1:9222/devtools/browser/0d6c", want: "ws://127.0.0.1:9222/devtools/browser/0d6c"},
		"secure":         {value: "wss://browsers.example/devtools/browser/0d6c", want: "wss://browsers.example/devtools/browser/0d6c"},
		"http":           {value: "http://chrome:9222", want: "http://chrome:9222"},
		"https":          {value: "https://browsers.example", want: "https://browsers.example"},
		"no scheme":      {value: "localhost:9222", wantErr: `the scheme "localhost" is neither ws nor http`},
		"a path":         {value: "/usr/bin/chromium", wantErr: `the scheme "" is neither ws nor http`},
		"no host":        {value: "http:///json", wantErr: "no host"},
		"another scheme": {value: "ftp://host:21", wantErr: `the scheme "ftp" is neither ws nor http`},
		"not a URL":      {value: "http://[::1", wantErr: "UDONE_BROWSER=http://[::1 is neither the full path of a browser nor a DevTools endpoint"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := browser.ParseEndpoint(tt.value)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.String())
		})
	}
}

// TestEndpoint_Secrets keeps the user, the password and the token of an endpoint that
// is of no use out of the error.
func TestEndpoint_Secrets(t *testing.T) {
	refuses := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(refuses.Close)
	namesNone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte(`{"webSocketDebuggerUrl":"http://host/?token=hunter2"}`))
		assert.NoError(t, err)
	}))
	t.Cleanup(namesNone.Close)
	at := func(server *httptest.Server) string { return strings.TrimPrefix(server.URL, "http://") }
	tests := map[string]struct{ value, want string }{
		"nothing listens":                {value: "ws://me:hunter2@127.0.0.1:1/devtools/browser/1?token=hunter2", want: "UDONE_BROWSER=ws://xxxxx@127.0.0.1:1/devtools/browser/1?xxxxx: "},
		"nothing listens, http":          {value: "http://me:hunter2@127.0.0.1:1?token=hunter2", want: "UDONE_BROWSER=http://xxxxx@127.0.0.1:1?xxxxx: "},
		"no WebSocket there":             {value: "ws://me:hunter2@" + at(refuses) + "/?token=hunter2", want: "/?xxxxx: "},
		"no DevTools there":              {value: "http://me:hunter2@" + at(refuses) + "?token=hunter2", want: "?xxxxx: /json/version: 404 Not Found"},
		"no WebSocket URL named":         {value: "http://me:hunter2@" + at(namesNone) + "?token=hunter2", want: "?xxxxx: /json/version names no WebSocket URL"},
		"another scheme":                 {value: "ftp://me:hunter2@host?token=hunter2", want: "UDONE_BROWSER=ftp://xxxxx@host?xxxxx is neither"},
		"no scheme":                      {value: "me:hunter2@host?token=hunter2", want: "UDONE_BROWSER=… is neither"},
		"a token for a user":             {value: "ws://hunter2@127.0.0.1:1/", want: "UDONE_BROWSER=ws://xxxxx@127.0.0.1:1/: "},
		"one slash":                      {value: "ws:/me:hunter2@host", want: "UDONE_BROWSER=… is neither"},
		"a password that is not escaped": {value: "ws://me:hunter2#@host?token=hunter2", want: "UDONE_BROWSER=… is neither"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond) // it is asked until then
			defer cancel()

			u, err := browser.ParseEndpoint(tt.value)
			if err == nil {
				_, err = browser.Launch(ctx, browser.Options{Endpoint: u})
			}

			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), "hunter2")
		})
	}
}

func TestConnectBrowser(t *testing.T) {
	f := newFakeBrowser(t)
	tests := map[string]string{
		"http, at the host it was reached at": f.server.URL,
		"websocket":                           "ws" + strings.TrimPrefix(f.server.URL, "http") + "/devtools/browser/1",
	}
	for name, endpoint := range tests {
		t.Run(name, func(t *testing.T) {
			u, err := browser.ParseEndpoint(endpoint)
			require.NoError(t, err)

			b, err := browser.Launch(t.Context(), browser.Options{Endpoint: u})

			require.NoError(t, err)
			version, err := b.Version(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "HeadlessChrome/159.0.8154.59", version)
			require.NoError(t, b.Stop())
			assert.Empty(t, f.Called("Browser.close"), "stop closed a browser udone did not start")
		})
	}
}

func TestBrowser_Open_DisposedOnDetach(t *testing.T) {
	f := newFakeBrowser(t)
	u, err := browser.ParseEndpoint(f.server.URL)
	require.NoError(t, err)
	b, err := browser.Launch(t.Context(), browser.Options{Endpoint: u})
	require.NoError(t, err)
	defer func() { assert.NoError(t, b.Stop()) }()

	page, err := b.Open(t.Context(), "http://127.0.0.1:1/page", "", nil)

	require.NoError(t, err)
	assert.NoError(t, page.Close())
	assert.JSONEq(t, `{"disposeOnDetach":true}`, string(f.Called("Target.createBrowserContext")[0]), "Ctrl-C leaves no pages in the browser")
	assert.JSONEq(t, `{"url":"http://127.0.0.1:1/page"}`, string(f.Called("Page.navigate")[0]))
}

func TestPage_Call(t *testing.T) {
	f := newFakeBrowser(t)
	u, err := browser.ParseEndpoint(f.server.URL)
	require.NoError(t, err)
	b, err := browser.Launch(t.Context(), browser.Options{Endpoint: u})
	require.NoError(t, err)
	defer func() { assert.NoError(t, b.Stop()) }()
	page, err := b.Open(t.Context(), "about:blank", "", nil)
	require.NoError(t, err)
	defer func() { assert.NoError(t, page.Close()) }()
	var version struct {
		Product string `json:"product"`
	}

	err = page.Call(t.Context(), "Emulation.setDeviceMetricsOverride", map[string]any{"width": 400}, &version)

	require.NoError(t, err)
	assert.JSONEq(t, `{"width":400}`, string(f.Called("Emulation.setDeviceMetricsOverride")[0]))
	assert.Equal(t, "HeadlessChrome/159.0.8154.59", version.Product, "the result, decoded")
}

func TestConnectBrowser_Offline(t *testing.T) {
	f := newFakeBrowser(t)
	saved := http.DefaultTransport
	http.DefaultTransport = offline.Transport{}
	defer func() { http.DefaultTransport = saved }()
	u, err := browser.ParseEndpoint(f.server.URL)
	require.NoError(t, err)

	b, err := browser.Launch(t.Context(), browser.Options{Endpoint: u})

	require.NoError(t, err, "-offline fetches nothing, and connecting to a browser is not fetching")
	require.NoError(t, b.Stop())
}

func TestConnectBrowser_NotListening(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()

	_, err = browser.Launch(ctx, browser.Options{Endpoint: u})

	assert.ErrorContains(t, err, "UDONE_BROWSER="+server.URL+": /json/version: 404 Not Found\nSet UDONE_BROWSER to ")
}

// TestPage_DevToolsURL names the page at the host udone reached the browser
// at, as UDONE_BROWSER names it, not the one the browser says it listens at.
func TestPage_DevToolsURL(t *testing.T) {
	f := newFakeBrowser(t)
	u, err := browser.ParseEndpoint(f.server.URL)
	require.NoError(t, err)
	b, err := browser.Launch(t.Context(), browser.Options{Endpoint: u, DevTools: true})
	require.NoError(t, err)
	defer func() { assert.NoError(t, b.Stop()) }()
	page, err := b.Open(t.Context(), "about:blank", "", nil)
	require.NoError(t, err)
	defer func() { assert.NoError(t, page.Close()) }()

	got := page.DevToolsURL()

	assert.Equal(t, "devtools://devtools/bundled/inspector.html?ws="+u.Host+"/devtools/page/T1", got)
}

// A call whose time runs out as it is sent ends alone: the browser stays for
// the others, as the pages rendered beside one that is slow.
func TestBrowser_CallCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	fake := newFakeBrowser(t)
	endpoint, err := url.Parse("ws" + strings.TrimPrefix(fake.server.URL, "http") + "/devtools/browser/1")
	require.NoError(t, err)
	b, err := browser.Launch(ctx, browser.Options{Endpoint: endpoint})
	require.NoError(t, err)
	defer func() { assert.NoError(t, b.Stop()) }()
	page, err := b.Open(ctx, "about:blank", "", func(string, json.RawMessage) {})
	require.NoError(t, err)

	for i := range 300 {
		short, stop := context.WithTimeout(ctx, time.Duration(i)*time.Microsecond)
		if err := page.Call(short, "Runtime.enable", nil, nil); err != nil {
			require.ErrorIs(t, err, context.DeadlineExceeded)
		}
		stop()
	}

	assert.NoError(t, page.Call(ctx, "Runtime.enable", nil, nil))
}

// A call to a browser that no longer reads ends with its context, as when the
// browser is stopped.
func TestBrowser_CallWedged(t *testing.T) {
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/devtools/browser/1", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer func() { assert.NoError(t, conn.CloseNow()) }()
		for range 5 { // what opening a page asks for, then no more
			var call struct {
				ID int64 `json:"id"`
			}
			if !assert.NoError(t, wsjson.Read(r.Context(), conn, &call)) {
				return
			}
			if !assert.NoError(t, wsjson.Write(r.Context(), conn, map[string]any{"id": call.ID, "result": map[string]any{"targetId": "T1"}})) {
				return
			}
		}
		<-release
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	defer close(release)
	endpoint, err := url.Parse("ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/1")
	require.NoError(t, err)
	b, err := browser.Launch(t.Context(), browser.Options{Endpoint: endpoint})
	require.NoError(t, err)
	page, err := b.Open(t.Context(), "about:blank", "", func(string, json.RawMessage) {})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()

	err = page.Call(ctx, "Runtime.evaluate", map[string]string{"expression": strings.Repeat("x", 64<<20)}, nil)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
}
