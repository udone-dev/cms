import DOMPurify from "dompurify";
import { marked } from "marked";
import type { Locales } from "./drafts.ts";
import type { Author, Collection, EntrySummary, Field, LocaleStatus, Schema } from "./types.ts";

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

export function isRecord(value: unknown): value is Record<string, unknown> {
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

export function renderMarkdownPreview(md: string): string {
  if (md.trim() === "") return "";
  const rawHtml = marked.parse(md, { async: false, gfm: true, breaks: false });
  return DOMPurify.sanitize(typeof rawHtml === "string" ? rawHtml : "");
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
  const trimmed = value.trim();
  if (dateOnly) {
    return trimmed.replaceAll(".", "-").replaceAll("/", "-").slice(0, 10);
  }
  const dtMatch = /^(\d{4})[-./](\d{1,2})[-./](\d{1,2})[T\s](\d{1,2}):(\d{2})/.exec(trimmed);
  if (dtMatch !== null) {
    const [, y = "", mo = "", d = "", h = "", mi = ""] = dtMatch;
    return `${y}-${mo.padStart(2, "0")}-${d.padStart(2, "0")}T${h.padStart(2, "0")}:${mi}`;
  }
  const dMatch = /^(\d{4})[-./](\d{1,2})[-./](\d{1,2})$/.exec(trimmed);
  if (dMatch !== null) {
    const [, y = "", mo = "", d = ""] = dMatch;
    return `${y}-${mo.padStart(2, "0")}-${d.padStart(2, "0")}T00:00`;
  }
  return trimmed;
}

export function filterEntries(
  entries: readonly EntrySummary[],
  query: string,
  draftsOnly: boolean,
): readonly EntrySummary[] {
  const q = query.trim().toLowerCase();
  return entries.filter((entry) => {
    if (draftsOnly && !entry.hasDraft && entry.sharedBy === undefined) return false;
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

export interface LocalePair {
  readonly activeLocale: string;
  readonly compareLocale: string | null;
}

export function chooseDefaultCompareLocale(
  locales: readonly string[],
  activeLocale: string,
): string | null {
  if (locales.length < 2) return null;
  const source = locales[0];
  if (source !== undefined && activeLocale !== source) return source;
  return locales.find((loc) => loc !== activeLocale) ?? null;
}

export function switchActiveLocale(
  pair: LocalePair,
  nextActive: string,
  locales: readonly string[],
): LocalePair {
  if (!locales.includes(nextActive)) return pair;
  if (pair.compareLocale !== null && pair.compareLocale === nextActive) {
    return { activeLocale: nextActive, compareLocale: pair.activeLocale };
  }
  return { activeLocale: nextActive, compareLocale: pair.compareLocale };
}

export function switchCompareLocale(
  pair: LocalePair,
  nextCompare: string | null,
  locales: readonly string[],
): LocalePair {
  if (nextCompare === null) {
    return { activeLocale: pair.activeLocale, compareLocale: null };
  }
  if (!locales.includes(nextCompare)) return pair;
  if (nextCompare === pair.activeLocale) {
    const nextActive = pair.compareLocale ?? chooseDefaultCompareLocale(locales, nextCompare) ??
      pair.activeLocale;
    return { activeLocale: nextActive, compareLocale: nextCompare };
  }
  return { activeLocale: pair.activeLocale, compareLocale: nextCompare };
}

export function swapCompareLocales(pair: LocalePair): LocalePair {
  if (pair.compareLocale === null || pair.compareLocale === pair.activeLocale) {
    return pair;
  }
  return { activeLocale: pair.compareLocale, compareLocale: pair.activeLocale };
}

export function buildEntryFilePath(
  col: Collection,
  slug: string,
  activeLocale: string,
): string {
  const cleanSlug = slug.trim();
  if (cleanSlug === "") return "";
  const folder = col.folder.replace(/^\/+|\/+$/g, "");
  if (!col.i18n) return `${folder}/${cleanSlug}.md`;
  return `${folder}/${activeLocale}/${cleanSlug}.md`;
}

export function buildEntryPublicUrl(
  baseUrl: string,
  col: Collection,
  slug: string,
  activeLocale: string,
  defaultLocale?: string,
): string | null {
  const base = baseUrl.trim().replace(/\/+$/, "");
  const cleanSlug = slug.trim();
  if (base === "" || cleanSlug === "") return null;

  if (col.previewPath && col.previewPath.trim() !== "") {
    const expanded = col.previewPath
      .trim()
      .replaceAll("{{slug}}", cleanSlug)
      .replaceAll("{{locale}}", activeLocale)
      .replaceAll("{{collection}}", col.name);
    const normalizedPath = expanded.startsWith("/") ? expanded : `/${expanded}`;
    return `${base}${normalizedPath}`;
  }

  const localePrefix = col.i18n && defaultLocale !== undefined && activeLocale !== defaultLocale
    ? `/${activeLocale}`
    : "";
  if (cleanSlug === "index") {
    return `${base}${localePrefix}/`;
  }
  return `${base}${localePrefix}/${col.name}/${cleanSlug}/`;
}

/**
 * The language to draw the characters of a locale in, on a page in `page`: 直 is
 * not the same in Japanese and Chinese. Others may quote Japanese, so they are
 * drawn as the page is.
 */
export function drawnAs(locale: string, page: string): string {
  return /^(zh|ko)(?![a-z])/i.test(locale) ? locale.replaceAll("_", "-") : page;
}

/**
 * The language to open an entry in, of `locales` with the main one first: the
 * one that was chosen, unless the entry has neither it nor the main one.
 */
export function openingLocale(chosen: string, locales: readonly string[], held: readonly string[]): string {
  if ([chosen, locales[0]].some((locale) => locale !== undefined && held.includes(locale))) return chosen;
  return locales.find((locale) => held.includes(locale)) ?? chosen;
}

/** The entries with what is written of them: those that are not on the site yet come first. */
export function withDrafts(
  entries: readonly EntrySummary[],
  drafts: ReadonlyMap<string, Locales>,
): readonly EntrySummary[] {
  const slugs = new Set(entries.map((entry) => entry.slug));
  const added = [...drafts].filter(([slug]) => !slugs.has(slug)).map(([slug, locales]) => {
    const title = Object.values(locales).map((doc) => doc.title).find((value) => typeof value === "string" && value !== "");
    return { slug, summary: typeof title === "string" ? title : slug, locales: Object.keys(locales), hasDraft: true };
  });
  return [...added, ...entries.map((entry) => ({ ...entry, hasDraft: drafts.has(entry.slug) }))];
}

/**
 * An entry as a Markdown file, for the site's page that shows drafts. The server
 * writes the file that is published; YAML reads JSON, so this says the same.
 */
export function entryFile(doc: Readonly<Record<string, unknown>>): string {
  const { body, ...fields } = doc;
  const lines = Object.entries(fields)
    .filter(([, value]) => value !== undefined && value !== null)
    .map(([name, value]) => `${name}: ${JSON.stringify(value)}\n`);
  return `---\n${lines.join("")}---\n\n${typeof body === "string" ? body.trim() : ""}\n`;
}

export function sanitizeSlugInput(raw: string): string {
  return raw
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^[-_]+|[-_]+$/g, "");
}

export function generateDefaultSlug(now: Date, randomHex: string): string {
  const year = String(now.getFullYear());
  const month = String(now.getMonth() + 1).padStart(2, "0");
  const day = String(now.getDate()).padStart(2, "0");
  const datePart = `${year}-${month}-${day}`;
  const suffix = randomHex.toLowerCase().replace(/[^a-z0-9]/g, "").slice(0, 6);
  return suffix !== "" ? `${datePart}-${suffix}` : datePart;
}

/** The author IDs an entry holds; anything else in the file is left out. */
export function authorIds(value: unknown): readonly string[] {
  return Array.isArray(value) ? value.filter((id): id is string => typeof id === "string") : [];
}

/** An ID the config no longer lists is shown as it is. */
export function authorName(authors: readonly Author[], id: string): string {
  return authors.find((author) => author.id === id)?.name ?? id;
}

/** What a new entry starts with: its authors fields name the one who writes it. */
export function newEntryDoc(
  fields: readonly Field[],
  authors: readonly Author[],
  me: string,
): Record<string, unknown> {
  if (!authors.some((author) => author.id === me)) return {};
  return Object.fromEntries(
    fields.filter((field) => field.widget === "authors").map((field) => [field.name, [me]]),
  );
}

/**
 * Copies the fields that every locale shares from the source locale's document
 * into the others', in place: the form's inputs hold on to the documents, so
 * none may be replaced while an entry is open.
 */
export function shareDuplicateFields(
  fields: readonly Field[],
  localesData: Readonly<Record<string, Record<string, unknown>>>,
  sourceLocale: string,
): void {
  const source = localesData[sourceLocale];
  if (source === undefined) return;
  const shared = fields.filter((f) => f.i18n === "duplicate" && f.name in source);
  for (const doc of Object.values(localesData)) {
    if (doc === source) continue;
    for (const { name } of shared) doc[name] = structuredClone(source[name]);
  }
}
