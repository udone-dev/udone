import type { JSX } from "@solidjs/web";

// Window is the frame of a terminal or a browser: three dots and a title,
// which address shows as a browser's address bar.
export default function Window(
  props: { title: string; address?: boolean; label?: string; children: JSX.Element },
) {
  return (
    <figure class="window" aria-label={props.label}>
      <div class="window-bar">
        <span class="window-dot" aria-hidden="true" />
        <span class="window-dot" aria-hidden="true" />
        <span class="window-dot" aria-hidden="true" />
        <p class={props.address ? "window-title window-address" : "window-title"}>{props.title}</p>
      </div>
      {props.children}
    </figure>
  );
}
