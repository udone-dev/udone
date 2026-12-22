import { createSignal } from "solid-js";
import CopyButton from "../../components/CopyButton.tsx";
import Tabs from "../../components/Tabs.tsx";

type Way = { name: string; prompt: string; command: string };

const unix: Way = {
  name: "macOS / Linux",
  prompt: "$ ",
  command: "curl -fsSL https://udone.dev/install.sh | sh",
};
const windows: Way = {
  name: "Windows",
  prompt: "> ",
  command: "irm https://udone.dev/install.ps1 | iex",
};

// Install shows the one-line installer for each system, the reader's own first.
export default function Install() {
  const ways = navigator.userAgent.includes("Windows") ? [windows, unix] : [unix, windows];
  const [current, setCurrent] = createSignal<Way>(ways[0]);
  return (
    <div class="start">
      <h2 class="start-title">Install it yourself</h2>
      <div class="start-box">
        <div class="start-bar">
          <Tabs
            label="System"
            tone="dark"
            items={ways}
            current={current()}
            name={(way) => way.name}
            onSelect={setCurrent}
          />
        </div>
        <div class="start-code">
          <pre class="install-command">
            <code>
              <span class="prompt">{current().prompt}</span>
              {current().command}
            </code>
          </pre>
          <CopyButton text={current().command} />
        </div>
      </div>
    </div>
  );
}
