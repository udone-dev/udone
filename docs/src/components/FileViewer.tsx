import { createMemo, createSignal, For } from "solid-js";
import type { JSX } from "@solidjs/web";
import CodeBlock from "./CodeBlock.tsx";

export interface ViewerFile {
  readonly name: string;
  readonly body: JSX.Element;
  readonly code: string;
}

// The icons are Lucide's (ISC license): folder and file.
function FolderIcon() {
  return (
    <svg class="file-viewer-icon" viewBox="0 0 24 24" aria-hidden="true">
      <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
    </svg>
  );
}

function FileIcon() {
  return (
    <svg class="file-viewer-icon" viewBox="0 0 24 24" aria-hidden="true">
      <path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />
      <path d="M14 2v4a2 2 0 0 0 2 2h4" />
    </svg>
  );
}

// A read-only file browser: pick a file in the tree and read what it holds.
export default function FileViewer(props: {
  root: string;
  files: readonly ViewerFile[];
  label?: string;
}) {
  const [selected, setSelected] = createSignal(0);
  const current = createMemo(() => props.files[selected()]);

  return (
    <div class="file-viewer">
      <div class="file-viewer-tree">
        <p class="file-viewer-root">
          <FolderIcon />
          <span>{props.root}</span>
        </p>
        <ul class="file-viewer-files" aria-label={props.label ?? "Files"}>
          <For each={props.files}>
            {(file, index) => (
              <li>
                <button
                  type="button"
                  class="file-viewer-file"
                  aria-pressed={selected() === index() ? "true" : "false"}
                  onClick={() => setSelected(index())}
                >
                  <FileIcon />
                  <span>{file.name}</span>
                </button>
              </li>
            )}
          </For>
        </ul>
      </div>
      <div class="file-viewer-main">
        <div class="file-viewer-header">
          <span class="file-viewer-filename">{current().name}</span>
          <span class="file-viewer-badge">Read only</span>
        </div>
        <p class="file-viewer-note">{current().body}</p>
        <div class="file-viewer-code">
          <CodeBlock code={current().code} label={current().name} />
        </div>
      </div>
    </div>
  );
}
