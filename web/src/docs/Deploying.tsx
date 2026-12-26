import { Show } from "solid-js";
import CodeBlock from "./components/CodeBlock.tsx";
import { latest, released } from "./release.ts";

const rsync = `rsync -av --delete dist/ user@host:/var/www/my-app/`;

const s3 = `aws s3 sync dist/ s3://my-bucket --delete`;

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

const cspHeaders = `/*
  Content-Security-Policy: script-src 'self' 'sha256-3Z0gN…='`;

const subdomains = `index.html          example.com        -> dist/
docs.index.html     docs.example.com   -> docs.dist/
favicon.ico         both
src/brand/logo.svg  import logo from "#/brand/logo.svg"`;

// CI builds and runs these (docker/test), with the versions they name.
const docker = import.meta.glob("/src/docs/docker/*", {
  query: "?raw",
  import: "default",
  eager: true,
});

const nginx = docker["/src/docs/docker/nginx.conf"]!.trim();

// The image with a browser comes with 0.8.1: until then the Dockerfiles name
// the one there is. Once it is out, this can go.
const withBrowser = () => released("0.8.1", latest());
const dockerfile = (name: string) => {
  const text = docker[`/src/docs/docker/${name}.Dockerfile`]!.trim();
  return withBrowser() ? text : text.replace("udone:0.8-chromium", "udone:0.8");
};

export default function Deploying() {
  return (
    <>
      <p class="lead">
        <code>udone build</code> writes your site to <code>dist</code> as plain files. Any host that
        serves files can serve it, with nothing to install there.
      </p>

      <h2>Choose a host</h2>

      <h3>Cloudflare Workers</h3>
      <p>
        Put this beside <code>package.json</code>, and deploy after each build:
      </p>
      <CodeBlock code={wranglerConfig} label="wrangler.jsonc" />
      <CodeBlock code={workers} label="Shell" />

      <h3>Netlify, Vercel, GitHub Pages and others</h3>
      <p>
        Set the build command to <code>udone build</code> and the directory to publish to{" "}
        <code>dist</code>, or upload it yourself:
      </p>
      <CodeBlock code={netlify} label="Netlify" />
      <CodeBlock code={pages} label="Cloudflare Pages" />
      <p>
        On GitHub Pages, build in an Actions workflow and upload <code>dist</code> with{" "}
        <code>actions/upload-pages-artifact</code>.
      </p>

      <h3>Your own server</h3>
      <p>
        Copy the files, and let nginx, Caddy or Apache serve them:
      </p>
      <CodeBlock code={rsync} label="Shell" />

      <h3>S3 and other object stores</h3>
      <p>
        Upload the files, and put a CDN in front with <code>index.html</code> as the directory
        document:
      </p>
      <CodeBlock code={s3} label="Shell" />

      <h3>Just to show someone</h3>
      <p>
        Share the build from your own machine for as long as the command runs, with no account:
      </p>
      <CodeBlock code={tunnel} label="Shell" />

      <h2 id="routes">If a page gives a 404 when reloaded</h2>
      <p>
        Your app knows the route <code>/users/123</code>, but the host has no such file. Have it
        answer such paths with <code>200.html</code>, which the build writes for this:
      </p>
      <ul>
        <li>
          <strong>Cloudflare</strong>: nothing to do. The Workers settings above do it, and Pages
          does it by itself, both with <code>index.html</code>.
        </li>
        <li>
          <strong>Netlify</strong>: put <code>/* /200.html 200</code> in a file named{" "}
          <code>_redirects</code>.
        </li>
        <li>
          <strong>Vercel</strong>: in <code>vercel.json</code>, rewrite <code>/(.*)</code> to{" "}
          <code>/200.html</code>.
        </li>
        <li>
          <strong>GitHub Pages</strong>: copy <code>dist/200.html</code> to{" "}
          <code>dist/404.html</code> after the build.
        </li>
        <li>
          <strong>S3 behind a CDN</strong>: have the CDN answer a missing file with{" "}
          <code>/200.html</code> and status 200. In CloudFront, that is a custom error response.
        </li>
        <li>
          <strong>nginx</strong>: see the settings under <a href="#caching">Caching</a>.
        </li>
      </ul>

      <h2 id="caching">Caching</h2>
      <p>
        A second visit is fast if browsers keep your files. On your own server, tell them to keep the
        app's code and packages for good, as a changed file gets a new name. With nginx, set{" "}
        <code>root</code> to where you copy <code>dist</code>:
      </p>
      <CodeBlock code={nginx} label="nginx.conf" />
      <p>
        On another server, keep the same two rules. A missing file below <code>/src/</code> or{" "}
        <code>/udone/npm/</code> must give a 404, not a page, and never with this header. Otherwise a
        visitor who comes in the middle of a deploy can be left with a broken site for a year.
      </p>
      <p>
        On Cloudflare and Netlify, set nothing: they ask for each file whether it has changed, which
        is safe.
      </p>
      <p>
        After a deploy, a tab that is still open may ask for a file of the last one. Keep the old
        files for a while, or reload the page when an <code>import()</code> fails.
      </p>

      <h2 id="base-path">Base path</h2>
      <p>
        If your site is not at the root of its address but below it, as{" "}
        <code>https://example.com/app/</code>, say so when you build:
      </p>
      <CodeBlock code={subPath} label="Shell" />
      <p>
        Give your router the same path, which is in <code>import.meta.env.BASE_URL</code>. In style
        sheets, name files from the sheet, as <code>url(../hero.png)</code>.
      </p>
      <p>
        For a page with no routes that has to work wherever it is copied, use <code>-base ./</code>.
      </p>

      <h2 id="subdomains">A page for each subdomain</h2>
      <p>
        Your site and its docs can be one app, sharing components and packages. Beside{" "}
        <code>index.html</code>, add a page named after the subdomain:
      </p>
      <CodeBlock code={subdomains} label="Files" />
      <p>
        <code>udone build</code> writes a directory for each; point each domain at its own. While you
        work, <code>udone dev</code> shows the docs at <code>http://docs.localhost:5199/</code>.
      </p>
      <p>
        Files such as <code>favicon.ico</code> and <code>_headers</code> go to every site. For one
        site only, put its name in front: <code>docs._headers</code>. Add <code>*.dist/</code> to{" "}
        <code>.gitignore</code>.
      </p>

      <h2 id="docker">Docker</h2>
      <p>
        Build the site in one stage, and serve it from another. Put the{" "}
        <a href="#caching">nginx settings above</a> beside it as <code>nginx.conf</code>. The cache
        mount makes later builds quick:
      </p>
      <CodeBlock code={dockerfile("web")} label="Dockerfile" />
      <p data-since="0.8.1">
        This image has a browser, so your pages are <a href="/prerendering">prerendered</a>. It is
        for the build only: the image you deploy has nginx and your files.
      </p>
      <p>
        If your backend is built in a container already, copy udone into that stage instead:
      </p>
      <CodeBlock code={dockerfile("go")} label="Dockerfile" />
      <p data-since="0.8.1">
        For a whole app to start from, copy the{" "}
        <a href="https://github.com/udone-dev/udone/tree/main/examples/go-server">
          Go server with a React page
        </a>
        . Its image holds only the server's binary, with prerendered pages in it.
      </p>
      <Show
        when={withBrowser()}
        fallback={
          <p>
            The image has no browser, so pages built in it are not{" "}
            <a href="/prerendering">prerendered</a>. To have them prerendered, build outside it and
            copy <code>dist</code> in.
          </p>
        }
      >
        <p>
          That stage has no browser, so the pages are not prerendered. To have them prerendered,
          build the site in a stage of its own, as above, and copy <code>dist</code> from there.
        </p>
      </Show>

      <h2 id="content-security-policy">Content Security Policy</h2>
      <p>
        The built site works under a strict policy. A few small scripts are in the page itself, and
        the policy has to list their hashes, which the build prints for you:
      </p>
      <CodeBlock code={cspOutput} label="udone build" />
      <CodeBlock code={cspHeaders} label="_headers" />
      <p>
        The hashes can change with each build, so have your deploy read them from{" "}
        <code>dist/udone/csp.json</code> instead of copying them once. Add what your own app needs,
        such as a payment provider's address. If a CommonJS package is blocked, it needs{" "}
        <code>'unsafe-eval'</code>.{" "}
        <span data-since="0.9.0">
          The build names such packages below the policy, and leaves{" "}
          <code>'unsafe-eval'</code> for you to add, as it lets the page run any text as code.
        </span>
      </p>

      <h2 id="what-build-writes">If a file is missing from dist</h2>
      <p>
        The build includes what your app uses, and nothing else, so no draft or test ends up on your
        site. If something is missing, refer to it from your code or page:
      </p>
      <ul>
        <li>
          Import images, or name them in <code>src</code>, <code>href</code> or <code>url()</code>.
        </li>
        <li>
          A file named only in a string is not found. Write{" "}
          <code>{'new URL("../sw.js", import.meta.url)'}</code>, for a service worker too.
        </li>
        <li>
          Files that are asked for by name are included when they are beside{" "}
          <code>index.html</code>: <code>favicon.ico</code>, <code>apple-touch-icon.png</code>,{" "}
          <code>robots.txt</code>, <code>ads.txt</code>, <code>app-ads.txt</code>,{" "}
          <code>404.html</code>, <code>_headers</code>, <code>_redirects</code>,{" "}
          <code>_routes.json</code>, <code>_worker.js</code>, <code>CNAME</code> and{" "}
          <code>.well-known/</code>.
        </li>
      </ul>
      <p>
        <code>udone dev</code> follows the same rule, so you find out while you work.
      </p>
      <p>
        The licenses of the packages you use are collected in <code>udone/licenses.txt</code>.
      </p>
    </>
  );
}
