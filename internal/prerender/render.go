package prerender

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
  document.addEventListener("readystatechange", () => {
    if (w.built) return;
    const { lang, dir } = document.documentElement;
    w.built = { lang, dir, own: new Set(document.head.querySelectorAll("*")), tags: [...document.head.querySelectorAll("meta, link")].map((el) => ({ el, html: el.outerHTML })) };
  });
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
  const links = [...document.querySelectorAll("a[href]")].filter((a) => !a.hasAttribute("download")).map((a) => a.href);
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
}

// network keeps a page's requests that have not ended, by id, with their
// URLs; when one last started or ended; and those that failed, as
// "url: net::ERR_…", but those the page canceled. The failures say why a
// module did not load when the server saw nothing wrong.
type network struct {
	mu       sync.Mutex
	inFlight map[string]string
	changed  time.Time
	failed   []string
}

func (n *network) listen(method string, params json.RawMessage) {
	var e struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL string `json:"url"`
		} `json:"request"`
		ErrorText string `json:"errorText"`
		Canceled  bool   `json:"canceled"`
	}
	if json.Unmarshal(params, &e) != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	switch method {
	case "Network.requestWillBeSent":
		n.inFlight[e.RequestID] = e.Request.URL
	case "Network.loadingFinished":
		delete(n.inFlight, e.RequestID)
	case "Network.loadingFailed":
		if !e.Canceled {
			n.failed = append(n.failed, n.inFlight[e.RequestID]+": "+e.ErrorText)
		}
		delete(n.inFlight, e.RequestID)
	default:
		return
	}
	n.changed = time.Now()
}

// idle reports whether no request is in flight, nor has started or ended
// within quiet.
func (n *network) idle(quiet time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.inFlight) == 0 && time.Since(n.changed) >= quiet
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

// render opens url in a page of b and waits until it is rendered: loaded,
// with no request in flight and its DOM unchanged for pageQuiet. It then
// takes what the elements of mounts hold, and the page's links. An error
// thrown that nothing caught fails the page.
func render(ctx context.Context, b *browser.Browser, url string, mounts []string) (_ pageResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	n := &network{inFlight: map[string]string{}, changed: time.Now()}
	page, err := b.Open(ctx, url, watchScript, n.listen)
	if err != nil {
		return pageResult{}, err
	}
	defer func() { err = errors.Join(err, page.Close()) }()
	tick := time.NewTicker(pageQuiet / 4)
	defer tick.Stop()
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
			if state.Complete && time.Duration(state.Quiet*float64(time.Millisecond)) >= pageQuiet && n.idle(pageQuiet) {
				break
			}
		}
		select {
		case <-ctx.Done():
			return pageResult{}, n.explain(fmt.Errorf("not rendered within %s", pageTimeout))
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
	return pageResult{rendered: out.Rendered, links: out.Links}, nil
}
