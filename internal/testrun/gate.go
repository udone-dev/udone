package testrun

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// gate is the HTTP proxy every request of udone run's browser context goes
// through, from the page, its workers and frames, and the pages it opens:
// it lets one go on to udone's server or a host the module may reach, and
// fails the others as the network would, telling blocked of the host.
type gate struct {
	own     string // udone's server, host:port
	net     Net
	blocked func(host string)
	ctx     context.Context // ends the tunnels
	forward *httputil.ReverseProxy
	dial    net.Dialer
	wg      sync.WaitGroup // the tunnels
}

// gateDialTimeout is how long the gate tries to reach a host.
const gateDialTimeout = 30 * time.Second

func newGate(ctx context.Context, own string, n Net, blocked func(host string)) *gate {
	g := &gate{own: own, net: n, blocked: blocked, ctx: ctx, dial: net.Dialer{Timeout: gateDialTimeout}}
	g.forward = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL = r.In.URL // absolute, as a proxy is asked
			r.Out.Host = r.In.Host
		},
		Transport: &http.Transport{DialContext: g.dial.DialContext}, // not the environment's proxy
	}
	return g
}

// allows reports whether the module may reach host, host[:port].
func (g *gate) allows(host string) bool {
	return host == g.own || g.net.allows(&url.URL{Host: host})
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if r.Method != http.MethodConnect {
		host = r.URL.Host
	}
	if host == "" {
		http.Error(w, "udone run's proxy takes requests of the page only", http.StatusBadRequest)
		return
	}
	if !g.allows(host) {
		g.blocked(shownHost(host, r.Method == http.MethodConnect))
		g.fail(w)
		return
	}
	if r.Method != http.MethodConnect {
		g.forward.ServeHTTP(w, r)
		return
	}
	up, err := g.dial.DialContext(r.Context(), "tcp", host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	conn, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = up.Close() // not actionable: the tunnel is not made
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	g.wg.Go(func() { g.tunnel(conn, buffered.Reader, up) })
}

// fail ends the request with no answer, as a host that cannot be reached
// does, so that the page gets a network error, not a status.
func (g *gate) fail(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "blocked by udone run", http.StatusForbidden)
		return
	}
	_ = conn.Close() // not actionable: the request is refused either way
}

// tunnel joins the page's conn, from which buffered reads, to up, the host,
// until either ends or g.ctx is done.
func (g *gate) tunnel(conn net.Conn, buffered io.Reader, up net.Conn) {
	stop := context.AfterFunc(g.ctx, func() {
		_ = conn.Close() // not actionable: closing to end the tunnel
		_ = up.Close()   // not actionable: closing to end the tunnel
	})
	defer stop()
	defer func() {
		_ = conn.Close() // not actionable: the tunnel has ended
		_ = up.Close()   // not actionable: the tunnel has ended
	}()
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(up, buffered) // not actionable: either side may end the tunnel
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, up) // not actionable: either side may end the tunnel
		done <- struct{}{}
	}()
	<-done // the other copy ends as the connections close
}

// shownHost is host as udone names it: with no port where it is the
// scheme's own, 443 for a tunnel and 80 otherwise.
func shownHost(host string, tunnel bool) string {
	port := ":80"
	if tunnel {
		port = ":443"
	}
	return strings.TrimSuffix(host, port)
}
