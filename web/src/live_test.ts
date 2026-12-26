import { test } from "udone:test";
import { type Draft, LivePage } from "./live.ts";
import { assertEquals } from "./test_assert.ts";

/** A site's page that shows drafts, but for one with no content. */
const site = URL.createObjectURL(
  new Blob([`<script>
    onmessage = async ({ source, origin, data }) => {
      const upload = await data.uploads.get("/uploads/a.png")?.text();
      if (data.content) document.body.textContent = [data.locale, data.slug, data.content, upload].join(" ");
      source.postMessage({ problem: data.content ? null : "no content" }, origin);
    };
  </script>`], { type: "text/html" }),
);

test("the site's page follows the entry, and says when it cannot show it", async () => {
  const pane = document.createElement("aside");
  pane.innerHTML = `<span class="live-note"></span><iframe title="Page"></iframe>`;
  document.body.append(pane);
  let draft: Draft | null = null;
  const live = new LivePage(pane, () => draft);
  const write = (content: string): Promise<void> => {
    draft = { page: site, locale: "ja", slug: "a", content, uploads: new Map([["/uploads/a.png", new Blob(["picture"])]]) };
    const answered = new Promise<void>((resolve) => addEventListener("message", () => resolve(), { once: true }));
    live.follow();
    return answered;
  };
  const shown = () => ({
    page: pane.querySelector("iframe")?.contentDocument?.body.textContent,
    note: pane.querySelector(".live-note")?.textContent,
    behind: pane.classList.contains("behind"),
  });

  await write("first");
  assertEquals(shown(), { page: "ja a first picture", note: "", behind: false });
  await write("");
  assertEquals(shown(), { page: "ja a first picture", note: "Not up to date: no content", behind: true });
  await write("second");
  assertEquals(shown(), { page: "ja a second picture", note: "", behind: false });

  pane.remove();
});

test("says when the site's page does not answer, and loads it again", async () => {
  const pane = document.createElement("aside");
  pane.innerHTML = `<span class="live-note"></span><iframe title="Page"></iframe>`;
  document.body.append(pane);
  const mute = URL.createObjectURL(new Blob(["<p>No such page</p>"], { type: "text/html" }));
  const live = new LivePage(pane, () => ({ page: mute, locale: "ja", slug: "a", content: "x", uploads: new Map() }), 300);
  let loads = 0;
  pane.querySelector("iframe")?.addEventListener("load", () => loads++);

  live.follow();
  await new Promise((resolve) => setTimeout(resolve, 900));
  assertEquals(pane.querySelector(".live-note")?.textContent, `Not up to date: ${mute} does not answer`);
  const before = loads;
  live.follow();
  await new Promise((resolve) => setTimeout(resolve, 400));
  assertEquals(loads, before + 1);

  pane.remove();
});
