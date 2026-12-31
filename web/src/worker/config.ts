import { parse } from "yaml";
import { isRecord } from "./json.ts";
import type { Collection, Field, FieldWidget, Schema } from "../types.ts";

/** Where a site says what is edited. */
export const configPath = "admin/config.yml";

const widgets: readonly FieldWidget[] = [
  "authors", "string", "text", "markdown", "datetime", "image",
  "select", "boolean", "number", "object", "list",
];

/** Reads of a config.yml what the editor and this Worker use, as internal/schema does for `udonecms serve`. */
export function parseConfig(text: string): Schema {
  const raw: unknown = parse(text, { merge: true });
  if (!isRecord(raw)) throw new Error(`${configPath}: not a mapping`);
  const i18n = isRecord(raw.i18n) ? raw.i18n : {};
  const locales = list(i18n.locales).map(String);
  const authors = list(raw.authors).filter(isRecord).map((author) => {
    const id = required(author, "id", "an author");
    return { id, name: string(author.name) ?? id };
  });
  const authorIds = authors.map((author) => author.id);
  return {
    i18n: { locales, defaultLocale: string(i18n.default_locale) ?? locales[0] },
    siteUrl: string(raw.site_url),
    mediaFolder: string(raw.media_folder),
    publicFolder: string(raw.public_folder),
    authors,
    collections: list(raw.collections).filter(isRecord).map((collection) => toCollection(collection, authorIds)),
  };
}

function toCollection(raw: Record<string, unknown>, authorIds: readonly string[]): Collection {
  const name = required(raw, "name", "a collection");
  return {
    name,
    label: string(raw.label),
    folder: required(raw, "folder", `collection ${name}`),
    i18n: boolean(raw, "i18n", false, `collection ${name}`),
    create: boolean(raw, "create", true, `collection ${name}`),
    delete: boolean(raw, "delete", true, `collection ${name}`),
    previewPath: string(raw.preview_path),
    draftPath: string(raw.draft_path),
    summary: string(raw.summary),
    fields: toFields(raw.fields, authorIds),
  };
}

function toFields(raw: unknown, authorIds: readonly string[]): Field[] {
  return list(raw).filter(isRecord).map((field) => {
    const name = required(field, "name", "a field");
    const named = string(field.widget) ?? "string";
    const widget = widgets.find((known) => known === named);
    if (widget === undefined) throw new Error(`${configPath}: field ${name} has unsupported widget ${named}`);
    return {
      name,
      label: string(field.label),
      widget,
      required: boolean(field, "required", true, `field ${name}`),
      hint: string(field.hint),
      i18n: typeof field.i18n === "boolean" ? (field.i18n ? "translate" : "none") : string(field.i18n),
      timeFormat: typeof field.time_format === "boolean" ? field.time_format : string(field.time_format),
      summary: string(field.summary),
      options: widget === "authors" ? authorIds : options(field.options),
      fields: toFields(field.fields, authorIds),
    };
  });
}

function options(raw: unknown): string[] {
  return list(raw).map((option) => isRecord(option) ? option.value : option).filter((value) => typeof value === "string");
}

function list(value: unknown): readonly unknown[] {
  return Array.isArray(value) ? value : [];
}

function string(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() !== "" ? value.trim() : undefined;
}

/** Reads yes and no as `udonecms serve` does, and refuses what is neither: `delete: no` must not allow it. */
function boolean(raw: Record<string, unknown>, key: string, unset: boolean, of: string): boolean {
  const value = raw[key];
  switch (typeof value === "string" ? value.toLowerCase() : value) {
    case undefined: case null: return unset;
    case true: case "y": case "yes": case "on": return true;
    case false: case "n": case "no": case "off": return false;
    default: throw new Error(`${configPath}: ${key} of ${of} is neither true nor false`);
  }
}

function required(raw: Record<string, unknown>, key: string, of: string): string {
  const value = string(raw[key]);
  if (value === undefined) throw new Error(`${configPath}: ${of} has no ${key}`);
  return value;
}
