import type { JSX } from "@solidjs/web";

export default function KnownLimits(props: { children: JSX.Element }) {
  return (
    <aside class="known-limits" aria-label="Known limits">
      <strong class="known-limits-label">Known limits</strong>
      <div>{props.children}</div>
    </aside>
  );
}
