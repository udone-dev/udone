import { createSignal, Show } from "solid-js";

const latest = "https://api.github.com/repos/udone-dev/udone/releases/latest";

// Version is the badge over the headline, with the version of the latest
// release. It asks GitHub when the page opens, because udone is released
// without publishing this site; until it answers, or if it does not, the badge
// only says Latest release.
export default function Version() {
  const [version, setVersion] = createSignal("");
  fetch(latest)
    .then((response) => response.json())
    .then((release: { tag_name?: string }) => setVersion(release.tag_name ?? ""))
    .catch(() => {});

  return (
    <a class="pill" href="https://github.com/udone-dev/udone/releases/latest">
      Latest release <Show when={version()}>
        <span class="pill-version">{version()}</span>
      </Show>
    </a>
  );
}
