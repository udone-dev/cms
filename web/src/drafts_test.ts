import { test } from "udone:test";
import { Drafts, without } from "./drafts.ts";
import { assertEquals } from "./test_assert.ts";
import type { SharedDraft } from "./types.ts";

test("keeps the drafts of each site and collection apart, until they are removed", () => {
  localStorage.clear();
  const drafts = new Drafts(localStorage, "site");
  drafts.set("news", "a", { ja: { title: "A" }, en: { title: "a" } }, { ja: "1", en: "" });
  drafts.set("notes", "a", { ja: { title: "Note" } }, {});
  new Drafts(localStorage, "other").set("news", "b", { ja: { title: "B" } }, {});

  const again = new Drafts(localStorage, "site");
  assertEquals([...again.of("news")], [["a", { ja: { title: "A" }, en: { title: "a" } }]]);
  assertEquals(again.from("news", "a"), { ja: "1", en: "" });

  again.set("news", "a", without(again.get("news", "a"), "ja"), again.from("news", "a"));
  assertEquals(again.get("news", "a"), { en: { title: "a" } });
  assertEquals(again.from("news", "a"), { en: "" });

  localStorage.setItem("udonecms:draft:site/news/damaged", '{"ja":');
  assertEquals([...again.of("news").keys()].sort(), ["a", "damaged"]);
  assertEquals(again.get("news", "damaged"), {});
  again.set("news", "damaged", {}, {});

  again.set("news", "a", {}, {});
  assertEquals([...again.of("news")], []);
  assertEquals([again.get("news", "a"), again.from("news", "a")], [{}, {}]);
  localStorage.clear();
});

const theirs = (id: string, title: string): SharedDraft => ({ id, by: "b@example.com", locales: { ja: { title } }, from: { ja: "1" } });

function emptyDrafts(): Drafts {
  localStorage.clear();
  return new Drafts(localStorage, "site");
}

test("follows a shared draft while nothing else is written here", () => {
  const drafts = emptyDrafts();

  drafts.follow("news", "a", theirs("1", "One"));
  drafts.follow("news", "a", theirs("2", "Two"));

  assertEquals(drafts.get("news", "a"), { ja: { title: "Two" } });
  assertEquals(drafts.from("news", "a"), { ja: "1" });
  assertEquals(drafts.beside("news", "a", theirs("2", "Two")), "same");
});

test("keeps what is written here from a shared draft", () => {
  const drafts = emptyDrafts();
  drafts.follow("news", "a", theirs("1", "One"));
  drafts.set("news", "a", { ja: { title: "Mine" } }, { ja: "1" });
  const before = drafts.beside("news", "a", theirs("1", "One"));

  drafts.follow("news", "a", theirs("2", "Two"));

  assertEquals(drafts.get("news", "a"), { ja: { title: "Mine" } });
  assertEquals([before, drafts.beside("news", "a", theirs("2", "Two"))], ["ahead", "apart"]);
});

test("has nothing to share when the same is kept again", () => {
  const drafts = emptyDrafts();
  drafts.follow("news", "a", theirs("1", "One"));

  drafts.set("news", "a", { ja: { title: "One" } }, { ja: "1" });

  assertEquals(drafts.beside("news", "a", theirs("1", "One")), "same");
});

test("goes on from the shared draft that it was put onto", () => {
  const drafts = emptyDrafts();
  drafts.set("news", "a", { ja: { title: "Mine" } }, { ja: "1" });

  drafts.onto("news", "a", theirs("1", "One"));
  const kept = drafts.beside("news", "a", theirs("1", "One"));
  drafts.onto("news", "a", theirs("2", "Mine"));

  assertEquals([kept, drafts.beside("news", "a", theirs("2", "Mine"))], ["ahead", "same"]);
});

test("drops what was only taken from others once they end it, and nothing written here", () => {
  const drafts = emptyDrafts();
  drafts.follow("news", "taken", theirs("1", "One"));
  drafts.follow("news", "changed", theirs("1", "One"));
  drafts.set("news", "changed", { ja: { title: "Mine" } }, { ja: "1" });
  drafts.set("news", "shared", { ja: { title: "One" } }, { ja: "1" });
  drafts.onto("news", "shared", theirs("1", "One"));
  drafts.set("news", "own", { ja: { title: "Own" } }, { ja: "1" });

  for (const slug of ["taken", "changed", "shared", "own"]) drafts.follow("news", slug, null);

  assertEquals([...drafts.of("news").keys()].sort(), ["changed", "own", "shared"]);
  localStorage.clear();
});
