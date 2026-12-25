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
}

// network keeps a page's requests that have not ended, by id, with their
// URLs; when one last started or ended; those that failed, as
// "url: net::ERR_…", but those the page canceled; the URLs of the scripts it
// loaded; and what it gave console.error. The failures say why a module did not load when the
// server saw nothing wrong.
type network struct {
	mu       sync.Mutex
	inFlight map[string]string
	script   map[string]bool // of the requests in flight, those for a script
	changed  time.Time
	failed   []string
	scripts  []string
	logged   []string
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
	if len(n.inFlight) > 0 {
		return "requests to end: " + strings.Join(slices.Sorted(maps.Values(n.inFlight)), ", ")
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

// render opens url in a page of b and waits until it is rendered: loaded,
// with no request in flight and its DOM unchanged for quiet. It then
// takes what the elements of mounts hold, the page's links, and the scripts
// it loaded. An error
// thrown that nothing caught fails the page; one that is not rendered in time
// says what it was waited for.
func render(ctx context.Context, b *browser.Browser, url string, mounts []string, quiet time.Duration) (_ pageResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	n := &network{inFlight: map[string]string{}, script: map[string]bool{}, changed: time.Now()}
	page, err := b.Open(ctx, "about:blank", watchScript, n.listen)
	if err != nil {
		return pageResult{}, err
	}
	defer func() { err = errors.Join(err, page.Close()) }()
	if err := page.Call(ctx, "Runtime.enable", nil, nil); err != nil { // to hear the console from the first
		return pageResult{}, err
	}
	if err := page.Navigate(ctx, url); err != nil {
		return pageResult{}, err
	}
	tick := time.NewTicker(pageQuiet / 4)
	defer tick.Stop()
	waiting := "it to load"
	for {
		var state struct {
			Complete bool     `json:"complete"`
			Quiet    float64  `json:"quiet"`
			Errors   []string `json:"errors"`
		}
		// A page that is navigating fails to evaluate for a moment: not yet.
		if err := page.Eval(ctx, stateScript, &state); err == nil {
			if len(state.Errors) > 0 {
				return pageResult{}, fmt.Errorf("the page threw: %s", state.Errors[0])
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
			return pageResult{}, n.explain(fmt.Errorf("not rendered within %s, waiting for %s", pageTimeout, waiting))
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
	if len(out.Rendered.Mounts) == 0 {
		return pageResult{}, n.explain(errors.New("the app rendered nothing into #" + strings.Join(mounts, ", #")))
	}
	scripts, logged := n.loaded()
	return pageResult{rendered: out.Rendered, links: out.Links, scripts: scripts, logged: logged}, nil
}
