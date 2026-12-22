import type { Collection, EntrySummary, Field, LocaleStatus, Schema } from "./types.ts";

export interface TransportResponse {
  readonly ok: boolean;
  readonly status: number;
  readonly text: string;
}

export interface Transport {
  request(url: string, init: RequestInit): Promise<TransportResponse>;
}

export class ApiError extends Error {
  readonly status: number;

  constructor(message: string, status: number, options?: ErrorOptions) {
    super(message, options);
    this.name = "ApiError";
    this.status = status;
  }
}

export class FetchTransport implements Transport {
  async request(url: string, init: RequestInit): Promise<TransportResponse> {
    const res = await fetch(url, init);
    const text = await res.text();
    return { ok: res.ok, status: res.status, text };
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export class ApiClient {
  readonly #transport: Transport;

  constructor(transport: Transport = new FetchTransport()) {
    this.#transport = transport;
  }

  async requestJSON<T>(url: string, init: RequestInit = {}): Promise<T> {
    const method = (init.method ?? "GET").toUpperCase();
    const headers = new Headers(init.headers);
    if (method !== "GET" && method !== "HEAD") {
      headers.set("X-Requested-With", "udone-cms");
    }

    const res = await this.#transport.request(url, { ...init, headers });
    let parsed: unknown = null;
    if (res.text !== "") {
      try {
        parsed = JSON.parse(res.text);
      } catch {
        // reason: non-JSON responses (such as plain-text proxy errors) fall back to raw text.
        parsed = null;
      }
    }

    if (!res.ok) {
      const apiMsg = isRecord(parsed) && typeof parsed.error === "string"
        ? parsed.error
        : res.text || `HTTP ${res.status}`;
      throw new ApiError(apiMsg, res.status);
    }
    return parsed as T;
  }
}

export function base64urlToBytes(b64url: string): Uint8Array<ArrayBuffer> {
  const padded = b64url
    .replaceAll("-", "+")
    .replaceAll("_", "/")
    .padEnd(Math.ceil(b64url.length / 4) * 4, "=");
  const bin = atob(padded);
  const buffer = new ArrayBuffer(bin.length);
  const bytes = new Uint8Array(buffer);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes;
}

export function bytesToBase64url(buf: ArrayBuffer | Uint8Array): string {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    const code = bytes[i];
    if (code !== undefined) {
      bin += String.fromCharCode(code);
    }
  }
  return btoa(bin).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

export function renderSummaryTemplate(
  tmpl: string | undefined,
  obj: Readonly<Record<string, unknown>>,
  fallback: string,
): string {
  if (!tmpl) return fallback;
  const out = tmpl.replace(/\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}/g, (_match, key: string) => {
    const val = obj[key];
    return val === undefined || val === null ? "" : String(val);
  }).trim();
  return out || fallback;
}

export interface MarkdownHeading {
  readonly level: number;
  readonly text: string;
  readonly line: number;
  readonly offset: number;
}

export function escapeHtml(str: string): string {
  return str
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");
}

function escapeAttr(str: string): string {
  return escapeHtml(str).replaceAll('"', "&quot;");
}

function splitTableRow(line: string): readonly string[] {
  const trimmed = line.trim();
  const inner = trimmed.replace(/^\|/, "").replace(/\|$/, "");
  return inner.split("|").map((cell) => cell.trim());
}

function isTableDelimiterLine(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed.includes("|") && !trimmed.includes("-")) return false;
  const cells = splitTableRow(trimmed);
  return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell));
}

function isHorizontalRule(line: string): boolean {
  return /^(?:---+|\*\*\*+|___+)$/.test(line.trim());
}

function isUnorderedListLine(line: string): boolean {
  return /^[-*]\s+/.test(line);
}

function isOrderedListLine(line: string): boolean {
  return /^\d+\.\s+/.test(line);
}

function isBlockquoteLine(line: string): boolean {
  return /^>\s?/.test(line);
}

function isBlockStart(lines: readonly string[], index: number): boolean {
  const line = lines[index] ?? "";
  if (line.trim() === "") return true;
  if (/^```/.test(line.trim())) return true;
  if (/^:::(?:message(?:\s+alert)?|details(?:\s+.*)?)\s*$/.test(line.trim())) return true;
  if (/^#{1,4}\s+/.test(line)) return true;
  if (isHorizontalRule(line)) return true;
  if (isUnorderedListLine(line) || isOrderedListLine(line) || isBlockquoteLine(line)) return true;
  const next = lines[index + 1];
  if (line.includes("|") && next !== undefined && isTableDelimiterLine(next)) return true;
  return false;
}

function renderMarkdownBlocks(raw: string, baseLine: number): string {
  const lines = raw.replaceAll("\r\n", "\n").split("\n");
  const out: string[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();
    const lineNo = baseLine + i;

    if (trimmed === "") {
      i++;
      continue;
    }

    // Fenced code block (``` or ```lang or Zenn-style ```lang:filename).
    const fenceMatch = /^```([^\s`]*)\s*$/.exec(trimmed);
    if (fenceMatch !== null) {
      const info = fenceMatch[1] ?? "";
      const colonIdx = info.indexOf(":");
      const filename = colonIdx >= 0 ? info.slice(colonIdx + 1) : "";
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && (lines[i] ?? "").trim() !== "```") {
        codeLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length && (lines[i] ?? "").trim() === "```") {
        i++;
      }
      const header = filename !== ""
        ? `<div class="md-code-filename">${escapeHtml(filename)}</div>`
        : "";
      out.push(
        `<div class="md-code-block" data-line="${lineNo}">${header}<pre><code>${
          escapeHtml(codeLines.join("\n"))
        }</code></pre></div>`,
      );
      continue;
    }

    // Zenn callout container (:::message / :::message alert).
    const messageMatch = /^:::message(?:\s+(alert))?\s*$/.exec(trimmed);
    if (messageMatch !== null) {
      const variant = messageMatch[1] === "alert" ? "alert" : "info";
      const bodyStart = i + 1;
      const innerLines: string[] = [];
      i++;
      while (i < lines.length && (lines[i] ?? "").trim() !== ":::") {
        innerLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length && (lines[i] ?? "").trim() === ":::") {
        i++;
      }
      const innerHtml = renderMarkdownBlocks(innerLines.join("\n"), baseLine + bodyStart);
      out.push(
        `<aside class="md-callout md-callout-${variant}" data-line="${lineNo}">${innerHtml}</aside>`,
      );
      continue;
    }

    // Zenn collapsible details container (:::details Summary).
    const detailsMatch = /^:::details(?:\s+(.*))?\s*$/.exec(trimmed);
    if (detailsMatch !== null) {
      const summaryText = (detailsMatch[1] ?? "").trim() || "Details";
      const bodyStart = i + 1;
      const innerLines: string[] = [];
      i++;
      while (i < lines.length && (lines[i] ?? "").trim() !== ":::") {
        innerLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length && (lines[i] ?? "").trim() === ":::") {
        i++;
      }
      const innerHtml = renderMarkdownBlocks(innerLines.join("\n"), baseLine + bodyStart);
      out.push(
        `<details class="md-details" data-line="${lineNo}"><summary>${
          formatInlineMarkdown(summaryText)
        }</summary><div class="md-details-body">${innerHtml}</div></details>`,
      );
      continue;
    }

    // Headings (# .. ####).
    const headingMatch = /^(#{1,4})\s+(.+)$/.exec(line);
    if (headingMatch !== null) {
      const level = (headingMatch[1] ?? "#").length;
      const text = (headingMatch[2] ?? "").trim();
      out.push(`<h${level} data-line="${lineNo}">${formatInlineMarkdown(text)}</h${level}>`);
      i++;
      continue;
    }

    // Horizontal rule.
    if (isHorizontalRule(line)) {
      out.push(`<hr data-line="${lineNo}" />`);
      i++;
      continue;
    }

    // Pipe table.
    const nextLine = lines[i + 1];
    if (line.includes("|") && nextLine !== undefined && isTableDelimiterLine(nextLine)) {
      const headerCells = splitTableRow(line);
      const thead = `<thead><tr>${
        headerCells.map((cell) => `<th>${formatInlineMarkdown(cell)}</th>`).join("")
      }</tr></thead>`;
      i += 2;
      const bodyRows: string[] = [];
      while (i < lines.length) {
        const rowLine = lines[i] ?? "";
        if (rowLine.trim() === "" || !rowLine.includes("|")) break;
        const cells = splitTableRow(rowLine);
        bodyRows.push(
          `<tr>${cells.map((cell) => `<td>${formatInlineMarkdown(cell)}</td>`).join("")}</tr>`,
        );
        i++;
      }
      const tbody = bodyRows.length > 0 ? `<tbody>${bodyRows.join("")}</tbody>` : "";
      out.push(
        `<div class="md-table-wrap" data-line="${lineNo}"><table class="md-table">${thead}${tbody}</table></div>`,
      );
      continue;
    }

    // Unordered list.
    if (isUnorderedListLine(line)) {
      const items: string[] = [];
      while (i < lines.length && isUnorderedListLine(lines[i] ?? "")) {
        items.push(`<li>${formatInlineMarkdown((lines[i] ?? "").replace(/^[-*]\s+/, ""))}</li>`);
        i++;
      }
      out.push(`<ul data-line="${lineNo}">${items.join("")}</ul>`);
      continue;
    }

    // Ordered list.
    if (isOrderedListLine(line)) {
      const items: string[] = [];
      while (i < lines.length && isOrderedListLine(lines[i] ?? "")) {
        items.push(`<li>${formatInlineMarkdown((lines[i] ?? "").replace(/^\d+\.\s+/, ""))}</li>`);
        i++;
      }
      out.push(`<ol data-line="${lineNo}">${items.join("")}</ol>`);
      continue;
    }

    // Blockquote.
    if (isBlockquoteLine(line)) {
      const quoteLines: string[] = [];
      while (i < lines.length && isBlockquoteLine(lines[i] ?? "")) {
        quoteLines.push(formatInlineMarkdown((lines[i] ?? "").replace(/^>\s?/, "")));
        i++;
      }
      out.push(`<blockquote data-line="${lineNo}">${quoteLines.join("<br>")}</blockquote>`);
      continue;
    }

    // Paragraph.
    const paraLines: string[] = [];
    while (i < lines.length && (lines[i] ?? "").trim() !== "") {
      if (paraLines.length > 0 && isBlockStart(lines, i)) break;
      paraLines.push(formatInlineMarkdown(lines[i] ?? ""));
      i++;
    }
    out.push(`<p data-line="${lineNo}">${paraLines.join("<br>")}</p>`);
  }

  return out.join("");
}

export function renderMarkdownPreview(md: string): string {
  return renderMarkdownBlocks(md, 0);
}

function formatInlineMarkdown(rawText: string): string {
  const escaped = escapeHtml(rawText);
  const segments = escaped.split(/(`[^`]+`)/g);
  return segments
    .map((segment, index) => {
      if (index % 2 === 1) {
        return `<code>${segment.slice(1, -1)}</code>`;
      }
      return segment
        .replace(
          /!\[([^\]]*)\]\(((?:https?:\/\/|\/)[^\s)]+)\)/g,
          (_match, alt: string, src: string) => `<img src="${escapeAttr(src)}" alt="${alt}" />`,
        )
        .replace(
          /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g,
          (_match, label: string, href: string) =>
            `<a href="${escapeAttr(href)}" target="_blank" rel="noopener">${label}</a>`,
        )
        .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
        .replace(/~~([^~]+)~~/g, "<del>$1</del>")
        .replace(/\*([^*]+)\*/g, "<em>$1</em>");
    })
    .join("");
}

export function extractMarkdownHeadings(md: string): readonly MarkdownHeading[] {
  const normalized = md.replaceAll("\r\n", "\n");
  const lines = normalized.split("\n");
  const headings: MarkdownHeading[] = [];
  let inCodeBlock = false;
  let offset = 0;

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();
    if (/^```/.test(trimmed)) {
      inCodeBlock = !inCodeBlock;
    } else if (!inCodeBlock) {
      const match = /^(#{1,4})\s+(.+)$/.exec(line);
      if (match !== null) {
        const level = (match[1] ?? "#").length;
        const text = (match[2] ?? "").trim();
        if (text !== "") {
          headings.push({ level, text, line: i, offset });
        }
      }
    }
    offset += line.length + 1;
  }

  return headings;
}

export function estimateReadingMinutes(text: string): number {
  const chars = countChars(text.trim());
  if (chars === 0) return 0;
  return Math.max(1, Math.ceil(chars / 500));
}

export function computeSyncedScrollTop(
  sourceScrollTop: number,
  sourceScrollHeight: number,
  sourceClientHeight: number,
  targetScrollHeight: number,
  targetClientHeight: number,
): number {
  const sourceMax = sourceScrollHeight - sourceClientHeight;
  const targetMax = targetScrollHeight - targetClientHeight;
  if (sourceMax <= 0 || targetMax <= 0) return 0;
  const ratio = Math.max(0, Math.min(1, sourceScrollTop / sourceMax));
  return Math.round(ratio * targetMax);
}

export function getCollectionLocales(col: Collection, schema: Schema): readonly string[] {
  const locales = schema.i18n?.locales;
  if (col.i18n && locales && locales.length > 0) {
    const first = locales[0] ?? "default";
    const def = schema.i18n?.defaultLocale || first;
    return [def, ...locales.filter((loc) => loc !== def)];
  }
  return ["default"];
}

export function normalizeDateInput(value: unknown, dateOnly: boolean): string {
  if (typeof value !== "string") return "";
  if (!dateOnly) return value;
  return value.trim().replaceAll(".", "-").replaceAll("/", "-").slice(0, 10);
}

export function filterEntries(
  entries: readonly EntrySummary[],
  query: string,
  draftsOnly: boolean,
): readonly EntrySummary[] {
  const q = query.trim().toLowerCase();
  return entries.filter((entry) => {
    if (draftsOnly && !entry.hasDraft) return false;
    if (q === "") return true;
    return entry.summary.toLowerCase().includes(q) || entry.slug.toLowerCase().includes(q);
  });
}

export interface TextInsertResult {
  readonly value: string;
  readonly cursor: number;
}

export function insertAtCursor(
  text: string,
  start: number,
  end: number,
  snippet: string,
): TextInsertResult {
  const safeStart = Math.max(0, Math.min(start, text.length));
  const safeEnd = Math.max(safeStart, Math.min(end, text.length));
  return {
    value: text.slice(0, safeStart) + snippet + text.slice(safeEnd),
    cursor: safeStart + snippet.length,
  };
}

export function wrapSelection(
  text: string,
  start: number,
  end: number,
  before: string,
  after: string,
  placeholder: string,
): TextInsertResult {
  const safeStart = Math.max(0, Math.min(start, text.length));
  const safeEnd = Math.max(safeStart, Math.min(end, text.length));
  const selected = text.slice(safeStart, safeEnd);
  const inner = selected === "" ? placeholder : selected;
  const wrapped = before + inner + after;
  return {
    value: text.slice(0, safeStart) + wrapped + text.slice(safeEnd),
    cursor: safeStart + before.length + inner.length,
  };
}

export function countChars(text: string): number {
  return [...text].length;
}

export function getLocaleStatus(
  locale: string,
  published: readonly string[],
  drafted: readonly string[],
): LocaleStatus {
  if (drafted.includes(locale)) return "draft";
  if (published.includes(locale)) return "published";
  return "missing";
}

export function syncDuplicateFields(
  fields: readonly Field[],
  localesData: Readonly<Record<string, Readonly<Record<string, unknown>>>>,
  sourceLocale: string,
): Record<string, Record<string, unknown>> {
  const source = localesData[sourceLocale];
  const duplicateNames = fields
    .filter((f) => f.i18n === "duplicate")
    .map((f) => f.name);

  const out: Record<string, Record<string, unknown>> = {};
  for (const [loc, doc] of Object.entries(localesData)) {
    const cloned: Record<string, unknown> = structuredClone({ ...doc });
    if (source !== undefined && loc !== sourceLocale) {
      for (const name of duplicateNames) {
        if (name in source) {
          cloned[name] = structuredClone(source[name]);
        }
      }
    }
    out[loc] = cloned;
  }
  return out;
}
