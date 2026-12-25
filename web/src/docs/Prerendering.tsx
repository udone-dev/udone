import CodeBlock from "./components/CodeBlock.tsx";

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

const dataFile = `curl -fsS https://api.example.com/posts > src/posts.json && udone build`;

const importData = `import posts from "#/posts.json" with { type: "json" };`;

const output = `$ udone build
prerendered 3 pages in 1.4s
built /home/me/app/dist`;

const visitor = `const activated = document.prerendering
  ? new Promise<void>((resolve) => {
      document.addEventListener(
        "prerenderingchange",
        () => resolve(),
        { once: true },
      );
    })
  : Promise.resolve();

export async function fetchMe(): Promise<{ name: string }> {
  await activated;
  const res = await fetch("https://accounts.example.com/me");
  return res.json();
}`;

const readInSolid = `// Solid 2
function Greeting() {
  const me = createMemo(() => fetchMe());
  return <p>Hello, {me().name}</p>;
}

<Loading fallback={<p>Signing in</p>}>
  <Greeting />
</Loading>`;

const readInReact = `// React
const me = fetchMe(); // once

function Greeting() {
  return <p>Hello, {use(me).name}</p>;
}

<Suspense fallback={<p>Signing in</p>}>
  <Greeting />
</Suspense>`;

export default function Prerendering() {
  return (
    <>
      <p class="lead">
        With prerendering, a page shows before its scripts have loaded.
      </p>
      <p data-since="0.8.0">
        <code>udone build</code> prerenders every app, with no setting. It is only an optimization:
        it writes what it can of each page, and never fails the build. udone downloads a browser for
        it the first time, about 130 MB; it has none for Linux on ARM, and with no browser the pages
        are written as without prerendering, with a warning. <code>udone.prerender</code> in{" "}
        <code>package.json</code>, in any form, and the name of the experiment it was only get a
        warning that they are no longer needed.
      </p>
      <p>
        In udone 0.7.0 and before, prerendering is an experiment, turned on by its name, and{" "}
        <code>udone.prerender</code> lists pages no link reaches. A page that throws, renders
        nothing or takes over 15 s is written as without prerendering, with a warning.
      </p>
      <CodeBlock code={turnOnBefore} label="package.json, udone 0.7.0" />
      <CodeBlock code={unlinked} label="package.json, udone 0.7.0" />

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
        <code>/about</code> to <code>dist/about/index.html</code>.
        <span data-since="0.8.0"> Only the pages the links reach are written: link to a page to have it prerendered.</span>
      </p>
      <p data-since="0.8.0">
        A page is rendered at the address your link has, <code>/about</code> or{" "}
        <code>/about/</code>, and both are written to the same file. Where the app has both, it is{" "}
        <code>/about</code>. Many hosts, as Cloudflare, Netlify and GitHub Pages, redirect{" "}
        <code>/about</code> to <code>/about/</code>. On such a host, if your router matches{" "}
        <code>/about/</code> too, link to that everywhere: the page is then written as it is at the
        address its visitors see.
      </p>
      <p data-since="0.8.0">
        <code>/404</code>, if a link reaches it, is written to <code>dist/404.html</code>, which
        static hosts answer a path with no file with; Cloudflare Workers does with{" "}
        <code>"not_found_handling": "404-page"</code>. Cloudflare Pages then no longer answers
        such a path with <code>index.html</code>, so link to <code>/404</code> only if every
        route is written. A <code>404.html</code> of your own beside <code>index.html</code> is
        kept.
      </p>
      <p data-since="0.8.0">
        <code>dist/200.html</code> is <code>index.html</code> as it is without prerendering, with
        nothing rendered in it. If your app has routes that no page is written for, as{" "}
        <code>/users/123</code>, have your host answer those with <code>200.html</code>:{" "}
        <code>index.html</code> would show the visitor the page at <code>/</code> until the app has
        started. In nginx that is <code>try_files $uri $uri/ /200.html;</code>, and on Netlify{" "}
        <code>/* /200.html 200</code> in <code>_redirects</code>. A <code>200.html</code> of your own
        beside <code>index.html</code> is kept.
      </p>
      <p data-since="0.8.0">
        Some hosts can answer only with <code>index.html</code>, as Cloudflare Workers with{" "}
        <code>"not_found_handling": "single-page-application"</code>. There, a small script in{" "}
        <code>index.html</code> keeps the page at <code>/</code> from showing at another path, and
        gives that path the head of <code>index.html</code> as it was built. A
        crawler that runs no scripts still reads the page at <code>/</code>. With{" "}
        <code>-base ./</code> there is no such script, as the app has no routes.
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
        page was rendered at is left out, with a warning, and so is the element of{" "}
        <code>index.html</code> that it took the place of: write your site's own address in it.
      </p>
      <p data-since="0.8.0">
        The URL of a file your app imports, as <code>import logo from "./logo.svg"</code>, is
        absolute, with that address. In an attribute that holds a URL, as the <code>href</code> of
        an icon or the <code>src</code> of an image, the page is written with your site's URL there,
        as the build writes its own: from the path of <code>-base</code>, or relative to the page
        with <code>-base ./</code>. A canonical link, a link to the page in another language and the{" "}
        <code>content</code> of a <code>&lt;meta&gt;</code> need your site's own address, which{" "}
        <code>build</code> does not know.
      </p>
      <p data-since="0.8.0">
        Each page preloads the modules of the build it loaded as it was rendered: the chunk of a
        lazy route and the packages that chunk imports. Without that, the browser finds them only
        once the page's file has run, and the app draws the page again that much later.
      </p>
      <p data-since="0.8.0">
        That address elsewhere in the page, as in a share link made from <code>location.href</code>,
        is written, with a warning: write your site's own address there too, or work it out when the
        visitor acts, as in the click handler.
      </p>
      <p data-since="0.8.0">
        A page is taken once it has loaded, makes no request and has not changed for a moment, or
        after 15 s, as it is then, with a warning. A page that throws is written as far as it got,
        with a warning, since a visitor may meet the same error. A page that shows nothing, as at a
        link of your app's to a URL of your server's, as <code>/api/logout</code>, is written as
        without prerendering.
      </p>
      <p data-since="0.8.0">
        Any change to the DOM counts, an attribute or a style set by a script too. A loading state
        that animates by changing the DOM, as a spinner or a progress bar that a timer moves, keeps
        each page where it shows from being done until the 15 s are up, so the build takes that long
        for each such page. Animate it with CSS, as <code>@keyframes</code>, which changes no DOM.
      </p>

      <section data-since="0.8.0">
        <h2>Data in the HTML</h2>
        <p>
          What a page fetches from a file of the app, and from other hosts, is answered and waited
          for, and is in the HTML. Any other request to the app's own server, by{" "}
          <code>fetch</code>, <code>XMLHttpRequest</code>, <code>EventSource</code> or{" "}
          <code>&lt;link rel="preload" as="fetch"&gt;</code>, as for <code>/api/posts</code>, is
          held: never answered, and not waited for, even from a worker or under a service worker.
          udone asks no backend while it builds. A synchronous <code>XMLHttpRequest</code> would
          stop the page while it is held: once the page stops answering, about a second, the
          requests held are answered as a server with no such file answers, with 404. The page then shows its placeholder, the fallback of Solid's{" "}
          <code>Loading</code>, React's <code>Suspense</code> or the app's own loading state, and
          that is what is written; the visitor's browser fetches the data.
        </p>
        <p>
          To have such data in the HTML, write it to a file of the app before the build, and import
          it. Prerendering writes it as it writes the rest of the page.
        </p>
        <CodeBlock code={dataFile} label="Shell" />
        <CodeBlock code={importData} label="src/Posts.tsx" />
        <p>
          The data is as of the build: build again for newer.
        </p>
      </section>

      <section data-since="0.8.0">
        <h3>Content that depends on the visitor</h3>
        <p>
          A request for the visitor's own data to the app's own server is held, so its placeholder
          is written. One to another host, as an accounts service, is answered, as if nobody were
          signed in. While <code>build</code> renders a page, <code>document.prerendering</code> is{" "}
          <code>true</code>: have such requests wait until it is not:
        </p>
        <CodeBlock code={visitor} label="src/me.ts" />
        <p>
          Read it under <code>Loading</code> in Solid 2 or <code>Suspense</code> in React. In React,
          make the promise outside the component: <code>use(fetchMe())</code> requests again at each
          render, without end.
        </p>
        <CodeBlock code={readInSolid} label="Solid 2" />
        <CodeBlock code={readInReact} label="React" />
        <p>
          The build writes the fallback, since <code>prerenderingchange</code> never fires there, and a
          visitor gets the real content. Animate a fallback with CSS: a script that keeps changing the
          DOM keeps the page from being done until the 15 s are up. Data that everyone shares should
          not wait, so that it is in the HTML.
        </p>
        <p>
          In browsers, the property tells of a page that Chrome prerenders before the visitor opens it,
          where this code is right too; one without the property makes the request at once. That it is
          true at build time is udone's extension of that meaning.
        </p>
      </section>

      <h2>Limits</h2>
      <ul>
        <li>
          This is not hydration: the app draws its page anew over the written one, so your code
          needs no change. Until the scripts run, clicks do nothing and typing is lost.
        </li>
        <li>
          The page is rendered once, 800 px wide, so content that depends on the visitor, date or
          screen shows as it was at build time
          <span data-since="0.8.0">, unless it waits until the page is seen (<code>prerenderingchange</code>)</span>.
        </li>
        <li>Styles added by CSS-in-JS at run time are not written.</li>
      </ul>
    </>
  );
}
