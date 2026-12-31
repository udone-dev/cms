import { isRecord } from "./logic.ts";
import type { SharedDraft } from "./types.ts";

/** What is written of an entry, by locale. */
export type Locales = Readonly<Record<string, Readonly<Record<string, unknown>>>>;

/**
 * What is written and not published, kept in this browser: nothing of it is
 * sent anywhere until it is published or shared.
 */
export class Drafts {
  readonly #storage: Storage;
  readonly #prefix: string;
  readonly #fromPrefix: string;
  readonly #sharedPrefix: string;

  /** `site` keeps apart the sites that are edited at one address, one after the other. */
  constructor(storage: Storage, site: string) {
    this.#storage = storage;
    this.#prefix = `udonecms:draft:${site}/`;
    this.#fromPrefix = `udonecms:draft-from:${site}/`;
    this.#sharedPrefix = `udonecms:draft-shared:${site}/`;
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

  /** The versions of the entry that its draft was begun from, by locale; "" is that there was none. */
  from(collection: string, slug: string): Readonly<Record<string, string>> {
    const found = this.#parse(`${this.#fromPrefix}${collection}/${slug}`);
    return Object.fromEntries(Object.entries(found).filter((entry): entry is [string, string] => typeof entry[1] === "string"));
  }

  /**
   * Keeps the locales in place of the draft, begun from these versions; {}
   * removes it. Throws if the browser has no room.
   */
  set(collection: string, slug: string, locales: Locales, from: Readonly<Record<string, string>>): void {
    const key = this.#key(collection, slug);
    const fromKey = `${this.#fromPrefix}${collection}/${slug}`;
    if (Object.keys(locales).length === 0) {
      this.#storage.removeItem(key);
      this.#storage.removeItem(fromKey);
      this.#storage.removeItem(this.#sharedKey(collection, slug));
      return;
    }
    const draft = JSON.stringify(locales);
    const begun = JSON.stringify(Object.fromEntries(Object.entries(from).filter(([locale]) => locale in locales)));
    if (draft === this.#storage.getItem(key) && begun === this.#storage.getItem(fromKey)) return;
    const link = this.#link(collection, slug);
    if (link?.same) this.#setLink(collection, slug, { ...link, same: false, mine: true });
    this.#storage.setItem(key, draft);
    this.#storage.setItem(fromKey, begun);
  }

  /**
   * Brings the draft of an entry to the one that is shared, or null for none,
   * unless something is written here that was not shared. What was only taken
   * from others goes when they end it; what was written here stays.
   */
  follow(collection: string, slug: string, shared: SharedDraft | null): void {
    const link = this.#link(collection, slug);
    if (shared === null) {
      if (link?.same && !link.mine) this.set(collection, slug, {}, {});
      this.#storage.removeItem(this.#sharedKey(collection, slug));
      return;
    }
    const written = this.#storage.getItem(this.#key(collection, slug)) !== null;
    if (link?.id === shared.id || (written && !link?.same)) return;
    this.set(collection, slug, shared.locales, shared.from);
    this.#setLink(collection, slug, { id: shared.id, same: true, mine: false });
  }

  /** Notes that the draft here is to take the place of this one, or is this one. */
  onto(collection: string, slug: string, shared: SharedDraft): void {
    const same = JSON.stringify(this.get(collection, slug)) === JSON.stringify(shared.locales);
    this.#setLink(collection, slug, { id: shared.id, same, mine: true });
  }

  /** How the draft here is to the one that is shared: the same, with changes to share, or begun from another. */
  beside(collection: string, slug: string, shared: SharedDraft): "same" | "ahead" | "apart" {
    const link = this.#link(collection, slug);
    if (link?.id !== shared.id) return "apart";
    return link.same ? "same" : "ahead";
  }

  #link(collection: string, slug: string): Link | null {
    const { id, same, mine } = this.#parse(this.#sharedKey(collection, slug));
    return typeof id === "string" ? { id, same: same === true, mine: mine === true } : null;
  }

  #setLink(collection: string, slug: string, link: Link): void {
    this.#storage.setItem(this.#sharedKey(collection, slug), JSON.stringify(link));
  }

  #sharedKey(collection: string, slug: string): string {
    return `${this.#sharedPrefix}${collection}/${slug}`;
  }

  #key(collection: string, slug: string): string {
    return `${this.#prefix}${collection}/${slug}`;
  }

  #read(key: string): Locales {
    return Object.fromEntries(
      Object.entries(this.#parse(key)).filter((entry): entry is [string, Record<string, unknown>] => isRecord(entry[1])),
    );
  }

  #parse(key: string): Record<string, unknown> {
    try {
      const parsed: unknown = JSON.parse(this.#storage.getItem(key) ?? "{}");
      return isRecord(parsed) ? parsed : {};
    } catch {
      return {}; // reason: one that is damaged must not keep the others from being opened
    }
  }
}

/** Of a draft, which shared one it goes with. */
interface Link {
  readonly id: string;
  /** Whether nothing was written since. */
  readonly same: boolean;
  /** Whether it was written here, at least in part. */
  readonly mine: boolean;
}

/** The locales without one of them. */
export function without(locales: Locales, locale: string): Locales {
  return Object.fromEntries(Object.entries(locales).filter(([name]) => name !== locale));
}
