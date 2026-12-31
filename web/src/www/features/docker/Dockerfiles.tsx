import Window from "#/www/components/Window.tsx";
import { dockerfile } from "#/docs/docker/files.ts";

// The stage that builds the site: the one that serves it is the same in both.
const stage = (name: "node" | "site") => dockerfile(name).split("\n\n")[0];

// Dockerfiles compares how a site is built in a container.
export default function Dockerfiles() {
  return (
    <div class="dockerfiles">
      <div class="footprint-trees">
        <Window title="Dockerfile with Node.js">
          <pre class="dockerfile"><code>{stage("node")}</code></pre>
        </Window>
        <Window title="Dockerfile with udone">
          <pre class="dockerfile"><code>{stage("site")}</code></pre>
        </Window>
      </div>
      <div>
        <h3 class="footprint-times">15 MB to download, not 95 MB</h3>
        <p class="footprint-note">
          With nothing cached, this stage takes 1.0 s with udone and 4.9 s with Node.js and Vite,
          without the download of the base image. For a small React app, not prerendered, on GitHub
          Actions runners, 2026-12-31: <a href="https://docs.udone.dev/docker#measured">how</a>.
          The image you deploy is the same size.
        </p>
        <p class="dockerfiles-more">
          <a href="https://docs.udone.dev/docker">Build with udone in Docker</a>
        </p>
      </div>
    </div>
  );
}
