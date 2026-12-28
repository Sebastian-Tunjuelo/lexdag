import { useEffect, useRef } from "react";
import { EditorState, Compartment } from "@codemirror/state";
import {
  EditorView,
  keymap,
  lineNumbers,
  highlightActiveLine,
  highlightActiveLineGutter,
  drawSelection,
} from "@codemirror/view";
import {
  defaultKeymap,
  history,
  historyKeymap,
  indentWithTab,
} from "@codemirror/commands";
import {
  HighlightStyle,
  syntaxHighlighting,
  bracketMatching,
} from "@codemirror/language";
import { searchKeymap, highlightSelectionMatches } from "@codemirror/search";
import { markdown } from "@codemirror/lang-markdown";
import { yaml } from "@codemirror/lang-yaml";
import { tags } from "@lezer/highlight";
import { cn } from "@/lib/utils";

export type EditorLanguage = "markdown" | "yaml";

export interface CodeMirrorEditorProps {
  value: string;
  onChange: (value: string) => void;
  language: EditorLanguage;
  ariaLabel: string;
  readOnly?: boolean;
  minHeight?: string;
  className?: string;
  id?: string;
}

const warmPaperHighlight = HighlightStyle.define([
  { tag: tags.heading, color: "#1E3A5F", fontWeight: "700" },
  { tag: tags.heading1, color: "#1E3A5F", fontWeight: "700", fontSize: "1.12em" },
  { tag: tags.heading2, color: "#1E3A5F", fontWeight: "700" },
  { tag: tags.strong, fontWeight: "700", color: "#1E2028" },
  { tag: tags.emphasis, fontStyle: "italic", color: "#1E2028" },
  { tag: tags.link, color: "#1E3A5F", textDecoration: "underline" },
  { tag: tags.url, color: "#1E3A5F" },
  { tag: tags.monospace, color: "#5C3D12", backgroundColor: "#F3EFE7" },
  { tag: tags.quote, color: "#545863", fontStyle: "italic" },
  { tag: tags.comment, color: "#6B6F7A", fontStyle: "italic" },
  { tag: tags.propertyName, color: "#1E3A5F", fontWeight: "600" },
  { tag: tags.string, color: "#165435" },
  { tag: tags.number, color: "#8A5008" },
  { tag: tags.bool, color: "#9B2C2C", fontWeight: "600" },
  { tag: tags.null, color: "#6B6F7A" },
  { tag: tags.keyword, color: "#1E3A5F", fontWeight: "600" },
  { tag: tags.punctuation, color: "#545863" },
]);

function createWarmPaperTheme(minHeight: string) {
  return EditorView.theme({
    "&": {
      backgroundColor: "#FFFFFF",
      color: "#1E2028",
      fontFamily: '"JetBrains Mono Variable", "JetBrains Mono", ui-monospace, SFMono-Regular, monospace',
      fontSize: "13px",
      lineHeight: "1.6",
      minHeight,
      borderRadius: "0.375rem",
    },
    "&.cm-focused": {
      outline: "2px solid #1E3A5F",
      outlineOffset: "0px",
    },
    ".cm-scroller": {
      fontFamily: '"JetBrains Mono Variable", "JetBrains Mono", ui-monospace, SFMono-Regular, monospace',
      minHeight,
      overflow: "auto",
    },
    ".cm-content": {
      padding: "12px 14px",
      caretColor: "#1E3A5F",
      minHeight,
    },
    ".cm-gutters": {
      backgroundColor: "#FAF8F4",
      color: "#6B655B",
      borderRight: "1px solid #E2DACB",
      userSelect: "none",
    },
    ".cm-activeLineGutter": {
      backgroundColor: "#EFEAE0",
      color: "#1E2028",
      fontWeight: "600",
    },
    ".cm-activeLine": {
      backgroundColor: "rgba(239, 234, 224, 0.45)",
    },
    ".cm-selectionBackground, ::selection": {
      backgroundColor: "#DCE6F2 !important",
    },
    ".cm-cursor": {
      borderLeftColor: "#1E3A5F",
      borderLeftWidth: "2px",
    },
    ".cm-line": {
      padding: "0 2px",
    },
  });
}

/**
 * Editor CodeMirror 6 con estética Warm Paper.
 * El soporte Markdown (@codemirror/lang-markdown) se usa estrictamente para
 * resaltado sintáctico durante la edición; la vista previa y el formateo canónico
 * provienen siempre del servidor Go (POST /api/v1/parse y POST /api/v1/format).
 */
export function CodeMirrorEditor({
  value,
  onChange,
  language,
  ariaLabel,
  readOnly = false,
  minHeight = "380px",
  className,
  id,
}: CodeMirrorEditorProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const viewRef = useRef<EditorView | null>(null);
  const onChangeRef = useRef(onChange);
  const langCompartmentRef = useRef(new Compartment());
  const readOnlyCompartmentRef = useRef(new Compartment());
  const applyingExternalRef = useRef(false);

  onChangeRef.current = onChange;

  useEffect(() => {
    const parent = containerRef.current;
    if (!parent) return;

    const langExt = language === "yaml" ? yaml() : markdown();
    const state = EditorState.create({
      doc: value,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightActiveLine(),
        drawSelection(),
        history(),
        bracketMatching(),
        highlightSelectionMatches(),
        syntaxHighlighting(warmPaperHighlight),
        createWarmPaperTheme(minHeight),
        EditorView.lineWrapping,
        langCompartmentRef.current.of(langExt),
        readOnlyCompartmentRef.current.of([
          EditorState.readOnly.of(readOnly),
          EditorView.editable.of(!readOnly),
        ]),
        keymap.of([
          indentWithTab,
          ...defaultKeymap,
          ...historyKeymap,
          ...searchKeymap,
        ]),
        EditorView.contentAttributes.of({
          "aria-label": ariaLabel,
          ...(id ? { id } : {}),
          spellcheck: language === "markdown" ? "true" : "false",
        }),
        EditorView.updateListener.of((update) => {
          if (update.docChanged && !applyingExternalRef.current) {
            onChangeRef.current(update.state.doc.toString());
          }
        }),
      ],
    });

    const view = new EditorView({ state, parent });
    viewRef.current = view;

    return () => {
      view.destroy();
      viewRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Sincroniza cambios externos (p. ej. Formatear IDs, cargar ours/theirs) preservando historial undo/redo.
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    const current = view.state.doc.toString();
    if (current === value) return;
    applyingExternalRef.current = true;
    try {
      view.dispatch({
        changes: {
          from: 0,
          to: current.length,
          insert: value,
        },
      });
    } finally {
      applyingExternalRef.current = false;
    }
  }, [value]);

  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: langCompartmentRef.current.reconfigure(
        language === "yaml" ? yaml() : markdown(),
      ),
    });
  }, [language]);

  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: readOnlyCompartmentRef.current.reconfigure([
        EditorState.readOnly.of(readOnly),
        EditorView.editable.of(!readOnly),
      ]),
    });
  }, [readOnly]);

  return (
    <div
      ref={containerRef}
      data-testid="codemirror-editor"
      data-language={language}
      className={cn(
        "overflow-hidden rounded-md border border-[#8F8677] bg-white",
        className,
      )}
    />
  );
}
