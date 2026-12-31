package prerender

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
)

// watchScript runs in each page before the app: it notes when the DOM last
// changed, the errors nothing caught, and, once the HTML is parsed and before
// the app's module scripts run, the page's language and head as it was built:
// its meta and link elements, and all of them, to tell those the app adds.
// It also makes document.prerendering true, as in a page a browser prerenders,
// so the app can keep what depends on the visitor out of the HTML: nobody
// visits this page, so prerenderingchange never comes. And it notes the ids of
// the elements whose innerHTML a script read while they were empty.
const watchScript = `(() => {
  const w = { errors: [], changed: 0, built: null, foundEmpty: new Set() };
  const { get, ...inner } = Object.getOwnPropertyDescriptor(Element.prototype, "innerHTML");
  Object.defineProperty(Element.prototype, "innerHTML", { ...inner, get() {
    const html = get.call(this);
    if (html === "") w.foundEmpty.add(this.id);
    return html;
  } });
  Object.defineProperty(window, "__udonePrerender", { value: w });
  Object.defineProperty(document, "prerendering", { value: true });
  addEventListener("error", (e) => { w.errors.push(String((e.error && e.error.stack) || e.message)); });
  addEventListener("unhandledrejection", (e) => { w.errors.push("unhandled rejection: " + String((e.reason && e.reason.stack) || e.reason)); });
  const take = () => {
    if (w.built) return;
    const { lang, dir } = document.documentElement;
    w.built = { lang, dir, own: new Set(document.head.querySelectorAll("*")), tags: [...document.head.querySelectorAll("meta, link")].map((el) => ({ el, html: el.outerHTML })) };
  };
  document.addEventListener("readystatechange", take);
  if (document.readyState !== "loading") take(); // late: the page has no script, so its head is as built
  new MutationObserver(() => { w.changed = performance.now(); })
    .observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
})()`

// stateScript says whether the page has loaded, how long its DOM has not
// changed since, and the errors so far.
const stateScript = `(() => {
  const w = window.__udonePrerender;
  const nav = performance.getEntriesByType("navigation")[0];
  const loaded = document.readyState === "complete" && nav && nav.loadEventEnd > 0;
  return { complete: Boolean(w && loaded), quiet: w && loaded ? performance.now() - Math.max(w.changed, nav.loadEventEnd) : 0, errors: w ? w.errors : [] };
})()`

// jsonLD selects the scripts that hold structured data, which do not run.
const jsonLD = `script[type="application/ld+json"]`

// headTags selects the elements of the head that say something about the page.
// The links that load files are the build's, or the app's own to add again.
const headTags = `meta, link:not([rel~="stylesheet"], [rel~="modulepreload"], [rel~="preload"]), ` + jsonLD

// collectScript gives what the page shows, in the elements of the ids
// %s lists, what the app made of its language and head, and where its links
// go. A script's text is not escaped in HTML, where "</script>" in it would
// end it early, so a "<" in structured data is written as JSON's \u003C.
const collectScript = `((ids) => {
  for (const el of document.querySelectorAll(` + "'" + jsonLD + "'" + `)) {
    el.textContent = el.textContent.replaceAll("<", "\\u003C");
  }
  const mounts = {};
  for (const id of ids) {
    const el = document.getElementById(id);
    if (el && el.childNodes.length > 0) mounts[id] = el.innerHTML;
  }
  // An SVG <a>'s href is no string: its attribute, read against the page.
  const resolve = (a) => { try { return new URL(a.getAttribute("href"), document.baseURI).href; } catch { return ""; } };
  const links = [...document.querySelectorAll("a[href]")].filter((a) => !a.hasAttribute("download")).map(resolve).filter((href) => href !== "");
  const { built, foundEmpty } = window.__udonePrerender;
  const { lang, dir } = document.documentElement;
  const changed = {};
  built.tags.forEach(({ el, html }, i) => {
    const now = document.head.contains(el) ? el.outerHTML : "";
    if (now !== html) changed[i] = now;
  });
  const added = [...document.head.querySelectorAll(` + "'" + headTags + "'" + `)].filter((el) => !built.own.has(el)).map((el) => el.outerHTML);
  return {
    rendered: {
      mounts, title: document.title,
      lang: lang === built.lang ? null : lang, dir: dir === built.dir ? null : dir,
      tags: built.tags.length, changed, added, foundEmpty: ids.some((id) => foundEmpty.has(id)),
    },
    links,
  };
})(%s)`

// pageResult is what rendering a page found.
type pageResult struct {
	rendered rendered
	links    []string // as the browser resolved them
	scripts  []string // the URLs of the scripts the page loaded
	logged   []string // what it gave console.error
	threw    string   // the first error nothing caught, if one was thrown
	// late says what the page was still waited for when its time was up,
	// with the requests that failed, if it was.
	late string
}

// network keeps a page's requests that have not ended, by id, with their
// URLs; those of them held, which are not waited for, until they are
// released, after which none is held; when one last started
// or ended; those that failed, as "url: net::ERR_…", but those the page
// canceled; the URLs of the scripts it loaded; and what it gave
// console.error. The failures say why a module did not load when the server
// saw nothing wrong.
type network struct {
	mu       sync.Mutex
	inFlight map[string]string
	script   map[string]bool   // of the requests in flight, those for a script
	held     map[string]paused // by the request's id in the Network domain
	released bool
	changed  time.Time
	failed   []string
	scripts  []string
	logged   []string
}

// hold notes that the paused request p is held: it does not end until it is
// released. It reports false, holding nothing, once the held requests were
// released.
func (n *network) hold(p paused) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.released {
		return false
	}
	n.held[p.NetworkID] = p
	return true
}

// release gives the requests held, which are then waited for as any other,
// and holds no more.
func (n *network) release() []paused {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.released = true
	held := slices.Collect(maps.Values(n.held))
	clear(n.held)
	return held
}

// fail notes a request that failed.
func (n *network) fail(failure string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.failed = append(n.failed, failure)
}

func (n *network) listen(method string, params json.RawMessage) {
	var e struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL string `json:"url"`
		} `json:"request"`
		Type      string `json:"type"`
		Initiator struct {
			Type string `json:"type"`
		} `json:"initiator"`
		ErrorText string `json:"errorText"`
		Canceled  bool   `json:"canceled"`
	}
	if json.Unmarshal(params, &e) != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	switch method {
	case "Runtime.consoleAPICalled":
		if kind, text := browser.Console(params); kind == "error" {
			n.logged = append(n.logged, text)
		}
		return
	case "Network.requestWillBeSent":
		// A worker's script, which no element or script of the page asks
		// for, ends in the worker's session, not the page's: it would be
		// waited for until the time was up.
		if e.Type == "Script" && e.Initiator.Type == "other" && !strings.Contains(os.Getenv("UDONE_LP"), "scripts") { // experiment: Lightpanda says "other" of every request
			return
		}
		n.inFlight[e.RequestID] = e.Request.URL
		n.script[e.RequestID] = e.Type == "Script"
	case "Network.loadingFinished":
		if n.script[e.RequestID] {
			n.scripts = append(n.scripts, n.inFlight[e.RequestID])
		}
		delete(n.inFlight, e.RequestID)
		delete(n.script, e.RequestID)
	case "Network.loadingFailed":
		if !e.Canceled {
			n.failed = append(n.failed, n.inFlight[e.RequestID]+": "+e.ErrorText)
		}
		delete(n.inFlight, e.RequestID)
		delete(n.script, e.RequestID)
	default:
		return
	}
	n.changed = time.Now()
}

// busy says what to wait for: the requests in flight, or that none starts or
// ends within quiet. It is "" once there is nothing to wait for.
func (n *network) busy(quiet time.Duration) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	waited := maps.Clone(n.inFlight)
	maps.DeleteFunc(waited, func(id, _ string) bool {
		_, held := n.held[id]
		return held
	})
	if len(waited) > 0 {
		return "requests to end: " + strings.Join(slices.Sorted(maps.Values(waited)), ", ")
	}
	if time.Since(n.changed) < quiet {
		return "it to stop making requests"
	}
	return ""
}

// explain adds to waiting, what the page was waited for, the requests that
// failed, if any.
func (n *network) explain(waiting string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.failed) == 0 {
		return waiting
	}
	return waiting + "; requests that failed: " + strings.Join(n.failed, ", ")
}

// loaded are the URLs of the scripts the page loaded, and what it logged as
// errors.
func (n *network) loaded() (scripts, logged []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.scripts), slices.Clone(n.logged)
}

// paused is the part of Fetch.requestPaused that render reads.
type paused struct {
	RequestID string `json:"requestId"`
	NetworkID string `json:"networkId"`
	Request   struct {
		URL string `json:"url"`
	} `json:"request"`
}

// stateTimeout is how long the page has to say how it is (stateScript): one
// that does not answer in time is blocked, as by a synchronous
// XMLHttpRequest held, which the DevTools protocol does not tell from others.
const stateTimeout = time.Second

// render opens url in a page of b and waits until it is rendered: loaded,
// with no request in flight and its DOM unchanged for quiet, or limit has
// passed. A request of the page for data (see heldKinds) to the server at
// url's origin that holds says to hold, by its URL, is not answered, nor
// waited for, so that the page shows what it shows while it waits; but if the
// page stops answering, as a synchronous request blocks it, the requests held
// are sent to the server after all, as any other, and no more are held.
// render then takes what the elements of mounts hold, the
// page's links, and the scripts it loaded, with the first error thrown that
// nothing caught, and what it still waited for if limit passed. It fails
// only if the browser does.
func render(ctx context.Context, b *browser.Browser, url string, mounts []string, quiet, limit time.Duration, holds func(url string) bool) (_ pageResult, err error) {
	// Time to take what the page shows once limit has passed.
	ctx, cancel := context.WithTimeout(ctx, limit+5*time.Second)
	defer cancel()
	n := &network{inFlight: map[string]string{}, script: map[string]bool{}, held: map[string]paused{}, changed: time.Now()}
	var page *browser.Page
	var continued sync.WaitGroup
	// Not in listen, where the browser's events wait for the reply.
	send := func(p paused) {
		continued.Go(func() {
			if err := page.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, nil); err != nil && ctx.Err() == nil {
				n.fail(p.Request.URL + ": " + err.Error())
			}
		})
	}
	listen := func(method string, params json.RawMessage) {
		if method != "Fetch.requestPaused" {
			n.listen(method, params)
			return
		}
		var p paused
		if json.Unmarshal(params, &p) != nil {
			return
		}
		if !holds(p.Request.URL) || !n.hold(p) {
			send(p)
		}
	}
	page, err = b.Open(ctx, "about:blank", watchScript, listen)
	if err != nil {
		return pageResult{}, err
	}
	defer func() {
		err = errors.Join(err, page.Close())
		continued.Wait()
	}()
	if err := page.Call(ctx, "Runtime.enable", nil, nil); err != nil { // to hear the console from the first
		return pageResult{}, err
	}
	if err := page.Call(ctx, "Fetch.enable", map[string]any{"patterns": heldPatterns(url)}, nil); err != nil {
		return pageResult{}, err
	}
	// A service worker that took over the page would fetch for it, out of
	// its sight: its requests would be answered, not held.
	if err := page.Call(ctx, "Network.setBypassServiceWorker", map[string]any{"bypass": true}, nil); err != nil {
		return pageResult{}, err
	}
	if strings.Contains(os.Getenv("UDONE_LP"), "viewport") { // experiment: chrome-headless-shell's own
		if err := page.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 800, "height": 600, "deviceScaleFactor": 1, "mobile": false}, nil); err != nil {
			return pageResult{}, err
		}
	}
	if err := page.Navigate(ctx, url); err != nil {
		return pageResult{}, err
	}
	tick := time.NewTicker(pageQuiet / 4)
	defer tick.Stop()
	timeUp := time.NewTimer(limit)
	defer timeUp.Stop()
	waiting := "it to load"
	var threw, late string
	for done := false; !done; {
		var state struct {
			Complete bool     `json:"complete"`
			Quiet    float64  `json:"quiet"`
			Errors   []string `json:"errors"`
		}
		// A page that is navigating fails to evaluate for a moment: not yet.
		asking, cancelAsking := context.WithTimeout(ctx, stateTimeout)
		err := page.Eval(asking, stateScript, &state)
		cancelAsking()
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			for _, p := range n.release() {
				send(p)
			}
		}
		if err == nil {
			if len(state.Errors) > 0 {
				threw = state.Errors[0]
			}
			var reasons []string
			if !state.Complete {
				reasons = append(reasons, "it to load")
			} else if time.Duration(state.Quiet*float64(time.Millisecond)) < quiet {
				reasons = append(reasons, "its DOM to stop changing")
			}
			if busy := n.busy(quiet); busy != "" {
				reasons = append(reasons, busy)
			}
			if len(reasons) == 0 {
				break
			}
			waiting = strings.Join(reasons, ", and ")
		}
		select {
		case <-ctx.Done():
			return pageResult{}, ctx.Err()
		case <-timeUp.C:
			late = n.explain(waiting)
			done = true
		case <-tick.C:
		}
	}
	ids, err := json.Marshal(mounts)
	if err != nil {
		return pageResult{}, err
	}
	var out struct {
		Rendered rendered `json:"rendered"`
		Links    []string `json:"links"`
	}
	if err := page.Eval(ctx, fmt.Sprintf(collectScript, ids), &out); err != nil {
		return pageResult{}, err
	}
	scripts, logged := n.loaded()
	return pageResult{rendered: out.Rendered, links: out.Links, scripts: scripts, logged: logged, threw: threw, late: late}, nil
}

// heldPatterns are those of Fetch.enable for the requests of the kinds a
// page's server may hold, to the origin of url, the page's: the browser
// pauses those, and render answers or holds each.
func heldPatterns(url string) []map[string]string {
	origin := url
	if scheme, rest, ok := strings.Cut(url, "://"); ok {
		host, _, _ := strings.Cut(rest, "/")
		origin = scheme + "://" + host
	}
	var patterns []map[string]string
	for _, kind := range heldKinds {
		patterns = append(patterns, map[string]string{"urlPattern": origin + "/*", "resourceType": kind, "requestStage": "Request"})
	}
	return patterns
}
