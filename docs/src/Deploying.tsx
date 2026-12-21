import CodeBlock from "./components/CodeBlock.tsx";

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

const pages = `wrangler pages deploy dist --project-name my-app`;

const tunnel = `python3 -m http.server 8000 --directory dist
cloudflared tunnel --url http://127.0.0.1:8000`;

const netlify = `netlify deploy --dir=dist --prod`;

export default function Deploying() {
  return (
    <>
      <p>
        <code>udone build</code> writes a static site to <code>dist/</code>: HTML, the app's
        modules, its packages minified into files of their own, and the files beside{" "}
        <code>index.html</code> in the app. Nothing in it needs Node.js or udone at the host: copy
        it to any web server or static host as it is. URLs are relative, so it works under a
        subdirectory as well as at a domain's root.
      </p>

      <h2>Your own server</h2>
      <p>
        Copy <code>dist/</code> to the server with <code>rsync</code>, <code>scp</code> or your CI's
        deploy step, and let nginx, Caddy or Apache serve the directory. The packages under{" "}
        <code>dist/</code> keep their names between builds, so they can be cached for a long time;
        serve <code>index.html</code> without a long cache so a deploy is seen at once.
      </p>
      <p>
        An app whose routes are resolved in the browser needs the server to answer a path with no
        file, such as <code>/settings</code>, with <code>index.html</code>: with{" "}
        <code>try_files $uri $uri/ /index.html;</code> in nginx, for example. Apps whose routes
        are pages of their own need no such rule.
      </p>
      <CodeBlock code={rsync} label="Shell" />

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
        Cloudflare now recommends Workers with static assets for new sites, rather than Pages. A{" "}
        <code>wrangler.jsonc</code> beside the app's <code>package.json</code> points a Worker at{" "}
        <code>dist/</code>, and <code>wrangler deploy</code> uploads it. For an app whose routes
        are resolved in the browser, <code>"not_found_handling": "single-page-application"</code>{" "}
        answers a path with no file with <code>index.html</code>; leave it out for an app whose
        routes are pages of their own. A <code>_headers</code> or <code>_redirects</code> file beside{" "}
        <code>index.html</code> is in <code>dist/</code> and Workers applies it.
      </p>
      <CodeBlock code={wranglerConfig} label="wrangler.jsonc" />
      <CodeBlock code={workers} label="Shell" />
      <p>
        Workers serves assets from the global network with <code>Cache-Control: max-age=0,
        must-revalidate</code> and an <code>ETag</code> on each file; override it per path in{" "}
        <code>_headers</code>. A Worker with only <code>assets</code> needs no script.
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
