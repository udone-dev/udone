import { createSignal } from "solid-js";

// The docs are published apart from udone's releases, so they can be ahead of
// them. Anything about something new says the version it came in, with
// data-since="0.2.0" on an element, or since on a page in pages.tsx, and shows
// once that version is the latest release. The stylesheet hides an element with
// data-since until it is marked data-released.

const api = "https://api.github.com/repos/udone-dev/udone/releases/latest";

// The latest release, as "0.1.1": undefined until GitHub answers, and "" if it
// does not give one.
const [latest, setLatest] = createSignal<string | undefined>(undefined);
export { latest };

export function loadLatestRelease() {
  fetch(api)
    .then((response) => response.json())
    .then((release: { tag_name?: string }) => setLatest(release.tag_name?.replace(/^v/, "") ?? ""))
    .catch(() => setLatest(""));
}

// released reports whether to show what came in the version since, when version
// is the latest release. Without an answer from GitHub it shows everything.
export function released(since: string | undefined, version: string | undefined): boolean {
  if (since === undefined) return true;
  if (version === undefined) return false;
  return version === "" || version.localeCompare(since, undefined, { numeric: true }) >= 0;
}
