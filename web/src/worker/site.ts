import type { Collection, EntryResponse, EntrySummary, SaveResult, Schema, SharedDraft } from "../types.ts";
import { configPath, parseConfig } from "./config.ts";
import { type Fields, formatDocument, parseDocument } from "./document.ts";
import { RequestError } from "./errors.ts";
import { isRecord } from "./json.ts";
import type { Branch, Change, Repository } from "./github.ts";

type Locales = Readonly<Record<string, Fields>>;
/** By language, which version of a file was read; "" is that there was none. */
export type Versions = Readonly<Record<string, string>>;

const slugPattern = /^[A-Za-z0-9][A-Za-z0-9_-]*$/;

/** The content of a site, as its config.yml describes it. */
export class Site {
  readonly #repository: Repository;
  readonly #writer: string;
  readonly schema: Schema;

  private constructor(repository: Repository, writer: string, schema: Schema) {
    this.#repository = repository;
    this.#writer = writer;
    this.schema = schema;
  }

  /** `writer` is the email address of whoever changes the site through this. */
  static async open(repository: Repository, writer: string): Promise<Site> {
    const config = (await repository.read([configPath])).files.get(configPath);
    if (!config) throw new RequestError(404, `the site has no ${configPath}`);
    return new Site(repository, writer, parseConfig(config));
  }

  async list(name: string): Promise<EntrySummary[]> {
    const collection = this.#collection(name);
    const locales = this.#locales(collection);
    const [{ files }, shared] = await Promise.all([
      this.#repository.read(locales.map((locale) => this.#folder(collection, locale))),
      this.#shared(name),
    ]);
    const slugs = locales.flatMap((locale) => {
      const prefix = `${this.#folder(collection, locale)}/`;
      return [...files.keys()].filter((path) => path.startsWith(prefix) && path.endsWith(".md"))
        .map((path) => path.slice(prefix.length, -".md".length));
    });
    const published = [...new Set(slugs)].map((slug) => {
      const present = locales.filter((locale) => files.has(this.#path(collection, locale, slug)));
      const [main = ""] = present; // the main language, or else the first it has
      const file = files.get(this.#path(collection, main, slug));
      const fields = typeof file === "string" ? readable(file) : {};
      return {
        slug,
        summary: summarize(collection.summary, fields, slug),
        date: typeof fields.date === "string" ? fields.date : "",
        locales: present,
        ...(shared.has(slug) ? { sharedBy: shared.get(slug)?.by } : {}),
      };
    }).sort((a, b) => b.date.localeCompare(a.date) || a.slug.localeCompare(b.slug));
    const added = [...shared].filter(([slug]) => !slugs.includes(slug))
      .map(([slug, { summary, by, from }]) => ({ slug, summary, locales: Object.keys(from), sharedBy: by }));
    return [...added, ...published];
  }

  async get(name: string, slug: string): Promise<EntryResponse> {
    const paths = this.#paths(this.#collection(name), slug);
    const [{ files }, shared] = await Promise.all([this.#entry(paths), this.#sharedOf(name, slug)]);
    const locales: Record<string, Fields> = {};
    const versions: Record<string, string> = {};
    for (const [locale, path] of paths) {
      const file = files.get(path);
      if (file === undefined) continue;
      locales[locale] = parseDocument(file);
      versions[locale] = await versionOf(file);
    }
    if (shared === undefined) {
      if (files.size === 0) throw new RequestError(404, `there is no entry ${slug}`);
      return { collection: name, slug, locales, versions };
    }
    const { head: id, by, from } = shared;
    const draft = await this.#entry(new Map([...paths].filter(([locale]) => locale in from)), id);
    const written = [...paths].flatMap(([locale, path]) => {
      const file = draft.files.get(path);
      return file === undefined ? [] : [[locale, parseDocument(file)]];
    });
    return { collection: name, slug, locales, versions, shared: { id, by, locales: Object.fromEntries(written), from } };
  }

  /**
   * Shares a draft of an entry, whether or not it could be published, in place
   * of the one whose ID is `known`; "" is that none is known. {} ends it.
   */
  async share(name: string, slug: string, locales: Locales, from: Versions, known: string): Promise<SharedDraft | null> {
    const collection = this.#collection(name);
    const paths = this.#paths(collection, slug);
    const shared = await this.#sharedOf(name, slug);
    if ((shared?.head ?? "") !== known) throw new RequestError(409, "someone else shared or ended a draft of this entry meanwhile");
    const branch = `${shelf(name)}${slug}`;
    if (Object.keys(locales).length === 0) {
      if (shared) await this.#repository.drop(branch, shared.head);
      return null;
    }
    const files = new Map<string, string>();
    const begun: Record<string, string> = {};
    for (const [locale, fields] of Object.entries(locales)) {
      const path = paths.get(locale);
      if (path === undefined) throw new RequestError(400, `${name} has no language ${locale}`);
      files.set(path, formatDocument(fields, collection.fields));
      begun[locale] = from[locale] ?? "";
    }
    const [first = {}] = Object.values(locales);
    const title = typeof first.title === "string" ? first.title : "";
    const id = await this.#repository.propose(branch, shared?.head ?? null, {
      headline: `cms(${name}): draft of ${slug}`,
      body: noteOf({ summary: title.replace(/\s+/g, " ").trim() || slug, from: begun, by: this.#writer }),
    }, files);
    return { id, by: this.#writer, locales, from: begun };
  }

  /** Writes over no version other than those in `from`; for a language not in it, over none. */
  async save(name: string, slug: string, locales: Locales, from: Versions, create: boolean): Promise<SaveResult> {
    const collection = this.#collection(name);
    const paths = this.#paths(collection, slug);
    if (create && !collection.create) throw new RequestError(403, `${name} takes no new entries`);
    const { head, files } = await this.#entry(paths);
    if (create && files.size > 0) throw new RequestError(409, `there is an entry ${slug} already`);
    const changes: Change[] = [];
    const versions: Record<string, string> = {};
    for (const [locale, fields] of Object.entries(locales)) {
      const path = paths.get(locale);
      if (path === undefined) throw new RequestError(400, `${name} has no language ${locale}`);
      validate(collection, fields);
      const file = formatDocument(fields, collection.fields);
      versions[locale] = await versionOf(file);
      const current = files.get(path);
      if (file === current) continue; // as when the answer to a publish was lost, and it is sent again
      if ((from[locale] ?? "") !== (current === undefined ? "" : await versionOf(current))) {
        throw new RequestError(409, "someone else published this entry meanwhile");
      }
      changes.push({ path, content: new TextEncoder().encode(file) });
    }
    return { ...await this.#commit(head, `cms(${name}): update ${slug}`, changes), versions };
  }

  async delete(name: string, slug: string): Promise<SaveResult> {
    const collection = this.#collection(name);
    if (!collection.delete) throw new RequestError(403, `entries of ${name} are not deleted here`);
    const { head, files } = await this.#repository.read([...this.#paths(collection, slug).values()]);
    if (files.size === 0) throw new RequestError(404, `there is no entry ${slug}`);
    const deleted = await this.#commit(head, `cms(${name}): delete ${slug}`, [...files.keys()].map((path) => ({ path, content: null })));
    try {
      const shared = await this.#sharedOf(name, slug);
      if (shared) await this.#repository.drop(`${shelf(name)}${slug}`, shared.head);
    } catch (err) {
      console.error(err); // the entry is deleted all the same, and its draft is in the list
    }
    return deleted;
  }

  /** The shared drafts of a collection, by slug. */
  async #shared(name: string): Promise<ReadonlyMap<string, Branch & Note>> {
    const branches = await this.#repository.branches(shelf(name));
    return new Map(branches.flatMap((branch) => {
      const note = readNote(branch.body);
      return note === null ? [] : [[branch.name, { ...branch, ...note }]];
    }));
  }

  async #sharedOf(name: string, slug: string): Promise<(Branch & Note) | undefined> {
    return (await this.#shared(name)).get(slug);
  }

  /** Adds an upload and returns where the site will have it. */
  async upload(filename: string, content: Uint8Array<ArrayBuffer>): Promise<string> {
    const [, stem = "", extension = ""] = /([^\\/]*?)(\.\w+)?$/.exec(filename) ?? [];
    const safe = stem.replace(/[^\w.-]+/g, "-").replace(/^[-.]+|[-.]+$/g, "") || "file"; // as of 写真.png
    // Of a name for its content: screenshots are all image.png.
    const name = `${safe}-${await digest(content, 4)}${extension}`;
    const path = this.#mediaPath(name);
    for (let tries = 1;; tries++) {
      const { head } = await this.#repository.read([configPath]);
      try {
        // The site needs the file only once an entry that uses it is published.
        await this.#commit(head, `cms(media): upload ${name} [skip ci]`, [{ path, content }]);
        break;
      } catch (err) {
        // Another commit at the same moment is no conflict for a new file.
        if (!(err instanceof RequestError) || err.status !== 409 || tries === 3) throw err;
      }
    }
    return `/${join(this.schema.publicFolder, name)}`;
  }

  async media(name: string): Promise<ArrayBuffer> {
    const content = /^[\w.-]+$/.test(name) ? await this.#repository.raw(this.#mediaPath(name)) : null;
    if (content === null) throw new RequestError(404, `there is no upload ${name}`);
    return content;
  }

  async #commit(head: string, headline: string, changes: readonly Change[]): Promise<SaveResult> {
    if (changes.length === 0) return {};
    // The commit is the app's; this is how Git and GitHub name a person beside it.
    const message = { headline, body: `Co-authored-by: ${this.#writer} <${this.#writer}>` };
    return { commit: (await this.#repository.commit(head, message, changes)).slice(0, 7), pushed: true };
  }

  /** The files of an entry. One that came in part would lose the rest when written back. */
  async #entry(
    paths: ReadonlyMap<string, string>,
    commit?: string,
  ): Promise<{ readonly head: string; readonly files: ReadonlyMap<string, string> }> {
    const { head, files } = await this.#repository.read([...paths.values()], commit);
    const whole = new Map<string, string>();
    for (const [path, file] of files) {
      if (file === null) throw new RequestError(413, `${path} is too long to edit here`);
      whole.set(path, file);
    }
    return { head, files: whole };
  }

  #collection(name: string): Collection {
    const found = this.schema.collections.find((collection) => collection.name === name);
    if (!found) throw new RequestError(404, `there is no collection ${name}`);
    return found;
  }

  /** The languages of a collection, the main one first. */
  #locales(collection: Collection): readonly string[] {
    const { locales = [], defaultLocale } = this.schema.i18n ?? {};
    if (!collection.i18n || locales.length === 0) return ["default"];
    return [...new Set([...(defaultLocale ? [defaultLocale] : []), ...locales])];
  }

  #folder(collection: Collection, locale: string): string {
    return collection.i18n && this.schema.i18n?.locales?.length ? join(collection.folder, locale) : join(collection.folder);
  }

  #path(collection: Collection, locale: string, slug: string): string {
    return `${this.#folder(collection, locale)}/${slug}.md`;
  }

  /** The files of an entry by language, there or not. */
  #paths(collection: Collection, slug: string): ReadonlyMap<string, string> {
    if (!slugPattern.test(slug)) throw new RequestError(400, `${slug} cannot name an entry`);
    return new Map(this.#locales(collection).map((locale) => [locale, this.#path(collection, locale, slug)]));
  }

  #mediaPath(name: string): string {
    if (this.schema.mediaFolder === undefined) throw new RequestError(403, "the site has no media_folder");
    return join(this.schema.mediaFolder, name);
  }
}

/** What the commit of a shared draft says of it. */
interface Note {
  readonly summary: string;
  readonly from: Versions;
  readonly by: string;
}

function noteOf({ summary, from, by }: Note): string {
  return `${summary}\n\nDraft-from: ${JSON.stringify(from)}\nCo-authored-by: ${by} <${by}>`;
}

/** Null if the commit is of something else. */
function readNote(body: string): Note | null {
  const [, summary = "", from = "", by = ""] = /^(.+)\n\nDraft-from: (\{.*\})\nCo-authored-by: (\S+) </.exec(body) ?? [];
  if (from === "") return null;
  let versions: unknown;
  try {
    versions = JSON.parse(from);
  } catch {
    return null; // reason: a branch that is not of this app must not keep the others from the list
  }
  if (!isRecord(versions)) return null;
  return { summary, by, from: Object.fromEntries(Object.entries(versions).map(([locale, version]) => [locale, String(version)])) };
}

/**
 * The folder of branches with the shared drafts of a collection. A branch goes
 * by its entry, so that an entry has one draft at most and Git tells which.
 */
function shelf(collection: string): string {
  // Of a name that Git may not take, by its bytes: a config may call a collection anything.
  const safe = encodeURIComponent(collection).replace(/[.~*!'()]/g, (c) => `%${c.charCodeAt(0).toString(16)}`);
  return `cms/${safe}/`;
}

function versionOf(file: string): Promise<string> {
  return digest(new TextEncoder().encode(file), 8);
}

async function digest(content: Uint8Array<ArrayBuffer>, length: number): Promise<string> {
  const bytes = new Uint8Array(await crypto.subtle.digest("SHA-256", content)).slice(0, length);
  return [...bytes].map((byte) => byte.toString(16).padStart(2, "0")).join("");
}

function join(...parts: readonly (string | undefined)[]): string {
  return parts.flatMap((part) => part?.split("/") ?? []).filter((part) => part !== "" && part !== ".").join("/");
}

/** One file with a mistake must not keep the others from the list. */
function readable(file: string): Fields {
  try {
    return parseDocument(file);
  } catch {
    // reason: opening the entry says what is wrong with it.
    return {};
  }
}

function summarize(template: string | undefined, fields: Fields, slug: string): string {
  const text = template?.replace(/\{\{\s*([\w.-]+)\s*\}\}/g, (_, key: string) => {
    const value = key === "slug" ? slug : fields[key];
    return value === undefined || value === null ? "" : String(value);
  }).trim();
  return text || slug;
}

function validate(collection: Collection, fields: Fields): void {
  for (const field of collection.fields) {
    const value = fields[field.name];
    const empty = value === undefined || value === null || value === "" || (Array.isArray(value) && value.length === 0);
    if (empty && field.required) throw new RequestError(400, `${field.label ?? field.name} is empty`);
    if (empty || field.widget !== "authors") continue;
    const authors: readonly unknown[] = field.options ?? [];
    if (!Array.isArray(value) || !value.every((id) => authors.includes(id))) {
      throw new RequestError(400, `${field.label ?? field.name} names someone who is not in the config's authors`);
    }
  }
}
