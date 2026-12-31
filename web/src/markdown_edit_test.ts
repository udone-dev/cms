import { test } from "udone:test";
import { continueLine, insertText, linkFromPaste, prefixLines, type TextEdit, wrapBlock, wrapSelection } from "./markdown_edit.ts";
import { assertEquals } from "./test_assert.ts";

/** The text after an edit, with what is selected in ‹›, or | for a caret. */
function after(text: string, edit: TextEdit | null): string | null {
  if (edit === null) return null;
  const { from, to, insert, selectFrom, selectTo } = edit;
  const next = text.slice(0, from) + insert + text.slice(to);
  const selected = next.slice(selectFrom, selectTo);
  return next.slice(0, selectFrom) + (selected === "" ? "|" : `‹${selected}›`) + next.slice(selectTo);
}

/** The selection that ‹› or | marks in a text. */
function marked(source: string): { readonly text: string; readonly from: number; readonly to: number } {
  const from = source.search(/[‹|]/);
  const to = source.includes("›") ? source.indexOf("›") - 1 : from;
  return { text: source.replace(/[‹›|]/g, ""), from, to };
}

test("insertText takes the place of the selection", () => {
  const { text, from, to } = marked("a ‹b› c");

  assertEquals(after(text, insertText(from, to, "写真")), "a 写真| c");
});

test("wrapSelection wraps the selection, or a placeholder to type over", () => {
  const cases = [
    { source: "これは‹大事›です", expected: "これは**大事|**です" },
    { source: "これは|です", expected: "これは**‹bold›**です" },
  ];
  for (const c of cases) {
    const { text, from, to } = marked(c.source);

    assertEquals(after(text, wrapSelection(text, from, to, "**", "**", "bold")), c.expected);
  }
});

test("wrapBlock gives a block lines of its own", () => {
  const cases = [
    { source: "|", expected: "```\n‹code›\n```" },
    { source: "前|後", expected: "前後\n\n```\n‹code›\n```" },
    { source: "前|\n後", expected: "前\n\n```\n‹code›\n```\n\n後" },
    { source: "前\n\n|\n\n後", expected: "前\n\n```\n‹code›\n```\n\n後" },
    { source: "前\n‹x = 1›\n後", expected: "前\n```\nx = 1|\n```\n\n後" },
  ];
  for (const c of cases) {
    const { text, from, to } = marked(c.source);

    assertEquals(after(text, wrapBlock(text, from, to, "```\n", "\n```", "code")), c.expected);
  }
});

test("prefixLines starts whole lines with the prefix, and takes it away again", () => {
  const cases = [
    { name: "a caret within a line", source: "前\n見出|し", expected: "前\n- 見出し|" },
    { name: "an empty line", source: "前\n|", expected: "前\n- ‹Item›" },
    { name: "an empty first line", source: "|\n一", expected: "- ‹Item›\n一" },
    { name: "several lines", source: "‹一\n\n二›", expected: "‹- 一\n\n- 二›" },
    { name: "a selection up to the next line", source: "‹一\n›二", expected: "- 一|\n二" },
    { name: "lines that have it", source: "‹- 一\n- 二›", expected: "‹一\n二›" },
    { name: "only some that have it", source: "‹- 一\n二›", expected: "‹- 一\n- 二›" },
  ];
  for (const c of cases) {
    const { text, from, to } = marked(c.source);

    assertEquals(after(text, prefixLines(text, from, to, "- ", "Item")), c.expected, c.name);
  }
});

test("continueLine begins the next item, or ends the list", () => {
  const cases = [
    { name: "a bullet", source: "- 一|", expected: "- 一\n- |" },
    { name: "within an item", source: "* 一|二", expected: "* 一\n* |二" },
    { name: "a nested bullet", source: "- 一\n  - 二|", expected: "- 一\n  - 二\n  - |" },
    { name: "a number", source: "9. 九|", expected: "9. 九\n10. |" },
    { name: "a number with a bracket", source: "1) a|", expected: "1) a\n2) |" },
    { name: "a done task", source: "- [x] 済|", expected: "- [x] 済\n- [ ] |" },
    { name: "a quote", source: "> 引用|", expected: "> 引用\n> |" },
    { name: "a list in a quote", source: "> - 一|", expected: "> - 一\n> - |" },
    { name: "an empty item", source: "- 一\n- |\n後", expected: "- 一\n|\n後" },
    { name: "an empty task", source: "- [ ] |", expected: "|" },
    { name: "an empty quote", source: "> |", expected: "|" },
    { name: "after a closed code block", source: "```\nx\n```\n- 一|", expected: "```\nx\n```\n- 一\n- |" },
  ];
  for (const c of cases) {
    const { text, from } = marked(c.source);

    assertEquals(after(text, continueLine(text, from)), c.expected, c.name);
  }
});

test("continueLine leaves every other line to the browser", () => {
  const sources = [
    "普通の文|",
    "|",
    "|- 一",
    "-|",
    "-一|",
    "2026.12|",
    "* * *|",
    "---|",
    "```\n- 一|",
    "~~~~\n~~~\n- 一|",
  ];
  for (const source of sources) {
    const { text, from } = marked(source);

    assertEquals(continueLine(text, from), null, source);
  }
});

test("linkFromPaste links the selected words to a pasted URL", () => {
  const cases = [
    { selected: "公式ガイド", pasted: " https://example.com/a?b=1\n", expected: "[公式ガイド](https://example.com/a?b=1)" },
    { selected: "wiki", pasted: "https://example.com/A_(b)", expected: "[wiki](https://example.com/A_%28b%29)" },
    { selected: "", pasted: "https://example.com", expected: null },
    { selected: "語", pasted: "見て https://example.com", expected: null },
    { selected: "語", pasted: "javascript:alert(1)", expected: null },
    { selected: "https://old.example", pasted: "https://example.com", expected: null },
    { selected: "一\n二", pasted: "https://example.com", expected: null },
    { selected: "[a", pasted: "https://example.com", expected: null },
  ];
  for (const c of cases) assertEquals(linkFromPaste(c.selected, c.pasted), c.expected, c.pasted);
});
