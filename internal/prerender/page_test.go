package prerender

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testOrigin = "http://127.0.0.1:5000"

func TestPageLink(t *testing.T) {
	tests := map[string]struct {
		href string
		want string
		ok   bool
	}{
		"the root":             {href: testOrigin + "/", want: "/", ok: true},
		"a page":               {href: testOrigin + "/about", want: "/about", ok: true},
		"a trailing slash":     {href: testOrigin + "/about/", want: "/about/", ok: true},
		"a fragment":           {href: testOrigin + "/about#team", want: "/about", ok: true},
		"a query":              {href: testOrigin + "/search?q=a", want: "/search", ok: true},
		"index.html":           {href: testOrigin + "/docs/index.html", want: "/docs/", ok: true},
		"an .html page":        {href: testOrigin + "/legal.html", want: "/legal.html", ok: true},
		"escaped":              {href: testOrigin + "/caf%C3%A9", want: "/caf%C3%A9", ok: true},
		"dots":                 {href: testOrigin + "/a/../b", want: "/b", ok: true},
		"a file":               {href: testOrigin + "/logo.svg"},
		"a script":             {href: testOrigin + "/src/main.1a2b3c4d.js"},
		"another origin":       {href: "https://example.com/about"},
		"another port":         {href: "http://127.0.0.1:5001/about"},
		"another scheme":       {href: "mailto:a@example.com"},
		"javascript":           {href: "javascript:void(0)"},
		"not a URL":            {href: "http://[::1"},
		"https at the same IP": {href: "https://127.0.0.1:5000/about"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := pageLink(tt.href, testOrigin)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPageLink_Path(t *testing.T) {
	at := testOrigin + "/app"
	tests := map[string]struct {
		href string
		want string
		ok   bool
	}{
		"the app's root":        {href: at + "/", want: "/", ok: true},
		"the app's root, no /":  {href: at, want: "/", ok: true},
		"a page":                {href: at + "/about", want: "/about", ok: true},
		"out of the path":       {href: testOrigin + "/about"},
		"a path that starts so": {href: testOrigin + "/application"},
		"another origin":        {href: "https://example.com/app/about"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := pageLink(tt.href, at)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPagePath(t *testing.T) {
	tests := map[string]struct {
		path string
		want string
		ok   bool
	}{
		"the root":    {path: "/", want: "/", ok: true},
		"a page":      {path: "/404", want: "/404", ok: true},
		"a slash":     {path: "/a/b/", want: "/a/b/", ok: true},
		"slashes":     {path: "/a//b//", want: "/a/b/", ok: true},
		"404, slash":  {path: "/404/", want: "/404", ok: true},
		"html, slash": {path: "/a.html/", want: "/a.html", ok: true},
		"relative":    {path: "about"},
		"empty":       {path: ""},
		"a file":      {path: "/robots.txt"},
		"a full URL":  {path: "https://example.com/"},
		"root index":  {path: "/index.html", want: "/", ok: true},
		"an .html":    {path: "/a.html", want: "/a.html", ok: true},
		"out and in":  {path: "/../a", want: "/a", ok: true},
		"dot in path": {path: "/v1.2/notes", want: "/v1.2/notes", ok: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := pagePath(tt.path)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestOutputFile(t *testing.T) {
	tests := map[string]struct {
		path    string
		file    string
		depth   int
		wantErr bool
	}{
		"the root":      {path: "/", file: "index.html"},
		"a page":        {path: "/about", file: "about/index.html", depth: 1},
		"a slash":       {path: "/about/", file: "about/index.html", depth: 1},
		"nested":        {path: "/docs/start", file: "docs/start/index.html", depth: 2},
		"an .html page": {path: "/legal.html", file: "legal.html"},
		"not found":     {path: "/404", file: "404.html"},
		"a post 404":    {path: "/posts/404", file: "posts/404/index.html", depth: 2},
		"nested .html":  {path: "/a/b.html", file: "a/b.html", depth: 1},
		"escaped":       {path: "/caf%C3%A9", file: "café/index.html", depth: 1},
		"a space":       {path: "/a%20b", file: "a b/index.html", depth: 1},
		"a colon":       {path: "/a:b", wantErr: true},
		"a backslash":   {path: "/a%5Cb", wantErr: true},
		"an escaped ..": {path: "/%2E%2E/x", wantErr: true},
		"a control":     {path: "/a%0Ab", wantErr: true},
		"bad escape":    {path: "/a%zz", wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			file, depth, err := outputFile(tt.path)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.file, file)
			assert.Equal(t, tt.depth, depth)
		})
	}
}

// testPage is index.html as build writes it.
const testPage = `<!doctype html>
<html>
  <head>
    <title>Shop</title>
    <link rel="icon" href="favicon.svg" />
    <link rel="stylesheet" href="./src/style.1a2b3c4d.css" />
    <script type="importmap">{"imports":{"react":"./udone/npm/1a2b3c4d/react.js"},"integrity":{"./udone/npm/1a2b3c4d/react.js":"sha384-x"}}</script><link rel="modulepreload" href="./udone/npm/1a2b3c4d/react.js" integrity="sha384-x">
  </head>
  <body>
    <a href="https://example.com/">elsewhere</a>
    <a href="#top">top</a>
    <a href="/about">about</a>
    <div id="root"></div>
    <script type="module" src="./src/main.1a2b3c4d.js"></script>
  </body>
</html>`

func TestNewShell(t *testing.T) {
	tests := map[string]struct {
		page    string
		mounts  []string
		wantErr bool
	}{
		"one":              {page: testPage, mounts: []string{"root"}},
		"two":              {page: `<body><header id="nav"></header><main id='app'>` + "\n" + `</main></body>`, mounts: []string{"nav", "app"}},
		"in the head":      {page: `<head><div id="root"></div></head><body></body>`, wantErr: true},
		"no body":          {page: `<div id="root"></div>`, wantErr: true},
		"not empty":        {page: `<body><div id="root">Loading…</div></body>`, wantErr: true},
		"a script":         {page: `<body><script id="data"></script></body>`, wantErr: true},
		"a template":       {page: `<body><template id="row"></template><div id="root"></div></body>`, mounts: []string{"root"}},
		"no id":            {page: `<body><div class="root"></div></body>`, wantErr: true},
		"an id like class": {page: `<body><div data-id="x"></div></body>`, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(tt.page)

			if tt.wantErr {
				assert.ErrorIs(t, err, errNoMount)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.mounts, s.mounts)
		})
	}
}

func TestShell_Write(t *testing.T) {
	s, err := newShell(testPage)
	require.NoError(t, err)
	r := rendered{Mounts: map[string]string{"root": `<main><h1>Shop &amp; more</h1></main>`}, Title: "Shop & more"}

	got := s.write(0, r, "")

	want := `<!doctype html>
<html>
  <head>
    <title>Shop &amp; more</title>
    <link rel="icon" href="favicon.svg" />
    <link rel="stylesheet" href="./src/style.1a2b3c4d.css" />
    <script type="importmap">{"imports":{"react":"./udone/npm/1a2b3c4d/react.js"},"integrity":{"./udone/npm/1a2b3c4d/react.js":"sha384-x"}}</script><link rel="modulepreload" href="./udone/npm/1a2b3c4d/react.js" integrity="sha384-x">
  </head>
  <body>
    <a href="https://example.com/">elsewhere</a>
    <a href="#top">top</a>
    <a href="/about">about</a>
    <div id="root"><main><h1>Shop &amp; more</h1></main></div>
    <script type="module" src="./src/main.1a2b3c4d.js"></script>
  </body>
</html>`
	assert.Equal(t, want, got, "the page is the build's but for the content and the title")
}

func TestShell_Write_Nested(t *testing.T) {
	s, err := newShell(testPage)
	require.NoError(t, err)
	r := rendered{Mounts: map[string]string{"root": `<a href="team">team</a>`}}

	got := s.write(2, r, "udone/prerender.1a2b3c4d.js")

	assert.Contains(t, got, `<title>Shop</title>`, "no title: the shell's")
	assert.Contains(t, got, `href="../../favicon.svg"`)
	assert.Contains(t, got, `href="../../src/style.1a2b3c4d.css"`)
	assert.Contains(t, got, `{"imports":{"react":"../../udone/npm/1a2b3c4d/react.js"},"integrity":{"../../udone/npm/1a2b3c4d/react.js":"sha384-x"}}`)
	assert.Contains(t, got, `<link rel="modulepreload" href="../../udone/npm/1a2b3c4d/react.js" integrity="sha384-x">`)
	assert.Contains(t, got, `<a href="https://example.com/">elsewhere</a>`)
	assert.Contains(t, got, `<a href="#top">top</a>`)
	assert.Contains(t, got, `<a href="/about">about</a>`)
	assert.Contains(t, got, `<div id="root" data-udone-prerendered><a href="team">team</a></div>`, "what the app rendered is as it was")
	assert.Contains(t, got, `<script type="module" src="../../udone/prerender.1a2b3c4d.js"></script><script type="module" src="../../src/main.1a2b3c4d.js"></script>`, "the script that takes over runs before the app's")
}

func TestShell_Write_NotRendered(t *testing.T) {
	s, err := newShell(testPage)
	require.NoError(t, err)

	got := s.write(1, rendered{}, "udone/prerender.1a2b3c4d.js")

	assert.Contains(t, got, `<div id="root"></div>`)
	assert.NotContains(t, got, "prerender.1a2b3c4d.js", "nothing to take over")
	assert.Contains(t, got, `src="../src/main.1a2b3c4d.js"`)
}

func TestShell_Write_Head(t *testing.T) {
	const page = `<!doctype html>
<html lang="ja" class="light">
  <head>
    <!-- <meta name="old"> -->
    <title>Shop</title>
    <meta name="description" content="a > b">
    <link rel="icon" href="/favicon.svg">
    <meta name="robots" content="noindex">
    <script type="application/ld+json">{"@type":"Organization","slogan":"<meta name='x'>"}</script>
    <noscript><link rel="stylesheet" href="/plain.css"></noscript>
  </head>
  <body><div id="root"></div><script type="module" src="/src/main.js"></script></body>
</html>`
	en, none, rtl := "en", "", "rtl"
	mounts := map[string]string{"root": "<p>shop</p>"}
	canonical := `<link rel="canonical" href="https://example.com/">`
	tests := map[string]struct {
		rendered rendered
		inPlace  bool
		want     []string
		wantNot  []string
	}{
		"as it was built": {
			rendered: rendered{Tags: 3},
			want:     []string{`<html lang="ja" class="light">`, `content="a > b"`, `content="noindex"`},
		},
		"a language and a direction": {
			rendered: rendered{Tags: 3, Lang: &en, Dir: &rtl},
			want:     []string{`<html dir="rtl" lang="en" class="light">`},
		},
		"a language taken away": {
			rendered: rendered{Tags: 3, Lang: &none},
			want:     []string{`<html class="light">`},
		},
		"elements changed and removed": {
			rendered: rendered{Tags: 3, Changed: map[int]string{0: `<meta name="description" content="new">`, 2: ""}},
			want:     []string{`<meta name="description" content="new">`, `<link rel="icon" href="/favicon.svg">`, `<!-- <meta name="old"> -->`, `{"@type":"Organization","slogan":"<meta name='x'>"}`},
			wantNot:  []string{`a > b`, `noindex`},
		},
		"elements a script had added to": {
			rendered: rendered{Tags: 4, Changed: map[int]string{0: `<meta name="description" content="new">`}},
			want:     []string{`content="a > b"`},
			wantNot:  []string{`content="new"`},
		},
		"elements added": {
			rendered: rendered{Tags: 3, Added: []string{canonical}},
			want:     []string{`<link data-udone-prerendered rel="canonical" href="https://example.com/"></head>`, `<script type="module" src="/udone/prerender.js"></script>`},
		},
		"structured data added": {
			rendered: rendered{Tags: 3, Added: []string{`<script type="application/ld+json">{"name":"a & b"}</script>`}},
			want:     []string{`<script data-udone-prerendered type="application/ld+json">{"name":"a & b"}</script></head>`},
		},
		"elements added, drawn in place": {
			rendered: rendered{Tags: 3, Mounts: mounts, Added: []string{canonical}},
			inPlace:  true,
			want:     []string{`<link data-udone-prerendered rel="canonical"`, `<div id="root"><p>shop</p></div>`, `src="/udone/prerender.js"`},
		},
		"no elements added, drawn in place": {
			rendered: rendered{Tags: 3, Mounts: mounts},
			inPlace:  true,
			wantNot:  []string{`prerender.js`, `data-udone-prerendered`},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(page)
			require.NoError(t, err)
			s.inPlace = tt.inPlace

			got := s.write(0, tt.rendered, "/udone/prerender.js")

			for _, want := range tt.want {
				assert.Contains(t, got, want)
			}
			for _, not := range tt.wantNot {
				assert.NotContains(t, got, not)
			}
		})
	}
}

func TestRendered_DropLocal(t *testing.T) {
	local := `<link rel="canonical" href="http://127.0.0.1:5000/a">`
	image := `<meta property="og:image" content="http://127.0.0.1:5000/a.png">`
	public := `<link rel="canonical" href="https://example.com/a">`
	data := `<script type="application/ld+json">{"url":"http:\/\/127.0.0.1:5000\/a"}</script>`
	share := `<meta name="share" content="https://x.com/intent/post?url=http%3A%2F%2F127.0.0.1%3A5000%2Fa">`
	other := `<link rel="help" href="http://127.0.0.1:50001/">`
	r := rendered{Added: []string{local, public, data, share, other}, Changed: map[int]string{0: image, 1: ""}}

	dropped := r.dropLocal(localAddress("127.0.0.1:5000"))

	assert.Equal(t, []string{local, data, share, image}, dropped)
	assert.Equal(t, []string{public, other}, r.Added)
	assert.Equal(t, map[int]string{1: ""}, r.Changed)
}

func TestRendered_Local(t *testing.T) {
	long := strings.Repeat("あ", 40)
	tests := map[string]struct {
		title   string
		content string
		want    []string
	}{
		"a link": {
			content: `<p>Hi</p><a class="[&>p]:m-0" href="http://127.0.0.1:5000/en" rel="me">Link</a>`,
			want:    []string{`<a href="http://127.0.0.1:5000/en">`},
		},
		"a share link": {
			content: `<a href="https://x.com/intent/post?text=Hi&amp;url=http%3A%2F%2F127.0.0.1%3A5000%2Fen">Share</a>`,
			want:    []string{`<a href="https://x.com/intent/post?text=Hi&amp;url=http%3A%2F%2F127.0.0.1%3A5000%2Fen">`},
		},
		"escaped in lower case": {
			content: `<a href="/share?url=http%3a%2f%2f127.0.0.1%3a5000">Share</a>`,
			want:    []string{`<a href="/share?url=http%3a%2f%2f127.0.0.1%3a5000">`},
		},
		"other attributes": {
			content: `<img srcset="/a.png 1x, http://127.0.0.1:5000/b.png 2x"><input readonly="" value="http://127.0.0.1:5000/">`,
			want:    []string{`<img srcset="/a.png 1x, http://127.0.0.1:5000/b.png 2x">`, `<input value="http://127.0.0.1:5000/">`},
		},
		"text": {
			content: "<p class=\"at\">This page:\n  http://127.0.0.1:5000/en</p>",
			want:    []string{`<p>This page: http://127.0.0.1:5000/en`},
		},
		"text after an element, and alone": {
			content: `127.0.0.1:5000<p><b>At</b> http://127.0.0.1:5000/</p>`,
			want:    []string{`127.0.0.1:5000`, `</b> http://127.0.0.1:5000/`},
		},
		"structured data": {
			content: `<script type="application/ld+json">{"url":"http:\/\/127.0.0.1:5000\/en"}</script>`,
			want:    []string{`<script>{"url":"http:\/\/127.0.0.1:5000\/en"}`},
		},
		"long text is cut between characters": {
			content: `<p>a` + long + `127.0.0.1:5000/` + long + `</p>`,
			want:    []string{`<p>…` + long[:60] + `127.0.0.1:5000/` + long[:57] + `…`},
		},
		"two targets, one of them twice": {
			content: `<a href="https://a.example/?u=http://127.0.0.1:5000/">A</a><a href="https://b.example/?u=http://127.0.0.1:5000/">B</a><a href="https://a.example/?t=2&amp;u=http://127.0.0.1:5000/">A</a>`,
			want:    []string{`<a href="https://a.example/?u=http://127.0.0.1:5000/">`, `<a href="https://b.example/?u=http://127.0.0.1:5000/">`},
		},
		"many in one attribute, and in one text": {
			content: `<img srcset="http://127.0.0.1:5000/1.png 1x, http://127.0.0.1:5000/2.png 2x"><p>http://127.0.0.1:5000/ http://127.0.0.1:5000/</p>`,
			want:    []string{`<img srcset="http://127.0.0.1:5000/1.png 1x, http://127.0.0.1:5000/2.png 2x">`, `<p>http://127.0.0.1:5000/ http://127.0.0.1:5000/`},
		},
		"a long class of many lines": {
			content: "<a class=\"" + strings.Repeat("m-0\n", 1000) + "\" href=\"http://127.0.0.1:5000/\">http://127.0.0.1:5000/</a>",
			want:    []string{`<a href="http://127.0.0.1:5000/">`, `<a>http://127.0.0.1:5000/`},
		},
		"control characters": {
			content: "<p title=\"\x1b[31m\n127.0.0.1:5000\">\x1b]0;x\a127.0.0.1:5000\u009b</p>",
			want:    []string{`<p title="[31m 127.0.0.1:5000">`, `<p>]0;x127.0.0.1:5000`},
		},
		"the title": {title: "At 127.0.0.1:5000", want: []string{`<title>At 127.0.0.1:5000`}},
		"other addresses": {
			title:   "Shop",
			content: `<a href="http://127.0.0.1:5199/">http://127.0.0.1:50001/ http://localhost:5000/ 127.0.0.1</a>`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := rendered{Title: tt.title, Mounts: map[string]string{"root": tt.content}}

			var got []string
			for _, p := range r.local(localAddress("127.0.0.1:5000")) {
				got = append(got, p.html)
			}

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRelocate_Base(t *testing.T) {
	page := `<head><base href="/app/"><link rel="stylesheet" href="./a.css"></head>`

	assert.Equal(t, page, relocate(page, 2), "the URLs resolve against <base>")
}
