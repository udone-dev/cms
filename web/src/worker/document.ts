import { parse, stringify } from "yaml";
import { isRecord } from "./json.ts";
import type { Field } from "../types.ts";

/** The fields of an entry in one language; its text is `body`. */
export type Fields = Readonly<Record<string, unknown>>;

/** Reads a Markdown file with YAML front matter. */
export function parseDocument(file: string): Fields {
  const text = file.replaceAll("\r\n", "\n");
  if (!text.startsWith("---\n")) return { body: text.trim() };
  const end = `${text}\n`.indexOf("\n---\n", 3);
  if (end < 0) throw new Error("the front matter has no end");
  const fields: unknown = parse(text.slice(4, end + 1), { merge: true }) ?? {};
  if (!isRecord(fields)) throw new Error("the front matter is not a mapping");
  return { ...fields, body: text.slice(end + 5).trim() };
}

/** Writes a file with its fields in the order `udonecms serve` has them. */
export function formatDocument(fields: Fields, schema: readonly Field[]): string {
  const { body, ...rest } = fields;
  const front = ordered(rest, schema);
  // YAML 1.1 quotes what older parsers take for a date or a boolean.
  const yaml = Object.keys(front).length === 0
    ? ""
    : stringify(front, { version: "1.1", lineWidth: 0, blockQuote: "literal" });
  const text = typeof body === "string" ? body.trim() : "";
  return `---\n${yaml}---\n${text === "" ? "" : `\n${text}\n`}`;
}

/** The fields in the config's order, then any others by name. */
function ordered(fields: Fields, schema: readonly Field[]): Fields {
  const known = schema.map((field) => field.name);
  const others = Object.keys(fields).filter((name) => !known.includes(name)).sort();
  const out: Record<string, unknown> = {};
  for (const name of [...known, ...others]) {
    const value = fields[name];
    if (value === undefined || value === null) continue;
    out[name] = orderedValue(value, schema.find((field) => field.name === name)?.fields ?? []);
  }
  return out;
}

function orderedValue(value: unknown, schema: readonly Field[]): unknown {
  if (Array.isArray(value)) return value.map((item) => orderedValue(item, schema));
  return isRecord(value) ? ordered(value, schema) : value;
}
