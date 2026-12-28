import { parse } from "yaml";
import { isRecord } from "./json.ts";
import type { Collection, Field, FieldWidget, Schema } from "../types.ts";

/** Where a site says what is edited. */
export const configPath = "admin/config.yml";

const widgets: readonly FieldWidget[] = [
  "authors", "string", "text", "markdown", "datetime", "image",
  "select", "boolean", "number", "object", "list",
];

/** Reads a config.yml as internal/schema does for `udonecms serve`. */
export function parseConfig(text: string): Schema {
  const raw: unknown = parse(text);
  if (!isRecord(raw)) throw new Error(`${configPath}: not a mapping`);
  const i18n = isRecord(raw.i18n) ? raw.i18n : {};
  const locales = list(i18n.locales).map(String);
  const authors = list(raw.authors).filter(isRecord).map((author) => {
    const id = required(author, "id", "an author");
    return { id, name: string(author.name) ?? id };
  });
  const authorIds = authors.map((author) => author.id);
  return {
    i18n: { structure: string(i18n.structure), locales, defaultLocale: string(i18n.default_locale) ?? locales[0] },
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
    labelSingular: string(raw.label_singular),
    folder: required(raw, "folder", `collection ${name}`),
    i18n: raw.i18n === true,
    create: raw.create !== false,
    delete: raw.delete !== false,
    slug: string(raw.slug),
    previewPath: string(raw.preview_path),
    draftPath: string(raw.draft_path),
    summary: string(raw.summary),
    sortableFields: list(raw.sortable_fields).map(String),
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
      required: field.required !== false,
      hint: string(field.hint),
      default: field.default,
      i18n: typeof field.i18n === "boolean" ? (field.i18n ? "translate" : "none") : string(field.i18n),
      format: string(field.format),
      dateFormat: string(field.date_format),
      timeFormat: typeof field.time_format === "boolean" ? field.time_format : string(field.time_format),
      pickerUtc: field.picker_utc === true,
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

function required(raw: Record<string, unknown>, key: string, of: string): string {
  const value = string(raw[key]);
  if (value === undefined) throw new Error(`${configPath}: ${of} has no ${key}`);
  return value;
}
