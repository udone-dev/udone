package pluginhost

import (
	"net/http"
	"net/http/httputil"
	"sync"
)

// gate is the HTTP proxy every request of the plugin page's browser context
// goes through, from the page, its workers and frames: it lets one go on to
// the host's own server and fails the others as the network would. It is the
// gate of udone run (#506) with no host allowed but udone's own and so no
// tunnels: the host's server speaks plain HTTP.
type gate struct {
	own     string // the host's server, host:port
	forward *httputil.ReverseProxy

	mu      sync.Mutex
	blocked []string // the hosts refused, in order, once each
}

func newGate(own string) *gate {
	return &gate{own: own, forward: &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL = r.In.URL // absolute, as a proxy is asked
			r.Out.Host = r.In.Host
		},
		Transport: &http.Transport{}, // not the environment's proxy
	}}
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if r.Method != http.MethodConnect {
		host = r.URL.Host
	}
	if r.Method == http.MethodConnect || host != g.own {
		g.block(host)
		// No answer, as a host that cannot be reached gives, so that the
		// page gets a network error, not a status.
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = conn.Close() // not actionable: the request is refused either way
			return
		}
		http.Error(w, "blocked by udone's plugin host", http.StatusForbidden)
		return
	}
	g.forward.ServeHTTP(w, r)
}

func (g *gate) block(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, h := range g.blocked {
		if h == host {
			return
		}
	}
	g.blocked = append(g.blocked, host)
}

// refused are the hosts the page tried to reach and was refused.
func (g *gate) refused() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.blocked...)
}
