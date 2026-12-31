import type { Locales } from "./drafts.ts";
import { test } from "udone:test";
import { assertContains, assertEquals, assertNotContains, assertRejects } from "./test_assert.ts";
import {
  ApiClient,
  ApiError,
  authorIds,
  authorName,
  base64urlToBytes,
  buildEntryFilePath,
  buildEntryPublicUrl,
  entryFile,
  drawnAs,
  openingLocale,
  withDrafts,
  bytesToBase64url,
  chooseDefaultCompareLocale,
  computeSyncedScrollTop,
  countChars,
  estimateReadingMinutes,
  extractMarkdownHeadings,
  filterEntries,
  generateDefaultSlug,
  getCollectionLocales,
  getLocaleStatus,
  insertAtCursor,
  newEntryDoc,
  normalizeDateInput,
  renderMarkdownPreview,
  renderSummaryTemplate,
  sanitizeSlugInput,
  swapCompareLocales,
  switchActiveLocale,
  switchCompareLocale,
  shareDuplicateFields,
  type Transport,
  type TransportResponse,
  wrapSelection,
} from "./logic.ts";
import type { Collection, EntrySummary, Field, Schema } from "./types.ts";

interface RecordedRequest {
  readonly url: string;
  readonly method: string;
  readonly csrfHeader: string | null;
}

class FakeTransport implements Transport {
  readonly responses: TransportResponse[];
  readonly requests: RecordedRequest[] = [];
  #index = 0;

  constructor(responses: readonly TransportResponse[] = []) {
    this.responses = [...responses];
  }

  request(url: string, init: RequestInit): Promise<TransportResponse> {
    const headers = new Headers(init.headers);
    this.requests.push({
      url,
      method: (init.method ?? "GET").toUpperCase(),
      csrfHeader: headers.get("X-Requested-With"),
    });
    if (this.responses.length === 0) {
      return Promise.resolve({ ok: true, status: 200, text: "{}" });
    }
    const idx = Math.min(this.#index, this.responses.length - 1);
    const chosen = this.responses[idx] ?? { ok: true, status: 200, text: "{}" };
    this.#index++;
    return Promise.resolve(chosen);
  }
}

test("base64url helpers round-trip arbitrary bytes", () => {
  const input = new Uint8Array([0, 1, 250, 251, 252, 253, 254, 255]);

  const encoded = bytesToBase64url(input);
  const decoded = base64urlToBytes(encoded);

  assertEquals(decoded, input);
});

test("renderSummaryTemplate formats fields and falls back when empty", () => {
  const cases = [
    {
      tmpl: "{{date}} — {{title}}",
      obj: { date: "2026-12-23", title: "Launch" },
      fallback: "Item 1",
      expected: "2026-12-23 — Launch",
    },
    {
      tmpl: "{{missing}}",
      obj: {},
      fallback: "Fallback",
      expected: "Fallback",
    },
    {
      tmpl: undefined,
      obj: { title: "Ignored" },
      fallback: "Default",
      expected: "Default",
    },
  ] as const;

  for (const c of cases) {
    const actual = renderSummaryTemplate(c.tmpl, c.obj, c.fallback);

    assertEquals(actual, c.expected);
  }
});

test("normalizeDateInput formats date and datetime-local values", () => {
  const cases = [
    { value: "2026.11.12", dateOnly: true, expected: "2026-11-12" },
    { value: "2026/12/05", dateOnly: true, expected: "2026-12-05" },
    { value: "2026-12-23T10:30:00Z", dateOnly: true, expected: "2026-12-23" },
    { value: "2026-12-23T10:30:00Z", dateOnly: false, expected: "2026-12-23T10:30" },
    { value: "2026-12-23", dateOnly: false, expected: "2026-12-23T00:00" },
    { value: "2026-12-23T10:30", dateOnly: false, expected: "2026-12-23T10:30" },
    { value: null, dateOnly: true, expected: "" },
  ] as const;

  for (const c of cases) {
    const actual = normalizeDateInput(c.value, c.dateOnly);

    assertEquals(actual, c.expected);
  }
});

test("getCollectionLocales orders default locale first", () => {
  const schema: Schema = {
    i18n: { locales: ["en", "ja"], defaultLocale: "ja" },
    collections: [],
  };
  const i18nCol: Collection = {
    name: "company",
    folder: "src/content/company",
    i18n: true,
    create: false,
    delete: false,
    fields: [],
  };
  const plainCol: Collection = {
    name: "notes",
    folder: "src/content/notes",
    i18n: false,
    create: true,
    delete: true,
    fields: [],
  };

  assertEquals(getCollectionLocales(i18nCol, schema), ["ja", "en"]);
  assertEquals(getCollectionLocales(plainCol, schema), ["default"]);
});

test("renderMarkdownPreview renders CommonMark headings, lists, and fenced code blocks", () => {
  const md = [
    "# Title",
    "",
    "- First",
    "- Second",
    "",
    "```ts",
    "const x = 1;",
    "```",
  ].join("\n");

  const html = renderMarkdownPreview(md);

  assertContains(html, "<h1>Title</h1>");
  assertContains(html, "<ul>");
  assertContains(html, "<li>First</li>");
  assertContains(html, '<code class="language-ts">const x = 1;');
});

test("renderMarkdownPreview renders GFM tables, strikethrough, and task lists", () => {
  const md = [
    "~~old~~",
    "",
    "- [x] done",
    "- [ ] todo",
    "",
    "| Name | Role |",
    "| --- | --- |",
    "| Alice | Admin |",
  ].join("\n");

  const html = renderMarkdownPreview(md);

  assertContains(html, "<del>old</del>");
  assertContains(html, 'type="checkbox"');
  assertContains(html, "checked");
  assertContains(html, "<table>");
  assertContains(html, "<td>Alice</td>");
});

test("renderMarkdownPreview strips unsafe HTML and javascript links", () => {
  const md = "Hello <script>alert(1)</script> <img src=x onerror=alert(2)> [click](javascript:alert(3))";

  const html = renderMarkdownPreview(md);

  assertContains(html, "Hello");
  assertNotContains(html, "<script");
  assertNotContains(html, "onerror");
  assertNotContains(html.toLowerCase(), "javascript:");
});

test("extractMarkdownHeadings collects headings and ignores fenced code blocks", () => {
  const md = [
    "# Intro",
    "```bash",
    "# comment in code",
    "```",
    "## Setup",
    "### Step 1",
  ].join("\n");

  const headings = extractMarkdownHeadings(md);

  assertEquals(headings, [
    { level: 1, text: "Intro", line: 0, offset: 0 },
    { level: 2, text: "Setup", line: 4, offset: 38 },
    { level: 3, text: "Step 1", line: 5, offset: 47 },
  ]);
});

test("estimateReadingMinutes computes reading duration from character count", () => {
  const cases = [
    { text: "", expected: 0 },
    { text: "   ", expected: 0 },
    { text: "Short note", expected: 1 },
    { text: "a".repeat(1200), expected: 3 },
  ] as const;

  for (const c of cases) {
    const actual = estimateReadingMinutes(c.text);

    assertEquals(actual, c.expected);
  }
});

test("computeSyncedScrollTop maps source scroll ratio and handles non-scrollable panes", () => {
  const cases = [
    { scrollTop: 0, srcH: 1000, srcC: 400, dstH: 1600, dstC: 400, expected: 0 },
    { scrollTop: 300, srcH: 1000, srcC: 400, dstH: 1600, dstC: 400, expected: 600 },
    { scrollTop: 600, srcH: 1000, srcC: 400, dstH: 1600, dstC: 400, expected: 1200 },
    { scrollTop: 100, srcH: 400, srcC: 400, dstH: 1600, dstC: 400, expected: 0 },
  ] as const;

  for (const c of cases) {
    const actual = computeSyncedScrollTop(c.scrollTop, c.srcH, c.srcC, c.dstH, c.dstC);

    assertEquals(actual, c.expected);
  }
});

test("ApiClient omits CSRF header on GET requests", async () => {
  const transport = new FakeTransport([{ ok: true, status: 200, text: '{"ok":true}' }]);
  const client = new ApiClient(transport);

  const res = await client.requestJSON<{ ok: boolean }>("/api/health");

  assertEquals(res, { ok: true });
  assertEquals(transport.requests[0]?.csrfHeader, null);
});

test("ApiClient attaches CSRF header on mutating requests", async () => {
  const transport = new FakeTransport([{ ok: true, status: 200, text: '{"ok":true}' }]);
  const client = new ApiClient(transport);

  await client.requestJSON<{ ok: boolean }>("/api/auth/logout", { method: "POST" });

  assertEquals(transport.requests[0]?.csrfHeader, "udone-cms");
});

test("ApiClient throws ApiError with status and message on non-2xx JSON response", async () => {
  const transport = new FakeTransport([
    { ok: false, status: 403, text: '{"error":"missing csrf header"}' },
  ]);
  const client = new ApiClient(transport);

  const err = await assertRejects(
    () => client.requestJSON("/api/auth/magic-link", { method: "POST" }),
    ApiError,
    "missing csrf header",
  );

  assertEquals(err.status, 403);
});

test("ApiClient falls back to raw text when error body is not JSON", async () => {
  const transport = new FakeTransport([
    { ok: false, status: 502, text: "bad gateway" },
  ]);
  const client = new ApiClient(transport);

  const err = await assertRejects(
    () => client.requestJSON("/api/schema"),
    ApiError,
    "bad gateway",
  );

  assertEquals(err.status, 502);
});

test("filterEntries matches summary, slug, and drafts-only flag", () => {
  const entries: readonly EntrySummary[] = [
    { slug: "2026-12-23-launch", summary: "Launch post", hasDraft: true },
    { slug: "2026-11-12-founded", summary: "FOALK founded", hasDraft: false },
    { slug: "2026-12-01-notes", summary: "Release notes", hasDraft: true },
  ];
  const cases = [
    {
      query: "",
      draftsOnly: false,
      expected: ["2026-12-23-launch", "2026-11-12-founded", "2026-12-01-notes"],
    },
    { query: "", draftsOnly: true, expected: ["2026-12-23-launch", "2026-12-01-notes"] },
    { query: "FOUNDED", draftsOnly: false, expected: ["2026-11-12-founded"] },
    { query: "release", draftsOnly: true, expected: ["2026-12-01-notes"] },
  ] as const;

  for (const c of cases) {
    const actual = filterEntries(entries, c.query, c.draftsOnly).map((e) => e.slug);

    assertEquals(actual, [...c.expected]);
  }
});

test("insertAtCursor inserts and replaces text with updated caret position", () => {
  const cases = [
    {
      text: "Hello world",
      start: 5,
      end: 5,
      snippet: "![img](/uploads/a.png)",
      expected: { value: "Hello![img](/uploads/a.png) world", cursor: 27 },
    },
    {
      text: "Hello old world",
      start: 6,
      end: 9,
      snippet: "new",
      expected: { value: "Hello new world", cursor: 9 },
    },
  ] as const;

  for (const c of cases) {
    const actual = insertAtCursor(c.text, c.start, c.end, c.snippet);

    assertEquals(actual, c.expected);
  }
});

test("getLocaleStatus prioritizes draft over published and defaults to missing", () => {
  const cases = [
    { locale: "ja", published: ["ja"], drafted: ["ja"], expected: "draft" },
    { locale: "ja", published: ["ja"], drafted: [], expected: "published" },
    { locale: "en", published: ["ja"], drafted: [], expected: "missing" },
  ] as const;

  for (const c of cases) {
    const actual = getLocaleStatus(c.locale, c.published, c.drafted);

    assertEquals(actual, c.expected);
  }
});

test("chooseDefaultCompareLocale picks source locale or first alternate", () => {
  const cases = [
    { locales: ["ja"], active: "ja", expected: null },
    { locales: ["ja", "en"], active: "ja", expected: "en" },
    { locales: ["ja", "en"], active: "en", expected: "ja" },
    { locales: ["ja", "en", "zh"], active: "zh", expected: "ja" },
  ] as const;

  for (const c of cases) {
    assertEquals(chooseDefaultCompareLocale(c.locales, c.active), c.expected);
  }
});

test("switchActiveLocale auto-swaps when choosing the current compare locale", () => {
  const locales = ["ja", "en", "zh"] as const;
  const cases = [
    {
      pair: { activeLocale: "ja", compareLocale: null },
      next: "en",
      expected: { activeLocale: "en", compareLocale: null },
    },
    {
      pair: { activeLocale: "ja", compareLocale: "en" },
      next: "zh",
      expected: { activeLocale: "zh", compareLocale: "en" },
    },
    {
      pair: { activeLocale: "ja", compareLocale: "en" },
      next: "en",
      expected: { activeLocale: "en", compareLocale: "ja" },
    },
  ] as const;

  for (const c of cases) {
    assertEquals(switchActiveLocale(c.pair, c.next, locales), c.expected);
  }
});

test("switchCompareLocale auto-swaps when choosing the current active locale", () => {
  const locales = ["ja", "en", "zh"] as const;
  const cases = [
    {
      pair: { activeLocale: "ja", compareLocale: "en" },
      next: null,
      expected: { activeLocale: "ja", compareLocale: null },
    },
    {
      pair: { activeLocale: "ja", compareLocale: "en" },
      next: "zh",
      expected: { activeLocale: "ja", compareLocale: "zh" },
    },
    {
      pair: { activeLocale: "ja", compareLocale: "en" },
      next: "ja",
      expected: { activeLocale: "en", compareLocale: "ja" },
    },
  ] as const;

  for (const c of cases) {
    assertEquals(switchCompareLocale(c.pair, c.next, locales), c.expected);
  }
});

test("swapCompareLocales swaps active and compare locales when comparing", () => {
  assertEquals(
    swapCompareLocales({ activeLocale: "ja", compareLocale: "en" }),
    { activeLocale: "en", compareLocale: "ja" },
  );
  assertEquals(
    swapCompareLocales({ activeLocale: "ja", compareLocale: null }),
    { activeLocale: "ja", compareLocale: null },
  );
});

test("buildEntryFilePath matches LocalGitStore layout", () => {
  const i18nCol: Collection = {
    name: "company",
    folder: "src/content/company",
    i18n: true,
    create: false,
    delete: false,
    fields: [],
  };
  const plainCol: Collection = {
    name: "posts",
    folder: "/content/posts/",
    i18n: false,
    create: true,
    delete: true,
    fields: [],
  };
  const cases = [
    { col: plainCol, slug: "hello", locale: "default", expected: "content/posts/hello.md" },
    { col: i18nCol, slug: "index", locale: "ja", expected: "src/content/company/ja/index.md" },
    { col: i18nCol, slug: "index", locale: "en", expected: "src/content/company/en/index.md" },
  ] as const;

  for (const c of cases) {
    assertEquals(buildEntryFilePath(c.col, c.slug, c.locale), c.expected);
  }
});

test("buildEntryPublicUrl formats default, localized, and custom preview paths", () => {
  const company: Collection = {
    name: "company",
    folder: "src/content/company",
    i18n: true,
    create: false,
    delete: false,
    fields: [],
  };
  const news: Collection = {
    name: "news",
    folder: "src/content/news",
    i18n: true,
    create: true,
    delete: true,
    fields: [],
  };
  const custom: Collection = {
    name: "blog",
    folder: "src/content/blog",
    i18n: true,
    create: true,
    delete: true,
    previewPath: "{{locale}}/articles/{{slug}}",
    fields: [],
  };
  const cases = [
    {
      base: "https://foalk.co.jp/",
      col: company,
      slug: "index",
      locale: "ja",
      def: "ja",
      expected: "https://foalk.co.jp/",
    },
    {
      base: "https://foalk.co.jp",
      col: company,
      slug: "index",
      locale: "en",
      def: "ja",
      expected: "https://foalk.co.jp/en/",
    },
    {
      base: "https://foalk.co.jp",
      col: news,
      slug: "launch",
      locale: "en",
      def: "ja",
      expected: "https://foalk.co.jp/en/news/launch/",
    },
    {
      base: "https://foalk.co.jp",
      col: custom,
      slug: "post-1",
      locale: "ja",
      def: "ja",
      expected: "https://foalk.co.jp/ja/articles/post-1",
    },
    {
      base: "",
      col: company,
      slug: "index",
      locale: "ja",
      def: "ja",
      expected: null,
    },
  ] as const;

  for (const c of cases) {
    assertEquals(buildEntryPublicUrl(c.base, c.col, c.slug, c.locale, c.def), c.expected);
  }
});

test("sanitizeSlugInput normalizes ASCII slugs and strips invalid chars", () => {
  const cases = [
    { raw: "  Hello World!! ", expected: "hello-world" },
    { raw: "FOALK_Launch--2026", expected: "foalk_launch-2026" },
    { raw: "日本語のみ", expected: "" },
    { raw: "---edge---", expected: "edge" },
  ] as const;

  for (const c of cases) {
    assertEquals(sanitizeSlugInput(c.raw), c.expected);
  }
});

test("generateDefaultSlug formats local date with sanitized 6-char suffix", () => {
  const d = new Date(2026, 0, 5); // 2026-01-05 local
  assertEquals(generateDefaultSlug(d, "A1B2C3D4"), "2026-01-05-a1b2c3");
  assertEquals(generateDefaultSlug(d, "x!y@z"), "2026-01-05-xyz");
  assertEquals(generateDefaultSlug(d, ""), "2026-01-05");
});

test("shareDuplicateFields copies the shared fields into the other locales", () => {
  const fields: readonly Field[] = [
    { name: "date", widget: "datetime", required: true, i18n: "duplicate" },
    { name: "tags", widget: "list", required: false, i18n: "duplicate" },
    { name: "title", widget: "string", required: true, i18n: "translate" },
  ];
  const ja: Record<string, unknown> = { date: "2026-12-23", title: "日本語" };
  const en: Record<string, unknown> = { date: "2026-01-01", tags: ["kept"], title: "English" };

  shareDuplicateFields(fields, { ja, en }, "ja");

  assertEquals(en, { date: "2026-12-23", tags: ["kept"], title: "English" });
  assertEquals(ja, { date: "2026-12-23", title: "日本語" });
});

test("shareDuplicateFields gives each locale its own copy of a list", () => {
  const fields: readonly Field[] = [{ name: "tags", widget: "list", required: false, i18n: "duplicate" }];
  const ja: Record<string, unknown> = { tags: ["a"] };
  const en: Record<string, unknown> = {};

  shareDuplicateFields(fields, { ja, en }, "ja");
  (ja.tags as string[]).push("b");

  assertEquals(en.tags, ["a"]);
});

const authors = [{ id: "hanako", name: "山田 花子" }, { id: "taro", name: "Taro" }];

test("authorIds keeps only a list's strings", () => {
  const cases = [
    { value: ["hanako", "taro"], expected: ["hanako", "taro"] },
    { value: ["hanako", 1, null], expected: ["hanako"] },
    { value: "hanako", expected: [] },
    { value: undefined, expected: [] },
  ];
  for (const c of cases) assertEquals(authorIds(c.value), c.expected);
});

test("authorName falls back to the ID of someone no longer listed", () => {
  assertEquals(authorName(authors, "hanako"), "山田 花子");
  assertEquals(authorName(authors, "jiro"), "jiro");
});

test("newEntryDoc names the writer in authors fields only", () => {
  const fields: readonly Field[] = [
    { name: "title", widget: "string", required: true },
    { name: "by", widget: "authors", required: false },
  ];
  const cases = [
    { me: "taro", expected: { by: ["taro"] } },
    { me: "", expected: {} },
    { me: "jiro", expected: {} },
  ];
  for (const c of cases) assertEquals(newEntryDoc(fields, authors, c.me), c.expected);
});

test("wrapSelection wraps selection or inserts placeholder", () => {
  const cases = [
    {
      text: "Hello world",
      start: 6,
      end: 11,
      before: "**",
      after: "**",
      placeholder: "bold",
      expected: { value: "Hello **world**", cursor: 13 },
    },
    {
      text: "Hello ",
      start: 6,
      end: 6,
      before: "`",
      after: "`",
      placeholder: "code",
      expected: { value: "Hello `code`", cursor: 11 },
    },
  ] as const;

  for (const c of cases) {
    const actual = wrapSelection(c.text, c.start, c.end, c.before, c.after, c.placeholder);

    assertEquals(actual, c.expected);
  }
});

test("countChars counts Unicode code points accurately", () => {
  assertEquals(countChars("FOALK 日本語🚀"), 10);
});

test("entryFile writes an entry as a Markdown file", () => {
  const doc = { title: 'A "quoted": title', date: "2026-12-26", authors: ["ann"], left: undefined, body: "Text\n\n" };

  assertEquals(
    entryFile(doc),
    '---\ntitle: "A \\"quoted\\": title"\ndate: "2026-12-26"\nauthors: ["ann"]\n---\n\nText\n',
  );
});

test("drawnAs leaves the page's language only for Chinese and Korean", () => {
  const cases = [
    { locale: "zh", expected: "zh" },
    { locale: "zh-Hant", expected: "zh-Hant" },
    { locale: "zh_CN", expected: "zh-CN" },
    { locale: "ko", expected: "ko" },
    { locale: "kok", expected: "ja" }, // Konkani
    { locale: "en", expected: "ja" },
    { locale: "jp", expected: "ja" }, // a folder's name, not a language
    { locale: "default", expected: "ja" },
    { locale: "", expected: "ja" },
  ];
  for (const { locale, expected } of cases) assertEquals(drawnAs(locale, "ja"), expected, locale);
});

test("openingLocale keeps the language that was chosen, unless the entry has neither it nor the main one", () => {
  const locales = ["ja", "en", "zh"];
  const cases = [
    { chosen: "ja", held: ["ja", "zh"], expected: "ja" },
    { chosen: "en", held: ["ja"], expected: "en" }, // to translate it
    { chosen: "ja", held: ["zh"], expected: "zh" },
    { chosen: "en", held: ["zh"], expected: "zh" },
    { chosen: "ja", held: [], expected: "ja" },
  ];
  for (const c of cases) {
    assertEquals(openingLocale(c.chosen, locales, c.held), c.expected, `${c.chosen} of ${c.held.join()}`);
  }
});

test("withDrafts marks the drafts, and lists what is not on the site first", () => {
  const entries: readonly EntrySummary[] = [{ slug: "a", summary: "A" }, { slug: "b", summary: "B" }];
  const drafts = new Map<string, Locales>([["b", { ja: { title: "B again" } }], ["c", { ja: { title: "" }, en: { title: "C" } }], ["d", {}]]);

  assertEquals(withDrafts(entries, drafts), [
    { slug: "c", summary: "C", locales: ["ja", "en"], hasDraft: true },
    { slug: "d", summary: "d", locales: [], hasDraft: true },
    { slug: "a", summary: "A", hasDraft: false },
    { slug: "b", summary: "B", hasDraft: true },
  ]);
});
