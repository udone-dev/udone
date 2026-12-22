import { createEffect, createMemo, createSignal, For, Show } from "solid-js";

type FileTreeProps = {
  files: Record<string, string>;
  activeFile: string;
  projectKey: number;
  protectedFiles: ReadonlySet<string>;
  onSelect: (path: string) => void;
  onCreate: (path: string) => string | null;
  onRename: (oldPath: string, newPath: string) => string | null;
  onDelete: (path: string) => void;
};

type TreeNode =
  | { kind: "dir"; name: string; path: string; children: TreeNode[] }
  | { kind: "file"; name: string; path: string };

function buildTree(paths: string[]): TreeNode[] {
  type DirMap = { dirs: Map<string, DirMap>; files: string[] };
  const root: DirMap = { dirs: new Map(), files: [] };

  for (const full of paths) {
    const parts = full.split("/");
    let cur = root;
    for (let i = 0; i < parts.length - 1; i++) {
      const seg = parts[i];
      let child = cur.dirs.get(seg);
      if (!child) {
        child = { dirs: new Map(), files: [] };
        cur.dirs.set(seg, child);
      }
      cur = child;
    }
    cur.files.push(full);
  }

  const convert = (node: DirMap, prefix: string): TreeNode[] => {
    const dirNodes: TreeNode[] = Array.from(node.dirs.entries())
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, sub]) => {
        const dirPath = prefix ? `${prefix}/${name}` : name;
        return { kind: "dir", name, path: dirPath, children: convert(sub, dirPath) };
      });
    const fileNodes: TreeNode[] = node.files
      .sort((a, b) => a.localeCompare(b))
      .map((full) => ({
        kind: "file",
        name: full.slice(full.lastIndexOf("/") + 1),
        path: full,
      }));
    return [...dirNodes, ...fileNodes];
  };

  return convert(root, "");
}

function fileBadge(name: string): { label: string; cls: string } {
  if (name.endsWith(".tsx")) return { label: "TSX", cls: "badge-tsx" };
  if (name.endsWith(".ts")) return { label: "TS", cls: "badge-ts" };
  if (name.endsWith(".jsx")) return { label: "JSX", cls: "badge-jsx" };
  if (name.endsWith(".js") || name.endsWith(".mjs")) return { label: "JS", cls: "badge-js" };
  if (name.endsWith(".css")) return { label: "CSS", cls: "badge-css" };
  if (name.endsWith(".html")) return { label: "HTML", cls: "badge-html" };
  if (name.endsWith(".json")) return { label: "JSON", cls: "badge-json" };
  return { label: "FILE", cls: "badge-other" };
}

export default function FileTree(props: FileTreeProps) {
  const [expanded, setExpanded] = createSignal<Record<string, boolean>>({});
  const [creating, setCreating] = createSignal(false);
  const [createValue, setCreateValue] = createSignal("");
  const [createError, setCreateError] = createSignal<string | null>(null);

  const [renaming, setRenaming] = createSignal<string | null>(null);
  const [renameValue, setRenameValue] = createSignal("");
  const [renameError, setRenameError] = createSignal<string | null>(null);

  let createInputRef: HTMLInputElement | undefined;
  let renameInputRef: HTMLInputElement | undefined;

  const pathSignature = createMemo(() => Object.keys(props.files).sort().join("\0"));
  const tree = createMemo(() => buildTree(pathSignature() ? pathSignature().split("\0") : []));

  createEffect(
    () => creating(),
    (mode) => {
      if (mode) createInputRef?.focus();
    },
  );

  createEffect(
    () => renaming(),
    (target) => {
      if (target !== null) {
        renameInputRef?.focus();
        renameInputRef?.select();
      }
    },
  );

  createEffect(
    () => props.projectKey,
    () => {
      setExpanded({});
      setCreating(false);
      setCreateError(null);
      setRenaming(null);
      setRenameError(null);
    },
  );

  const expandAncestors = (filePath: string) => {
    const parts = filePath.split("/");
    if (parts.length <= 1) return;
    setExpanded((prev) => {
      const next = { ...prev };
      for (let i = 1; i < parts.length; i++) {
        next[parts.slice(0, i).join("/")] = true;
      }
      return next;
    });
  };

  const toggleDir = (dirPath: string) => {
    setExpanded((prev) => ({ ...prev, [dirPath]: !(prev[dirPath] ?? true) }));
  };

  const openCreate = () => {
    setRenaming(null);
    setCreating(true);
    setCreateValue("src/");
    setCreateError(null);
  };

  const submitCreate = (e: SubmitEvent) => {
    e.preventDefault();
    const raw = createValue().trim().replace(/\\/g, "/").replace(/^\/+/, "");
    if (!raw || raw.endsWith("/")) {
      setCreating(false);
      return;
    }
    const err = props.onCreate(raw);
    if (err) {
      setCreateError(err);
      return;
    }
    expandAncestors(raw);
    setCreating(false);
    setCreateError(null);
  };

  const startRename = (filePath: string, e: MouseEvent) => {
    e.stopPropagation();
    setCreating(false);
    setRenaming(filePath);
    setRenameValue(filePath);
    setRenameError(null);
  };

  const submitRename = (e: SubmitEvent) => {
    e.preventDefault();
    const oldPath = renaming();
    if (!oldPath) return;
    const nextPath = renameValue().trim().replace(/\\/g, "/").replace(/^\/+/, "");
    if (!nextPath || nextPath === oldPath) {
      setRenaming(null);
      return;
    }
    const err = props.onRename(oldPath, nextPath);
    if (err) {
      setRenameError(err);
      return;
    }
    expandAncestors(nextPath);
    setRenaming(null);
    setRenameError(null);
  };

  const renderNodes = (nodes: TreeNode[], depth: number) => (
    <For each={nodes}>
      {(node) => {
        if (node.kind === "dir") {
          const isOpen = () => expanded()[node.path] ?? true;
          return (
            <div class="tree-group">
              <button
                type="button"
                class="tree-row tree-dir"
                style={{ "padding-left": `${8 + depth * 12}px` }}
                aria-expanded={isOpen() ? "true" : "false"}
                onClick={() => toggleDir(node.path)}
              >
                <svg class={`tree-chevron ${isOpen() ? "open" : ""}`} viewBox="0 0 16 16" aria-hidden="true">
                  <path d="M6 4l4 4-4 4" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
                <span class="tree-name">{node.name}</span>
              </button>
              <Show when={isOpen()}>{renderNodes(node.children, depth + 1)}</Show>
            </div>
          );
        }

        const badge = fileBadge(node.name);
        const isProtected = props.protectedFiles.has(node.path);

        return (
          <Show
            when={renaming() === node.path}
            fallback={
              <div
                role="treeitem"
                tabindex={0}
                class={`tree-row tree-file ${props.activeFile === node.path ? "active" : ""}`}
                style={{ "padding-left": `${20 + depth * 12}px` }}
                aria-selected={props.activeFile === node.path ? "true" : "false"}
                onClick={() => props.onSelect(node.path)}
                onKeyDown={(e) => {
                  if (e.target !== e.currentTarget) return;
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    props.onSelect(node.path);
                  }
                }}
              >
                <span class={`tree-badge ${badge.cls}`}>{badge.label}</span>
                <span class="tree-name">{node.name}</span>
                <Show when={!isProtected}>
                  <span class="tree-actions">
                    <button
                      type="button"
                      class="tree-action"
                      title={`Rename ${node.path}`}
                      aria-label={`Rename ${node.path}`}
                      onClick={(e) => startRename(node.path, e)}
                    >
                      ✎
                    </button>
                    <button
                      type="button"
                      class="tree-action"
                      title={`Delete ${node.path}`}
                      aria-label={`Delete ${node.path}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        props.onDelete(node.path);
                      }}
                    >
                      ×
                    </button>
                  </span>
                </Show>
              </div>
            }
          >
            <form class="tree-inline-form" style={{ "padding-left": `${12 + depth * 12}px` }} onSubmit={submitRename}>
              <input
                ref={(el) => {
                  renameInputRef = el;
                }}
                type="text"
                class="tree-inline-input"
                value={renameValue()}
                onInput={(e) => {
                  setRenameValue(e.currentTarget.value);
                  setRenameError(null);
                }}
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    setRenaming(null);
                    setRenameError(null);
                  }
                }}
              />
            </form>
            <Show when={renameError()}>{(err) => <p class="tree-error">{err()}</p>}</Show>
          </Show>
        );
      }}
    </For>
  );

  return (
    <aside class="explorer" aria-label="Explorer">
      <div class="explorer-header">
        <span class="explorer-title">Explorer</span>
        <div class="explorer-tools">
          <button
            type="button"
            class="icon-btn"
            title="New file (e.g. src/components/Badge.tsx)"
            aria-label="New file"
            onClick={openCreate}
          >
            + File
          </button>
        </div>
      </div>

      <Show when={creating()}>
        <form class="tree-inline-form" onSubmit={submitCreate}>
          <input
            ref={(el) => {
              createInputRef = el;
            }}
            type="text"
            class="tree-inline-input"
            placeholder="src/components/Badge.tsx"
            value={createValue()}
            onInput={(e) => {
              setCreateValue(e.currentTarget.value);
              setCreateError(null);
            }}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setCreating(false);
                setCreateError(null);
              }
            }}
          />
          <button type="submit" class="tree-inline-ok">Add</button>
        </form>
        <Show when={createError()}>{(err) => <p class="tree-error">{err()}</p>}</Show>
      </Show>

      <div class="tree-scroll" role="tree" aria-label="Project files">
        {renderNodes(tree(), 0)}
      </div>
    </aside>
  );
}
