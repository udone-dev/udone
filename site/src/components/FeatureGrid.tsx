import { For, Show } from "solid-js";
import Icon from "./Icon.tsx";
import type { IconName } from "./Icon.tsx";

export type Feature = {
  icon: IconName;
  title: string;
  body: string;
  // link leads to more, such as why the feature is so.
  link?: { href: string; label: string };
};

// FeatureGrid lists features beside their icons, three to a row on wide
// screens: open on the page, or each in a card.
export default function FeatureGrid(props: { items: readonly Feature[]; cards?: boolean }) {
  return (
    <ul class="features">
      <For each={props.items}>
        {(feature) => (
          <li class={{ feature: true, card: props.cards }}>
            <Icon name={feature.icon} />
            <h3>{feature.title}</h3>
            <p>
              {feature.body}
              <Show when={feature.link}>
                {(link) => (
                  <>
                    {" "}
                    <a href={link().href}>{link().label}</a>
                  </>
                )}
              </Show>
            </p>
          </li>
        )}
      </For>
    </ul>
  );
}
