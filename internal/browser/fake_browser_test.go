package browser_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/stretchr/testify/assert"
)

// fakeBrowser answers /json/version as Chrome does, naming the host it
// listens at, and takes a CDP connection at /devtools/browser/1 that answers
// every command, keeping the parameters of each.
type fakeBrowser struct {
	server *httptest.Server

	mu     sync.Mutex
	params map[string][]json.RawMessage // by method
}

// Called is the parameters of each call of method, in order.
func (f *fakeBrowser) Called(method string) []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.params[method]
}

// newFakeBrowser starts a fakeBrowser, which the test's end stops.
func newFakeBrowser(tb testing.TB) *fakeBrowser {
	tb.Helper()
	f := &fakeBrowser{params: map[string][]json.RawMessage{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte(`{"Browser":"HeadlessChrome/159.0.8154.59","webSocketDebuggerUrl":"ws://0.0.0.0:9222/devtools/browser/1"}`))
		assert.NoError(tb, err)
	})
	mux.HandleFunc("/devtools/browser/1", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { assert.NoError(tb, conn.CloseNow()) }()
		for {
			var call struct {
				ID     int64           `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if wsjson.Read(r.Context(), conn, &call) != nil {
				return
			}
			f.mu.Lock()
			f.params[call.Method] = append(f.params[call.Method], call.Params)
			f.mu.Unlock()
			result := map[string]any{"product": "HeadlessChrome/159.0.8154.59", "targetId": "T1"}
			if wsjson.Write(r.Context(), conn, map[string]any{"id": call.ID, "result": result}) != nil {
				return
			}
		}
	})
	f.server = httptest.NewServer(mux)
	tb.Cleanup(f.server.Close)
	return f
}
