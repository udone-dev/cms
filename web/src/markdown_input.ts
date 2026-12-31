import { history, historyKeymap, insertNewline, standardKeymap } from "@codemirror/commands";
import { defineLanguageFacet, Language, languageDataProp, syntaxTree } from "@codemirror/language";
import { search, searchKeymap } from "@codemirror/search";
import { EditorState, type Range } from "@codemirror/state";
import { Decoration, type DecorationSet, EditorView, type KeyBinding, keymap, ViewPlugin, type ViewUpdate } from "@codemirror/view";
import { GFM, parser } from "@lezer/markdown";

import { continueLine, type TextEdit } from "./markdown_edit.ts";

export interface MarkdownInputOptions {
  readonly text: string;
  /** What a screen reader calls it. */
  readonly label: string;
  readonly onChange: (text: string) => void;
  /** They come before those the input has by itself. */
  readonly keys: readonly KeyBinding[];
  /** How much of the window is behind other things, from its top and from its bottom. */
  readonly covered: () => { readonly top: number; readonly bottom: number };
}

/**
 * A text field for Markdown that looks, while one writes, much as what it
 * means: headings are large and bold text is bold. Its text is still the
 * Markdown, marks and all, so nothing is rewritten.
 */
export function markdownInput({ text, label, onChange, keys, covered }: MarkdownInputOptions): EditorView {
  return new EditorView({
    state: EditorState.create({
      doc: text,
      extensions: [
        history(),
        search(),
        markdown,
        looks,
        EditorView.lineWrapping,
        EditorView.contentAttributes.of({ "aria-label": label, spellcheck: "true", autocorrect: "on", autocapitalize: "on" }),
        EditorView.scrollMargins.of(() => {
          const { top, bottom } = covered();
          return { top, bottom: bottom + 64 };
        }),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) onChange(update.state.doc.toString());
        }),
        keymap.of([
          ...keys,
          { key: "Enter", run: enter, shift: insertNewline },
          ...searchKeymap,
          ...historyKeymap,
          ...standardKeymap,
        ]),
      ],
    }),
  });
}

/** Makes a change as if it was typed. */
export function typeEdit(view: EditorView, { from, to, insert, selectFrom, selectTo }: TextEdit): void {
  view.dispatch({
    changes: { from, to, insert },
    selection: { anchor: selectFrom, head: selectTo },
    scrollIntoView: view.hasFocus,
    userEvent: "input",
  });
}

function enter(view: EditorView): boolean {
  const { empty, head } = view.state.selection.main;
  const edit = empty ? continueLine(view.state.doc.toString(), head) : null;
  if (edit === null) return insertNewline(view);
  typeEdit(view, edit);
  return true;
}

const data = defineLanguageFacet();
const markdown = new Language(data, parser.configure([GFM, { props: [languageDataProp.add({ Document: data })] }]), [], "markdown");

/** By the name of what the parser finds: a class for all its lines. */
const lineClasses: Readonly<Record<string, string>> = {
  ATXHeading1: "md-h1",
  ATXHeading2: "md-h2",
  ATXHeading3: "md-h3",
  ATXHeading4: "md-h4",
  ATXHeading5: "md-h4",
  ATXHeading6: "md-h4",
  SetextHeading1: "md-h1",
  SetextHeading2: "md-h2",
  Blockquote: "md-quoted",
  FencedCode: "md-code-line",
  CodeBlock: "md-code-line",
  Table: "md-table-line",
};

/** The same, for a class on the text itself. */
const textClasses: Readonly<Record<string, string>> = {
  StrongEmphasis: "md-strong",
  Emphasis: "md-em",
  Strikethrough: "md-struck",
  InlineCode: "md-code",
  Link: "md-linked",
  Autolink: "md-linked",
  Image: "md-linked",
  // The marks stay, but step back.
  HeaderMark: "md-mark",
  EmphasisMark: "md-mark",
  StrikethroughMark: "md-mark",
  CodeMark: "md-mark",
  CodeInfo: "md-mark",
  LinkMark: "md-mark",
  URL: "md-mark",
  LinkTitle: "md-mark",
  QuoteMark: "md-mark",
  ListMark: "md-bullet",
  TaskMarker: "md-bullet",
  TableDelimiter: "md-mark",
  HorizontalRule: "md-mark",
};

/** Gives what is on the screen its looks. */
const looks = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;

    constructor(view: EditorView) {
      this.decorations = decorate(view);
    }

    update(update: ViewUpdate): void {
      const parsed = syntaxTree(update.startState) !== syntaxTree(update.state);
      if (update.docChanged || update.viewportChanged || parsed) this.decorations = decorate(update.view);
    }
  },
  { decorations: (plugin) => plugin.decorations },
);

function decorate({ state, visibleRanges }: EditorView): DecorationSet {
  const found: Range<Decoration>[] = [];
  for (const { from, to } of visibleRanges) {
    syntaxTree(state).iterate({
      from,
      to,
      enter: (node) => {
        const lineClass = lineClasses[node.name];
        if (lineClass !== undefined) {
          const last = state.doc.lineAt(Math.min(node.to, to)).number;
          for (let line = state.doc.lineAt(Math.max(node.from, from)).number; line <= last; line++) {
            found.push(Decoration.line({ class: lineClass }).range(state.doc.line(line).from));
          }
        }
        const textClass = textClasses[node.name];
        if (textClass !== undefined && node.from < node.to) found.push(Decoration.mark({ class: textClass }).range(node.from, node.to));
      },
    });
  }
  return Decoration.set(found, true);
}
