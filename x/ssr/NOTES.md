# x/ssr: a page with its data in the HTML, and no JavaScript on the server

An experiment, with no promise that it stays. Nothing of udone uses it.

    (cd x/ssr/apps/react && udone build)   # solid and preact too
    go run ./x/ssr -app react [-routes book,price]
    python x/ssr/fill.py "$TMP"/udone-x-ssr-*.json

**Question:** can a server in any language answer with a page's real content, though only a browser runs the app?

## How

1. At build, the browser renders a route with a mark in place of each value. Where a mark shows is where the value goes.
2. While it does, the app's code tells what it does with the marks (`track.go`): what it compares one with, which table it looks it up in, how it formats it. Each value it was compared with is then rendered too, and so on until nothing new is heard. What changes in the HTML becomes the template's choices and loops.
3. What a template cannot do is refused with the reason: data put in order or computed with, a regular expression, what only the visitor's browser knows.
4. The template is checked against the app as it is built, on 200 other data sets. One difference refuses it.
5. The server fills the template (JSON: text, values, formats, choices, loops) with its own API's answers, and puts the answers in the page. The app takes its first requests from there, and is shown once its HTML is the same.

A page that is refused is served as today, with the answers in it.

## What it gives

On 13 test pages in React, Solid and Preact, written for this:

- 11 have a template, the same as the browser in 201 of 201 data sets, filled by Go and by Python. They have lists in lists, empty lists, two requests, a 404, the URL's value, `title` and `og:title`, `switch`, `Map`, `includes`, a word the code puts together, `toFixed`, currency, percent, dates with a time zone, and today's date.
- 2 are refused, as they should be: a sorted list, and `localStorage`.
- 7 to 21 renders to find a template, and 4 to 6 s a page, most of it the check.
- In the pages watched as they load, the visitor saw no "Loading…" on the way.

## Open

- **Real apps.** None was tried.
- The routes and a sample of each answer are written by hand, in `main.go`.
- Refused though a template could do it: comparing two values of the data, `length` of a string, a format with no locale or time zone named (it is the visitor's).
- Two choices one inside the other, where the inner one is only met in the rare branch: the check refuses it, if its data gets there.
- A router's regular expression on the URL is let through, and only the check would find a mistake.
- An API must give dates as RFC 3339, a date alone, or milliseconds.
- A server needs the code that fills: about 300 lines of Go, 150 of Python.
- What is typed before the app takes over is lost, as with prerendering today.
