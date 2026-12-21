import { createMemo, createSignal, For, Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { latest, released } from "./release.ts";

const source = "https://raw.githubusercontent.com/udone-dev/udone/main/CHANGELOG.md";
const repo = "https://github.com/udone-dev/udone/blob/main/CHANGELOG.md";

interface ListBlock {
  readonly kind: "list";
  readonly items: string[];
}

interface TextBlock {
  readonly kind: "text";
  text: string;
}

type Block = ListBlock | TextBlock;

interface Group {
  readonly title: string;
  readonly blocks: Block[];
}

interface Entry {
  readonly version: string;
  readonly date: string;
  readonly groups: Group[];
}

const releaseHeading = /^## \[([^\]]+)\](?: - (.+))?$/;

function parse(text: string): Entry[] {
  const entries: Entry[] = [];
  let entry: Entry | undefined;
  let group: Group | undefined;
  let block: Block | undefined;
  let lastItem = -1;

  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trimEnd();
    const heading = releaseHeading.exec(line);
    if (heading) {
      block = undefined;
      lastItem = -1;
      if (heading[1] === "Unreleased") {
        entry = undefined;
        group = undefined;
        continue;
      }
      entry = { version: heading[1], date: heading[2] ?? "", groups: [] };
      entries.push(entry);
      group = undefined;
      continue;
    }
    if (!entry) continue;

    if (line.startsWith("### ")) {
      block = undefined;
      lastItem = -1;
      group = { title: line.slice(4), blocks: [] };
      entry.groups.push(group);
      continue;
    }
    if (!group) continue;

    if (line.startsWith("- ")) {
      if (block?.kind !== "list") {
        block = { kind: "list", items: [] };
        group.blocks.push(block);
      }
      block.items.push(line.slice(2));
      lastItem = block.items.length - 1;
      continue;
    }
    if (line.trim() === "") {
      block = undefined;
      lastItem = -1;
      continue;
    }
    if (block?.kind === "list" && lastItem >= 0) {
      block.items[lastItem] += ` ${line.trim()}`;
    } else if (block?.kind === "text") {
      block.text += ` ${line.trim()}`;
    } else {
      block = { kind: "text", text: line.trim() };
      group.blocks.push(block);
    }
  }

  return entries;
}

function inline(text: string): JSX.Element[] {
  const nodes: JSX.Element[] = [];
  let plain = "";
  const flush = () => {
    if (plain !== "") {
      nodes.push(plain);
      plain = "";
    }
  };

  let i = 0;
  while (i < text.length) {
    const ch = text.charAt(i);
    if (ch === "`") {
      let ticks = 1;
      while (text.charAt(i + ticks) === "`") ticks++;
      const delimiter = "`".repeat(ticks);
      const end = text.indexOf(delimiter, i + ticks);
      if (end !== -1) {
        flush();
        let code = text.slice(i + ticks, end);
        if (code.startsWith(" ") && code.endsWith(" ") && code.trim() !== "") {
          code = code.slice(1, -1);
        }
        nodes.push(<code>{code}</code>);
        i = end + ticks;
        continue;
      }
    } else if (ch === "*" && text[i + 1] === "*") {
      const end = text.indexOf("**", i + 2);
      if (end !== -1) {
        flush();
        nodes.push(<strong>{inline(text.slice(i + 2, end))}</strong>);
        i = end + 2;
        continue;
      }
    } else if (ch === "[") {
      const middle = text.indexOf("](", i + 1);
      if (middle !== -1) {
        const end = text.indexOf(")", middle + 2);
        if (end !== -1) {
          flush();
          nodes.push(
            <a href={text.slice(middle + 2, end)}>{inline(text.slice(i + 1, middle))}</a>,
          );
          i = end + 1;
          continue;
        }
      }
    }
    plain += ch;
    i++;
  }
  flush();
  return nodes;
}

export default function Changelog() {
  const [text, setText] = createSignal<string>();
  const [failed, setFailed] = createSignal(false);

  fetch(source)
    .then((response) => {
      if (!response.ok) throw new Error(`${response.status} ${response.statusText}`);
      return response.text();
    })
    .then(setText)
    .catch(() => setFailed(true));

  const entries = createMemo(() => {
    const body = text();
    if (body === undefined) return [];
    return parse(body).filter((entry) =>
      released(entry.version.replace(/^v/, ""), latest()),
    );
  });

  return (
    <>
      <p>
        Notable changes to udone, newest first. The same list is in{" "}
        <a href={repo}>CHANGELOG.md</a>.
      </p>
      <Show when={failed()}>
        <p>
          Could not load the changelog. See <a href={repo}>CHANGELOG.md</a> on GitHub.
        </p>
      </Show>
      <Show when={!failed() && (text() === undefined || latest() === undefined)}>
        <p>Loading…</p>
      </Show>
      <For each={entries()}>
        {(entry) => (
          <section>
            <h2 id={entry.version}>
              {entry.version}
              {entry.date === "" ? "" : ` - ${entry.date}`}
            </h2>
            <For each={entry.groups}>
              {(group) => (
                <>
                  <h3>{group.title}</h3>
                  <For each={group.blocks}>
                    {(block) =>
                      block.kind === "list" ? (
                        <ul>
                          <For each={block.items}>{(item) => <li>{inline(item)}</li>}</For>
                        </ul>
                      ) : (
                        <p>{inline(block.text)}</p>
                      )
                    }
                  </For>
                </>
              )}
            </For>
          </section>
        )}
      </For>
    </>
  );
}
