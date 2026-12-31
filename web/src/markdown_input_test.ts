import type { EditorView } from "@codemirror/view";
import { test } from "udone:test";

import { insertText } from "./markdown_edit.ts";
import { markdownInput, typeEdit } from "./markdown_input.ts";
import { assertEquals } from "./test_assert.ts";

/** An input on the page with this text, and what it tells of changes. */
function shown(text: string): { readonly input: EditorView; readonly changes: readonly string[] } {
  const changes: string[] = [];
  const input = markdownInput({ text, label: "本文", onChange: (next) => changes.push(next), keys: [], covered: () => ({ top: 0, bottom: 0 }) });
  document.body.replaceChildren(input.dom);
  return { input, changes };
}

/** What has a class, by its text. */
function withClass(input: EditorView, name: string): readonly (string | null)[] {
  return [...input.dom.querySelectorAll(`.${name}`)].map((node) => node.textContent);
}

function press(input: EditorView, key: string, init: KeyboardEventInit = {}): void {
  input.contentDOM.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init }));
}

test("text looks as what it means, with its marks", () => {
  const cases = [
    { text: "## 見出し", name: "md-h2", expected: ["## 見出し"] },
    { text: "見出し\n===", name: "md-h1", expected: ["見出し", "==="] },
    { text: "これは**大事**です", name: "md-strong", expected: ["**大事**"] },
    { text: "これは**大事**です", name: "md-mark", expected: ["**", "**"] },
    { text: "~~古い~~", name: "md-struck", expected: ["~~古い~~"] },
    { text: "> 一\n> 二\n\n三", name: "md-quoted", expected: ["> 一", "> 二"] },
    { text: "```ts\nconst a = 1;\n```\n後", name: "md-code-line", expected: ["```ts", "const a = 1;", "```"] },
    { text: "- [ ] 一", name: "md-bullet", expected: ["-", "[ ]"] },
    { text: "#見出しではない", name: "md-h1", expected: [] },
  ];
  for (const c of cases) {
    const { input } = shown(c.text);

    assertEquals(withClass(input, c.name), c.expected, `${c.name} of ${c.text}`);
    input.destroy();
  }
});

test("an edit changes the text, tells of it once and can be undone", () => {
  const { input, changes } = shown("前後");

  typeEdit(input, insertText(1, 1, "**中**"));
  const styled = withClass(input, "md-strong");
  press(input, "z", { ctrlKey: true, keyCode: 90 });

  assertEquals(styled, ["**中**"]);
  assertEquals(changes, ["前**中**後", "前後"]);
  input.destroy();
});

test("Enter goes on with a list", () => {
  const { input } = shown("- 一");
  input.dispatch({ selection: { anchor: 3 } });

  press(input, "Enter", { keyCode: 13 });

  assertEquals(input.state.doc.toString(), "- 一\n- ");
  input.destroy();
});
