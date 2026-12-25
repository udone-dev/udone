package prerender

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
// visits this page, so prerenderingchange never comes.
const watchScript = `(() => {
  const w = { errors: [], changed: 0, built: null };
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
  const { built } = window.__udonePrerender;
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
      tags: built.tags.length, changed, added,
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
// URLs; those of them held, which are not waited for; when one last started
// or ended; those that failed, as "url: net::ERR_…", but those the page
// canceled; the URLs of the scripts it loaded; and what it gave
// console.error. The failures say why a module did not load when the server
// saw nothing wrong.
type network struct {
	mu       sync.Mutex
	inFlight map[string]string
	script   map[string]bool // of the requests in flight, those for a script
	held     map[string]bool
	changed  time.Time
	failed   []string
	scripts  []string
	logged   []string
}

// hold notes that the request id is held: it never ends.
func (n *network) hold(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.held[id] = true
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
	maps.DeleteFunc(waited, func(id, _ string) bool { return n.held[id] })
	if len(waited) > 0 {
		return "requests to end: " + strings.Join(slices.Sorted(maps.Values(waited)), ", ")
	}
	if time.Since(n.changed) < quiet {
		return "it to stop making requests"
	}
	return ""
}

// explain adds to err the requests that failed, if any.
func (n *network) explain(err error) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.failed) == 0 {
		return err
	}
	return fmt.Errorf("%w; requests that failed: %s", err, strings.Join(n.failed, ", "))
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
	Kind      string `json:"resourceType"`
	Request   struct {
		URL string `json:"url"`
	} `json:"request"`
}

// render opens url in a page of b and waits until it is rendered: loaded,
// with no request in flight and its DOM unchanged for quiet, or limit has
// passed. A request of the page to the server at url's origin that holds
// says to hold, by its kind (as the DevTools protocol names it) and URL, is
// never answered, nor waited for, so that the page shows what it shows
// while it waits. render then takes what the elements of mounts hold, the
// page's links, and the scripts it loaded, with the first error thrown that
// nothing caught, and what it still waited for if limit passed. It fails
// only if the browser does.
func render(ctx context.Context, b *browser.Browser, url string, mounts []string, quiet, limit time.Duration, holds func(kind, url string) bool) (_ pageResult, err error) {
	// Time to take what the page shows once limit has passed.
	ctx, cancel := context.WithTimeout(ctx, limit+5*time.Second)
	defer cancel()
	n := &network{inFlight: map[string]string{}, script: map[string]bool{}, held: map[string]bool{}, changed: time.Now()}
	var page *browser.Page
	var continued sync.WaitGroup
	listen := func(method string, params json.RawMessage) {
		if method != "Fetch.requestPaused" {
			n.listen(method, params)
			return
		}
		var p paused
		if json.Unmarshal(params, &p) != nil {
			return
		}
		if holds(p.Kind, p.Request.URL) {
			n.hold(p.NetworkID)
			return
		}
		// Not here, where the browser's events wait for the reply.
		continued.Go(func() {
			if err := page.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, nil); err != nil && ctx.Err() == nil {
				n.fail(p.Request.URL + ": " + err.Error())
			}
		})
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
		if err := page.Eval(ctx, stateScript, &state); err == nil {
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
			late = n.explain(errors.New(waiting)).Error()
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
