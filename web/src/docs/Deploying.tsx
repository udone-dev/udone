import CodeBlock from "./components/CodeBlock.tsx";

const rsync = `rsync -av --delete dist/ user@host:/var/www/my-app/`;

const s3 = `aws s3 sync dist/ s3://my-bucket --delete`;

const cache = `Cache-Control: public, max-age=31536000, immutable`;

const wranglerConfig = `{
  "name": "my-app",
  "compatibility_date": "2026-12-21",
  "assets": {
    "directory": "./dist",
    "not_found_handling": "single-page-application"
  }
}`;

const workers = `wrangler deploy`;

const subPath = `udone build -base /app/`;

const pages = `wrangler pages deploy dist --project-name my-app`;

const tunnel = `python3 -m http.server 8000 --directory dist
cloudflared tunnel --url http://127.0.0.1:8000`;

const netlify = `netlify deploy --dir=dist --prod`;

const cspOutput = `built /home/me/my-app/dist
Content-Security-Policy: script-src 'self' 'sha256-3Z0gN…=' (in udone/csp.json)`;

const cspJSON = `{
  "script-src": [
    "'self'",
    "'sha256-3Z0gN…='"
  ]
}`;

const cspHeaders = `/*
  Content-Security-Policy: script-src 'self' 'sha256-3Z0gN…='`;

const subdomains = `index.html          example.com        -> dist/
docs.index.html     docs.example.com   -> docs.dist/
favicon.ico         both
src/brand/logo.svg  import logo from "#/brand/logo.svg"`;

const dockerMultiStage = `FROM ghcr.io/udone-dev/udone:0.8 AS frontend
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM nginx:alpine
COPY --from=frontend /app/dist /usr/share/nginx/html`;

const dockerCopyFrom = `FROM golang:1.26 AS build
COPY --from=ghcr.io/udone-dev/udone:0.8 /usr/local/bin/udone /usr/local/bin/udone
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build ./web
RUN go build -o /server ./cmd/server`;

export default function Deploying() {
  return (
    <>
      <p class="lead">
        <code>udone build</code> writes a static site to <code>dist/</code>. Nothing in it needs
        Node.js or udone on the host: copy it to any web server or static host.
      </p>

      <section data-since="0.7.0">
        <h2 id="base-path">Base path</h2>
        <p>
          The URLs <code>index.html</code> has of the files build writes start at the root of the
          host, as <code>/src/main.1a2b3c4d.js</code> and <code>/udone/npm/…</code>: the script
          tags, the style sheet and <code>modulepreload</code> links, and the import map. So too
          the page's own URLs that start with <code>/</code>, as{" "}
          <code>&lt;link rel="icon" href="/favicon.svg"&gt;</code>. They name the same files
          whatever page the host answers with <code>index.html</code>, so a route such as{" "}
          <code>/blog/a-post</code> loads behind a single-page-application fallback. The modules
          and style sheets name each other relatively, so they need no base.
        </p>
        <p>
          For an app served below a path of the host, as <code>https://example.com/app/</code>,
          build with <code>-base</code>; the URLs then start with that path. The app reads it as{" "}
          <code>import.meta.env.BASE_URL</code>, for its router's base and its own links.{" "}
          <code>-base ./</code> writes URLs relative to <code>index.html</code>, as udone did before
          0.7.0: they name the files from a page at the top of <code>dist/</code> only, so use it
          for an app with no routes, whose output may be moved anywhere. Neither changes a URL from
          the root in a <code>srcset</code>, a <code>poster</code> or CSS: <code>build</code> warns
          of it. In a style sheet, name the file from the sheet, as <code>url(../hero.png)</code>.
        </p>
        <CodeBlock code={subPath} label="Shell" />
        <p>
          <code>dev</code> serves the app at the root, with <code>BASE_URL</code>{" "}
          <code>/</code>. <code>udone shot -build</code> serves the output at the path it was built
          for, below which its routes are.
        </p>
      </section>

      <section data-since="0.7.0">
        <h2 id="subdomains">A page for each subdomain</h2>
        <p>
          Sites published together, such as <code>example.com</code> and{" "}
          <code>docs.example.com</code>, can be one app: <code>index.html</code> is the page of the
          apex domain, and <code>docs.index.html</code> beside it that of <code>docs.</code> They
          share <code>package.json</code>, <code>js.lock</code> and <code>src</code>.
        </p>
        <CodeBlock code={subdomains} label="Files" />
        <ul>
          <li>
            <code>udone build</code> writes each site to an output of its own, with only the
            packages and files it reaches. Point each domain at its output in your host's
            configuration.
          </li>
          <li>
            <code>udone dev</code> serves them all: <code>docs.index.html</code> at{" "}
            <code>http://docs.localhost:5199/</code>.
          </li>
          <li>
            <code>udone build docs.index.html</code> builds one site, and{" "}
            <code>udone dev docs.index.html</code> serves it at <code>127.0.0.1:5199</code>, for a
            browser that does not open names below <code>localhost</code>.
          </li>
          <li>
            Fixed-URL files such as <code>favicon.ico</code> and <code>_headers</code> are every
            site's. For one site's own, put its name before: <code>docs._headers</code>.
          </li>
          <li>
            Add <code>*.dist/</code> to <code>.gitignore</code>.
          </li>
        </ul>
        <p>
          The sites have one version of each package and one set of plugins. Apps that need their
          own are projects of their own, and can share a{" "}
          <a href="/packages">local package</a>.
        </p>
      </section>

      <section data-since="0.5.0">
        <h2 id="what-build-writes">What build writes</h2>
        <p>
          <code>dist/</code> holds four kinds of file:
        </p>
        <ul>
          <li>
            <strong>Pages</strong>: <code>index.html</code>.
          </li>
          <li>
            <strong>Your app</strong>: the modules and style sheets, minified and named by content,
            and the assets they refer to by import,{" "}
            <code>new URL("./logo.svg", import.meta.url)</code>, <code>url()</code>,{" "}
            <code>@import</code>, <code>src</code> or <code>href</code>.
          </li>
          <li>
            <strong>Packages</strong>: minified into files of their own.
          </li>
          <li>
            <strong>Fixed-URL files</strong> beside <code>index.html</code>:
            <ul>
              <li>
                <code>favicon.ico</code>, <code>apple-touch-icon.png</code>, <code>robots.txt</code>,{" "}
                <code>ads.txt</code>, <code>app-ads.txt</code> and <code>404.html</code> (and what it
                links)
              </li>
              <li>
                <code>_headers</code>, <code>_redirects</code>, <code>_routes.json</code>,{" "}
                <code>_worker.js</code>, <code>CNAME</code> and <code>.well-known/</code>
              </li>
            </ul>
          </li>
        </ul>

        <h3>What else to know about the output</h3>
        <ul>
          <li>
            Nothing else goes in: no <code>README.md</code>, tests, other tools' config or{" "}
            <code>public</code> directory. Put an image beside the module that uses it.
          </li>
          <li>
            A URL in a string is not followed, so register a service worker as{" "}
            <code>{'register(new URL("../sw.js", import.meta.url))'}</code>.
          </li>
          <li>
            <code>dev</code> serves the same files and answers the rest with a 404 that says why.
          </li>
          <li>
            <code>build</code> stops when <code>index.html</code> links a file the page will not
            find, as one under Vite's <code>public/</code>, and says where it goes.
          </li>
          <li data-since="0.7.0">
            The app's modules are one file, but for an app whose lazy code is large: when what only{" "}
            <code>import()</code>s reach comes to 400 KiB minified, each <code>import()</code>ed
            module that alone reaches 4 KiB or more is a file of its own, which loads when the{" "}
            <code>import()</code> runs. What two of them share stays in the page's file, and every
            module still runs in the order it would unbundled.
            <span data-since="0.8.0">
              {" "}
              What two or more of them share is a file of its own too, one for each set of them
              that shares 4 KiB or more and one for the rest, so the first visit loads none of it;
              an <code>import()</code> asks for its shared files at once. A smaller lazy module
              that shares one has a file as well. What a lazy module that has no file of its own
              reaches stays in the page's file.
            </span>
          </li>
          <li>
            The packages' license comments are gathered in <code>udone/licenses.txt</code>, which the
            page does not load.
            <span data-since="0.7.0">
              {" "}
              It lists every comment of each package the output holds code of, as a package's
              license covers all of it, and none of a package that tree shaking leaves out.
            </span>
          </li>
        </ul>
      </section>

      <h2 id="caching">Caching</h2>
      <p>
        <code>build</code> names the app's bundles and style sheets by their content, as{" "}
        <code>src/main.1a2b3c4d.js</code>, and puts the packages below a directory named the same
        way, as <code>udone/npm/1a2b3c4d/</code>. Serve those with the header below and revalidate{" "}
        <code>index.html</code>; a returning visitor then fetches <code>index.html</code> alone.
      </p>
      <CodeBlock code={cache} label="Header for hashed files" />
      <p>
        Send it only with a file that is there. While a deploy spreads over a host's network, some
        servers can answer for a new file with a 404 or with <code>index.html</code>, and a browser
        that is told to keep that for a year shows a broken page until the file's URL changes. On
        Cloudflare Workers a rule in <code>_headers</code> applies to a missing file too, so leave
        these files with the default there, which asks each time whether they have changed. In
        nginx, <code>add_header</code> without <code>always</code> leaves a 404 alone; answer a
        missing file with a 404, not with <code>index.html</code>, wherever you send the header:
        below <code>/src/</code> as well as <code>/udone/</code>.
      </p>
      <p data-since="0.8.0">
        When <code>build</code> has split an app with much lazy code, its files name one another
        through the import map in <code>index.html</code>, so a deploy that changes one module
        renames only that module's file, and a returning visitor fetches that file and{" "}
        <code>index.html</code>.
      </p>
      <p data-since="0.7.0">
        When <code>build</code> has split an app with much lazy code, a tab that was open before a
        deploy still asks for the last one's files when an <code>import()</code> runs. Keep those
        on the host for a while, or reload the page when an <code>import()</code> fails.
      </p>
      <p data-since="0.6.0">
        A style sheet is written with the sheets it <code>@import</code>s joined into it, so the
        page loads its style in one request. On a page that shows something before its scripts
        run, <code>@font-face</code> rules with <code>font-display: swap</code> move to a sheet linked
        at the end of the body, so they do not hold up the first paint.
      </p>

      <section data-since="0.7.0">
        <h2 id="content-security-policy">Content Security Policy</h2>
        <p>
          A strict policy, such as <code>script-src 'self'</code> with no{" "}
          <code>'unsafe-inline'</code>, allows the scripts <code>dist/</code> holds. The one script
          that cannot be a file is the import map, which browsers load only inline: list its hash.{" "}
          <code>build</code> prints the <code>script-src</code> sources the pages need and writes
          them to <code>udone/csp.json</code>:
        </p>
        <CodeBlock code={cspOutput} label="udone build" />
        <CodeBlock code={cspJSON} label="dist/udone/csp.json" />
        <ul>
          <li>
            The hash is of the import map as written, so it changes when the packages do. Take it
            from <code>udone/csp.json</code> at every deploy rather than copying it once.
          </li>
          <li>
            Every inline script of the pages is listed, yours too, as one in{" "}
            <code>index.html</code>; a page that <a href="/prerendering">prerendering</a> writes below
            the top has an import map of its own, and its hash is listed as well.
            <span data-since="0.8.0">
              {" "}
              Structured data (<code>application/ld+json</code>) does not run, so it needs no hash.
            </span>
          </li>
          <li>
            With the <code>commonjs</code> plugin, the <code>process.env.NODE_ENV</code> that
            packages read is set by <code>udone/process.1a2b3c4d.js</code>, a file the page loads
            before its modules, so <code>'self'</code> covers it.
          </li>
          <li>
            Add the sources your app needs besides, such as <code>blob:</code> or a payment
            provider's origin.
          </li>
        </ul>
        <p>
          A server that writes its headers in code can read <code>udone/csp.json</code> at start.
          A static host takes them from its own rules, as <code>_headers</code> on Cloudflare and
          Netlify, which a deploy step can write from the file:
        </p>
        <CodeBlock code={cspHeaders} label="_headers" />
      </section>

      <h2>Your own server</h2>
      <p>
        Copy <code>dist/</code> to the server with <code>rsync</code>, <code>scp</code> or your CI's
        deploy step, and let nginx, Caddy or Apache serve the directory. Set cache headers as in{" "}
        <a href="#caching">Caching</a>.
      </p>
      <p>
        An app whose routes are resolved in the browser needs the server to answer a path with no
        file, such as <code>/settings</code>, with <code>index.html</code>: with{" "}
        <code>try_files $uri $uri/ /index.html;</code> in nginx, for example. Apps whose routes are
        pages of their own need no such rule.
      </p>
      <p data-since="0.8.0">
        With <a href="/prerendering">prerendering</a>, answer such a path with <code>200.html</code>{" "}
        instead: <code>index.html</code> then has the page at <code>/</code> in it.
      </p>
      <CodeBlock code={rsync} label="Shell" />

      <section data-since="0.8.0">
        <h2 id="docker">Docker</h2>
        <p>
          The official image, <code>ghcr.io/udone-dev/udone</code>, ships udone for{" "}
          <code>linux/amd64</code> and <code>linux/arm64</code> on Alpine. The headless browser that{" "}
          <a href="/prerendering">prerendering</a> needs does not run on Alpine, so{" "}
          <code>build</code> warns there and writes the pages without it: for prerendered pages, run
          it outside this image.
        </p>
        <p>
          Because <code>udone build</code> reads <code>js.lock</code> straight into its cache with
          no <code>node_modules</code>, there is no separate install step or{" "}
          <code>COPY package.json</code> layer split. Mount <code>/root/.cache/udone</code> with
          BuildKit so packages and compiled files are reused across builds:
        </p>
        <CodeBlock code={dockerMultiStage} label="Dockerfile" />
        <p>
          If your backend already builds in a container, such as Go with <code>embed.FS</code>, copy
          the single binary into that stage instead of adding a frontend stage:
        </p>
        <CodeBlock code={dockerCopyFrom} label="Dockerfile" />
        <p>
          Each release tags <code>0.8.0</code>, <code>0.8</code> and <code>latest</code>, with build
          provenance you can verify with{" "}
          <code>gh attestation verify oci://ghcr.io/udone-dev/udone:0.8.0 --repo udone-dev/udone</code>.
        </p>
      </section>

      <h2>S3 and other object stores</h2>
      <p>
        Upload <code>dist/</code> to a bucket and put a CDN in front of it, with{" "}
        <code>index.html</code> as the directory document. Only files that changed are sent, so a
        deploy of an app change is small. For a host that serves no unknown paths as{" "}
        <code>index.html</code>, add a rewrite there for an app with browser routes.
      </p>
      <CodeBlock code={s3} label="Shell" />

      <h2>Cloudflare Workers</h2>
      <p>
        Cloudflare recommends Workers with static assets for new sites, rather than Pages. A{" "}
        <code>wrangler.jsonc</code> beside the app's <code>package.json</code> points a Worker at{" "}
        <code>dist/</code>, and <code>wrangler deploy</code> uploads it. For an app whose routes
        are resolved in the browser, <code>"not_found_handling": "single-page-application"</code>{" "}
        answers a path with no file with <code>index.html</code>; leave it out for an app whose
        routes are pages of their own. A <code>_headers</code> or <code>_redirects</code> file
        beside <code>index.html</code> is in <code>dist/</code> and Workers applies it.
      </p>
      <CodeBlock code={wranglerConfig} label="wrangler.jsonc" />
      <CodeBlock code={workers} label="Shell" />
      <p>
        Workers serves assets from the global network with <code>Cache-Control: max-age=0,
          must-revalidate</code> and an <code>ETag</code> on each file; <code>_headers</code>{" "}
        overrides it per path, with <a href="#caching">a risk for hashed files</a>. A Worker with only <code>assets</code> needs no script.
      </p>

      <h2>Cloudflare Pages</h2>
      <p>
        Pages still hosts static sites: upload the directory with wrangler, or drag{" "}
        <code>dist/</code> onto the project in the Cloudflare dashboard. It applies{" "}
        <code>_headers</code> and <code>_redirects</code> too, and answers paths with no file with{" "}
        <code>index.html</code> already.
      </p>
      <CodeBlock code={pages} label="Shell" />

      <h2>A quick public URL</h2>
      <p>
        For a quick public URL while trying an app from your machine, serve <code>dist/</code>{" "}
        with any static file server and expose it through a Cloudflare Tunnel with{" "}
        <code>cloudflared</code>. It needs no account for a quick tunnel, and the URL lasts while
        the command runs: good for showing a build to someone, not for hosting it.
      </p>
      <CodeBlock code={tunnel} label="Shell" />

      <h2>Other static hosts</h2>
      <p>
        Netlify, Vercel, GitHub Pages and the rest take the same directory: point them at{" "}
        <code>dist/</code> with <code>udone build</code> as the build command, or upload it with
        their CLI. On GitHub Pages, build with <code>udone build</code> in an Actions workflow and
        upload <code>dist/</code> with <code>actions/upload-pages-artifact</code>. Netlify's CLI is
        below; its build command is <code>udone build</code> and its publish directory{" "}
        <code>dist</code>.
      </p>
      <CodeBlock code={netlify} label="Shell" />
    </>
  );
}
