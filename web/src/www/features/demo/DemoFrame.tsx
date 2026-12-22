import { createSignal } from "solid-js";
import type { JSX } from "@solidjs/web";
import BrandIcon, { type BrandName } from "../../components/BrandIcon.tsx";
import Tabs from "../../components/Tabs.tsx";
import Window from "../../components/Window.tsx";

const source = "https://github.com/udone-dev/udone/tree/main/demos";

type Demo = { id: string; name: BrandName; note: string };

const demos: readonly Demo[] = [
  { id: "react", name: "React", note: "React 19, run as npm publishes it" },
  { id: "solid", name: "Solid", note: "Solid 2.0, compiled inside udone" },
  { id: "preact", name: "Preact", note: "Preact, straight from the CDN" },
];

// DemoFrame shows the same app built three ways, live, in a browser frame.
export default function DemoFrame(props: { children?: JSX.Element }) {
  const [current, setCurrent] = createSignal<Demo>(demos[0]);
  return (
    <div class="demo">
      <div class="demo-copy">
        {props.children}
        <Tabs
          label="Framework"
          tone="light"
          items={demos}
          current={current()}
          name={(demo) => (
            <>
              <BrandIcon name={demo.name} />
              {demo.name}
            </>
          )}
          onSelect={setCurrent}
        />
        <p class="demo-caption">
          {current().note}. <a href={`/demo/${current().id}/`}>Open it</a> ·{" "}
          <a href={`https://play.udone.dev/?template=${current().id}`}>Open in Playground</a> ·{" "}
          <a href={`${source}/${current().id}`}>Source</a>
        </p>
      </div>
      <Window title={`udone.dev/demo/${current().id}/`} address>
        <iframe
          class="demo-frame"
          src={`/demo/${current().id}/`}
          title={`The task app in ${current().name}`}
          loading="lazy"
        />
      </Window>
    </div>
  );
}
