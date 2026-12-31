package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// direct is the HTTP client for the browser's DevTools endpoint. It is not
// net/http's default, which -offline replaces: connecting to a browser,
// one udone started or the one UDONE_BROWSER names, fetches nothing.
var direct = &http.Client{Transport: &http.Transport{}}

// ParseEndpoint reads a UDONE_BROWSER that is not the path of a program: a
// browser's DevTools endpoint, either
// its WebSocket URL, ws://host:port/devtools/browser/…, or the address of
// its HTTP endpoint, http://host:port, which names the WebSocket URL at
// /json/version.
func ParseEndpoint(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if strings.ContainsAny(value, "@?#") { // it may hold a secret
		if err != nil {
			value, err = "…", errors.New("it is not a URL")
		} else {
			value = withoutSecrets(u)
		}
	}
	if err == nil {
		switch {
		case u.Scheme != "ws" && u.Scheme != "wss" && u.Scheme != "http" && u.Scheme != "https":
			err = fmt.Errorf("the scheme %q is neither ws nor http", u.Scheme)
		case u.Host == "":
			err = errors.New("no host")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("UDONE_BROWSER=%s is neither the full path of a browser nor a DevTools endpoint, ws://host:port/devtools/browser/… or http://host:port: %w%s", value, err, fixNamed)
	}
	return u, nil
}

// withoutSecrets is u for an error, which may end in CI's log: without its user
// and its query, either of which may be a token. It is "…" if what is no user
// to net/url may be one, as in user:password@host or ws:/user:password@host.
func withoutSecrets(u *url.URL) string {
	if strings.Contains(u.Opaque+u.Path, "@") {
		return "…"
	}
	shown := *u
	if shown.User != nil {
		shown.User = url.User("xxxxx") // as net/url writes a password it leaves out
	}
	if shown.RawQuery != "" {
		shown.RawQuery = "xxxxx"
	}
	shown.Fragment, shown.RawFragment = "", ""
	return shown.String()
}

// endpointError is the error err of the browser at u, which UDONE_BROWSER
// names. net/http's errors repeat the URL, with its query: only why it failed
// is kept of them.
func endpointError(u *url.URL, err error) error {
	var request *url.Error
	if errors.As(err, &request) {
		err = request.Err
	}
	return namedError(withoutSecrets(u), err)
}

// connectBrowser connects to the running browser whose endpoint is u. A
// browser at an HTTP endpoint may still be starting, as one in a service
// container does, so it is asked until it answers or browserStartTimeout
// passes.
func connectBrowser(ctx context.Context, u *url.URL) (*Browser, error) {
	ws := u.String()
	if u.Scheme == "http" || u.Scheme == "https" {
		var err error
		if ws, err = versionEndpoint(ctx, u); err != nil {
			return nil, endpointError(u, err)
		}
	}
	c, err := dialCDP(ctx, ws)
	if err != nil {
		return nil, endpointError(u, err)
	}
	return &Browser{cdp: c}, nil
}

// versionEndpoint is the WebSocket URL that the browser at u names at
// /json/version, at the host u has: the browser names the one it listens
// at, which may not be how it is reached, from outside its container say.
func versionEndpoint(ctx context.Context, u *url.URL) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, browserStartTimeout)
	defer cancel()
	version := u.JoinPath("json", "version").String()
	for {
		ws, err := askVersion(ctx, version)
		if err == nil {
			parsed, err := url.Parse(ws)
			if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") {
				return "", errors.New("/json/version names no WebSocket URL")
			}
			parsed.Host = u.Host
			if u.Scheme == "https" {
				parsed.Scheme = "wss"
			}
			return parsed.String(), nil
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("/json/version: %w", err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func askVersion(ctx context.Context, version string) (_ string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, version, nil)
	if err != nil {
		return "", err
	}
	res, err := direct.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return "", errors.New(res.Status)
	}
	var v struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		return "", err
	}
	if v.WebSocketDebuggerURL == "" {
		return "", errors.New("no webSocketDebuggerUrl")
	}
	return v.WebSocketDebuggerURL, nil
}
