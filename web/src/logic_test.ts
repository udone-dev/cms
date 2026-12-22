import { assertEquals, assertRejects } from "@std/assert";
import {
  ApiClient,
  ApiError,
  base64urlToBytes,
  bytesToBase64url,
  computeSyncedScrollTop,
  countChars,
  estimateReadingMinutes,
  extractMarkdownHeadings,
  filterEntries,
  getCollectionLocales,
  getLocaleStatus,
  insertAtCursor,
  normalizeDateInput,
  renderMarkdownPreview,
  renderSummaryTemplate,
  syncDuplicateFields,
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

Deno.test("base64url helpers round-trip arbitrary bytes", () => {
  const input = new Uint8Array([0, 1, 250, 251, 252, 253, 254, 255]);

  const encoded = bytesToBase64url(input);
  const decoded = base64urlToBytes(encoded);

  assertEquals(decoded, input);
});

Deno.test("renderSummaryTemplate formats fields and falls back when empty", () => {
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

Deno.test("normalizeDateInput formats date-only picker values", () => {
  const cases = [
    { value: "2026.11.12", dateOnly: true, expected: "2026-11-12" },
    { value: "2026/12/05", dateOnly: true, expected: "2026-12-05" },
    { value: "2026-12-23T10:30:00Z", dateOnly: true, expected: "2026-12-23" },
    { value: "2026-12-23T10:30", dateOnly: false, expected: "2026-12-23T10:30" },
    { value: null, dateOnly: true, expected: "" },
  ] as const;

  for (const c of cases) {
    const actual = normalizeDateInput(c.value, c.dateOnly);

    assertEquals(actual, c.expected);
  }
});

Deno.test("getCollectionLocales orders default locale first", () => {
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

Deno.test("renderMarkdownPreview escapes HTML across paragraphs, headings, and lists", () => {
  const raw = [
    "# Title <script>alert(1)</script>",
    "<script>alert(1)</script> **bold** *italic* ~~old~~ `**code**` [site](https://foalk.co.jp)",
    "![logo](/uploads/logo.png)",
    "> Quote line",
    "- First\n- Second",
    "1. One\n2. Two",
    "---",
  ].join("\n\n");

  const html = renderMarkdownPreview(raw);

  assertEquals(
    html,
    '<h1 data-line="0">Title &lt;script&gt;alert(1)&lt;/script&gt;</h1><p data-line="2">&lt;script&gt;alert(1)&lt;/script&gt; <strong>bold</strong> <em>italic</em> <del>old</del> <code>**code**</code> <a href="https://foalk.co.jp" target="_blank" rel="noopener">site</a></p><p data-line="4"><img src="/uploads/logo.png" alt="logo" /></p><blockquote data-line="6">Quote line</blockquote><ul data-line="8"><li>First</li><li>Second</li></ul><ol data-line="11"><li>One</li><li>Two</li></ol><hr data-line="14" />',
  );
});

Deno.test("renderMarkdownPreview renders fenced code blocks with optional filenames", () => {
  const raw = [
    "```ts:app.ts",
    "const x = '<tag>'; // **not bold**",
    "```",
    "",
    "```",
    "plain",
    "```",
  ].join("\n");

  const html = renderMarkdownPreview(raw);

  assertEquals(
    html,
    '<div class="md-code-block" data-line="0"><div class="md-code-filename">app.ts</div><pre><code>const x = \'&lt;tag&gt;\'; // **not bold**</code></pre></div><div class="md-code-block" data-line="4"><pre><code>plain</code></pre></div>',
  );
});

Deno.test("renderMarkdownPreview renders Zenn message, alert, and details containers", () => {
  const raw = [
    ":::message",
    "Info note",
    ":::",
    "",
    ":::message alert",
    "Warning note",
    ":::",
    "",
    ":::details More <b>info</b>",
    "Hidden body",
    ":::",
  ].join("\n");

  const html = renderMarkdownPreview(raw);

  assertEquals(
    html,
    '<aside class="md-callout md-callout-info" data-line="0"><p data-line="1">Info note</p></aside><aside class="md-callout md-callout-alert" data-line="4"><p data-line="5">Warning note</p></aside><details class="md-details" data-line="8"><summary>More &lt;b&gt;info&lt;/b&gt;</summary><div class="md-details-body"><p data-line="9">Hidden body</p></div></details>',
  );
});

Deno.test("renderMarkdownPreview renders pipe tables with escaped cells", () => {
  const raw = [
    "| Name | Role |",
    "| --- | --- |",
    "| Alice | **Admin** |",
    "| <Bob> | Editor |",
  ].join("\n");

  const html = renderMarkdownPreview(raw);

  assertEquals(
    html,
    '<div class="md-table-wrap" data-line="0"><table class="md-table"><thead><tr><th>Name</th><th>Role</th></tr></thead><tbody><tr><td>Alice</td><td><strong>Admin</strong></td></tr><tr><td>&lt;Bob&gt;</td><td>Editor</td></tr></tbody></table></div>',
  );
});

Deno.test("extractMarkdownHeadings collects headings and ignores fenced code blocks", () => {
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

Deno.test("estimateReadingMinutes computes reading duration from character count", () => {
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

Deno.test("computeSyncedScrollTop maps source scroll ratio and handles non-scrollable panes", () => {
  const cases = [
    {
      scrollTop: 0,
      srcH: 1000,
      srcC: 400,
      dstH: 1600,
      dstC: 400,
      expected: 0,
    },
    {
      scrollTop: 300,
      srcH: 1000,
      srcC: 400,
      dstH: 1600,
      dstC: 400,
      expected: 600,
    },
    {
      scrollTop: 600,
      srcH: 1000,
      srcC: 400,
      dstH: 1600,
      dstC: 400,
      expected: 1200,
    },
    {
      scrollTop: 100,
      srcH: 400,
      srcC: 400,
      dstH: 1600,
      dstC: 400,
      expected: 0,
    },
  ] as const;

  for (const c of cases) {
    const actual = computeSyncedScrollTop(c.scrollTop, c.srcH, c.srcC, c.dstH, c.dstC);

    assertEquals(actual, c.expected);
  }
});

Deno.test("ApiClient omits CSRF header on GET requests", async () => {
  const transport = new FakeTransport([{ ok: true, status: 200, text: '{"ok":true}' }]);
  const client = new ApiClient(transport);

  const res = await client.requestJSON<{ ok: boolean }>("/api/health");

  assertEquals(res, { ok: true });
  assertEquals(transport.requests[0]?.csrfHeader, null);
});

Deno.test("ApiClient attaches CSRF header on mutating requests", async () => {
  const transport = new FakeTransport([{ ok: true, status: 200, text: '{"ok":true}' }]);
  const client = new ApiClient(transport);

  await client.requestJSON<{ ok: boolean }>("/api/auth/logout", { method: "POST" });

  assertEquals(transport.requests[0]?.csrfHeader, "udone-cms");
});

Deno.test("ApiClient throws ApiError with status and message on non-2xx JSON response", async () => {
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

Deno.test("ApiClient falls back to raw text when error body is not JSON", async () => {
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

Deno.test("filterEntries matches summary, slug, and drafts-only flag", () => {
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

Deno.test("insertAtCursor inserts and replaces text with updated caret position", () => {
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

Deno.test("getLocaleStatus prioritizes draft over published and defaults to missing", () => {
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

Deno.test("syncDuplicateFields copies duplicate fields without mutating inputs", () => {
  const fields: readonly Field[] = [
    { name: "date", widget: "datetime", required: true, i18n: "duplicate" },
    { name: "title", widget: "string", required: true, i18n: "translate" },
  ];
  const input = {
    ja: { date: "2026-12-23", title: "日本語" },
    en: { date: "2026-01-01", title: "English" },
  };

  const synced = syncDuplicateFields(fields, input, "ja");

  assertEquals(synced.en?.date, "2026-12-23");
  assertEquals(synced.en?.title, "English");
  assertEquals(input.en.date, "2026-01-01");
});

Deno.test("wrapSelection wraps selection or inserts placeholder", () => {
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

Deno.test("countChars counts Unicode code points accurately", () => {
  assertEquals(countChars("FOALK 日本語🚀"), 10);
});
