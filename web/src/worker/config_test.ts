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

test("shares fields by YAML merge keys", () => {
  const { collections: [posts] } = parseConfig(`
shared: &title { name: title, label: Title }
collections: [{ name: a, folder: a, fields: [{ <<: *title, label: Heading }] }]
`);

  assertEquals([posts?.fields[0]?.name, posts?.fields[0]?.label], ["title", "Heading"]);
});

test("refuses a widget the editor does not have", () => {
  assertThrows(
    () => parseConfig("collections: [{ name: a, folder: a, fields: [{ name: b, widget: map }] }]"),
    "unsupported widget map",
  );
});

test("reads yes and no as `udonecms serve` does", () => {
  const { collections: [closed, open] } = parseConfig(`
collections:
  - { name: a, folder: a, i18n: yes, create: No, delete: no, fields: [{ name: b, required: OFF }] }
  - { name: b, folder: b, i18n: off, create: on, delete: y, fields: [{ name: b, required: }] }
`);

  assertEquals([closed?.i18n, closed?.create, closed?.delete, closed?.fields[0]?.required], [true, false, false, false]);
  assertEquals([open?.i18n, open?.create, open?.delete, open?.fields[0]?.required], [false, true, true, true]);
});

test("refuses a switch that is neither on nor off", () => {
  assertThrows(
    () => parseConfig("collections: [{ name: a, folder: a, delete: never }]"),
    "delete of collection a is neither true nor false",
  );
});
