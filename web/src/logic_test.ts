import { assertEquals, assertRejects } from "@std/assert";
import {
  ApiClient,
  ApiError,
  base64urlToBytes,
  bytesToBase64url,
  getCollectionLocales,
  normalizeDateInput,
  renderMarkdownPreview,
  renderSummaryTemplate,
  type Transport,
  type TransportResponse,
} from "./logic.ts";
import type { Collection, Schema } from "./types.ts";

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

Deno.test("renderMarkdownPreview escapes HTML and renders basic formatting", () => {
  const raw = "# Title\n\n<script>alert(1)</script> **bold** [site](https://foalk.co.jp)";

  const html = renderMarkdownPreview(raw);

  assertEquals(
    html,
    '<p><h1>Title</h1></p><p>&lt;script&gt;alert(1)&lt;/script&gt; <strong>bold</strong> <a href="https://foalk.co.jp" target="_blank" rel="noopener">site</a></p>',
  );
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
