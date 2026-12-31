import CodeBlock from "./components/CodeBlock.tsx";
import { dockerfile, nginx } from "./docker/files.ts";

// The version that the Dockerfiles name, such as 0.9.
const version = dockerfile("site").match(/udone:(\S+)/)![1];

export default function Docker() {
  return (
    <>
      <p class="lead">
        udone's image has all it takes to build your site, in about 13 MB. Your Dockerfile needs no
        Node.js image and no <code>npm ci</code>.
      </p>

      <h2 id="build">Build and serve a site</h2>
      <p>
        One stage builds, and nginx serves the files. Put this beside <code>package.json</code>:
      </p>
      <CodeBlock code={dockerfile("site")} label="Dockerfile" />
      <CodeBlock code={nginx} label="nginx.conf" />
      <p>
        The image you deploy has nginx and your files, and nothing of udone. The nginx settings let
        browsers keep your files, and answer your app's routes: <a href="/deploying#caching">why</a>.
      </p>
      <p>
        This build does not prerender, and says so in a warning: it has no browser. Your pages show
        once their JavaScript has run, as with a plain Vite build.
      </p>

      <h2 id="from-node">Coming from a Node.js Dockerfile</h2>
      <p>With Node.js and Vite, the same image is often built like this:</p>
      <CodeBlock code={dockerfile("node")} label="Dockerfile with Node.js" />
      <ol>
        <li>
          Move the app to udone, if you have not: <a href="/from-vite">Moving from Vite</a>.{" "}
          <code>udone tidy</code> writes <code>js.lock</code> and <code>js.importmap.json</code>.
          Commit both.
        </li>
        <li>Replace the first stage with the one above. The second stays as it is.</li>
        <li>
          There is no step for packages. <code>udone build</code> fetches those that{" "}
          <code>js.lock</code> names, checks them, and runs none of their scripts.
        </li>
      </ol>

      <h2 id="prerendering">With prerendering</h2>
      <p>
        To have <a href="/prerendering">pages that show before their JavaScript</a>, the build needs
        a browser. Debian has one to install:
      </p>
      <CodeBlock code={dockerfile("web")} label="Dockerfile" />
      <p>
        The browser is a larger download, about 220 MB for the stage. It is for the build only, and
        not in the image you deploy.
      </p>
      <p>
        Any image that has a Chromium can take the place of Debian's: leave out the line that
        installs one, and set <code>UDONE_BROWSER</code> to its full path. Docker keeps the Chromium
        it installed for later builds; <code>docker build --no-cache</code> installs the newest that
        Debian has.
      </p>

      <h2 id="go">With a Go server, or another backend</h2>
      <p>
        If your backend is built in a container already, copy udone into that stage:
      </p>
      <CodeBlock code={dockerfile("go")} label="Dockerfile" />
      <p>
        For a whole app to start from, copy the{" "}
        <a href="https://github.com/udone-dev/udone/tree/main/examples/go-server">
          Go server with a React page
        </a>
        . Its image holds only the server's binary, with prerendered pages in it.
      </p>
      <p>
        The stage above has no browser, so the pages are not prerendered. To have them prerendered,
        build the site in a stage of its own, as in the Dockerfile before it, and copy{" "}
        <code>dist</code> from there.
      </p>

      <h2 id="faster">Faster builds</h2>
      <ul>
        <li>
          <strong>Keep the packages between builds</strong> with a cache mount:{" "}
          <code>RUN --mount=type=cache,target=/root/.cache/udone udone build</code>.
        </li>
        <li>
          <strong>For another CPU</strong>, as an x86 server from an ARM Mac, write{" "}
          <code>FROM --platform=$BUILDPLATFORM</code> in a stage that builds only the site. It then
          runs on your machine's own CPU, and the files are the same. A stage that also builds a
          server needs more:{" "}
          <a href="https://github.com/udone-dev/udone/blob/main/examples/go-server/Dockerfile">
            the example's Dockerfile
          </a>{" "}
          has it.
        </li>
      </ul>

      <h2 id="measured">Measured against Node.js</h2>
      <p>The stage that builds the site, for a small React app:</p>
      <table>
        <thead>
          <tr>
            <th></th>
            <th>udone</th>
            <th>udone, prerendered</th>
            <th>Node.js and Vite</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>Download</td>
            <td>15 MB</td>
            <td>221 MB</td>
            <td>95 MB</td>
          </tr>
          <tr>
            <td>Build, nothing cached</td>
            <td>1.0 s</td>
            <td>16.7 s</td>
            <td>4.9 s</td>
          </tr>
        </tbody>
      </table>
      <p>
        And the whole image, a Go server with that site in it, built again. Here each kept its
        packages in <a href="#faster">a cache mount</a>, npm too; without one, they are downloaded
        again:
      </p>
      <table>
        <thead>
          <tr>
            <th></th>
            <th>udone</th>
            <th>udone, prerendered</th>
            <th>Node.js and Vite</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>After a change to a source file</td>
            <td>1.0 s</td>
            <td>1.7 s</td>
            <td>1.7 s</td>
          </tr>
          <tr>
            <td>After another version of React</td>
            <td>1.2 s</td>
            <td>1.9 s</td>
            <td>3.2 s</td>
          </tr>
        </tbody>
      </table>
      <p>
        udone 0.9, Node.js 26 and Vite 8.4, on three GitHub Actions runners, 5 rounds on each: the
        median of their medians, 2026-12-31 (
        <a href="https://github.com/udone-dev/udone/actions/runs/52940448079">the run</a>). The
        downloads include the base images, and the times do not. A larger app takes longer with
        each. The image you deploy is the same size with all three.
      </p>

      <h2 id="tags">Tags</h2>
      <p>
        <code>{version}</code> gets the fixes of that minor version, and is the one to use.{" "}
        <code>{version}.0</code> never changes, and <code>latest</code> may bring breaking changes while
        udone is 0.x. Each is for amd64 and arm64, and signed
        where it was built:
      </p>
      <CodeBlock
        code={`gh attestation verify --repo udone-dev/udone \\\n  oci://ghcr.io/udone-dev/udone:${version}`}
        label="Shell"
      />
    </>
  );
}
