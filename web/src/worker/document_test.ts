import { test } from "udone:test";
import { assertEquals, assertThrows } from "../test_assert.ts";
import type { Field } from "../types.ts";
import { formatDocument, parseDocument } from "./document.ts";

const field = (name: string): Field => ({ name, widget: "string", required: false });

test("writes a file as udonecms serve does", () => {
  const file = formatDocument({ body: "本文\n", extra: 1, date: "2026-12-23", title: "題", gone: null }, [
    field("title"),
    field("date"),
    field("body"),
  ]);

  assertEquals(file, '---\ntitle: 題\ndate: "2026-12-23"\nextra: 1\n---\n\n本文\n');
});

test("reads what it wrote, whatever the text looks like", () => {
  const fields = {
    title: "a: b # c",
    answer: "yes",
    number: "007",
    lines: "one\n\ntwo",
    long: "長い文章 ".repeat(40).trim(),
    list: ["no", "- x"],
    body: "---\nnot front matter\n---",
  };

  assertEquals(parseDocument(formatDocument(fields, [])), fields);
});

test("reads a file with Windows line ends, and a date without quotes as text", () => {
  assertEquals(parseDocument("---\r\ndate: 2026-12-23\r\n---\r\n\r\nx\r\n"), { date: "2026-12-23", body: "x" });
});

test("refuses front matter with no end", () => {
  assertThrows(() => parseDocument("---\ntitle: x\n"), "no end");
});
