import { createEffect, onCleanup } from "solid-js";
import { closeBrackets, closeBracketsKeymap } from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { css } from "@codemirror/lang-css";
import { html } from "@codemirror/lang-html";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import {
  bracketMatching,
  foldGutter,
  foldKeymap,
  HighlightStyle,
  indentOnInput,
  syntaxHighlighting,
} from "@codemirror/language";
import { highlightSelectionMatches, searchKeymap } from "@codemirror/search";
import { EditorState } from "@codemirror/state";
import {
  drawSelection,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  rectangularSelection,
} from "@codemirror/view";
import { tags } from "@lezer/highlight";

type EditorProps = {
  filename: string;
  value: string;
  projectKey: number;
  fileKeys?: string;
  onChange?: (next: string) => void;
  onRun?: () => void;
};

const ideTheme = EditorView.theme(
  {
    "&": {
      height: "100%",
      backgroundColor: "#0d0d0f",
      color: "#e6e6eb",
      fontSize: "12.5px",
      fontFamily: '"JetBrains Mono", "Cascadia Code", "SF Mono", ui-monospace, Menlo, Consolas, monospace',
    },
    ".cm-scroller": {
      overflow: "auto",
      lineHeight: "1.55",
      fontFamily: "inherit",
    },
    ".cm-content": {
      padding: "10px 0",
      caretColor: "#f7d777",
    },
    ".cm-line": {
      padding: "0 14px 0 8px",
    },
    ".cm-gutters": {
      backgroundColor: "#0d0d0f",
      color: "#4b4b55",
      borderRight: "1px solid rgba(255, 255, 255, 0.06)",
      minWidth: "42px",
      userSelect: "none",
    },
    ".cm-lineNumbers .cm-gutterElement": {
      padding: "0 10px 0 8px",
      fontSize: "11.5px",
    },
    ".cm-foldGutter .cm-gutterElement": {
      padding: "0 4px",
      color: "#4b4b55",
    },
    ".cm-activeLine": {
      backgroundColor: "#16161a",
    },
    ".cm-activeLineGutter": {
      backgroundColor: "#16161a",
      color: "#9d9da8",
    },
    ".cm-cursor, .cm-dropCursor": {
      borderLeftColor: "#f7d777",
      borderLeftWidth: "1.5px",
    },
    "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": {
      backgroundColor: "rgba(247, 215, 119, 0.22)",
    },
    ".cm-matchingBracket": {
      backgroundColor: "rgba(247, 215, 119, 0.16)",
      outline: "1px solid rgba(247, 215, 119, 0.45)",
      color: "#ffffff",
    },
    ".cm-selectionMatch": {
      backgroundColor: "rgba(255, 255, 255, 0.08)",
    },
    ".cm-searchMatch": {
      backgroundColor: "rgba(247, 215, 119, 0.22)",
      outline: "1px solid rgba(247, 215, 119, 0.5)",
    },
  },
  { dark: true },
);

const ideHighlight = HighlightStyle.define([
  { tag: tags.comment, color: "#6a6a76", fontStyle: "italic" },
  { tag: [tags.keyword, tags.operatorKeyword, tags.modifier], color: "#f472b6" },
  { tag: [tags.string, tags.special(tags.string)], color: "#86efac" },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], color: "#fbbf24" },
  { tag: [tags.typeName, tags.className, tags.namespace], color: "#f7d777" },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], color: "#93c5fd" },
  { tag: [tags.tagName], color: "#f7d777" },
  { tag: [tags.attributeName], color: "#c4b5fd" },
  { tag: [tags.propertyName], color: "#d4d4dc" },
  { tag: [tags.punctuation, tags.bracket, tags.operator], color: "#9898a6" },
  { tag: tags.invalid, color: "#fca5a5" },
]);

function languageFor(filename: string) {
  if (filename.endsWith(".css")) return css();
  if (filename.endsWith(".html")) return html();
  if (filename.endsWith(".json")) return json();
  if (filename.endsWith(".ts")) return javascript({ typescript: true });
  if (filename.endsWith(".jsx")) return javascript({ jsx: true });
  if (filename.endsWith(".js") || filename.endsWith(".mjs")) return javascript();
  return javascript({ jsx: true, typescript: true });
}

export default function Editor(props: EditorProps) {
  let hostRef: HTMLDivElement | undefined;
  let view: EditorView | undefined;
  let lastProjectKey = -1;
  let activeFilename = "";
  let syncingExternal = false;

  const states = new Map<string, EditorState>();

  const createFileState = (filename: string, doc: string) =>
    EditorState.create({
      doc,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        foldGutter(),
        drawSelection(),
        rectangularSelection(),
        indentOnInput(),
        bracketMatching(),
        closeBrackets(),
        highlightSelectionMatches(),
        highlightActiveLine(),
        syntaxHighlighting(ideHighlight),
        ideTheme,
        EditorState.tabSize.of(2),
        languageFor(filename),
        keymap.of([
          {
            key: "Mod-Enter",
            run: () => {
              props.onRun?.();
              return true;
            },
          },
          {
            key: "Mod-s",
            preventDefault: true,
            run: () => {
              props.onRun?.();
              return true;
            },
          },
          indentWithTab,
          ...closeBracketsKeymap,
          ...defaultKeymap,
          ...searchKeymap,
          ...historyKeymap,
          ...foldKeymap,
        ]),
        EditorView.updateListener.of((update) => {
          if (activeFilename) {
            states.set(activeFilename, update.state);
          }
          if (update.docChanged && !syncingExternal) {
            props.onChange?.(update.state.doc.toString());
          }
        }),
      ],
    });

  createEffect(
    () => props.fileKeys,
    (keys) => {
      if (keys === undefined) return;
      const valid = new Set(keys ? keys.split("\0") : []);
      for (const k of states.keys()) {
        if (!valid.has(k)) states.delete(k);
      }
    },
  );

  createEffect(
    () => ({
      filename: props.filename,
      value: props.value,
      projectKey: props.projectKey,
    }),
    (next) => {
      if (!hostRef) return;
      if (next.projectKey !== lastProjectKey) {
        states.clear();
        lastProjectKey = next.projectKey;
        activeFilename = "";
      }

      if (!view) {
        activeFilename = next.filename;
        const initial = createFileState(next.filename, next.value);
        states.set(next.filename, initial);
        view = new EditorView({ state: initial, parent: hostRef });
        return;
      }

      if (next.filename !== activeFilename) {
        const valid = props.fileKeys === undefined ? null : new Set(props.fileKeys ? props.fileKeys.split("\0") : []);
        if (activeFilename && (!valid || valid.has(activeFilename))) {
          states.set(activeFilename, view.state);
        }
        activeFilename = next.filename;
        let targetState = states.get(next.filename);
        if (!targetState) {
          targetState = createFileState(next.filename, next.value);
          states.set(next.filename, targetState);
        }
        syncingExternal = true;
        view.setState(targetState);
        syncingExternal = false;
      }

      if (view.state.doc.toString() !== next.value) {
        syncingExternal = true;
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: next.value },
        });
        syncingExternal = false;
      }

      states.set(next.filename, view.state);
    },
  );

  onCleanup(() => {
    view?.destroy();
    view = undefined;
  });

  return (
    <div
      class="cm-host"
      ref={(el) => {
        hostRef = el;
      }}
    />
  );
}
