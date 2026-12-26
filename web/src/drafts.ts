import { isRecord } from "./logic.ts";

/** What is written of an entry, by locale. */
export type Locales = Readonly<Record<string, Readonly<Record<string, unknown>>>>;

/**
 * What is written and not published, kept in this browser: nothing of it is
 * sent anywhere until it is published.
 */
export class Drafts {
  readonly #storage: Storage;
  readonly #prefix: string;

  /** `site` keeps apart the sites that are edited at one address, one after the other. */
  constructor(storage: Storage, site: string) {
    this.#storage = storage;
    this.#prefix = `udonecms:draft:${site}/`;
  }

  /** The draft of an entry; {} if it has none. */
  get(collection: string, slug: string): Locales {
    return this.#read(this.#key(collection, slug));
  }

  /** The drafts of a collection, by slug. */
  of(collection: string): ReadonlyMap<string, Locales> {
    const prefix = this.#key(collection, "");
    const found = new Map<string, Locales>();
    for (const key of Object.keys(this.#storage)) {
      if (key.startsWith(prefix)) found.set(key.slice(prefix.length), this.#read(key));
    }
    return found;
  }

  /** Keeps the locales in place of the draft; {} removes it. Throws if the browser has no room. */
  set(collection: string, slug: string, locales: Locales): void {
    const key = this.#key(collection, slug);
    if (Object.keys(locales).length === 0) this.#storage.removeItem(key);
    else this.#storage.setItem(key, JSON.stringify(locales));
  }

  #key(collection: string, slug: string): string {
    return `${this.#prefix}${collection}/${slug}`;
  }

  #read(key: string): Locales {
    let parsed: unknown;
    try {
      parsed = JSON.parse(this.#storage.getItem(key) ?? "{}");
    } catch {
      return {}; // reason: one that is damaged must not keep the others from being opened
    }
    if (!isRecord(parsed)) return {};
    return Object.fromEntries(
      Object.entries(parsed).filter((entry): entry is [string, Record<string, unknown>] => isRecord(entry[1])),
    );
  }
}

/** The locales without one of them. */
export function without(locales: Locales, locale: string): Locales {
  return Object.fromEntries(Object.entries(locales).filter(([name]) => name !== locale));
}
