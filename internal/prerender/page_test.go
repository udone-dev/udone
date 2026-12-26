package prerender

import (
	"encoding/json"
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
		"the root":                     {path: "/", file: "index.html"},
		"a page":                       {path: "/about", file: "about/index.html", depth: 1},
		"a slash":                      {path: "/about/", file: "about/index.html", depth: 1},
		"nested":                       {path: "/docs/start", file: "docs/start/index.html", depth: 2},
		"an .html page":                {path: "/legal.html", file: "legal.html"},
		"not found":                    {path: "/404", file: "404.html"},
		"a post 404":                   {path: "/posts/404", file: "posts/404/index.html", depth: 2},
		"nested .html":                 {path: "/a/b.html", file: "a/b.html", depth: 1},
		"escaped":                      {path: "/caf%C3%A9", file: "café/index.html", depth: 1},
		"a space":                      {path: "/a%20b", file: "a b/index.html", depth: 1},
		"a colon":                      {path: "/a:b", wantErr: true},
		"a backslash":                  {path: "/a%5Cb", wantErr: true},
		"an escaped ..":                {path: "/%2E%2E/x", wantErr: true},
		"a control":                    {path: "/a%0Ab", wantErr: true},
		"bad escape":                   {path: "/a%zz", wantErr: true},
		"a device":                     {path: "/con", wantErr: true},
		"a device, upper case, deeper": {path: "/a/COM1/b", wantErr: true},
		"a device with an extension":   {path: "/Lpt9.html", wantErr: true},
		"a device with two":            {path: "/nul.tar.html", wantErr: true},
		"a device and a space":         {path: "/aux%20.html", wantErr: true},
		"a trailing dot":               {path: "/a./b", wantErr: true},
		"a trailing space":             {path: "/a%20", wantErr: true},
		"like a device":                {path: "/console/com10/lpt", file: "console/com10/lpt/index.html", depth: 3},
		"a device in a longer name":    {path: "/con-tact.html", file: "con-tact.html"},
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
	s.inPlace = true
	r := rendered{Mounts: map[string]string{"root": `<main><h1>Shop &amp; more</h1></main>`}, Title: "Shop & more"}

	got := s.write(0, r, "/udone/prerender.js", nil)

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

	got := s.write(2, r, "udone/prerender.1a2b3c4d.js", nil)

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

	got := s.write(1, rendered{}, "udone/prerender.1a2b3c4d.js", nil)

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
		"drawn in place, only when empty": {
			rendered: rendered{Tags: 3, Mounts: mounts, FoundEmpty: true},
			inPlace:  true,
			want:     []string{`<div id="root" data-udone-prerendered="in-place"><p>shop</p></div>`, `src="/udone/prerender.js"`},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(page)
			require.NoError(t, err)
			s.inPlace = tt.inPlace

			got := s.comments.Replace(s.write(0, tt.rendered, "/udone/prerender.js", nil))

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
	assert.Equal(t, map[int]string{0: "", 1: ""}, r.Changed, "what the app changed to one is left out, and so is the built one")
}

// TestShell_Write_DroppedChange writes a page without index.html's canonical
// link where the app changed it to one with the address it was rendered at:
// the built one is the page at /'s, which would be wrong anywhere else.
func TestShell_Write_DroppedChange(t *testing.T) {
	s, err := newShell(`<html><head><link rel="canonical" href="https://example.com/"></head><body><div id="root"></div></body></html>`)
	require.NoError(t, err)
	r := rendered{Tags: 1, Changed: map[int]string{0: `<link rel="canonical" href="http://127.0.0.1:5000/about">`}, Mounts: map[string]string{"root": "<p>about</p>"}}

	dropped := r.dropLocal(localAddress("127.0.0.1:5000"))
	got := s.write(1, r, "/udone/prerender.js", nil)

	assert.Equal(t, []string{`<link rel="canonical" href="http://127.0.0.1:5000/about">`}, dropped)
	assert.NotContains(t, got, "canonical")
}

func TestSiteURLs(t *testing.T) {
	tests := map[string]struct {
		at   string
		site string
		in   string
		want string
	}{
		"an icon, at the root": {
			at: testOrigin, site: "",
			in:   `<link rel="icon" href="http://127.0.0.1:5000/src/logo.1a2b3c4d.svg">`,
			want: `<link rel="icon" href="/src/logo.1a2b3c4d.svg">`,
		},
		"an image, below a path": {
			at: testOrigin + "/app", site: "/app",
			in:   `<p>Logo: <img alt="logo" src="http://127.0.0.1:5000/app/src/logo.svg?v=1#a"></p>`,
			want: `<p>Logo: <img alt="logo" src="/app/src/logo.svg?v=1#a"></p>`,
		},
		"relative to the page, at the top": {
			at: testOrigin, site: ".",
			in:   `<img src='http://127.0.0.1:5000/src/logo.svg'>`,
			want: `<img src='./src/logo.svg'>`,
		},
		"relative to the page, two directories down": {
			at: testOrigin, site: "../..",
			in:   `<a href=http://127.0.0.1:5000/>home</a><video poster="http://127.0.0.1:5000/a.png"></video>`,
			want: `<a href=../../>home</a><video poster="../../a.png"></video>`,
		},
		"srcset": {
			at: testOrigin, site: "..",
			in:   `<img srcset="http://127.0.0.1:5000/a.png 1x, https://cdn.example.com/b.png 2x,http://127.0.0.1:5000/c.png, http://127.0.0.1:5000/d.png 480w">`,
			want: `<img srcset="../a.png 1x, https://cdn.example.com/b.png 2x,../c.png, ../d.png 480w">`,
		},
		"other attributes": {
			at: testOrigin, site: "",
			in:   `<svg><use xlink:href="http://127.0.0.1:5000/i.svg#x"></use></svg><object data="http://127.0.0.1:5000/a.pdf"></object><form action="http://127.0.0.1:5000/search"></form>`,
			want: `<svg><use xlink:href="/i.svg#x"></use></svg><object data="/a.pdf"></object><form action="/search"></form>`,
		},
		"a canonical link": {
			at: testOrigin, site: "",
			in:   `<link rel="canonical" href="http://127.0.0.1:5000/a">`,
			want: `<link rel="canonical" href="http://127.0.0.1:5000/a">`,
		},
		"another language": {
			at: testOrigin, site: "",
			in:   `<link rel="alternate" hreflang="en" href="http://127.0.0.1:5000/en/">`,
			want: `<link rel="alternate" hreflang="en" href="http://127.0.0.1:5000/en/">`,
		},
		"a meta element": {
			at: testOrigin, site: "",
			in:   `<meta property="og:url" content="http://127.0.0.1:5000/a">`,
			want: `<meta property="og:url" content="http://127.0.0.1:5000/a">`,
		},
		"out of the app's path": {
			at: testOrigin + "/app", site: "/app",
			in:   `<img src="http://127.0.0.1:5000/logo.svg"><img src="http://127.0.0.1:5000/application.svg">`,
			want: `<img src="http://127.0.0.1:5000/logo.svg"><img src="http://127.0.0.1:5000/application.svg">`,
		},
		"another port": {
			at: testOrigin, site: "",
			in:   `<img src="http://127.0.0.1:50001/a.svg">`,
			want: `<img src="http://127.0.0.1:50001/a.svg">`,
		},
		"text, scripts and other attributes": {
			at: testOrigin, site: "",
			in:   `<p data-src="http://127.0.0.1:5000/a" title="http://127.0.0.1:5000/a">http://127.0.0.1:5000/a</p><script type="application/ld+json">{"image":"http://127.0.0.1:5000/a"}</script><!-- <img src="http://127.0.0.1:5000/a"> -->`,
			want: `<p data-src="http://127.0.0.1:5000/a" title="http://127.0.0.1:5000/a">http://127.0.0.1:5000/a</p><script type="application/ld+json">{"image":"http://127.0.0.1:5000/a"}</script><!-- <img src="http://127.0.0.1:5000/a"> -->`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, siteURLs(tt.in, tt.at, tt.site))
		})
	}
}

// TestRendered_ToSite puts the site's path in the head's elements and the
// content, so that only what needs the site's own address is dropped, or warned
// of, after.
func TestRendered_ToSite(t *testing.T) {
	icon := `<link rel="icon" href="http://127.0.0.1:5000/src/logo.svg">`
	canonical := `<link rel="canonical" href="http://127.0.0.1:5000/a">`
	image := `<meta property="og:image" content="http://127.0.0.1:5000/a.png">`
	r := rendered{
		Added:   []string{icon, canonical},
		Changed: map[int]string{0: image, 1: `<link rel="apple-touch-icon" href="http://127.0.0.1:5000/a.png">`},
		Mounts:  map[string]string{"root": `<img src="http://127.0.0.1:5000/src/logo.svg">`},
	}
	address := localAddress("127.0.0.1:5000")

	r.toSite(testOrigin, "")

	assert.Equal(t, []string{canonical, image}, r.dropLocal(address))
	assert.Equal(t, []string{`<link rel="icon" href="/src/logo.svg">`}, r.Added)
	assert.Equal(t, map[int]string{0: "", 1: `<link rel="apple-touch-icon" href="/a.png">`}, r.Changed)
	assert.Empty(t, r.local(address))
}

func TestRendered_Local(t *testing.T) {
	long := strings.Repeat("あ", 40)
	tests := map[string]struct {
		title   string
		content string
		want    string
	}{
		"a link": {
			content: `<a href="http://127.0.0.1:5000/en">Link</a>`,
			want:    `<a href="http://127.0.0.1:5000/en">Link</a>`,
		},
		"escaped": {
			content: `<a href="/share?url=http%3A%2F%2F127.0.0.1%3A5000%2Fen">Share</a>`,
			want:    `<a href="/share?url=http%3A%2F%2F127.0.0.1%3A5000%2Fen">Share</a>`,
		},
		"escaped in lower case": {
			content: `<a href="/share?url=http%3a%2f%2f127.0.0.1%3a5000">Share</a>`,
			want:    `<a href="/share?url=http%3a%2f%2f127.0.0.1%3a5000">Share</a>`,
		},
		"cut between characters": {
			content: `<p>a` + long + `127.0.0.1:5000/` + long + `</p>`,
			want:    `…` + long[:60] + `127.0.0.1:5000/` + long[:57] + `…`,
		},
		"on one line, without control characters": {
			content: "<p title=\"\x1b[31m\n127.0.0.1:5000\">\u009b</p>",
			want:    `<p title="[31m 127.0.0.1:5000"></p>`,
		},
		"the title first": {
			title:   "At 127.0.0.1:5000",
			content: `<p>127.0.0.1:5000</p>`,
			want:    `At 127.0.0.1:5000`,
		},
		"other addresses": {
			title:   "Shop",
			content: `<a href="http://127.0.0.1:5199/">http://127.0.0.1:50001/ http://localhost:5000/ 127.0.0.1</a>`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := rendered{Title: tt.title, Mounts: map[string]string{"root": tt.content}}

			assert.Equal(t, tt.want, r.local(localAddress("127.0.0.1:5000")))
		})
	}
}

// TestRelocate points the relative URLs of index.html's attributes that hold
// URLs at the same files from two directories down, however the value is
// quoted.
func TestRelocate(t *testing.T) {
	tests := map[string]struct {
		in   string
		want string
	}{
		"double quotes":       {in: `<link rel="icon" href="favicon.svg">`, want: `<link rel="icon" href="../../favicon.svg">`},
		"single quotes":       {in: `<script type="module" src='./src/main.js'></script>`, want: `<script type="module" src='../../src/main.js'></script>`},
		"no quotes":           {in: `<link rel=icon href=favicon.svg>`, want: `<link rel=icon href=../../favicon.svg>`},
		"spaces":              {in: `<img src = " a.png ">`, want: `<img src = " ../../a.png ">`},
		"srcset":              {in: `<img srcset="a.png 1x, ./b.png 2x,/c.png 3x" src=a.png>`, want: `<img srcset="../../a.png 1x, ../../b.png 2x,/c.png 3x" src=../../a.png>`},
		"imagesrcset":         {in: `<link rel="preload" as="image" imagesrcset="a.png 480w, b.png 960w">`, want: `<link rel="preload" as="image" imagesrcset="../../a.png 480w, ../../b.png 960w">`},
		"poster":              {in: `<video poster="p.png"></video>`, want: `<video poster="../../p.png"></video>`},
		"xlink:href":          {in: `<svg><use xlink:href="i.svg#x"></use></svg>`, want: `<svg><use xlink:href="../../i.svg#x"></use></svg>`},
		"data":                {in: `<object data="a.pdf"></object>`, want: `<object data="../../a.pdf"></object>`},
		"action":              {in: `<form action="search"><button formaction="find">Go</button></form>`, want: `<form action="../../search"><button formaction="../../find">Go</button></form>`},
		"absolute":            {in: `<img src="/a.png" srcset="https://example.com/b.png 2x, data:image/png,x 3x"><a href="#top">top</a><a href="?q">q</a>`, want: `<img src="/a.png" srcset="https://example.com/b.png 2x, data:image/png,x 3x"><a href="#top">top</a><a href="?q">q</a>`},
		"mismatched":          {in: `<img src="a.png'>`, want: `<img src="a.png'>`},
		"in a script":         {in: `<script>let src = "a.png";</script>`, want: `<script>let src = "a.png";</script>`},
		"other attribute":     {in: `<p data-src="a.png" title="a.png">a.png</p>`, want: `<p data-src="a.png" title="a.png">a.png</p>`},
		"a style in a script": {in: `<script>el.innerHTML = '<style>.a{}</style><img src="logo.png">';</script>`, want: `<script>el.innerHTML = '<style>.a{}</style><img src="logo.png">';</script>`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, relocate(tt.in, 2))
		})
	}
}

// TestRelocate_Elements points the URLs of an attribute only on the elements
// where it holds one, and reads the tag's attributes one by one: the text of
// one is not another.
func TestRelocate_Elements(t *testing.T) {
	tests := map[string]struct {
		in   string
		want string
	}{
		"data, not on an object":     {in: `<my-chart data="1,2,3"></my-chart>`, want: `<my-chart data="1,2,3"></my-chart>`},
		"action, not on a form":      {in: `<my-button action="save">Save</my-button>`, want: `<my-button action="save">Save</my-button>`},
		"formaction, not on a input": {in: `<div formaction="find"></div>`, want: `<div formaction="find"></div>`},
		"poster, not on a video":     {in: `<img poster="p.png" src="a.png">`, want: `<img poster="p.png" src="../../a.png">`},
		"src, not on an image":       {in: `<my-avatar src="me.png"></my-avatar>`, want: `<my-avatar src="me.png"></my-avatar>`},
		"href, not on a link":        {in: `<my-tab href="a">A</my-tab>`, want: `<my-tab href="a">A</my-tab>`},
		"svg":                        {in: `<svg><image href="i.png"/><feImage href="f.png"/></svg>`, want: `<svg><image href="../../i.png"/><feImage href="../../f.png"/></svg>`},
		"in another attribute":       {in: `<img alt="see src=logo.png" src="./a.png">`, want: `<img alt="see src=logo.png" src="../../a.png">`},
		"in another, unquoted":       {in: `<img alt='x src=logo.png' src=a.png>`, want: `<img alt='x src=logo.png' src=../../a.png>`},
		"a srcdoc":                   {in: `<iframe srcdoc="<img src=&quot;x.png&quot;>"></iframe>`, want: `<iframe srcdoc="&lt;img src=&#34;../../x.png&#34;&gt;"></iframe>`},
		"a srcdoc with no URL":       {in: `<iframe srcdoc="<p>&quot;hi&quot;</p>"></iframe>`, want: `<iframe srcdoc="<p>&quot;hi&quot;</p>"></iframe>`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, relocate(tt.in, 2))
		})
	}
}

// TestHeadElements finds the meta and link elements of a head, not those in
// the text of a script, which ends only at </script>.
func TestHeadElements(t *testing.T) {
	page := `<html><head><script>s.innerHTML = "<style>a{}</style><link rel=preload href=x>";</script><meta name="description" content="d"><title>t</title></head><body><div id="root"></div></body></html>`

	got := headElements(page)

	require.Len(t, got, 1)
	assert.Equal(t, `<meta name="description" content="d">`, page[got[0][0]:got[0][1]])
}

func TestRelocate_Base(t *testing.T) {
	page := `<head><base href="/app/"><link rel="stylesheet" href="./a.css"></head>`

	assert.Equal(t, page, relocate(page, 2), "the URLs resolve against <base>")
}

func TestShell_UndoneElsewhere(t *testing.T) {
	const body = `<body><div id="root"></div></body></html>`
	tests := map[string]struct {
		page  string
		start string // what is before the script
		knows string // what it is given, but for its paths and elements
	}{
		"an encoding": {page: `<html lang="ja"><head><meta charset="utf-8"><title>A &amp; B</title></head>` + body, start: `<html lang="ja"><head><meta charset="utf-8">`, knows: `"title":"A \u0026 B","lang":"ja","dir":""`},
		"no encoding": {page: `<html dir=rtl><head><title></script></title></head>` + body, start: `<html dir=rtl><head>`, knows: `"title":"\u003c/script\u003e","lang":"","dir":"rtl"`},
		"no head":     {page: `<html>` + body, start: `<html>`, knows: `"title":"","lang":"","dir":""`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(tt.page)
			require.NoError(t, err)

			got, err := s.undoneElsewhere(tt.page, nil, []string{"/app/"})

			require.NoError(t, err)
			script, ok := strings.CutPrefix(got, tt.start+"<script>")
			require.True(t, ok, got)
			assert.Contains(t, script, `({"paths":["/app/"],"mounts":["root"],"head":[],`+tt.knows+`});</script>`+tt.page[len(tt.start):])
		})
	}
}

// lazyPage is index.html as build writes it for an app whose pages are split
// into chunks, which it loads as they are needed.
const lazyPage = `<!doctype html>
<html>
  <head>
    <script type="importmap">{"imports":{"react":"./udone/npm/1a2b3c4d/react.js","@udone/chunk/src/main.js":"./src/main.1a2b3c4d.js","@udone/chunk/src/about.js":"./src/about.5e6f7a8b.js"},"scopes":{"./udone/npm/1a2b3c4d/":{"scheduler":"./udone/npm/1a2b3c4d/scheduler.js"}},"integrity":{"./udone/npm/1a2b3c4d/react.js":"sha384-x","./udone/npm/1a2b3c4d/scheduler.js":"sha384-y"}}</script><link rel="modulepreload" href="./udone/npm/1a2b3c4d/react.js" integrity="sha384-x">
  </head>
  <body>
    <div id="root"></div>
    <script type="module" src="./src/main.1a2b3c4d.js"></script>
  </body>
</html>`

func TestShell_Preloads(t *testing.T) {
	s, err := newShell(lazyPage)
	require.NoError(t, err)

	got := s.preloads("./", []string{
		"/udone/npm/1a2b3c4d/scheduler.js",
		"/src/main.1a2b3c4d.js",        // the page's own script
		"/udone/npm/1a2b3c4d/react.js", // preloaded already
		"/src/about.5e6f7a8b.js",
		"/src/about.5e6f7a8b.js",
		"/src/analytics.js", // not the build's
	})

	assert.Equal(t, []preload{
		{href: "./src/about.5e6f7a8b.js"},
		{href: "./udone/npm/1a2b3c4d/scheduler.js", integrity: "sha384-y"},
	}, got)
}

func TestShell_Preloads_NoImportMap(t *testing.T) {
	s, err := newShell(`<body><div id="root"></div><script type="module" src="/src/main.js"></script></body>`)
	require.NoError(t, err)

	assert.Empty(t, s.preloads("/", []string{"/src/main.js", "/src/about.js"}))
}

func TestShell_Write_Preloads(t *testing.T) {
	tests := map[string]struct {
		depth int
		href  string
	}{
		"at the top": {depth: 0, href: "./src/about.5e6f7a8b.js"},
		"nested":     {depth: 2, href: "../../src/about.5e6f7a8b.js"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(lazyPage)
			require.NoError(t, err)
			r := rendered{Mounts: map[string]string{"root": "<p>about</p>"}}

			got := s.write(tt.depth, r, "/udone/prerender.js", []preload{
				{href: "./src/about.5e6f7a8b.js"},
				{href: "./udone/npm/1a2b3c4d/scheduler.js", integrity: "sha384-y"},
			})

			assert.Contains(t, got, `<link rel="modulepreload" href="`+tt.href+`"><link rel="modulepreload" href="`+strings.Replace(tt.href, "src/about.5e6f7a8b.js", "udone/npm/1a2b3c4d/scheduler.js", 1)+`" integrity="sha384-y"></head>`)
		})
	}
}

func TestScriptPaths(t *testing.T) {
	got := scriptPaths([]string{
		"http://127.0.0.1:5199/app/src/about.5e6f7a8b.js",
		"http://127.0.0.1:5199/app/src/%E4%BC%9A%E7%A4%BE.1a2b3c4d.js",
		"http://127.0.0.1:5199/apple/src/x.js", // not below the app's path
		"https://cdn.example.com/app/x.js",     // another origin
	}, "http://127.0.0.1:5199/app")

	assert.Equal(t, []string{"/src/about.5e6f7a8b.js", "/src/会社.1a2b3c4d.js"}, got)
}

// A tag in a comment of index.html is not the page's, and the comment stays.
func TestShell_Comments(t *testing.T) {
	s, err := newShell(`<!-- <html lang="xx"> --><html lang="en"><head><!-- <base href="/"> <title>Old</title> </head> --><title>Built</title><script>const a = "<!-- -->";</script></head>
<body><!-- <div id="old"></div> --><div id="root"></div><script type="module" src="./src/main.js"></script></body></html>`)
	require.NoError(t, err)
	assert.Equal(t, []string{"root"}, s.mounts)
	lang := "ja"

	got := s.write(1, rendered{Title: "About", Lang: &lang, Added: []string{`<meta name="a">`}, Mounts: map[string]string{"root": "<!--0-->Hi"}}, "/udone/prerender.js", nil)

	assert.Equal(t, `<!-- <html lang="xx"> --><html lang="ja"><head><!-- <base href="/"> <title>Old</title> </head> --><title>About</title><script>const a = "<!-- -->";</script><meta data-udone-prerendered name="a"></head>
<body><!-- <div id="old"></div> --><div id="root" data-udone-prerendered><!--0-->Hi</div><script type="module" src="/udone/prerender.js"></script><script type="module" src="../src/main.js"></script></body></html>`, s.comments.Replace(got))
}

// TestShell_Write_BodyInHead changes the head's elements of a page whose head
// has "<body" in a script, a style sheet or a comment, which is not its body.
func TestShell_Write_BodyInHead(t *testing.T) {
	tests := map[string]string{
		"a script":      `<script>document.documentElement.append(document.createElement("body")); const s = "<body>";</script>`,
		"a style":       `<style>/* <body> */</style>`,
		"a comment":     `<!-- <body> -->`,
		"an import map": `<script type="importmap">{"imports":{"<body":"./a.js"}}</script>`,
	}
	for name, before := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(`<html><head>` + before + `<meta name="description" content="built"></head><body><div id="root"></div></body></html>`)
			require.NoError(t, err)

			got := s.comments.Replace(s.write(0, rendered{Tags: 1, Changed: map[int]string{0: `<meta name="description" content="new">`}, Mounts: map[string]string{"root": "<p>a</p>"}}, "/udone/prerender.js", nil))

			assert.Contains(t, got, before)
			assert.Contains(t, got, `<meta name="description" content="new"></head>`)
			assert.Contains(t, got, `<div id="root" data-udone-prerendered><p>a</p></div>`)
		})
	}
}

// TestShell_Write_SVGTitle writes the page's title into the head's <title>,
// not into an SVG's in the content, which keeps its own.
func TestShell_Write_SVGTitle(t *testing.T) {
	const content = `<button><svg><title>Close</title></svg></button>`
	tests := map[string]struct {
		head string
		want string
	}{
		"a title in the head": {head: `<title>Shop</title>`, want: `<head><title>About us</title></head>`},
		"none":                {head: ``, want: `<head></head>`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, err := newShell(`<html><head>` + tt.head + `</head><body><div id="root"></div></body></html>`)
			require.NoError(t, err)

			got := s.write(0, rendered{Title: "About us", Mounts: map[string]string{"root": content}}, "/udone/prerender.js", nil)

			assert.Contains(t, got, tt.want)
			assert.Contains(t, got, `<div id="root" data-udone-prerendered>`+content+`</div>`)
		})
	}
}

// TestShell_UndoneElsewhere_HeadData gives the script that undoes the page at /
// elsewhere index.html's head elements that the app changed or removed there,
// with where each goes back among the page's.
func TestShell_UndoneElsewhere_HeadData(t *testing.T) {
	const page = `<html><head><meta name="a" content="1"><meta name="b"><link rel="c" href="/c"><meta name="d"></head><body><div id="root"></div></body></html>`
	s, err := newShell(page)
	require.NoError(t, err)

	got, err := s.undoneElsewhere(page, map[int]string{0: `<meta name="a" content="2">`, 1: "", 3: ""}, []string{"/"})

	require.NoError(t, err)
	_, arg, ok := strings.Cut(got, "})(")
	require.True(t, ok, got)
	arg, _, ok = strings.Cut(arg, ");</script>")
	require.True(t, ok, got)
	var w elsewhere
	require.NoError(t, json.Unmarshal([]byte(arg), &w))
	assert.Equal(t, []builtElement{
		{At: 0, HTML: `<meta name="a" content="1">`, Replace: true},
		{At: 1, HTML: `<meta name="b">`},
		{At: 2, HTML: `<meta name="d">`},
	}, w.Head)
}
