# PROTOTYPE: rendering per request with no JavaScript on the server

Throwaway. `go run ./internal/ssrproto [-serve]`, after `udone build` in `app/`.

**Question:** can a server in any language answer with a page's real content, from a template made of what a browser renders at build?

**Answer:** yes for pages that show values, lists and booleans as they are; not for pages that compute with them, which the check refuses if its data shows it.

- Values, lists in lists, "none yet" and boolean ifs: 25 of 25 other data sets give what the browser renders, awkward strings included.
- `price.toFixed(2)`, `stock < 5`: refused by the check. The server would have to send what is shown.
- `status === "paid"`: missed unless a sample has "paid". The visitor's browser then corrects the page, but a crawler with no scripts reads the wrong text.
- Filling a template: 15 to 29 µs in Go. A render in a running browser: about 240 ms.
- Without the data in the page, the app's start shows "Loading…" again for about 95 ms. With it, no frame or one frame (15 ms) did.

**Not looked at:** Solid and Preact, more than one request in a page, data that depends on the URL or the time, a 404, the CSP of the inline script, a server that is not in Go.
