package reach

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWellKnown(t *testing.T) {
	tests := map[string]struct {
		rel  string
		want bool
	}{
		"favicon.ico":                      {rel: "favicon.ico", want: true},
		"robots.txt":                       {rel: "robots.txt", want: true},
		"the host's headers":               {rel: "_headers", want: true},
		"Cloudflare Pages' worker":         {rel: "_worker.js", want: true},
		"404.html":                         {rel: "404.html", want: true},
		"below .well-known":                {rel: ".well-known/assetlinks.json", want: true},
		"deeper below .well-known":         {rel: ".well-known/acme-challenge/token", want: true},
		"a dot file below .well-known":     {rel: ".well-known/.secret", want: false},
		".well-known itself":               {rel: ".well-known", want: false},
		"favicon.ico below the root":       {rel: "src/favicon.ico", want: false},
		"a manifest, which the page links": {rel: "manifest.webmanifest", want: false},
		"README.md":                        {rel: "README.md", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, WellKnown(tt.rel))
		})
	}
}

func TestHTML(t *testing.T) {
	tests := map[string]struct {
		page string
		want []string
	}{
		"links and scripts": {
			page: `<link rel="icon" href="/favicon.svg"><link rel="stylesheet" href="./src/style.css"><script type="module" src="/src/main.tsx"></script>`,
			want: []string{"favicon.svg", "src/style.css", "src/main.tsx"},
		},
		"images": {
			page: `<img src="/a.svg" srcset="/b.png 1x, /c.png 2x"><video poster='/d.jpg'></video><svg><use href="/e.svg#i"/></svg>`,
			want: []string{"a.svg", "b.png", "c.png", "d.jpg", "e.svg"},
		},
		"styles": {
			page: `<style>body { background: url(/bg.png) }</style><div style="background: url('/tile.png')"></div>`,
			want: []string{"bg.png", "tile.png"},
		},
		"an image for crawlers, by an absolute URL": {
			page: `<meta property="og:image" content="https://example.test/og.png"><meta name="viewport" content="width=device-width">`,
			want: []string{"og.png"},
		},
		"what names no file": {
			page: `<a href="https://example.test/">x</a><a href="#top">top</a><img src="data:image/gif;base64,AA==">`,
		},
		"a link to another site, by an absolute URL": {
			page: `<a href="https://example.com/README.md">readme</a><img src="https://cdn.example/x.png">`,
		},
		"character references": {
			page: `<img src="/a&amp;b.svg">`,
			want: []string{"a&b.svg"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, _ := htmlRefs("index.html", []byte(tt.page))

			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

func TestCSS(t *testing.T) {
	sheet := `@import "./base.css"; @import url(theme.css);
@font-face { src: url("./fonts/a.woff2") format("woff2"), url(https://cdn.example/b.woff2) }
.a { background: url( 'img/x.png' ) } .b { background: url(data:image/png;base64,AA==) }
/* url(./commented.png) */ .c { content: "./not-a-url.png" }`

	got := CSS("src/style.css", []byte(sheet))

	assert.Equal(t, []string{"src/base.css", "src/theme.css", "src/fonts/a.woff2", "src/img/x.png"}, got)
}

func TestCSS_ImageSet(t *testing.T) {
	sheet := `.a { background-image: image-set("a.png" 1x, 'b.png' 2x, "c.avif" type("image/avif")) }
.b { background-image: -webkit-image-set(url(d.png) 1x, "e.png" 2x) } .c { content: "f.png" }`

	got := CSS("src/style.css", []byte(sheet))

	assert.Equal(t, []string{"src/a.png", "src/b.png", "src/c.avif", "src/d.png", "src/e.png"}, got)
}

func TestOf(t *testing.T) {
	tests := map[string]struct {
		rel     string
		content string
		want    []string
	}{
		"a manifest": {
			rel:     "manifest.webmanifest",
			content: `{"name":"x","start_url":"/","icons":[{"src":"icons/192.png"},{"src":"/icons/512.png"}],"shortcuts":[{"icons":[{"src":"s.png"}]}]}`,
			want:    []string{"icons/192.png", "icons/512.png", "s.png"},
		},
		"manifest.json": {
			rel:     "app/manifest.json",
			content: `{"icons":[{"src":"icon.png"}]}`,
			want:    []string{"app/icon.png"},
		},
		"robots.txt's sitemaps": {
			rel:     "robots.txt",
			content: "User-agent: *\nDisallow:\nSitemap: https://example.test/sitemap.xml\n",
			want:    []string{"sitemap.xml"},
		},
		"another file": {
			rel:     "data.json",
			content: `{"src":"x.png"}`,
		},
		"a style sheet named in capitals": {
			rel:     "MAIN.CSS",
			content: `body { background: url(bg.png) }`,
			want:    []string{"bg.png"},
		},
		"a page named in capitals": {
			rel:     "ABOUT.HTM",
			content: `<img src="/a.png">`,
			want:    []string{"a.png"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, _ := of(tt.rel, kindOf(tt.rel), []byte(tt.content))

			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

func TestModule(t *testing.T) {
	tests := map[string]struct {
		code         string
		wantFiles    []string
		wantPatterns []string
	}{
		"new URL": {
			code:      `const a = new URL("./logo.svg", import.meta.url); const b = new URL('../img/b.png',import.meta.url).href;`,
			wantFiles: []string{"src/parts/logo.svg", "src/img/b.png"},
		},
		"import.meta.resolve": {
			code:      `import.meta.resolve("./data.json"); import.meta.resolve("greet");`,
			wantFiles: []string{"src/parts/data.json"},
		},
		"imports with a type": {
			code:      `import data from "./data.json" with { type: "json" }; const more = await import("../more.json", { with: { type: "json" } }); import "./plain.js";`,
			wantFiles: []string{"src/parts/data.json", "src/more.json"},
		},
		"a template": {
			code:         "new URL(`./tags/${name}-${kind}.svg`, import.meta.url)",
			wantPatterns: []string{"src/parts/tags/*-*.svg"},
		},
		"a template with a character a pattern reads": {
			code:         "new URL(`./[x]/${name}.svg`, import.meta.url)",
			wantPatterns: []string{`src/parts/\[x]/*.svg`},
		},
		"a template with a query": {
			code:         "new URL(`./icons/${n}.svg?inline`, import.meta.url); new URL(`./tags/${n}.svg#i`, import.meta.url)",
			wantPatterns: []string{"src/parts/icons/*.svg", "src/parts/tags/*.svg"},
		},
		"a template with a query after a value": {
			code:         "new URL(`./icons/${n}?v=${v}`, import.meta.url)",
			wantPatterns: []string{"src/parts/icons/*"},
		},
		"a template that starts with a value": {
			code: "new URL(`${base}/x.svg`, import.meta.url)",
		},
		"against another base": {
			code: `new URL("./x.svg", location.href); new URL("https://example.test/x.svg", import.meta.url);`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files, patterns := Module("src/parts/a.js", tt.code)

			assert.Equal(t, tt.wantFiles, files)
			assert.Equal(t, tt.wantPatterns, patterns)
		})
	}
}

func TestWalk(t *testing.T) {
	tests := map[string]struct {
		files map[string]string
		seeds []string
		want  []string // the files visited that the app has
	}{
		"what the well-known files refer to": {
			files: map[string]string{
				"robots.txt":  "Sitemap: https://x.example/sitemap.xml\n",
				"sitemap.xml": "<urlset/>",
				"404.html":    `<link rel="stylesheet" href="/404.css">`,
				"404.css":     `p { background: url(404.png) }`,
				"404.png":     "png",
				"unused.css":  "p {}",
			},
			want: []string{"robots.txt", "sitemap.xml", "404.html", "404.css", "404.png"},
		},
		"a manifest the page links, whatever its name": {
			files: map[string]string{
				"index.html":    `<link rel="manifest" href="/site.json"><script src="/data.json"></script>`,
				"site.json":     `{"icons":[{"src":"icons/192.png"}]}`,
				"icons/192.png": "png",
				"data.json":     `{"icons":[{"src":"icons/512.png"}]}`,
				"icons/512.png": "png",
			},
			seeds: []string{"index.html"},
			want:  []string{"index.html", "site.json", "icons/192.png", "data.json"},
		},
		"what a seed refers to, each once": {
			files: map[string]string{
				"src/a.css": `@import "./b.css"; p { background: url(x.png) }`,
				"src/b.css": `@import "./a.css";`,
				"src/x.png": "png",
			},
			seeds: []string{"src/a.css", "src/a.css"},
			want:  []string{"src/a.css", "src/b.css", "src/x.png"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := fstest.MapFS{}
			for name, content := range tt.files {
				app[name] = &fstest.MapFile{Data: []byte(content)}
			}
			var visited []string

			err := Walk(app, tt.seeds, func(file string, read bool) (File, error) {
				content, ok := tt.files[file]
				if !ok {
					return File{}, nil
				}
				assert.NotContains(t, visited, file, "visited once")
				visited = append(visited, file)
				if !read {
					return File{}, nil
				}
				return File{Content: []byte(content)}, nil
			})

			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, visited)
		})
	}
}

func TestWalk_Refs(t *testing.T) {
	app := fstest.MapFS{
		"src/w.js":  {Data: []byte(`import "./x.css"`)},
		"src/x.css": {Data: []byte(`p { background: url(y.png) }`)},
	}
	var visited []string

	err := Walk(app, []string{"src/w.js"}, func(file string, read bool) (File, error) {
		visited = append(visited, file)
		if file == "src/w.js" {
			return File{Content: []byte("not read"), Refs: []string{"src/x.css"}}, nil
		}
		if f, ok := app[file]; ok && read {
			return File{Content: f.Data}, nil
		}
		return File{}, nil
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"src/w.js", "src/x.css", "src/y.png"}, visited)
}

func TestLoads(t *testing.T) {
	tests := map[string]struct {
		page string
		want []Link
	}{
		"script, style sheet and icon": {
			page: `<link rel="stylesheet" href="/styles.css"><link rel="icon" href="./favicon.svg"><script type="module" src="/src/main.tsx"></script>`,
			want: []Link{{URL: "/styles.css", File: "styles.css"}, {URL: "./favicon.svg", File: "favicon.svg"}, {URL: "/src/main.tsx", File: "src/main.tsx"}},
		},
		"manifest and image": {
			page: `<LINK REL="manifest" HREF="/manifest.webmanifest"><img src="/img/a.png?v=2" alt="">`,
			want: []Link{{URL: "/manifest.webmanifest", File: "manifest.webmanifest"}, {URL: "/img/a.png?v=2", File: "img/a.png"}},
		},
		"a rel of several words": {
			page: `<link rel="shortcut icon" href="/favicon.ico">`,
			want: []Link{{URL: "/favicon.ico", File: "favicon.ico"}},
		},
		"routes and pages are not files": {
			page: `<a href="/about">about</a><link rel="canonical" href="/home"><link rel="alternate" href="/feed">`,
		},
		"other sites and data": {
			page: `<script src="https://cdn.test/x.js"></script><script src="//cdn.test/y.js"></script><img src="data:image/png;base64,AA==">`,
		},
		"another element's src": {
			page: `<iframe src="/embed"></iframe>`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, loads([]byte(tt.page)))
		})
	}
}

func TestMissingLinks(t *testing.T) {
	app := fstest.MapFS{
		"favicon.svg":                 {Data: []byte(`<svg/>`)},
		"favicon.ico":                 {Data: []byte(`ico`)},
		"src/main.tsx":                {Data: []byte(`console.log(1);`)},
		"src/lazy.tsx":                {Data: []byte(`console.log(2);`)},
		"src/plain.js":                {Data: []byte(`console.log(3);`)},
		"package.json":                {Data: []byte(`{}`)},
		"public/manifest.webmanifest": {Data: []byte(`{}`)},
		"public/icons/192.png":        {Data: []byte(`png`)},
		"icons/512.png":               {Data: []byte(`png`)},
	}
	tests := map[string]struct {
		page string
		want []string // what each says, with M before it for one that is misplaced
	}{
		"all there": {
			page: `<link rel="icon" href="/favicon.svg"><link rel="icon" href="/favicon.ico"><link rel="icon" href="/icons/512.png"><script type="module" src="/src/main.tsx"></script>`,
		},
		"not in the app": {
			page: `<link rel="stylesheet" href="/styles.css">`,
			want: []string{"index.html links /styles.css, which the app does not have: add styles.css, or fix the link; if your host serves it, there is nothing to do"},
		},
		"in Vite's public/": {
			page: `<link rel="manifest" href="/manifest.webmanifest">`,
			want: []string{"M index.html links /manifest.webmanifest, which is at public/manifest.webmanifest: udone has no public/ directory and serves each file from where it is, so move it to manifest.webmanifest, beside index.html"},
		},
		"below Vite's public/": {
			page: `<link rel="icon" href="/icons/192.png">`,
			want: []string{"M index.html links /icons/192.png, which is at public/icons/192.png: udone has no public/ directory and serves each file from where it is, so move it to icons/192.png"},
		},
		"what udone reads": {
			page: `<link rel="manifest" href="/package.json">`,
			want: []string{"M index.html links /package.json, which build leaves out and dev does not serve, as udone and the tools before it read it to build the app: link a copy under another name"},
		},
		"a module the page does not load as a script": {
			page: `<script type="module" src="/src/main.tsx"></script><link rel="modulepreload" href="/src/main.tsx">` +
				`<link rel="modulepreload" href="/src/lazy.tsx"><link rel="modulepreload" href="/src/plain.js">`,
			want: []string{`M index.html links /src/lazy.tsx, which build bundles into the page's module scripts and does not write as a file of its own: import it from a module, or load it with <script type="module" src="/src/lazy.tsx">`},
		},
		"module scripts, however written": {
			page: `<script type="module" src="/src/main.tsx"></script><script type="module" src="./src/lazy.tsx"></script><script type=module src=src/lazy.tsx></script>`,
		},
		"a module loaded as a classic script": {
			page: `<script src="/src/main.tsx"></script>`,
			want: []string{`M index.html links /src/main.tsx, which build bundles into the page's module scripts and does not write as a file of its own: import it from a module, or load it with <script type="module" src="/src/main.tsx">`},
		},
		"a directory": {
			page: `<link rel="stylesheet" href="/src">`,
			want: []string{"index.html links /src, which the app does not have: add src, or fix the link; if your host serves it, there is nothing to do"},
		},
		"once each": {
			page: `<link rel="stylesheet" href="/styles.css"><link rel="preload" href="/styles.css" as="style">`,
			want: []string{"index.html links /styles.css, which the app does not have: add styles.css, or fix the link; if your host serves it, there is nothing to do"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, m := range MissingLinks(app, []byte(tt.page)) {
				s := m.String()
				if m.Misplaced {
					s = "M " + s
				}
				got = append(got, s)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
