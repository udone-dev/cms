/** A change of a text: what is between `from` and `to` becomes `insert`. */
export interface TextEdit {
  readonly from: number;
  readonly to: number;
  readonly insert: string;
  /** What is selected then, in the new text. */
  readonly selectFrom: number;
  readonly selectTo: number;
}

/** Where the line that `offset` is in begins. */
function lineStart(text: string, offset: number): number {
  return text.slice(0, offset).lastIndexOf("\n") + 1; // lastIndexOf takes a position before 0 for 0
}

/** Puts `text` in the place of the selection, with the caret after it. */
export function insertText(from: number, to: number, text: string): TextEdit {
  const caret = from + text.length;
  return { from, to, insert: text, selectFrom: caret, selectTo: caret };
}

/**
 * Puts the selection between `before` and `after`, with the caret behind it.
 * With no selection it is `placeholder`, selected so that typing replaces it.
 */
export function wrapSelection(
  text: string,
  from: number,
  to: number,
  before: string,
  after: string,
  placeholder: string,
): TextEdit {
  const inner = from === to ? placeholder : text.slice(from, to);
  const start = from + before.length;
  const end = start + inner.length;
  return { from, to, insert: before + inner + after, selectFrom: from === to ? start : end, selectTo: end };
}

/**
 * Like wrapSelection, for what has to have lines of its own. With no selection
 * it comes after the line of the caret, unless that one is empty.
 */
export function wrapBlock(
  text: string,
  from: number,
  to: number,
  before: string,
  after: string,
  placeholder: string,
): TextEdit {
  const next = text.indexOf("\n", to);
  const lineEnd = next === -1 ? text.length : next;
  const at = from === to && text.slice(lineStart(text, from), lineEnd).trim() !== "" ? lineEnd : from;
  const until = Math.max(at, to);
  const rest = text.slice(until);
  const above = at === 0 || text[at - 1] === "\n" ? "" : "\n\n";
  // Without an empty line below, a table would take in the text that follows.
  const below = rest === "" || rest.startsWith("\n\n") ? "" : rest.startsWith("\n") ? "\n" : "\n\n";
  return wrapSelection(text, at, until, above + before, after + below, placeholder);
}

/**
 * Starts each line of the selection with `prefix`, or takes it away if they all
 * have it. An empty line alone gets `placeholder` too, selected.
 */
export function prefixLines(text: string, from: number, to: number, prefix: string, placeholder: string): TextEdit {
  const start = lineStart(text, from);
  // A selection that ends at the start of a line does not hold that line.
  const last = to > from && text[to - 1] === "\n" ? to - 1 : to;
  const next = text.indexOf("\n", last);
  const end = next === -1 ? text.length : next;
  const lines = text.slice(start, end).split("\n");

  if (lines.length === 1 && lines[0]?.trim() === "") {
    const selectFrom = start + prefix.length;
    return { from: start, to: end, insert: prefix + placeholder, selectFrom, selectTo: selectFrom + placeholder.length };
  }
  const written = lines.filter((line) => line.trim() !== "");
  const remove = written.every((line) => line.startsWith(prefix));
  const insert = lines.map((line) => {
    if (line.trim() === "") return line;
    if (remove) return line.slice(prefix.length);
    return line.startsWith(prefix) ? line : prefix + line;
  }).join("\n");
  const selectTo = start + insert.length;
  return { from: start, to: end, insert, selectFrom: lines.length === 1 ? selectTo : start, selectTo };
}

/**
 * What Enter does at `caret` in a list or a quote: the next item begins, or the
 * list ends if the item has no text. Elsewhere it is null: a new line as usual.
 */
export function continueLine(text: string, caret: number): TextEdit | null {
  const start = lineStart(text, caret);
  const next = text.indexOf("\n", caret);
  const line = text.slice(start, next === -1 ? text.length : next);
  if (/^[ \t]*([-*])([ \t]*\1){2,}[ \t]*$/.test(line)) return null; // a rule across the page

  const match = /^([ \t]*(?:>[ \t]?)*)(?:([-*+]|(\d{1,9})([.)]))([ \t]+)(\[[ xX]\][ \t]+)?)?/.exec(line);
  if (match === null) return null;
  const [marker, before = "", bullet, number, punctuation = "", space = "", task] = match;
  if (bullet === undefined && !before.includes(">")) return null;
  if (caret < start + marker.length || inFence(text.slice(0, start))) return null;

  if (line.slice(marker.length).trim() === "") {
    return { from: start, to: start + line.length, insert: "", selectFrom: start, selectTo: start };
  }
  const item = bullet === undefined
    ? ""
    : (number === undefined ? bullet : `${Number(number) + 1}${punctuation}`) + space + (task === undefined ? "" : "[ ] ");
  return insertText(caret, caret, `\n${before}${item}`);
}

/** Whether a code block is still open at the end of `text`. */
function inFence(text: string): boolean {
  let open = "";
  for (const line of text.split("\n")) {
    const match = /^[ \t]*(?:>[ \t]?)*(`{3,}|~{3,})(.*)$/.exec(line);
    if (match === null) continue;
    const [, fence = "", rest = ""] = match;
    if (open === "") open = fence;
    else if (fence.startsWith(open) && rest.trim() === "") open = "";
  }
  return open !== "";
}

/** The link that pasting a URL on selected words makes, or null if that is not what is pasted. */
export function linkFromPaste(selected: string, pasted: string): string | null {
  const url = pasted.trim();
  if (!/^https?:\/\/[^\s<>]+$/i.test(url)) return null;
  if (selected.trim() === "" || /[\n[\]]/.test(selected) || /^https?:/i.test(selected.trim())) return null;
  return `[${selected}](${url.replaceAll("(", "%28").replaceAll(")", "%29")})`;
}
