import { test } from "udone:test";
import { Drafts, without } from "./drafts.ts";
import { assertEquals } from "./test_assert.ts";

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
