# x/ssr: a page with its data in the HTML, and no JavaScript on the server

An experiment, with no promise that it stays. Nothing of udone uses it.

    (cd x/ssr/apps/react && udone build)   # solid and preact too
    go run ./x/ssr -app react [-routes book,price]

**Question:** can a server in any language answer with a page's real content, though only a browser runs the app?

**How:** at build, the browser renders each route with marked data, then with every word and number of the app's own code, null, "", both booleans, and lists of 0, 1 and 2 items. What changes in the HTML becomes a template: text, values, choices and loops, as JSON. 200 other data sets are then rendered both ways, and a page on which they differ once is left to the app. The server fills the template with what its own API answers, and puts the answers in the page, from which the app takes its first requests.

**Answer:** yes, with no change to the app, on the test pages, in React, Solid and Preact, filled by Go or Python.

| Page | |
|---|---|
| Values, lists in lists, empty lists, 404, title and og:title | template |
| `status === "paid"`, `stock < 5`, a table looked up by a word | template, with no sample that has them |
| Two requests, the URL's own value | template |
| `price.toFixed(2)`, today's date | found out, and left to the app: the visitor sees it, a reader with no scripts does not |

About 5 s for a page at build. The app takes over with no frame in between.

**Open:**

- The check can only find what its data shows. Words the app makes up (`"pa" + "id"`), or gets from a package, are not in its code.
- Formatted numbers and dates: the server sends them as text, or udone learns the usual ones.
- Only `.tsx` below `src/` is read; the routes and a sample of each answer are written by hand in `main.go`.
- State from elsewhere: `localStorage`, the window's size, the visitor's language.
- During the take-over two copies of the page exist: ids are there twice, and a rule for `#root` does not apply to the first.
- Real apps, and how the time grows with their size.
