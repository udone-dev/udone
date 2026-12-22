import { createSignal, onCleanup } from "solid-js";

// The icons are Lucide's (ISC license): copy, check and x.
const states = {
  idle: {
    label: "Copy",
    icon: "M10 8h10a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2zM4 16a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2",
  },
  copied: { label: "Copied", icon: "M20 6 9 17l-5-5" },
  failed: { label: "Copy failed", icon: "M18 6 6 18M6 6l12 12" },
} as const;

// CopyButton is an icon that copies text, and shows for two seconds how that
// went. It sits on an ink surface.
export default function CopyButton(props: { text: string }) {
  const [state, setState] = createSignal<keyof typeof states>("idle");
  let timer: number | undefined;
  onCleanup(() => clearTimeout(timer));
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(props.text);
      setState("copied");
    } catch {
      setState("failed");
    }
    clearTimeout(timer);
    timer = window.setTimeout(() => setState("idle"), 2000);
  };
  return (
    <button
      type="button"
      class="copy-button"
      onClick={copy}
      aria-label={states[state()].label}
      title={states[state()].label}
    >
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d={states[state()].icon} />
      </svg>
    </button>
  );
}
