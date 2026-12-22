import { createSignal, For, onCleanup, Show } from "solid-js";
import Window from "../../components/Window.tsx";

export type Line = { kind: "cmd" | "out" | "ok" | "dim"; text: string };

// Terminal plays its lines in, or shows them all at once when the reader
// prefers reduced motion. A component body runs once, so the timer starts here.
export default function Terminal(props: { title: string; lines: readonly Line[] }) {
  const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const [shown, setShown] = createSignal(still ? props.lines.length : 0);
  if (!still) {
    const timer = setInterval(() => {
      if (shown() >= props.lines.length) clearInterval(timer);
      else setShown(shown() + 1);
    }, 260);
    onCleanup(() => clearInterval(timer));
  }

  return (
    <Window title={props.title} label="A terminal session with udone">
      <pre class="terminal">
        <For each={props.lines}>
          {(line, i) => (
            <code class={`line line-${line.kind}${i() < shown() ? " shown" : ""}`}>
              <Show when={line.kind === "cmd"}>
                <span class="prompt">$ </span>
              </Show>
              {line.text}
              {"\n"}
            </code>
          )}
        </For>
      </pre>
    </Window>
  );
}
