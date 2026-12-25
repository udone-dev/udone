import CodeBlock from "./components/CodeBlock.tsx";

const turnOn = `{
  "udone": {
    "plugins": ["react"],
    "prerender": true
  }
}`;

const turnOnBefore = `{
  "udone": {
    "plugins": ["react"],
    "experiments": ["prerender"]
  }
}`;

const unlinked = `{
  "udone": {
    "plugins": ["react"],
    "prerender": ["/404", "/thanks"]
  }
}`;

const output = `$ udone build
prerendered 3 pages in 1.4s
built /home/me/app/dist`;

export default function Prerendering() {
  return (
    <>
      <p class="lead">
        With prerendering, a page shows before its scripts have loaded. Turn it on in{" "}
        <code>package.json</code>.
      </p>
      <div data-since="0.8.0">
        <CodeBlock code={turnOn} label="package.json" />
      </div>
      <p>
        In udone 0.7.0 and before, prerendering is an experiment, turned on by its name. Later
        versions still take the name, with a warning.
      </p>
      <CodeBlock code={turnOnBefore} label="package.json, udone 0.7.0" />

      <h2>What build writes</h2>
      <p>
        <code>udone build</code> writes each page's first render into its HTML, so the page shows
        as soon as the HTML arrives; the scripts then load and take over. The app's own router
        runs in a headless browser: chrome-headless-shell, which udone pins and downloads the first
        time, or the Chromium whose DevTools endpoint <code>UDONE_BROWSER</code> names.
      </p>
      <CodeBlock code={output} label="Output" />
      <p>
        It starts at <code>/</code> and follows the app's links, up to 500 pages, writing{" "}
        <code>/about</code> to <code>dist/about/index.html</code>. List pages no link reaches in{" "}
        <code>udone.prerender</code>:
      </p>
      <CodeBlock code={unlinked} label="package.json" />
      <p>
        In udone 0.7.0 and before, a list alone does nothing: add{" "}
        <code>"experiments": ["prerender"]</code> too.
      </p>
      <p data-since="0.8.0">
        A list turns prerendering on, as <code>true</code> does, and adds to the pages the links
        reach. In React Router's <code>prerender</code>, the list is every page.
      </p>
      <p data-since="0.8.0">
        <code>/404</code> is written to <code>dist/404.html</code>, which static hosts answer a
        path with no file with; Cloudflare Workers does with{" "}
        <code>"not_found_handling": "404-page"</code>. Cloudflare Pages then no longer answers
        such a path with <code>index.html</code>, so list or link to <code>/404</code> only if every
        route is written. For a part of the site with its own, on hosts that look for one there, list{" "}
        <code>/en/404.html</code>. A <code>404.html</code> of your own beside{" "}
        <code>index.html</code> is kept, with a warning if you list <code>/404</code>.
      </p>
      <p data-since="0.7.0">
        In an app with a page for each subdomain, these are pages of <code>index.html</code>; of
        another site, <code>build</code> renders what its links reach.
      </p>
      <p data-since="0.8.0">
        The page's language and head are written too: the <code>lang</code> and <code>dir</code> of{" "}
        <code>&lt;html&gt;</code>, the title, the <code>meta</code> and <code>link</code> elements
        your app adds or changes, and the structured data it adds (
        <code>&lt;script type="application/ld+json"&gt;</code>), so link previews and search engines
        see each page's own. Write them in your components, as your framework has it: React moves
        the <code>&lt;title&gt;</code>, <code>&lt;meta&gt;</code> and <code>&lt;link&gt;</code> in your
        JSX to the head, and Solid has <code>useHead</code>. Structured data in React's JSX stays
        where it is, and is written there. The language is{" "}
        <code>document.documentElement.lang</code>. An element of the head with the address the
        page was rendered at is left out, with a warning: write your site's own address in it.
      </p>
      <p data-since="0.8.0">
        That address elsewhere in the page, as in a share link made from <code>location.href</code>,
        is written, with a warning: write your site's own address there too, or work it out when the
        visitor acts, as in the click handler.
      </p>
      <p data-since="0.8.0">
        The build fails, naming each page, if a page throws, renders nothing or takes over 15 s, or
        if there is no browser to render in. A link of your app's to a URL of your server's, as{" "}
        <code>/api/logout</code>, is followed too, and fails if the app shows nothing there. To have
        the build succeed all the same, use <code>-allow-unrendered</code>:
      </p>
      <p>
        A page that throws, renders nothing or takes over 15 s is written as without
        prerendering, with a warning; the build does not fail.
      </p>

      <h2>Limits</h2>
      <ul>
        <li>
          This is not hydration: the app draws its page anew over the written one, so your code
          needs no change. Until the scripts run, clicks do nothing and typing is lost.
        </li>
        <li>
          The page is rendered once, 800 px wide, so content that depends on the visitor, date or
          screen shows as it was at build time.
        </li>
        <li>Styles added by CSS-in-JS at run time are not written.</li>
      </ul>
    </>
  );
}
