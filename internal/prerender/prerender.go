// Package prerender is what udone build does last: it opens each page of the
// built app in a headless browser, where the app's own router renders it, and
// writes what the page shows into its HTML, so that the page shows before its
// scripts have run. The scripts then draw the page again, in place of what was
// written: this is not hydration.
//
// It is only an optimization: it writes what it can of each page, and a page
// that does not render, or a machine with no browser, does not fail the build.
// A browser that UDONE_BROWSER names and that cannot be used does. A request
// the app makes to its own server for what the build has no file for is held,
// never answered, so that what the app shows while it waits is written: no
// backend is asked while the app is built.
//
// The pages are found by following the app's links from /.
package prerender

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
)

// Options say what to prerender and with which browser.
type Options struct {
	App    fs.FS  // what it was built from, with the site's own files as in the output
	OutDir string // the built app
	// Base is the path the app is built to be served at, as udone build
	// -base gives it: "/", a path such as "/app/", or "./" for URLs
	// relative to the page. The app is served there to render.
	Base string
	// RendersInPlace says that the app draws in place of what its element
	// holds, as React and Preact do; else what was written is removed once
	// the app adds to it.
	RendersInPlace bool
	// React says that the app is React's, which needs reactQuiet.
	React   bool
	Browser browser.Options
	// NoBrowser, if not nil, is the error of a UDONE_BROWSER that is neither
	// a path nor an endpoint: Run fails with it once there is a page to render.
	NoBrowser error
}

// shellFile is the file of the output that has index.html as it was built, for
// a host to answer a path that has no page with: index.html has the page at /
// written into it, which is not what the app shows elsewhere.
const shellFile = "200.html"

// maxPages is how many pages Run renders at most.
const maxPages = 500

// How long a page has to render, and how long it must be still to count as
// rendered. React holds back the content that takes a Suspense fallback's
// place until 300 ms after one last came or went (FALLBACK_THROTTLE_MS in
// react-dom), though the data is there: a page of its still for less than that
// may be taken with the fallback. The rest is for React to draw it. Others do
// not wait as long, as a page that changes more often than that never counts.
const (
	pageTimeout = 15 * time.Second
	pageQuiet   = 200 * time.Millisecond
	reactQuiet  = 400 * time.Millisecond
)

// Report is what Run did.
type Report struct {
	Rendered int      // pages written rendered
	Warnings []string // what the user should know: a page not rendered, say
}

// takeOverScript removes what was prerendered into an element once the app
// adds to it what it draws, before the browser paints: Solid's render, for
// one, adds to an element rather than draw in place of what it holds. The
// first read of the element's innerHTML before that finds it empty, as it is in
// index.html: an app that draws only into an empty element, as those of
// TanStack Router do, would never start. An element of the head goes once the
// app adds one of its kind, as React does; one the app takes for its own, as
// Solid's useHead does, stays. Structured data is all of one kind, as an app
// that adds one adds all it had; but useHead, whose elements have data-dh,
// takes those of a page one by one, and there only the same text is a copy. It
// runs before the app's own scripts.
const takeOverScript = `for (const el of document.querySelectorAll("body [data-udone-prerendered]")) {
  const inPlace = el.dataset.udonePrerendered === "in-place";
  el.removeAttribute("data-udone-prerendered");
  const prerendered = [...el.childNodes];
  const { set } = Object.getOwnPropertyDescriptor(Element.prototype, "innerHTML");
  Object.defineProperty(el, "innerHTML", { configurable: true, set, get() {
    delete el.innerHTML;
    return el.lastChild === prerendered.at(-1) ? "" : el.innerHTML;
  } });
  const o = new MutationObserver((records) => {
    if (!records.some((r) => [...r.addedNodes].some((n) => !prerendered.includes(n)))) return;
    o.disconnect();
    delete el.innerHTML;
    if (inPlace) return;
    for (const n of prerendered) if (n.parentNode === el) n.remove();
  });
  o.observe(el, { childList: true });
}
const written = new Set(document.head.querySelectorAll("[data-udone-prerendered]"));
if (written.size > 0) {
  const kind = (el) => [el.localName, ...["name", "property", "http-equiv", "rel", "hreflang", "type", "media", "sizes"].map((a) => el.getAttribute(a)), el.hasAttribute("data-dh") ? el.textContent : ""].join("\n");
  for (const el of written) el.removeAttribute("data-udone-prerendered");
  const o = new MutationObserver((records) => {
    const added = new Set(records.flatMap((r) => [...r.addedNodes]).filter((n) => n instanceof Element && !written.has(n)).map(kind));
    for (const el of written) {
      if (!added.has(kind(el))) continue;
      written.delete(el);
      el.remove();
    }
    if (written.size === 0) o.disconnect();
  });
  o.observe(document.head, { childList: true });
}
`

// elsewhereScript undoes, at another path than those of the page at /, what was
// written into index.html, as a host may answer any path that has no file with
// it: the content is not shown, and is gone, with the head's elements, before
// the app's own scripts run. The head, title, language and direction are those
// of the build again. %s is an elsewhere.
const elsewhereScript = `((w) => {
  if (w.paths.includes(location.pathname)) return;
  const hidden = new CSSStyleSheet();
  hidden.replaceSync(w.mounts.map((id) => "#" + CSS.escape(id)).join() + "{visibility:hidden}");
  document.adoptedStyleSheets.push(hidden);
  document.addEventListener("readystatechange", () => {
    for (const id of w.mounts) document.getElementById(id)?.replaceChildren();
    const els = [...document.head.querySelectorAll("meta, link")];
    for (const b of w.head) {
      if (els[b.at]) els[b.at].insertAdjacentHTML("beforebegin", b.html);
      else document.head.insertAdjacentHTML("beforeend", b.html);
      if (b.replace) els[b.at]?.remove();
    }
    for (const el of document.head.querySelectorAll("[data-udone-prerendered]")) el.remove();
    document.title = w.title;
    document.documentElement.lang = w.lang;
    document.documentElement.dir = w.dir;
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter((s) => s !== hidden);
  }, { once: true });
})(%s);`

// elsewhere is what elsewhereScript has to know.
type elsewhere struct {
	Paths  []string `json:"paths"`  // where index.html is the page at /
	Mounts []string `json:"mounts"` // the ids of the elements written into
	// The head elements of index.html that the app changed or removed,
	// to put back.
	Head []builtElement `json:"head"`
	// Of index.html as it was built.
	Title string `json:"title"`
	Lang  string `json:"lang"`
	Dir   string `json:"dir"`
}

// builtElement is an element of index.html's head, as it was built, that the
// page at / does not have: HTML is put before the element At, by its index
// among the meta and link elements of that page's head, or at the end of the
// head if there is none such, and Replace says that it takes its place.
type builtElement struct {
	At      int    `json:"at"`
	HTML    string `json:"html"`
	Replace bool   `json:"replace"`
}

// Run renders the pages of the app built into o.OutDir and writes each into
// its file, as far as it rendered: one that shows nothing, and every page if
// udone has no browser to run, stays as it was built. An index.html with
// nowhere to render, as of a site with no app, is left alone. Run fails only
// if the output cannot be read or written, ctx ends, or the browser that
// UDONE_BROWSER names cannot be used: then it removes index.html, so that the
// output is not taken for a finished one.
func Run(ctx context.Context, o Options) (rep Report, err error) {
	indexFile := filepath.Join(o.OutDir, "index.html")
	content, err := os.ReadFile(indexFile)
	if err != nil {
		return rep, err
	}
	s, err := newShell(string(content))
	if err != nil {
		return rep, nil
	}
	// Whether or not the pages render, as the host is set to answer with it.
	if !isFile(o.App, o.OutDir, "/"+shellFile) {
		if err := os.WriteFile(filepath.Join(o.OutDir, shellFile), content, 0o644); err != nil {
			return rep, err
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return rep, err
	}
	// The pages are rendered at the app's path, which the links are read
	// against, escaped as the browser gives them, as /%E3%82%A2/ for /ア/.
	root := o.root()
	at := (&url.URL{Scheme: "http", Host: ln.Addr().String(), Path: root}).String()
	served := site{dir: o.OutDir, shell: string(content)}
	srv := &http.Server{Handler: below(root, served), ReadHeaderTimeout: 10 * time.Second}
	serving := make(chan error, 1)
	go func() { serving <- srv.Serve(ln) }()
	defer func() {
		closed := srv.Close()
		if err := <-serving; !errors.Is(err, http.ErrServerClosed) {
			closed = errors.Join(closed, err)
		}
		err = errors.Join(err, closed)
	}()

	var b *browser.Browser
	err = o.NoBrowser
	if err == nil {
		b, err = browser.Launch(ctx, o.Browser)
	}
	if err != nil {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		if o.NoBrowser != nil || o.Browser.Program != "" || o.Browser.Endpoint != nil {
			return rep, errors.Join(err, os.Remove(indexFile))
		}
		rep.Warnings = append(rep.Warnings, "prerender: no browser to render the pages in, so they are written as they were built: "+err.Error())
		return rep, nil
	}
	quiet := pageQuiet
	if o.React {
		quiet = reactQuiet
	}
	results, crawlWarnings := crawl(ctx, maxPages, func(ctx context.Context, p string) (pageResult, error) {
		return render(ctx, b, at+p, s.mounts, quiet, pageTimeout, func(u string) bool { return served.holds(u, root) })
	}, at, o.App, o.OutDir)
	// The pages are rendered: a browser that does not stop cleanly is worth
	// a warning, not a failed build.
	if err := b.Stop(); err != nil {
		rep.Warnings = append(rep.Warnings, "prerender: the browser did not stop cleanly: "+err.Error())
	}
	if err := ctx.Err(); err != nil {
		return rep, err
	}
	rep.Warnings = append(rep.Warnings, crawlWarnings...)
	address := localAddress(ln.Addr().String())
	var leftOut []found // the head elements that have address, by page
	for i := range results {
		c := &results[i]
		if _, depth, err := outputFile(c.path); err == nil {
			// The app's path on the site, as the take-over script and the
			// preloads have it from this page.
			c.result.rendered.toSite(at, strings.TrimSuffix(fromPage(depth, o.Base), "/"))
		}
		for _, element := range c.result.rendered.dropLocal(address) {
			leftOut = append(leftOut, found{page: c.path, text: element})
		}
	}
	rep.Warnings = append(rep.Warnings, leftOutWarnings(leftOut, address)...)
	if w := localWarning(results, address); w != "" {
		rep.Warnings = append(rep.Warnings, w)
	}
	rep.Warnings = append(rep.Warnings, loggedWarnings(results)...)
	return rep, write(o, s, results, at, &rep)
}

// found is what a page had, as a warning tells of it.
type found struct{ page, text string }

// onceEach is warning of each text of all once, with the first page that had
// it, in the order they were first found: texts of one key are one. at is
// that page and how many others had the text (see firstPage).
func onceEach(all []found, key func(text string) string, warning func(text, at string) string) []string {
	type seen struct {
		text  string   // as the first page had it
		pages []string // that had it, the first first
	}
	var order []*seen
	byKey := map[string]*seen{}
	for _, f := range all {
		k := key(f.text)
		e, ok := byKey[k]
		if !ok {
			e = &seen{text: f.text}
			byKey[k] = e
			order = append(order, e)
		}
		if !slices.Contains(e.pages, f.page) {
			e.pages = append(e.pages, f.page)
		}
	}
	var warnings []string
	for _, e := range order {
		warnings = append(warnings, warning(e.text, firstPage(e.pages)))
	}
	return warnings
}

// firstPage is the first of pages, with how many more there are, as
// "/ (and 2 more)".
func firstPage(pages []string) string {
	if more := len(pages) - 1; more > 0 {
		return fmt.Sprintf("%s (and %d more)", pages[0], more)
	}
	return pages[0]
}

// loggedWarnings warns of what the pages gave console.error, each once, with
// the first page that did.
func loggedWarnings(results []crawled) []string {
	var logged []found
	for _, c := range results {
		for _, text := range c.result.logged {
			text, _, _ = strings.Cut(strings.TrimSpace(text), "\n") // without the stack
			logged = append(logged, found{page: c.path, text: text})
		}
	}
	return onceEach(logged, func(text string) string { return text }, func(text, at string) string {
		return fmt.Sprintf("prerender: %s: the page logged an error: %s", at, oneLine(text))
	})
}

// leftOutWarnings warns of each head element left out of a page as it has
// address, where it was rendered (see dropLocal), once, with the first page
// that had it: a canonical link made from location.href is one, though its
// URL differs from page to page.
func leftOutWarnings(leftOut []found, address *regexp.Regexp) []string {
	url := regexp.MustCompile(`(?:` + address.String() + `)[^"'\s>]*`) // the address and the rest of its URL
	return onceEach(leftOut, func(element string) string { return url.ReplaceAllString(element, "") }, func(element, at string) string {
		return fmt.Sprintf("prerender: %s: left out %s, which has the address the page was rendered at: write your site's there", at, element)
	})
}

// localWarning warns of the pages that have address, where they were rendered,
// in their title or content, with the place in the first of them. It is "" if
// none has.
func localWarning(results []crawled, address *regexp.Regexp) string {
	var pages []string
	var place string
	for _, c := range results {
		if found := c.result.rendered.local(address); found != "" {
			if len(pages) == 0 {
				place = found
			}
			pages = append(pages, c.path)
		}
	}
	if len(pages) == 0 {
		return ""
	}
	return fmt.Sprintf("prerender: %s: has the address the page was rendered at, in %s: write your site's there, or work it out when the visitor acts, as in the click handler", firstPage(pages), place)
}

// crawled is a page and how rendering it went.
type crawled struct {
	path   string
	result pageResult
	err    error
}

// crawl renders the page at /, then those its links point at, and so on, until there is no new one or max have been taken, a few at once. Each
// page's links are followed as soon as it is rendered, so a slow page holds
// up no other. A link to a file of app's below dir, the output, that is not
// index.html is not a page. Links are read against at, the URL the app is
// served at (see pageLink). The results are in the order of their paths.
//
// A page is a file of the output, which several paths may name, as /en and
// /en/: the result has the one that overrides the others, and only the pages
// that the links of such lead to. All its paths are rendered, though the others
// come to nothing: /en may be linked only from /en/, and to skip /en/ where /en
// was found first would make the pages found hang on which rendered sooner.
func crawl(ctx context.Context, maxPages int, renderPage func(context.Context, string) (pageResult, error), at string, app fs.FS, dir string) ([]crawled, []string) {
	seen := map[string]bool{}
	files := map[string]bool{} // of the pages queued or rendered
	var queue []string
	cut := false
	add := func(p string) {
		if seen[p] {
			return
		}
		seen[p] = true
		if p != "/" && isFile(app, dir, p) {
			return
		}
		if file := pageFile(p); !files[file] {
			if len(files) == maxPages {
				cut = true
				return
			}
			files[file] = true
		}
		queue = append(queue, p)
	}
	add("/")
	workers := min(4, runtime.NumCPU())
	done := make(chan crawled)
	kept := map[string]crawled{} // by file
	for running := 0; running > 0 || (len(queue) > 0 && ctx.Err() == nil); {
		for running < workers && len(queue) > 0 && ctx.Err() == nil {
			p := queue[0]
			queue = queue[1:]
			running++
			go func() {
				r, err := renderPage(ctx, p)
				done <- crawled{path: p, result: r, err: err}
			}()
		}
		c := <-done
		running--
		file := pageFile(c.path)
		if other, ok := kept[file]; !ok || overrides(c.path, other.path) {
			kept[file] = c
		}
		for _, p := range c.linked(at) {
			add(p)
		}
	}
	var results []crawled
	for next := []string{"/"}; len(next) > 0; next = next[1:] {
		file := pageFile(next[0])
		if c, ok := kept[file]; ok {
			delete(kept, file)
			results = append(results, c)
			next = append(next, c.linked(at)...)
		}
	}
	slices.SortFunc(results, func(a, b crawled) int { return strings.Compare(a.path, b.path) })
	var warnings []string
	if cut && len(results) > 0 {
		warnings = append(warnings, fmt.Sprintf("prerender: the app has more than %d pages; the first %d found were rendered. If yours has no page %s, a relative link, as about/, leads there: write it from the root, as /about/", maxPages, maxPages, longest(results)))
	}
	return results, warnings
}

// longest is the longest path of results, cut to say in a line: a link relative
// to its own page, as about/ on /about/, leads to ever longer ones.
func longest(results []crawled) string {
	p := slices.MaxFunc(results, func(a, b crawled) int { return cmp.Compare(len(a.path), len(b.path)) }).path
	if len(p) > 60 {
		return strings.ToValidUTF8(p[:60], "") + "…"
	}
	return p
}

// linked are the paths of the pages c links to, sorted by link.
func (c crawled) linked(at string) []string {
	var pages []string
	for _, href := range slices.Sorted(slices.Values(c.result.links)) {
		if p, ok := pageLink(href, at); ok {
			pages = append(pages, p)
		}
	}
	return pages
}

// isFile reports whether the page path p names a file of app's that build put
// below dir, not a page. A file only the output has is a page an earlier
// build wrote: an output outside the app is not emptied.
func isFile(app fs.FS, dir, p string) bool {
	file, _, err := outputFile(p)
	if err != nil {
		return false
	}
	file = strings.TrimSuffix(file, "/index.html")
	if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file))); err != nil || info.IsDir() {
		return false
	}
	_, err = fs.Stat(app, file)
	return err == nil
}

// root is the path the app is served at, without its trailing slash: "" for
// the root of the host, and for URLs relative to the page.
func (o Options) root() string {
	if !strings.HasPrefix(o.Base, "/") {
		return ""
	}
	return strings.TrimSuffix(o.Base, "/")
}

// below serves h at the path root, as "/app", to which the paths h is given
// are relative; elsewhere, nothing.
func below(root string, h http.Handler) http.Handler {
	if root == "" {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := within(r.URL.Path, root)
		if !ok {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = p, ""
		h.ServeHTTP(w, r2)
	})
}

// write writes each page into its file as far as it rendered, with the
// preloads of the modules of the build that it loaded, read against at, the
// URL the app was served at. A page that shows nothing is written as it was
// built; one that threw, or was still busy when its time was up, is written
// as it was then, with a warning, as is one the browser failed to render.
func write(o Options, s shell, results []crawled, at string, rep *Report) error {
	s.inPlace = o.RendersInPlace
	sum := sha256.Sum256([]byte(takeOverScript))
	takeOver := "udone/prerender." + hex.EncodeToString(sum[:4]) + ".js"
	// Below the base, as the build's URLs: from a path, as a host may
	// answer with the page at / for a page deeper down; from ./,
	// relative to the output (see fromPage).
	takeOverURL := o.Base + takeOver
	type file struct{ name, content string }
	var files []file
	takesOver := false // whether a page has the script
	for _, c := range results {
		name, depth, err := outputFile(c.path)
		if err != nil {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("prerender: %s: %v", c.path, err))
			continue
		}
		var r rendered
		switch {
		case c.err != nil:
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("prerender: %s was not rendered, so it is written as it was built: %v", c.path, c.err))
		case c.result.threw != "":
			threw, _, _ := strings.Cut(strings.TrimSpace(c.result.threw), "\n") // without the stack
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("prerender: %s threw, so it is written as far as it got: %s; open it in udone dev to see where", c.path, oneLine(threw)))
		case c.result.late != "":
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("prerender: %s was still busy after %s, so it is written as it was then; it waited for %s", c.path, pageTimeout, c.result.late))
		}
		if c.err == nil && len(c.result.rendered.Mounts) > 0 {
			r = c.result.rendered
			rep.Rendered++
		} else if c.path == "/" {
			continue // as it was built
		}
		// If a script had added to the head's elements by the time the app
		// started, their indexes name others.
		if len(r.Changed) > 0 && len(headElements(s.page)) != r.Tags {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("prerender: %s: a script added to the head before the app ran, so the elements of index.html that the app changed are written as they were", c.path))
			r.Changed = nil
		}
		page := s.write(depth, r, takeOverURL, s.preloads(o.Base, scriptPaths(c.result.scripts, at)))
		// With URLs relative to the page, the app has no other path.
		if c.path == "/" && strings.HasPrefix(o.Base, "/") {
			root := (&url.URL{Path: o.root()}).EscapedPath()
			page, err = s.undoneElsewhere(page, r.Changed, []string{root + "/", root + "/index.html", root})
			if err != nil {
				return err
			}
		}
		takesOver = takesOver || strings.Contains(page, takeOver)
		files = append(files, file{name, s.comments.Replace(page)})
	}
	// The script first, so that no page written loads it missing if a
	// later one fails.
	if takesOver {
		files = slices.Insert(files, 0, file{takeOver, takeOverScript})
	}
	for _, f := range files {
		target := filepath.Join(o.OutDir, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(f.content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// heldKinds are the kinds of request, as the DevTools protocol names them, by
// which an app asks a server for data: those of them that site.holds says to
// hold are held (see heldPatterns). A <link rel="preload" as="fetch"> is of
// the kind Other, and so is a worker's script; were the preload answered, the
// fetch it is for would be given its answer.
var heldKinds = []string{"Fetch", "XHR", "EventSource", "Other"}

// holds reports whether a page's request for data (see heldKinds) for the
// URL u of the site served at root is held, never answered while the page
// renders: what the app asks its own server for that the build has no file
// for, which its backend would answer. What the app shows while it waits is
// then what is written, as no backend is asked while the app is built. A
// request for a file of the build is answered.
func (s site) holds(u, root string) bool {
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	p, ok := within(parsed.Path, root)
	return !ok || !s.has(p)
}

// has reports whether the site answers the path p with a file of the output:
// index.html, as the shell, for the page at /.
func (s site) has(p string) bool {
	name, _, err := s.file(p)
	return isRoot(p) || (err == nil && name != "")
}

// isRoot reports whether the path p names the page at /: / or /index.html.
func isRoot(p string) bool {
	page, ok := pagePath(path.Clean(p))
	return ok && page == "/"
}

// file is the name of the file of the output that the site answers the path p
// with, with its info, or "" if there is none: the page at / is the shell's.
// err is that of looking for the file, unless it is that there is none. A
// path with a backslash, which Windows takes for a separator, as in ..\,
// which would lead out of the output, names none.
func (s site) file(p string) (name string, info fs.FileInfo, err error) {
	if strings.Contains(p, `\`) || isRoot(p) {
		return "", nil, nil
	}
	name = filepath.Join(s.dir, filepath.FromSlash(strings.TrimPrefix(path.Clean(p), "/")))
	info, err = os.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, nil
	}
	if err != nil || info.IsDir() {
		return "", nil, err
	}
	return name, info, nil
}

// site serves the built app as a static host does that serves its
// index.html for any page: a document that is not a file is the shell.
// The output is not written to while it serves.
type site struct {
	dir   string
	shell string
}

func (s site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := path.Clean(r.URL.Path)
	name, info, err := s.file(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if name != "" {
		content, err := os.ReadFile(name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", contentType(p))
		http.ServeContent(w, r, "", info.ModTime(), bytes.NewReader(content))
		return
	}
	if isRoot(p) {
		p = "/"
	} else if r.Header.Get("Sec-Fetch-Dest") != "document" {
		http.NotFound(w, r)
		return
	}
	// Its URLs from where the page will be written, as relative URLs from
	// the page's own would name no file. A path with a backslash has none.
	_, depth, err := outputFile(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(relocate(s.shell, depth)))
}

// contentType is the type of the file at p, text/javascript for a script
// whatever the system's table says (Windows' may say text/plain).
func contentType(p string) string {
	ext := path.Ext(p)
	if ext == ".js" || ext == ".mjs" {
		return "text/javascript; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}
