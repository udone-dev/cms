import { test } from "udone:test";
import { assertEquals } from "../test_assert.ts";
import { RequestError } from "./errors.ts";
import type { Branch, Change, Message, Repository, Snapshot } from "./github.ts";
import { answer } from "./index.ts";
import { isRecord } from "./json.ts";

const config = `
i18n: { locales: [ja, en], default_locale: ja }
media_folder: src/uploads
public_folder: /uploads
collections:
  - name: news
    folder: src/news
    i18n: true
    summary: "{{date}} {{title}}"
    fields: [{ name: title }, { name: date }, { name: body, widget: markdown, required: false }]
`;

/** A branch in memory. */
class FakeRepository implements Repository {
  readonly files: Map<string, string | null>;
  readonly messages: string[] = [];
  readonly bodies: string[] = [];
  /** The branches beside this one. */
  readonly proposed = new Map<string, { readonly head: string; readonly body: string; readonly files: ReadonlyMap<string, string | null> }>();
  proposals = 0;
  /** How many commits fail because another came first. */
  late = 0;

  constructor(files: Readonly<Record<string, string>> = {}) {
    this.files = new Map(Object.entries({ "admin/config.yml": config, ...files }));
  }

  read(paths: readonly string[], commit?: string): Promise<Snapshot> {
    const source = [...this.proposed.values()].find(({ head }) => head === commit)?.files ?? this.files;
    const files = [...source].filter(([file]) =>
      paths.some((path) => file === path || file.slice(0, file.lastIndexOf("/")) === path)
    );
    return Promise.resolve({ head: String(this.messages.length), files: new Map(files) });
  }

  raw(path: string): Promise<ArrayBuffer | null> {
    const file = this.files.get(path);
    return Promise.resolve(typeof file !== "string" ? null : new TextEncoder().encode(file).buffer);
  }

  recent(): Promise<never> {
    return Promise.reject(new Error("not asked for"));
  }

  checks(): Promise<never> {
    return Promise.reject(new Error("not asked for"));
  }

  branches(folder: string): Promise<readonly Branch[]> {
    return Promise.resolve([...this.proposed].filter(([name]) => name.startsWith(folder))
      .map(([name, { head, body }]) => ({ name: name.slice(folder.length), head, body })));
  }

  propose(branch: string, head: string | null, message: Message, files: ReadonlyMap<string, string>): Promise<string> {
    if ((this.proposed.get(branch)?.head ?? null) !== head) return Promise.reject(new Error("the branch is elsewhere"));
    const id = `draft-${++this.proposals}`;
    this.proposed.set(branch, { head: id, body: message.body, files: new Map([...this.files, ...files]) });
    return Promise.resolve(id);
  }

  drop(branch: string, head: string): Promise<void> {
    if (this.proposed.get(branch)?.head !== head) return Promise.reject(new Error("the branch is elsewhere"));
    this.proposed.delete(branch);
    return Promise.resolve();
  }

  commit(_head: string, message: Message, changes: readonly Change[]): Promise<string> {
    if (this.late-- > 0) return Promise.reject(new RequestError(409, "changed"));
    for (const { path, content } of changes) {
      if (content) this.files.set(path, new TextDecoder().decode(content));
      else this.files.delete(path);
    }
    this.messages.push(message.headline);
    this.bodies.push(message.body);
    return Promise.resolve("0123456789abcdef");
  }
}

const file = (title: string, date: string): string => `---\ntitle: ${title}\ndate: "${date}"\n---\n\ntext\n`;
const news = (): FakeRepository =>
  new FakeRepository({
    "src/news/ja/old.md": file("古い", "2026-01-01"),
    "src/news/ja/new.md": file("新しい", "2026-02-01"),
    "src/news/en/new.md": file("New", "2026-02-01"),
  });

async function ask(repository: Repository, method: string, path: string, body?: unknown): Promise<[number, unknown]> {
  const res = await answer(
    new Request(`https://cms.example/app/api/owner/site/${path}`, {
      method,
      headers: { "X-Requested-With": "udone-cms" },
      body: body instanceof FormData ? body : JSON.stringify(body),
    }),
    new Map([["owner/site", repository]]),
    "a@example.com",
  );
  return [res.status, await res.json()];
}

const fields = { title: "題", date: "2026-03-01", body: "text" };

test("lists the entries, the newest first", async () => {
  assertEquals(await ask(news(), "GET", "collections/news/entries"), [200, [
    { slug: "new", summary: "2026-02-01 新しい", date: "2026-02-01", locales: ["ja", "en"] },
    { slug: "old", summary: "2026-01-01 古い", date: "2026-01-01", locales: ["ja"] },
  ]]);
});

test("lists an entry without the main language by the first it has", async () => {
  const repository = news();
  repository.files.set("src/news/en/abroad.md", file("Abroad", "2026-03-01"));

  const [, entries] = await ask(repository, "GET", "collections/news/entries");

  assertEquals(Array.isArray(entries) && entries[0], {
    slug: "abroad",
    summary: "2026-03-01 Abroad",
    date: "2026-03-01",
    locales: ["en"],
  });
});

test("lists the others when one entry cannot be read", async () => {
  const repository = news();
  repository.files.set("src/news/ja/bad.md", "---\ntitle: x\n");

  const [, entries] = await ask(repository, "GET", "collections/news/entries");

  assertEquals(Array.isArray(entries) && entries.length, 3);
});

test("lists an entry too long to edit, and does not open it", async () => {
  const repository = news();
  repository.files.set("src/news/ja/old.md", null);

  const [listed] = await ask(repository, "GET", "collections/news/entries");
  const [opened] = await ask(repository, "GET", "collections/news/entries/old");

  assertEquals([listed, opened], [200, 413]);
});

test("opens an entry with every language it has", async () => {
  assertEquals(await ask(news(), "GET", "collections/news/entries/new"), [200, {
    collection: "news",
    slug: "new",
    locales: {
      ja: { title: "新しい", date: "2026-02-01", body: "text" },
      en: { title: "New", date: "2026-02-01", body: "text" },
    },
    versions: { ja: "81936532a8708438", en: "3213540ab5dedbc9" },
  }]);
});

test("publishes one language as one commit, and leaves the other", async () => {
  const repository = news();

  const answered = await ask(repository, "POST", "collections/news/entries/new/publish", { locales: { ja: fields }, from: { ja: "81936532a8708438" } });

  assertEquals(answered, [200, { commit: "0123456", pushed: true, versions: { ja: "c2c87734e7f30a50" } }]);
  assertEquals(repository.files.get("src/news/ja/new.md"), file("題", "2026-03-01"));
  assertEquals(repository.files.get("src/news/en/new.md"), file("New", "2026-02-01"));
  assertEquals(repository.messages, ["cms(news): update new"]);
  assertEquals(repository.bodies, ["Co-authored-by: a@example.com <a@example.com>"]);
});

test("makes no commit when nothing changed", async () => {
  const repository = news();
  const same = { title: "新しい", date: "2026-02-01", body: "text" };

  const [status] = await ask(repository, "POST", "collections/news/entries/new/publish", { locales: { ja: same } });

  assertEquals(status, 200);
  assertEquals(repository.messages, []);
});

test("publishes over the version it was written from, and over no other", async () => {
  const repository = news();
  const publish = (from: string, title: string): Promise<[number, unknown]> =>
    ask(repository, "POST", "collections/news/entries/new/publish", { locales: { ja: { ...fields, title } }, from: { ja: from } });

  const [first] = await publish("81936532a8708438", "先");
  const [second] = await publish("81936532a8708438", "後");
  const [unversioned] = await ask(repository, "POST", "collections/news/entries/new/publish", { locales: { en: fields } });

  const [again] = await publish("81936532a8708438", "先");

  assertEquals([first, second, unversioned, again], [200, 409, 409, 200]);
  assertEquals(repository.files.get("src/news/ja/new.md"), file("先", "2026-03-01"));
});

const draft = "collections/news/entries/new/draft";
const unfinished = { ja: { title: "", date: "2026-03-01", body: "text" } };
const from = { ja: "81936532a8708438" };

test("shares a draft that could not be published yet, and leaves the site", async () => {
  const repository = news();

  const shared = await ask(repository, "PUT", draft, { locales: unfinished, from });
  const [, opened] = await ask(repository, "GET", "collections/news/entries/new");

  const expected = { id: "draft-1", by: "a@example.com", locales: unfinished, from };
  assertEquals(shared, [200, expected]);
  assertEquals(isRecord(opened) && opened.shared, expected);
  assertEquals([...repository.proposed.keys()], ["cms/news/new"]);
  assertEquals(repository.messages, []);
});

test("lists what is shared, first the entries that are not on the site", async () => {
  const repository = news();
  await ask(repository, "PUT", draft, { locales: unfinished, from });
  await ask(repository, "PUT", "collections/news/entries/next/draft", { locales: { en: { title: "Next\n\nDraft-from: {}" } }, from: {} });

  const [, entries] = await ask(repository, "GET", "collections/news/entries");

  assertEquals(Array.isArray(entries) && entries.slice(0, 2), [
    { slug: "next", summary: "Next Draft-from: {}", locales: ["en"], sharedBy: "a@example.com" },
    { slug: "new", summary: "2026-02-01 新しい", date: "2026-02-01", locales: ["ja", "en"], sharedBy: "a@example.com" },
  ]);
});

test("opens a shared entry that is not on the site", async () => {
  const repository = news();
  await ask(repository, "PUT", "collections/news/entries/next/draft", { locales: unfinished, from: {} });

  assertEquals(await ask(repository, "GET", "collections/news/entries/next"), [200, {
    collection: "news",
    slug: "next",
    locales: {},
    versions: {},
    shared: { id: "draft-1", by: "a@example.com", locales: unfinished, from: { ja: "" } },
  }]);
});

test("shares over the draft that is known, and over no other", async () => {
  const repository = news();
  const share = (shared: string): Promise<[number, unknown]> => ask(repository, "PUT", draft, { locales: unfinished, from, shared });

  const statuses = [];
  for (const known of ["", "", "draft-1", "draft-1"]) statuses.push((await share(known))[0]);

  assertEquals(statuses, [200, 409, 200, 409]);
  assertEquals(repository.proposed.get("cms/news/new")?.head, "draft-2");
});

test("ends the sharing when nothing is left of a draft", async () => {
  const repository = news();
  await ask(repository, "PUT", draft, { locales: unfinished, from });

  const ended = await ask(repository, "PUT", draft, { locales: {}, shared: "draft-1" });

  assertEquals(ended, [200, null]);
  assertEquals(repository.proposed.size, 0);
});

test("deletes the shared draft of an entry with it", async () => {
  const repository = news();
  await ask(repository, "PUT", draft, { locales: unfinished, from });

  await ask(repository, "DELETE", "collections/news/entries/new");

  assertEquals(repository.proposed.size, 0);
});

test("takes no branch for a draft that is of something else", async () => {
  const repository = news();
  const files = new Map<string, string>();
  repository.proposed.set("cms/news/new", { head: "x", body: "by hand", files });
  repository.proposed.set("cms/news/old", { head: "y", body: "a\n\nDraft-from: {,}\nCo-authored-by: a@example.com <a@example.com>", files });

  const [status, entries] = await ask(repository, "GET", "collections/news/entries");

  assertEquals([status, Array.isArray(entries) && entries.some((entry) => "sharedBy" in entry)], [200, false]);
});

test("deletes an entry in every language", async () => {
  const repository = news();

  await ask(repository, "DELETE", "collections/news/entries/new");

  assertEquals([...repository.files.keys()], ["admin/config.yml", "src/news/ja/old.md"]);
});

const refused: Readonly<Record<string, readonly [string, string, unknown, number]>> = {
  "a new entry in the place of another": ["POST", "collections/news/entries", { slug: "old", locales: { ja: fields } }, 409],
  "a name that leads out of the folder": ["POST", "collections/news/entries", { slug: "../x", locales: { ja: fields } }, 400],
  "a language that leads out of the folder": ["POST", "collections/news/entries/new/publish", { locales: { "../../x": fields } }, 400],
  "an entry without a title": ["POST", "collections/news/entries/new/publish", { locales: { ja: { ...fields, title: "" } } }, 400],
  "an upload outside the media folder": ["GET", "media/..%2Fnews%2Fja%2Fold.md", undefined, 404],
  "a shared draft that leads out of the folder": ["PUT", "collections/news/entries/new/draft", { locales: { "../../x": fields } }, 400],
  "a collection that is not there": ["GET", "collections/x/entries", undefined, 404],
};
for (const [name, [method, path, body, status]] of Object.entries(refused)) {
  test(`refuses ${name}`, async () => {
    const repository = news();

    const [answered] = await ask(repository, method, path, body);

    assertEquals([answered, repository.messages], [status, []]);
  });
}

test("refuses a change that a form of another website could send", async () => {
  const repository = news();

  const res = await answer(
    new Request("https://cms.example/app/api/owner/site/collections/news/entries/new", { method: "DELETE" }),
    new Map([["owner/site", repository]]),
    "a@example.com",
  );

  assertEquals([res.status, repository.messages], [403, []]);
});

async function send(repository: Repository, name: string, content: string): Promise<unknown> {
  const form = new FormData();
  form.set("file", new File([content], name));
  return (await ask(repository, "POST", "media", form))[1];
}

test("keeps the kind of an upload whose name has no letter for a URL", async () => {
  assertEquals(await send(news(), "写真.png", "one"), { url: "/uploads/file-7692c3ad.png" });
});

test("commits an upload although another commit came first", async () => {
  const repository = news();
  repository.late = 1;

  assertEquals(await send(repository, "a.png", "one"), { url: "/uploads/a-7692c3ad.png" });
});

test("keeps two uploads of one name apart, and builds no site for them", async () => {
  const repository = news();

  const sent = [await send(repository, "image.png", "one"), await send(repository, "image.png", "two")];

  assertEquals(sent, [{ url: "/uploads/image-7692c3ad.png" }, { url: "/uploads/image-3fc4ccfe.png" }]);
  assertEquals(repository.files.get("src/uploads/image-3fc4ccfe.png"), "two");
  assertEquals(repository.messages.every((message) => message.endsWith("[skip ci]")), true);
});

test("answers for the site that is named, and for none that is not there", async () => {
  const other = new FakeRepository();
  const sites = new Map([["owner/site", news()], ["owner/other", other]]);
  const get = async (path: string): Promise<unknown> =>
    (await answer(new Request(`https://cms.example/app/api/${path}`), sites, "a@example.com")).json();

  assertEquals(await get("owner/other/collections/news/entries"), []);
  assertEquals(await get("owner/none/collections/news/entries"), { error: "there is no such site here; load the page again" });
});

test("serves a site whose owner is named as a route is", async () => {
  const sites = new Map([["health/site", news()]]);

  const res = await answer(new Request("https://cms.example/app/api/health/site/schema"), sites, "a@example.com");

  assertEquals((await res.json()).collections.length, 1);
});

test("names the sites to choose from", async () => {
  const sites = new Map([["owner/site", news()], ["owner/other", news()]]);

  const res = await answer(new Request("https://cms.example/app/api/health"), sites, "a@example.com");

  assertEquals((await res.json()).sites, ["owner/site", "owner/other"]);
});
