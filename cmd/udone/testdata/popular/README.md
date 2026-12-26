# Apps as popular templates write them

`TestPopular` builds and uses each of these with the packages of its `js.lock`.
`TestPopular_Smoke` does so every night with npm's newest that `package.json`
allows.

| App | Written as | For |
|---|---|---|
| `tanstack-router` | TanStack Router's example `basic-react-query-file-based`, with the routes of `quickstart-file-based` | It draws only if its element is empty. File routes, TanStack Query, both devtools, Tailwind |
| `react-router` | create-vite's `react-ts`, with React Router's guide to data mode and zustand's README | The most used template and router, client only, with a lazy route and a store |
| `shadcn` | shadcn/ui's `vite-app`, with its button and chart on Radix | Components copied into the app, `@/`, Tailwind with a theme and a font from npm, recharts |
| `solid` | create-vite's `solid-ts`, with Solid Router's README | Solid, with lazy routes |

Entry points and setup are the template's. Each app has a button that counts,
shown on both of its pages. As the docs' From Vite page says, Vite's packages
are gone from `package.json`, `udone` is there, and `index.html` has
`<!-- importmap -->`.

Some things differ because udone cannot do them yet. Put them back when it can:

- `tanstack-router` holds `@tanstack/react-query-devtools` at 5.102 (#23),
  and has no npm aliases for TypeScript (#656).
- `shadcn` does not import `shadcn/tailwind.css` (#655), and has Radix, not Base
  UI, beside recharts (#23).

To move an app to newer packages, run `go run ./cmd/udone tidy -u` on it, and
delete the `js.importmap.json` it writes: the test makes that.

## Licences

The files come from these projects, all under the MIT License below.

- TanStack Router: Copyright (c) 2021-present Tanner Linsley
- shadcn/ui: Copyright (c) 2023 shadcn
- Vite: Copyright (c) 2019-present, VoidZero Inc. and Vite contributors
- React Router: Copyright (c) React Training LLC 2015-2019, Copyright (c) Remix Software Inc. 2020-2021, Copyright (c) Shopify Inc. 2022-2023
- Solid Router: Copyright (c) 2020-2022 Ryan Carniato
- zustand: Copyright (c) 2019 Paul Henschel

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
