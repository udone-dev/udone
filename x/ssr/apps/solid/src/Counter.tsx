import { createSignal, For, Show } from "solid-js";
import Label from "./Label.tsx";

type Props = { title: string; items?: string[] };

export default function Counter(props: Props) {
  const [count, setCount] = createSignal<number>(0);

  return (
    <section class="counter" data-count={count()}>
      <h1>{props.title}</h1>
      <button type="button" onClick={() => setCount((c) => c + 1)}>
        <Label count={count()} />
      </button>
      <Show when={count() > 3} fallback={<p>keep going</p>}>
        <p>enough</p>
      </Show>
      <ul>
        <For each={props.items}>{(item) => <li>{item}</li>}</For>
      </ul>
    </section>
  );
}
