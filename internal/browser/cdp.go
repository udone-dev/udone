package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// cdp is a connection to a Chromium browser over the Chrome DevTools
// Protocol, enough to open pages, hear which of their requests failed, and
// close them: what the tests say comes back over udone's own WebSocket, not
// over this one.
type cdp struct {
	conn *websocket.Conn
	url  string // its endpoint, ws://…/devtools/browser/…

	mu        sync.Mutex
	next      int64
	waiting   map[int64]chan cdpReply
	listeners map[string]func(method string, params json.RawMessage) // by session
	err       error                                                  // why the connection ended, once it has
}

// cdpReply is a reply to a call, or, with no ID, an event.
type cdpReply struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	SessionID string          `json:"sessionId"`
}

// dialCDP connects to the browser's endpoint, ws://…/devtools/browser/….
// The connection lasts until ctx is done or close is called.
func dialCDP(ctx context.Context, url string) (*cdp, error) {
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: direct})
	if err != nil {
		return nil, fmt.Errorf("connect to the browser: %w", err)
	}
	conn.SetReadLimit(-1)
	c := &cdp{conn: conn, url: url, waiting: map[int64]chan cdpReply{}, listeners: map[string]func(string, json.RawMessage){}}
	go c.read(context.WithoutCancel(ctx))
	return c, nil
}

// read hands each reply to its call, and each event of a session to its
// listener, until the connection ends.
func (c *cdp) read(ctx context.Context) {
	for {
		var r cdpReply
		if err := wsjson.Read(ctx, c.conn, &r); err != nil {
			c.mu.Lock()
			c.err = err
			for id, ch := range c.waiting {
				close(ch)
				delete(c.waiting, id)
			}
			c.mu.Unlock()
			return
		}
		if r.ID == 0 { // an event
			session := r.SessionID
			if r.Method == "Target.detachedFromTarget" && session == "" {
				// The browser's own, about a session: the page has closed.
				var detached struct {
					SessionID string `json:"sessionId"`
				}
				if json.Unmarshal(r.Params, &detached) == nil {
					session = detached.SessionID
				}
			}
			c.mu.Lock()
			listener := c.listeners[session]
			c.mu.Unlock()
			if listener != nil && session != "" {
				listener(r.Method, r.Params)
			}
			continue
		}
		c.mu.Lock()
		ch := c.waiting[r.ID]
		delete(c.waiting, r.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- r
		}
	}
}

// listen hands the events of the session to listener, one at a time, until
// the returned function is called.
func (c *cdp) listen(session string, listener func(method string, params json.RawMessage)) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listeners[session] = listener
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.listeners, session)
	}
}

// ErrGone is the error of a call to a browser that has exited, or whose
// connection has ended.
var ErrGone = errors.New("the browser has gone")

// sendTimeout is how long a command may take to send, to a browser that no
// longer reads.
const sendTimeout = 10 * time.Second

// call sends the command method with params and decodes its result into
// result, which may be nil.
func (c *cdp) call(ctx context.Context, method string, params, result any) error {
	return c.callIn(ctx, "", method, params, result)
}

// callIn is call in the session, one of a target attached to; "" is the
// browser's own.
func (c *cdp) callIn(ctx context.Context, session, method string, params, result any) error {
	ch := make(chan cdpReply, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return fmt.Errorf("%s: %w: %w", method, ErrGone, err)
	}
	c.next++
	id := c.next
	c.waiting[id] = ch
	c.mu.Unlock()
	if params == nil {
		params = struct{}{}
	}
	message := map[string]any{"id": id, "method": method, "params": params}
	if session != "" {
		message["sessionId"] = session
	}
	// The write is not ended with ctx, only no longer waited for: one cut short
	// closes the connection, and with it every other page.
	sent := make(chan error, 1)
	go func() {
		sending, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
		defer cancel()
		sent <- wsjson.Write(sending, c.conn, message)
	}()
	forget := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.waiting, id)
	}
	select {
	case <-ctx.Done():
		forget()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	case err := <-sent:
		if err != nil {
			forget()
			return fmt.Errorf("%s: %w", method, err)
		}
	}
	select {
	case <-ctx.Done():
		forget()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	case r, ok := <-ch:
		if !ok {
			return fmt.Errorf("%s: %w", method, ErrGone)
		}
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(r.Result, result)
	}
}

// close ends the connection, which the browser may have ended already.
func (c *cdp) close() error {
	if err := c.conn.CloseNow(); !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}
