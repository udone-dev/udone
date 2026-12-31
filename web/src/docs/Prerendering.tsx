import CodeBlock from "./components/CodeBlock.tsx";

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
        Your pages show before their JavaScript has loaded, and there is nothing to set up.{" "}
        <code>udone build</code> opens your app in a browser, visits its pages, and saves what they
        show as HTML.
      </p>
      <CodeBlock code={output} label="Output" />
      <p>
        It starts at <code>/</code> and follows your links, so a page is included as soon as
        something links to it, up to 500 pages. The first build downloads the browser, about 130 MB.
      </p>

      <h2>Link previews and search</h2>
      <p>
        Give each page its own title and description in your components, and they are in its HTML,
        where search engines and link previews find them. In React, write{" "}
        <code>&lt;title&gt;</code> and <code>&lt;meta&gt;</code> in your JSX. In Solid, use{" "}
        <code>useHead</code>.
      </p>
      <p>
        Where such a tag needs a full address, as <code>og:image</code> and a canonical link do,
        write your site's own, starting with <code>https://</code>. The build cannot know it.
      </p>

      <h2>Data in the HTML</h2>
      <p>
        A page that loads its data from your site's own address, such as <code>/api/posts</code>, is
        saved with its loading state, and the data arrives in the visitor's browser, as it always did.
      </p>
      <p>
        An API at another address, such as <code>https://api.example.com</code>, is called during the
        build, even if it is yours, and what it answers is saved in the page.
      </p>
      <p>
        For data that is the same for everyone, such as blog posts, you can have it in the HTML
        too. Save it to a file before the build, and import that file:
      </p>
      <CodeBlock code={dataFile} label="Shell" />
      <CodeBlock code={importData} label="src/Posts.tsx" />
      <p>The page then shows the data as it was when you built it. Build again to update it.</p>

      <h3>Content that depends on the visitor</h3>
      <p>
        If your app asks such an address who is signed in, the page is saved as for someone signed
        out. To keep your loading state there instead, have
        the request wait while <code>document.prerendering</code> is <code>true</code>:
      </p>
      <CodeBlock code={visitor} label="src/me.ts" />
      <p>Then show it with a fallback, which is what the HTML has:</p>
      <CodeBlock code={readInSolid} label="Solid 2" />
      <CodeBlock code={readInReact} label="React" />
      <p>
        In React, start the request outside the component, as here, or it starts again at every
        render.
      </p>

      <h2>Pages without a file</h2>
      <p>
        A path like <code>/users/123</code>, which no link led to, has no HTML of its own. Have your
        host answer it with <code>200.html</code>, the empty page your app fills in.{" "}
        <a href="/deploying#routes">Deploying</a> shows how.
      </p>
      <p>
        To have a page for paths that do not exist, link to <code>/404</code> somewhere in your app:
        it becomes <code>404.html</code>, which most hosts use. Do this only if every other route
        has a file, as some hosts then stop sending unknown paths to your app. On Cloudflare Workers, also set{" "}
        <code>not_found_handling</code> to <code>"404-page"</code>.
      </p>

      <h2>If a page looks wrong</h2>
      <p>
        A page that does not render does not fail the build, which warns and saves what it has. These
        are the usual reasons:
      </p>
      <ul>
        <li>
          <strong>It takes 15 seconds.</strong> Something keeps changing the page, often a spinner
          moved by a script. Animate it with CSS.
        </li>
        <li>
          <strong>
            A link in it starts with <code>http://127.0.0.1</code>.
          </strong>{" "}
          It was made from <code>location.href</code>. Write your site's address, or make the link
          when it is clicked.
        </li>
        <li>
          <strong>It shows the wrong date or layout for a moment.</strong> A page is saved once, 800
          px wide, at the time of the build. Choose layouts with CSS media queries, not in
          JavaScript.
        </li>
        <li>
          <strong>Its styles are missing.</strong> Styles that CSS-in-JS adds while the app runs are
          not saved.
        </li>
        <li>
          <strong>A click does nothing at first.</strong> The page is a picture of your app until
          the scripts have loaded and drawn it again.
        </li>
        <li>
          <strong>There are no prerendered pages.</strong> Linux on ARM
          <span data-since="0.10.0">{" "}before udone 0.10.0</span> has no such browser, nor
          does the Docker image. Install Chromium, and set <code>UDONE_BROWSER</code> to its full
          path, or to the DevTools address of one that runs.{" "}
          For Docker, there is <a href="/deploying#docker">a Dockerfile</a> that does so.{" "}
          <span data-since="0.10.0">
            That browser takes the place of udone's own, and the build fails if it cannot be used.
          </span>
        </li>
        <li>
          <strong>Your router shows nothing at some address.</strong> A page is opened at the address
          your link has, with or without the slash at the end. Many hosts add the slash, so if your
          router takes both, link to <code>/about/</code>.
        </li>
      </ul>
    </>
  );
}
