import { test } from "udone:test";
import { assertEquals, assertThrows } from "../test_assert.ts";
import { parseConfig } from "./config.ts";

test("fills in what a config leaves out", () => {
  const { i18n, collections: [posts] } = parseConfig(`
i18n: { locales: [ja, en] }
authors: [{ id: ann }]
collections:
  - name: posts
    folder: posts
    fields:
      - { name: title, i18n: true }
      - { name: by, widget: authors, required: false }
`);

  assertEquals(i18n?.defaultLocale, "ja");
  assertEquals([posts?.create, posts?.delete, posts?.i18n], [true, true, false]);
  assertEquals(posts?.fields.map((f) => [f.widget, f.required, f.i18n, f.options]), [
    ["string", true, "translate", []],
    ["authors", false, undefined, ["ann"]],
  ]);
});

test("refuses a widget the editor does not have", () => {
  assertThrows(
    () => parseConfig("collections: [{ name: a, folder: a, fields: [{ name: b, widget: map }] }]"),
    "unsupported widget map",
  );
});
