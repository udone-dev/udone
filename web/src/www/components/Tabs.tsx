import { For } from "solid-js";
import type { JSX } from "@solidjs/web";

type TabsProps<T> = {
  label: string;
  items: readonly T[];
  current: T;
  name: (item: T) => JSX.Element;
  onSelect: (item: T) => void;
  // dark sits on an ink surface, light on the page.
  tone: "light" | "dark";
};

// Tabs is a row of pill tabs.
export default function Tabs<T>(props: TabsProps<T>) {
  const onKeyDown = (e: KeyboardEvent) => {
    const len = props.items.length;
    if (len === 0) return;
    const idx = props.items.indexOf(props.current);
    let nextIdx = -1;
    if (e.key === "ArrowRight") nextIdx = (idx + 1) % len;
    else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + len) % len;
    else if (e.key === "Home") nextIdx = 0;
    else if (e.key === "End") nextIdx = len - 1;
    if (nextIdx < 0) return;
    e.preventDefault();
    props.onSelect(props.items[nextIdx]);
    const list = e.currentTarget as HTMLElement;
    const tabs = list.querySelectorAll<HTMLButtonElement>('[role="tab"]');
    tabs[nextIdx]?.focus();
  };

  return (
    <div class={`tabs tabs-${props.tone}`} role="tablist" aria-label={props.label} onKeyDown={onKeyDown}>
      <For each={props.items}>
        {(item) => (
          <button
            type="button"
            role="tab"
            class="tab"
            tabindex={props.current === item ? 0 : -1}
            aria-selected={props.current === item ? "true" : "false"}
            onClick={() => props.onSelect(item)}
          >
            {props.name(item)}
          </button>
        )}
      </For>
    </div>
  );
}
