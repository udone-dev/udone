import { createMemo, createSignal, For, onCleanup, Show } from "solid-js";
import { createPlaygroundCompiler, type CompilerStatus, type Framework } from "./compiler.ts";
import { createPreview } from "./preview.js";
import Editor from "./Editor.tsx";
import FileTree from "./FileTree.tsx";
import { defaultOpenFile, templates } from "./presets.ts";
import { decodeShareHash, encodeShareHash } from "./share.ts";
import { FRAMEWORK_LABELS, TemplateCards } from "./TemplateCards.tsx";
import logo from "@/brand/logo.svg";
import { buildZip } from "./zip.ts";

type InspectorTab = "preview" | "output" | "importmap";
type ViewportMode = "desktop" | "mobile";
type DrawerTab = "logs" | "console";

type ConsoleEntry = {
  id: number;
  level: "log" | "info" | "warn" | "error";
  text: string;
};

type BuildLogEntry = {
  id: number;
  time: string;
  level: "udone" | "error";
  text: string;
};

function formatTime(): string {
  const d = new Date();
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

const PROTECTED_FILES = new Set(["index.html", "package.json", "src/main.tsx"]);

function parseTemplateParam(search: string): Framework | null {
  const param = new URLSearchParams(search).get("template");
  if (param === "react" || param === "solid" || param === "preact") {
    return param;
  }
  return null;
}

export default function App() {
  const hasShareHash = window.location.hash.startsWith("#v1=");
  const initialTemplate = parseTemplateParam(window.location.search);
  const startFramework: Framework = initialTemplate ?? "react";

  const [view, setView] = createSignal<"picker" | "ide">(initialTemplate && !hasShareHash ? "ide" : "picker");
  const [decodingShare, setDecodingShare] = createSignal(hasShareHash);
  const [newOpen, setNewOpen] = createSignal(false);
  const [shareOpen, setShareOpen] = createSignal(false);
  const [shareURL, setShareURL] = createSignal("");
  const [shareCopied, setShareCopied] = createSignal(false);

  const [framework, setFramework] = createSignal<Framework>(startFramework);
  const [files, setFiles] = createSignal<Record<string, string>>({ ...templates[startFramework] });
  const [openTabs, setOpenTabs] = createSignal<string[]>([
    defaultOpenFile,
    "src/components/Counter.tsx",
  ]);
  const [activeFile, setActiveFile] = createSignal(defaultOpenFile);
  const [projectKey, setProjectKey] = createSignal(1);

  const [sidebarOpen, setSidebarOpen] = createSignal(true);
  const [sidebarWidth, setSidebarWidth] = createSignal(220);
  const [editorRatio, setEditorRatio] = createSignal(0.5);
  const [dragging, setDragging] = createSignal<"sidebar" | "split" | null>(null);

  const [inspector, setInspector] = createSignal<InspectorTab>("preview");
  const [viewport, setViewport] = createSignal<ViewportMode>("desktop");

  const [status, setStatus] = createSignal<CompilerStatus>("loading-go");
  const [previewHTML, setPreviewHTML] = createSignal("");
  const [compiledFiles, setCompiledFiles] = createSignal<Record<string, string>>({});
  const [importMapText, setImportMapText] = createSignal("");
  const [compileError, setCompileError] = createSignal<string | null>(null);
  const [runtimeError, setRuntimeError] = createSignal<string | null>(null);
  const [durationMs, setDurationMs] = createSignal<number | null>(null);

  const [buildLogs, setBuildLogs] = createSignal<BuildLogEntry[]>([]);
  const [consoleEntries, setConsoleEntries] = createSignal<ConsoleEntry[]>([]);
  const [drawerOpen, setDrawerOpen] = createSignal(true);
  const [drawerTab, setDrawerTab] = createSignal<DrawerTab>("logs");

  let workspaceRef: HTMLElement | undefined;
  let iframeRef: HTMLIFrameElement | undefined;
  let shareWrapRef: HTMLDivElement | undefined;
  let logListRef: HTMLDivElement | undefined;
  let debounceTimer: number | undefined;
  let copyTimer: number | undefined;
  let nextConsoleId = 1;
  let nextLogId = 1;
  let loadingKind: "go" | "solid" | null = null;
  let loadStarted = 0;
  let projectSeq = 0;

  const clearShareHash = (fw: Framework) => {
    if (window.location.hash.startsWith("#v1=")) {
      window.history.replaceState(null, "", `${window.location.pathname}?template=${fw}`);
    }
  };

  const pushBuildLog = (text: string, level: "udone" | "error" = "udone") => {
    setBuildLogs((prev) => [...prev.slice(-99), { id: nextLogId++, time: formatTime(), level, text }]);
    queueMicrotask(() => {
      if (logListRef?.isConnected && drawerTab() === "logs") {
        logListRef.scrollTop = logListRef.scrollHeight;
      }
    });
  };

  const compiler = createPlaygroundCompiler((nextStatus, err) => {
    setStatus(nextStatus);
    if (nextStatus === "loading-go") {
      loadingKind = "go";
      loadStarted = performance.now();
      pushBuildLog("Loading udone.wasm…");
    } else if (nextStatus === "loading-solid") {
      loadingKind = "solid";
      loadStarted = performance.now();
      pushBuildLog("Loading udone-solid.wasm…");
    } else if (nextStatus === "ready" && loadingKind) {
      const elapsed = Math.round(performance.now() - loadStarted);
      const name = loadingKind === "solid" ? "udone-solid.wasm" : "udone.wasm";
      loadingKind = null;
      pushBuildLog(`${name} ready (${elapsed} ms)`);
    } else if (nextStatus === "error") {
      loadingKind = null;
      pushBuildLog(err || "Compiler worker failed", "error");
    }
    if (err) setCompileError(err);
  });

  const activeContent = createMemo(() => files()[activeFile()] ?? "");
  const activeBreadcrumbs = createMemo(() => activeFile().split("/"));

  const outputCode = createMemo(() => {
    const map = compiledFiles();
    const cur = activeFile();
    if (cur in map) return map[cur];
    const firstKey = Object.keys(map)[0];
    return firstKey ? map[firstKey] : "// Select a .tsx, .ts, or .js file to inspect its compiled ESM output.";
  });

  const runCompile = async (fw: Framework, currentFiles: Record<string, string>) => {
    const outcome = await compiler.compile({
      framework: fw,
      files: currentFiles,
    });
    if (!outcome) return;
    if (!outcome.result.ok) {
      const msg = outcome.result.error || "Compilation failed";
      setCompileError(msg);
      pushBuildLog("Build failed: " + msg, "error");
      return;
    }
    setDurationMs(outcome.durationMs);
    setCompileError(null);
    setRuntimeError(null);
    setCompiledFiles(outcome.result.compiled ?? {});
    setImportMapText(outcome.result.importMap ?? "");
    setPreviewHTML(outcome.result.html ?? "");
    // Updated in place, the page keeps running, and what it logged stays.
    const shown = preview.show(outcome.result);
    if (shown === "loaded") setConsoleEntries([]);
    const count = Object.keys(outcome.result.compiled ?? {}).length;
    const engine = fw === "solid" ? "udone-solid.wasm + esbuild" : "udone.wasm / esbuild";
    const how = shown === "updated" ? ", preview updated in place" : "";
    pushBuildLog(`Compiled ${count} modules in ${outcome.durationMs} ms (${engine})${how}`);
  };

  const scheduleCompile = (fw: Framework, currentFiles: Record<string, string>, immediate = false) => {
    if (debounceTimer !== undefined) {
      window.clearTimeout(debounceTimer);
      debounceTimer = undefined;
    }
    if (immediate) {
      void runCompile(fw, currentFiles);
      return;
    }
    debounceTimer = window.setTimeout(() => {
      debounceTimer = undefined;
      void runCompile(fw, currentFiles);
    }, 250);
  };

  const preview = createPreview((data) => {
    if (data.type === "error") {
      setRuntimeError(String(data.message || "Runtime error"));
    } else if (data.type === "console") {
      const level = data.level === "warn" || data.level === "error" || data.level === "info" ? data.level : "log";
      const text = Array.isArray(data.args) ? data.args.join(" ") : String(data.args ?? "");
      setConsoleEntries((prev) => [...prev.slice(-99), { id: nextConsoleId++, level, text }]);
    } else if (data.type === "reload") {
      setRuntimeError(null);
      setConsoleEntries([]);
    }
  });

  const onPointerMove = (e: PointerEvent) => {
    const mode = dragging();
    if (!mode || !workspaceRef) return;
    const rect = workspaceRef.getBoundingClientRect();
    if (mode === "sidebar") {
      const w = Math.max(150, Math.min(360, e.clientX - rect.left));
      setSidebarWidth(w);
    } else if (mode === "split") {
      const leftOffset = sidebarOpen() ? sidebarWidth() + 4 : 0;
      const avail = rect.width - leftOffset - 4;
      if (avail > 200) {
        const ratio = (e.clientX - rect.left - leftOffset) / avail;
        setEditorRatio(Math.max(0.25, Math.min(0.75, ratio)));
      }
    }
  };
  const onPointerUp = () => setDragging(null);
  const onWindowPointerDown = (e: PointerEvent) => {
    if (shareOpen() && shareWrapRef && !shareWrapRef.contains(e.target as Node)) {
      setShareOpen(false);
    }
  };
  const onWindowKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      if (shareOpen()) setShareOpen(false);
      if (newOpen()) setNewOpen(false);
    }
  };
  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("pointerup", onPointerUp);
  window.addEventListener("pointercancel", onPointerUp);
  window.addEventListener("pointerdown", onWindowPointerDown);
  window.addEventListener("keydown", onWindowKeyDown);

  onCleanup(() => {
    preview.dispose();
    window.removeEventListener("pointermove", onPointerMove);
    window.removeEventListener("pointerup", onPointerUp);
    window.removeEventListener("pointercancel", onPointerUp);
    window.removeEventListener("pointerdown", onWindowPointerDown);
    window.removeEventListener("keydown", onWindowKeyDown);
    if (debounceTimer !== undefined) window.clearTimeout(debounceTimer);
    if (copyTimer !== undefined) window.clearTimeout(copyTimer);
    compiler.dispose();
  });

  void (async () => {
    if (hasShareHash) {
      const seq = projectSeq;
      const shared = await decodeShareHash(window.location.hash);
      if (projectSeq !== seq) return;
      setDecodingShare(false);
      if (shared) {
        const initial = shared.active && Object.hasOwn(shared.files, shared.active)
          ? shared.active
          : Object.hasOwn(shared.files, defaultOpenFile)
          ? defaultOpenFile
          : Object.keys(shared.files)[0];
        setFramework(shared.framework);
        setFiles(shared.files);
        setOpenTabs([initial]);
        setActiveFile(initial);
        setProjectKey((k) => k + 1);
        setView("ide");
        scheduleCompile(shared.framework, shared.files, true);
        return;
      }
      if (initialTemplate) {
        setView("ide");
      } else {
        setView("picker");
        return;
      }
    }
    if (initialTemplate) {
      scheduleCompile(initialTemplate, files(), true);
    }
  })();

  const startProject = (fw: Framework) => {
    projectSeq++;
    setDecodingShare(false);
    const nextFiles = { ...templates[fw] };
    const tabs = [defaultOpenFile, "src/components/Counter.tsx"].filter((t) => t in nextFiles);
    setFramework(fw);
    setFiles(nextFiles);
    setOpenTabs(tabs.length > 0 ? tabs : [Object.keys(nextFiles)[0]]);
    setActiveFile(defaultOpenFile in nextFiles ? defaultOpenFile : Object.keys(nextFiles)[0]);
    setProjectKey((k) => k + 1);
    setCompileError(null);
    setRuntimeError(null);
    setConsoleEntries([]);
    setCompiledFiles({});
    setImportMapText("");
    setDurationMs(null);
    setPreviewHTML("");
    preview.clear();
    setNewOpen(false);
    setShareOpen(false);
    window.history.replaceState(null, "", `${window.location.pathname}?template=${fw}`);
    setView("ide");
    scheduleCompile(fw, nextFiles, true);
  };

  const resetFiles = () => {
    startProject(framework());
  };

  const selectFile = (filePath: string) => {
    if (!(filePath in files())) return;
    if (!openTabs().includes(filePath)) {
      setOpenTabs((prev) => [...prev, filePath]);
    }
    setActiveFile(filePath);
  };

  const closeTab = (filePath: string, e: MouseEvent) => {
    e.stopPropagation();
    const tabs = openTabs();
    if (tabs.length <= 1) return;
    const nextTabs = tabs.filter((t) => t !== filePath);
    setOpenTabs(nextTabs);
    if (activeFile() === filePath) {
      setActiveFile(nextTabs[nextTabs.length - 1]);
    }
  };

  const updateActiveCode = (next: string) => {
    if (shareOpen()) setShareOpen(false);
    const name = activeFile();
    const updated = { ...files(), [name]: next };
    setFiles(updated);
    clearShareHash(framework());
    if (name === "package.json") return;
    scheduleCompile(framework(), updated, false);
  };

  const normalizeFilePath = (raw: string): { path: string } | { error: string } => {
    const trimmed = raw.trim().replace(/\\/g, "/");
    if (!trimmed || trimmed.endsWith("/")) {
      return { error: "Invalid file path" };
    }
    const parts = trimmed.split("/").filter((s) => s !== "" && s !== ".");
    if (parts.length === 0 || parts.some((s) => s === "..")) {
      return { error: "Invalid file path" };
    }
    const norm = parts.join("/");
    if (!/^[A-Za-z0-9_./-]+$/.test(norm)) {
      return { error: "Use letters, numbers, /, ., -, _" };
    }
    return { path: norm };
  };

  const createFile = (raw: string): string | null => {
    const res = normalizeFilePath(raw);
    if ("error" in res) return res.error;
    const normalized = /\.[A-Za-z0-9]+$/.test(res.path) ? res.path : `${res.path}.tsx`;
    if (!/\.(tsx|ts|jsx|js|mjs|css|json)$/.test(normalized)) {
      return "Use .tsx, .ts, .jsx, .js, .mjs, .css, or .json";
    }
    if (Object.hasOwn(files(), normalized)) return "File already exists";
    if (shareOpen()) setShareOpen(false);
    const base = normalized.slice(normalized.lastIndexOf("/") + 1).replace(/\.[^.]+$/, "");
    const ident = base.replace(/[^A-Za-z0-9_$]+/g, "_").replace(/^(\d)/, "_$1") || "Component";
    const starter = normalized.endsWith(".css")
      ? `/* ${normalized} */\n`
      : normalized.endsWith(".json")
      ? `{}\n`
      : /\.(tsx|jsx)$/.test(normalized)
      ? `export function ${ident}() {\n  return <div>${normalized}</div>;\n}\n`
      : `export {};\n`;
    const updated = { ...files(), [normalized]: starter };
    setFiles(updated);
    clearShareHash(framework());
    selectFile(normalized);
    scheduleCompile(framework(), updated, true);
    return null;
  };

  const renameFile = (oldPath: string, newPath: string): string | null => {
    if (PROTECTED_FILES.has(oldPath)) return "Protected file cannot be renamed";
    const res = normalizeFilePath(newPath);
    if ("error" in res) return res.error;
    const target = res.path;
    if (target === oldPath) return null;
    if (!/\.(tsx|ts|jsx|js|mjs|css|json)$/.test(target)) {
      return "Use .tsx, .ts, .jsx, .js, .mjs, .css, or .json";
    }
    if (Object.hasOwn(files(), target)) return "Target path already exists";
    if (shareOpen()) setShareOpen(false);
    const updated = { ...files() };
    updated[target] = updated[oldPath];
    delete updated[oldPath];
    setFiles(updated);
    clearShareHash(framework());
    setOpenTabs((prev) => prev.map((t) => (t === oldPath ? target : t)));
    if (activeFile() === oldPath) {
      setActiveFile(target);
    }
    scheduleCompile(framework(), updated, true);
    return null;
  };

  const deleteFile = (filePath: string) => {
    if (PROTECTED_FILES.has(filePath) || Object.keys(files()).length <= 1) return;
    if (shareOpen()) setShareOpen(false);
    const updated = { ...files() };
    delete updated[filePath];
    setFiles(updated);
    clearShareHash(framework());
    const nextTabs = openTabs().filter((t) => t !== filePath);
    const fallback = nextTabs[0] ?? (defaultOpenFile in updated ? defaultOpenFile : Object.keys(updated)[0]);
    setOpenTabs(nextTabs.length > 0 ? nextTabs : [fallback]);
    if (activeFile() === filePath) {
      setActiveFile(fallback);
    }
    scheduleCompile(framework(), updated, true);
  };

  const markCopied = () => {
    setShareCopied(true);
    if (copyTimer !== undefined) window.clearTimeout(copyTimer);
    copyTimer = window.setTimeout(() => {
      copyTimer = undefined;
      setShareCopied(false);
    }, 1800);
  };

  const copyShareURL = async () => {
    try {
      await navigator.clipboard.writeText(shareURL());
      markCopied();
    } catch {
      // Clipboard may be unavailable outside secure contexts.
    }
  };

  const toggleShare = async () => {
    if (shareOpen()) {
      setShareOpen(false);
      return;
    }
    const hash = await encodeShareHash({
      framework: framework(),
      files: files(),
      active: activeFile(),
    });
    const url = `${window.location.origin}${window.location.pathname}${hash}`;
    setShareURL(url);
    setShareCopied(false);
    setNewOpen(false);
    setShareOpen(true);
    await copyShareURL();
  };

  const downloadProject = () => {
    const blob = buildZip(files());
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `udone-${framework()}-app.zip`;
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  const reloadPreview = () => {
    const html = previewHTML();
    if (iframeRef?.isConnected && html && !compileError()) {
      setRuntimeError(null);
      setConsoleEntries([]);
      preview.reload();
      pushBuildLog("Reloaded preview");
      return;
    }
    scheduleCompile(framework(), files(), true);
  };

  const goHome = () => {
    projectSeq++;
    setDecodingShare(false);
    setShareOpen(false);
    setNewOpen(false);
    setView("picker");
    window.history.replaceState(null, "", window.location.pathname);
  };

  const selectDrawerTab = (tab: DrawerTab) => {
    if (drawerOpen() && drawerTab() === tab) {
      setDrawerOpen(false);
    } else {
      setDrawerTab(tab);
      setDrawerOpen(true);
    }
  };

  const statusText = createMemo(() => {
    switch (status()) {
      case "loading-go":
        return "Loading udone.wasm…";
      case "loading-solid":
        return "Loading udone-solid.wasm…";
      case "error":
        return "Compiler error";
      case "ready": {
        if (compileError()) return "Build failed";
        const engine = framework() === "solid" ? "udone-solid.wasm + esbuild" : "udone.wasm (esbuild)";
        const ms = durationMs();
        return ms === null ? engine : `Compiled in ${ms} ms · ${engine}`;
      }
    }
  });

  const activeError = createMemo(() => compileError() ?? runtimeError());

  const gridColumns = createMemo(() => {
    const editorCols = `${editorRatio()}fr 4px ${1 - editorRatio()}fr`;
    return sidebarOpen() ? `${sidebarWidth()}px 4px ${editorCols}` : editorCols;
  });

  return (
    <div class={`workbench ${view() === "ide" && dragging() ? "is-dragging" : ""}`}>
      <header class="topbar">
        <div class="topbar-left">
          <a
            class="brand"
            href="/"
            title="udone playground"
            onClick={(e) => {
              e.preventDefault();
              goHome();
            }}
          >
            <img class="brand-logo" src={logo} alt="udone" width="1196" height="484" />
            <span class="pill">Play</span>
          </a>
          <Show when={view() === "ide"}>
            <span class="fw-pill">{FRAMEWORK_LABELS[framework()]}</span>
          </Show>
        </div>
        <div class="topbar-right">
          <Show when={view() === "ide"}>
            <button
              type="button"
              class="tool-btn"
              onClick={() => {
                setShareOpen(false);
                setNewOpen(true);
              }}
            >
              + New
            </button>
            <button type="button" class="tool-btn" onClick={downloadProject} title="Download as ZIP">
              Download
            </button>
            <div
              class="share-wrap"
              ref={(el) => {
                shareWrapRef = el;
              }}
            >
              <button
                type="button"
                class="tool-btn"
                aria-expanded={shareOpen() ? "true" : "false"}
                aria-haspopup="dialog"
                onClick={() => void toggleShare()}
              >
                Share
              </button>
              <Show when={shareOpen()}>
                <div class="share-popover" role="dialog" aria-label="Share playground">
                  <div class="share-popover-head">
                    <span class="share-popover-title">Share link</span>
                    <button
                      type="button"
                      class="popover-close"
                      aria-label="Close share dialog"
                      onClick={() => setShareOpen(false)}
                    >
                      ×
                    </button>
                  </div>
                  <div class="share-url-row">
                    <input
                      type="text"
                      class="share-url-input"
                      readonly
                      value={shareURL()}
                      aria-label="Share URL"
                      onClick={(e) => e.currentTarget.select()}
                    />
                    <button
                      type="button"
                      class="share-copy-btn"
                      onClick={() => void copyShareURL()}
                    >
                      {shareCopied() ? "Copied" : "Copy"}
                    </button>
                  </div>
                  <p class="share-note">Encoded in the URL — nothing is uploaded.</p>
                </div>
              </Show>
            </div>
            <button type="button" class="tool-btn" onClick={resetFiles}>
              Reset
            </button>
          </Show>
          <a class="nav-link" href="https://udone.dev/">udone.dev</a>
          <a class="nav-link" href="https://docs.udone.dev/">Docs</a>
          <a class="nav-link" href="https://github.com/udone-dev/udone">GitHub</a>
        </div>
      </header>

      <Show
        when={!decodingShare()}
        fallback={
          <main class="launcher">
            <div class="launcher-inner">
              <p class="launcher-sub">Loading shared playground…</p>
            </div>
          </main>
        }
      >
        <Show
          when={view() === "ide"}
          fallback={
            <main class="launcher">
              <div class="launcher-inner">
                <h1>Start a new playground</h1>
                <p class="launcher-sub">
                  Pick a framework to launch an in-browser workspace. No Node.js, no bundler — native ES modules and import maps.
                </p>
                <TemplateCards onSelect={startProject} />
              </div>
            </main>
          }
        >
          <main
            class="workspace"
            ref={(el) => {
              workspaceRef = el;
            }}
            style={{ "grid-template-columns": gridColumns() }}
          >
            <Show when={sidebarOpen()}>
              <FileTree
                files={files()}
                activeFile={activeFile()}
                projectKey={projectKey()}
                protectedFiles={PROTECTED_FILES}
                onSelect={selectFile}
                onCreate={createFile}
                onRename={renameFile}
                onDelete={deleteFile}
              />
              <div
                class="splitter"
                role="separator"
                aria-orientation="vertical"
                aria-label="Resize explorer"
                onPointerDown={(e) => {
                  e.preventDefault();
                  setDragging("sidebar");
                }}
              />
            </Show>

            <section class="pane pane-editor" aria-label="Editor">
              <div class="pane-bar pane-bar-dark">
                <button
                  type="button"
                  class="sidebar-icon-btn"
                  title={sidebarOpen() ? "Hide Explorer" : "Show Explorer"}
                  aria-label={sidebarOpen() ? "Hide Explorer" : "Show Explorer"}
                  aria-pressed={sidebarOpen() ? "true" : "false"}
                  onClick={() => setSidebarOpen((v) => !v)}
                >
                  <svg viewBox="0 0 16 16" aria-hidden="true">
                    <rect x="1.5" y="2.5" width="13" height="11" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.3" />
                    <path d="M6 2.5v11" stroke="currentColor" stroke-width="1.3" />
                  </svg>
                </button>
                <div class="editor-tabs" role="tablist" aria-label="Open files">
                  <For each={openTabs()}>
                    {(name) => (
                      <div
                        role="tab"
                        tabindex={0}
                        class="editor-tab"
                        aria-selected={activeFile() === name ? "true" : "false"}
                        onClick={() => setActiveFile(name)}
                        onKeyDown={(e) => {
                          if (e.target !== e.currentTarget) return;
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            setActiveFile(name);
                          }
                        }}
                      >
                        <span>{name.slice(name.lastIndexOf("/") + 1)}</span>
                        <Show when={openTabs().length > 1}>
                          <button
                            type="button"
                            class="tab-close"
                            aria-label={`Close ${name}`}
                            onClick={(e) => closeTab(name, e)}
                          >
                            ×
                          </button>
                        </Show>
                      </div>
                    )}
                  </For>
                </div>
              </div>

              <div class="breadcrumb-bar">
                <span class="breadcrumbs">
                  <For each={activeBreadcrumbs()}>
                    {(seg, i) => (
                      <>
                        <Show when={i() > 0}>
                          <span class="crumb-sep">›</span>
                        </Show>
                        <span class={i() === activeBreadcrumbs().length - 1 ? "crumb-leaf" : ""}>{seg}</span>
                      </>
                    )}
                  </For>
                </span>
                <span class="crumb-meta">{activeContent().split("\n").length} lines</span>
              </div>

              <Show when={activeFile() === "package.json"}>
                <div class="editor-notice">
                  Included in Download ZIP; live preview uses udone&apos;s built-in import maps.
                </div>
              </Show>

              <Editor
                filename={activeFile()}
                value={activeContent()}
                projectKey={projectKey()}
                fileKeys={Object.keys(files()).sort().join("\0")}
                onChange={updateActiveCode}
                onRun={() => scheduleCompile(framework(), files(), true)}
              />

              <div class="status-bar">
                <span class={`status-dot status-${compileError() ? "error" : status()}`} aria-hidden="true" />
                <span>{statusText()}</span>
                <span class="status-hint">Ctrl/Cmd+S to run</span>
              </div>
            </section>

            <div
              class="splitter"
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize editor and preview"
              onPointerDown={(e) => {
                e.preventDefault();
                setDragging("split");
              }}
            />

            <section class="pane pane-preview" aria-label="Preview and Inspector">
              <div class="pane-bar pane-bar-light">
                <div class="tabs-light" role="tablist" aria-label="View">
                  <button
                    type="button"
                    role="tab"
                    class="tab"
                    aria-selected={inspector() === "preview" ? "true" : "false"}
                    onClick={() => setInspector("preview")}
                  >
                    Preview
                  </button>
                  <button
                    type="button"
                    role="tab"
                    class="tab"
                    aria-selected={inspector() === "output" ? "true" : "false"}
                    onClick={() => setInspector("output")}
                  >
                    Output
                  </button>
                  <button
                    type="button"
                    role="tab"
                    class="tab"
                    aria-selected={inspector() === "importmap" ? "true" : "false"}
                    onClick={() => setInspector("importmap")}
                  >
                    Import Map
                  </button>
                </div>
                <div class="preview-controls">
                  <button
                    type="button"
                    class="ctrl-btn"
                    title="Reload preview"
                    aria-label="Reload preview"
                    onClick={reloadPreview}
                  >
                    ↻
                  </button>
                  <span class="url-pill">play.udone.dev</span>
                  <button
                    type="button"
                    class={`ctrl-btn ${viewport() === "mobile" ? "active" : ""}`}
                    title="Toggle mobile width (390px)"
                    aria-pressed={viewport() === "mobile" ? "true" : "false"}
                    onClick={() => setViewport((v) => (v === "desktop" ? "mobile" : "desktop"))}
                  >
                    390px
                  </button>
                </div>
              </div>

              <div class="preview-body">
                <div class={`preview-pane ${inspector() === "preview" ? "" : "is-hidden"}`}>
                  <div class={`preview-stage ${viewport() === "mobile" ? "is-mobile" : ""}`}>
                    <iframe
                      ref={(el) => {
                        iframeRef = el;
                        preview.attach(el);
                      }}
                      class="preview-frame"
                      sandbox="allow-scripts"
                      title="Playground preview"
                    />
                    <Show when={activeError()}>
                      {(err) => (
                        <pre class="error-overlay" role="alert">
                          {err()}
                        </pre>
                      )}
                    </Show>
                  </div>
                  <div class="console-drawer">
                    <div class="console-header">
                      <div class="console-tabs" role="tablist" aria-label="Output panels">
                        <button
                          type="button"
                          role="tab"
                          class="console-tab"
                          aria-selected={drawerOpen() && drawerTab() === "logs" ? "true" : "false"}
                          onClick={() => selectDrawerTab("logs")}
                        >
                          Logs ({buildLogs().length})
                        </button>
                        <button
                          type="button"
                          role="tab"
                          class="console-tab"
                          aria-selected={drawerOpen() && drawerTab() === "console" ? "true" : "false"}
                          onClick={() => selectDrawerTab("console")}
                        >
                          Console ({consoleEntries().length})
                        </button>
                      </div>
                      <div class="console-actions">
                        <Show when={drawerTab() === "logs" ? buildLogs().length > 0 : consoleEntries().length > 0}>
                          <button
                            type="button"
                            class="console-clear"
                            onClick={() => {
                              if (drawerTab() === "logs") {
                                setBuildLogs([]);
                              } else {
                                setConsoleEntries([]);
                              }
                            }}
                          >
                            Clear
                          </button>
                        </Show>
                        <button
                          type="button"
                          class="console-toggle"
                          aria-expanded={drawerOpen() ? "true" : "false"}
                          aria-label={drawerOpen() ? "Collapse logs" : "Expand logs"}
                          onClick={() => setDrawerOpen((v) => !v)}
                        >
                          {drawerOpen() ? "▾" : "▴"}
                        </button>
                      </div>
                    </div>
                    <Show when={drawerOpen()}>
                      <div
                        class="console-list"
                        ref={(el) => {
                          logListRef = el;
                        }}
                      >
                        <Show
                          when={drawerTab() === "logs"}
                          fallback={
                            <Show
                              when={consoleEntries().length > 0}
                              fallback={<p class="console-empty">No console output.</p>}
                            >
                              <For each={consoleEntries()}>
                                {(entry) => (
                                  <div class={`console-line console-${entry.level}`}>
                                    <span class="console-level">{entry.level}</span>
                                    <span>{entry.text}</span>
                                  </div>
                                )}
                              </For>
                            </Show>
                          }
                        >
                          <Show
                            when={buildLogs().length > 0}
                            fallback={<p class="console-empty">No logs yet.</p>}
                          >
                            <For each={buildLogs()}>
                              {(entry) => (
                                <div class={`console-line console-${entry.level}`}>
                                  <span class="console-time">{entry.time}</span>
                                  <span class="console-level">{entry.level}</span>
                                  <span>{entry.text}</span>
                                </div>
                              )}
                            </For>
                          </Show>
                        </Show>
                      </div>
                    </Show>
                  </div>
                </div>

                <Show when={inspector() === "output"}>
                  <pre class="inspector-code">
                    <code>{outputCode()}</code>
                  </pre>
                </Show>

                <Show when={inspector() === "importmap"}>
                  <pre class="inspector-code">
                    <code>{importMapText()}</code>
                  </pre>
                </Show>
              </div>
            </section>
          </main>

          <Show when={newOpen()}>
            <div
              class="modal-backdrop"
              onClick={(e) => {
                if (e.target === e.currentTarget) setNewOpen(false);
              }}
            >
              <div class="modal-card" role="dialog" aria-modal="true" aria-label="New project">
                <div class="modal-head">
                  <h2>New project</h2>
                  <button
                    type="button"
                    class="popover-close"
                    aria-label="Close new project dialog"
                    onClick={() => setNewOpen(false)}
                  >
                    ×
                  </button>
                </div>
                <p class="modal-sub">Choose a framework to start a fresh playground.</p>
                <TemplateCards current={framework()} onSelect={startProject} />
              </div>
            </div>
          </Show>
        </Show>
      </Show>
    </div>
  );
}
