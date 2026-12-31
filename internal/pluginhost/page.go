package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
)

// page is one page of the host, with its own instances of the plugins. It
// runs one transform at a time. p is nil until it has opened, and once it
// has died, until a transform takes it and opens it again.
type page struct {
	b         *browser.Browser // the browser it opened in
	p         *browser.Page
	transform string // the page's transform function, by its remote object ID
	plugins   []plugin
	// gone ends, with errCrashed or errClosed as its cause, when the page
	// crashes or closes.
	gone context.Context
	err  error // why it died or could not open, the last time
}

var (
	errCrashed = errors.New("the plugin page crashed")
	errClosed  = errors.New("the plugin page was closed")
	errTimeout = errors.New("the transform did not finish")
	// errHostClosed is the error of a transform after Close.
	errHostClosed = errors.New("the plugin host is closed")
)

// openTimeout is how long a page has to open and start its plugins.
const openTimeout = time.Minute

// open opens a page in b, imports the plugins into it and makes them for
// dev, as load does.
func (h *Host) open(ctx context.Context, b *browser.Browser) (*page, error) {
	gone, end := context.WithCancelCause(context.WithoutCancel(ctx))
	heard := func(method string, params json.RawMessage) {
		switch method {
		case "Inspector.targetCrashed":
			end(errCrashed)
		case "Inspector.detached", "Target.detachedFromTarget":
			end(errClosed)
		}
	}
	// A page that dies while it opens fails to open.
	openCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(gone, func() { cancel(context.Cause(gone)) })
	defer stop()
	p, err := b.OpenProxied(openCtx, h.origin+"/", noRTC, h.proxy, heard)
	if err == nil {
		pg := &page{b: b, p: p, gone: gone}
		if err = pg.start(openCtx, h.urls, h.eager); err == nil {
			return pg, nil
		}
		err = errors.Join(err, p.Close())
	}
	if cause := context.Cause(openCtx); ctx.Err() == nil && cause != nil {
		err = cause
	}
	end(errClosed)
	return nil, err
}

// start waits for the page to load, and imports the plugins at urls, with
// workers that start at once (eager) or when given work.
func (pg *page) start(ctx context.Context, urls []string, eager bool) error {
	// Inspector's events say when the page crashes or closes.
	if err := pg.p.Call(ctx, "Inspector.enable", nil, nil); err != nil {
		return err
	}
	if err := pg.waitLoaded(ctx); err != nil {
		return err
	}
	urlsJSON, err := json.Marshal(urls)
	if err != nil {
		return err
	}
	if err := pg.p.Eval(ctx, fmt.Sprintf(`import("/host.js").then((h) => h.load(%s, { eager: %t }))`, urlsJSON, eager), &pg.plugins); err != nil {
		return fmt.Errorf("load the plugins: %w", err)
	}
	var fn struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := pg.p.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "__udoneHost.transform"}, &fn); err != nil {
		return err
	}
	pg.transform = fn.Result.ObjectID
	return nil
}

// waitLoaded waits for the page to have loaded its document.
func (pg *page) waitLoaded(ctx context.Context) error {
	for range 500 {
		var ready bool
		if err := pg.p.Eval(ctx, `document.readyState === "complete" && location.pathname === "/"`, &ready); err == nil && ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return errors.New("the plugin page did not load")
}

// healthy reports whether pg is open, has not died, and is in the browser
// the host has now.
func (h *Host) healthy(pg *page) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return pg.p != nil && pg.gone.Err() == nil && pg.b == h.b
}

// drop closes pg, which died with err or no longer answers, for a transform
// to open it again.
func (pg *page) drop(err error) {
	pg.err = err
	if pg.p != nil {
		// Not actionable: the page is given up either way, and its browser
		// context goes with the browser if this fails.
		_ = pg.p.Close()
		pg.p = nil
	}
}

// renew opens pg again, in the browser the host has, or, if that has gone,
// in a new one.
func (h *Host) renew(ctx context.Context, pg *page) error {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	browserGone := errors.Is(pg.err, browser.ErrGone)
	pg.drop(pg.err)
	h.mu.Lock()
	b := h.b
	h.mu.Unlock()
	var err error
	if b == nil || browserGone {
		if b, err = h.restart(ctx, b); err != nil {
			return err
		}
	}
	opened, err := h.open(ctx, b)
	if err != nil && !browserGone && (errors.Is(err, browser.ErrGone) || errors.Is(err, context.DeadlineExceeded)) && h.ctx.Err() == nil {
		// The browser has gone, or no longer answers: once more in another.
		if b, err = h.restart(ctx, b); err != nil {
			return err
		}
		opened, err = h.open(ctx, b)
	}
	if err != nil {
		return fmt.Errorf("open the plugin page again: %w", err)
	}
	*pg = *opened
	return nil
}

// restart stops old, the host's browser, which has gone or does not answer,
// and starts another, unless another transform has already.
func (h *Host) restart(ctx context.Context, old *browser.Browser) (*browser.Browser, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errHostClosed
	}
	if h.b != old {
		return h.b, nil
	}
	if old != nil {
		// Not actionable: the browser has gone, and another replaces it.
		_ = old.Stop()
		h.b = nil
	}
	b, err := browser.Launch(ctx, h.launch)
	if err != nil {
		return nil, fmt.Errorf("start the browser again: %w", err)
	}
	h.b = b
	return b, nil
}

// take waits for a page no transform has, and opens it if it has died.
func (h *Host) take(ctx context.Context) (*page, error) {
	var pg *page
	select {
	case pg = <-h.idle:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-h.ctx.Done():
		return nil, errHostClosed
	}
	if h.ctx.Err() != nil {
		h.idle <- pg
		return nil, errHostClosed
	}
	if h.healthy(pg) {
		return pg, nil
	}
	if err := h.renew(ctx, pg); err != nil {
		pg.err = err
		h.idle <- pg
		return nil, err
	}
	return pg, nil
}

// Transformed is what Transform gives.
type Transformed struct {
	Code    string
	Changed bool          // whether some plugin transformed the file
	InPage  time.Duration // what the hooks took in the page, the protocol aside
}

// Transform runs, for command ("dev" or "build"), the transform hook of each
// plugin that takes the file id on code, in order, each on what the one before
// gave.
//
// A page that crashes, closes, or loses its browser during a hook is opened
// again, in a new browser if need be, and the hook runs once more there. A
// hook that takes longer than Options.Timeout fails, and its page is opened
// again for the next transform.
func (h *Host) Transform(ctx context.Context, command, id, code string) (Transformed, error) {
	t := Transformed{Code: code}
	for i, p := range h.plugins {
		if !p.takes(id) {
			continue
		}
		out, err := h.run(ctx, i, command, t.Code, id)
		if err != nil {
			return Transformed{}, fmt.Errorf("plugin %s: %s: %w", p.Name, id, err)
		}
		if out != nil {
			t.Code, t.Changed = out.Code, true
			t.InPage += time.Duration(out.MS * float64(time.Millisecond))
		}
	}
	return t, nil
}

// hooked is what the page's transform gives, null when the plugin leaves the
// file as it is.
type hooked struct {
	Code string  `json:"code"`
	MS   float64 `json:"ms"`
}

// run runs the page's transform with args in a page, and in another once if
// that page dies.
func (h *Host) run(ctx context.Context, args ...any) (*hooked, error) {
	var died error
	for {
		pg, err := h.take(ctx)
		if err != nil {
			return nil, errors.Join(died, err)
		}
		var out *hooked
		err = h.call(ctx, pg, &out, args...)
		var thrown *thrownError
		if err == nil || errors.As(err, &thrown) || ctx.Err() != nil {
			// The plugin's own error, or the caller gave up, which leaves
			// the page to finish the hook.
			h.idle <- pg
			return out, err
		}
		pg.drop(err)
		h.idle <- pg
		if h.ctx.Err() != nil {
			return nil, errHostClosed
		}
		if errors.Is(err, errTimeout) {
			return nil, err
		}
		if died != nil {
			return nil, fmt.Errorf("the plugin page died twice: %w", err)
		}
		died = err
	}
}

// thrownError is an exception the page's transform threw.
type thrownError struct{ message string }

func (e *thrownError) Error() string { return e.message }

// call calls the page's transform with args, by value, and decodes what it
// gives into result. The arguments go as values of the protocol, not in an
// expression, so that the page does not parse the code as a string literal.
// It ends, with the page's error, when the page crashes or closes, or
// when it takes longer than the host's timeout.
func (h *Host) call(ctx context.Context, pg *page, result any, args ...any) error {
	callCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(pg.gone, func() { cancel(context.Cause(pg.gone)) })
	defer stop()
	callCtx, cancelTimeout := context.WithTimeoutCause(callCtx, h.timeout, fmt.Errorf("%w in %v", errTimeout, h.timeout))
	defer cancelTimeout()

	values := make([]map[string]any, len(args))
	for i, a := range args {
		values[i] = map[string]any{"value": a}
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := pg.p.Call(callCtx, "Runtime.callFunctionOn", map[string]any{
		"objectId": pg.transform, "functionDeclaration": "function (...args) { return this(...args); }",
		"arguments": values, "awaitPromise": true, "returnByValue": true,
	}, &out)
	if err != nil {
		if cause := context.Cause(callCtx); ctx.Err() == nil && cause != nil {
			return cause
		}
		return err
	}
	if out.Exception != nil {
		if d := out.Exception.Exception.Description; d != "" {
			return &thrownError{d}
		}
		return &thrownError{out.Exception.Text}
	}
	if len(out.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(out.Result.Value, result)
}

// Close closes the pages and the browser and stops serving. A transform
// still running fails. Closing again gives what closing gave.
func (h *Host) Close() error {
	h.closeOnce.Do(func() { h.closeErr = h.close() })
	return h.closeErr
}

func (h *Host) close() error {
	h.cancel()
	h.opening.Wait()
	h.mu.Lock()
	h.closed = true
	b := h.b
	h.mu.Unlock()
	var err error
	if b != nil {
		err = b.Stop() // and with it every page
	}
	for _, srv := range []*http.Server{h.srv, h.gateSrv} {
		if srv == nil {
			continue
		}
		err = errors.Join(err, srv.Close())
		if e := <-h.served; !errors.Is(e, http.ErrServerClosed) {
			err = errors.Join(err, e)
		}
	}
	return err
}
