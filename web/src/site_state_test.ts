import { test } from "udone:test";
import { SiteStatus } from "./site_state.ts";
import { assertEquals } from "./test_assert.ts";
import type { SiteState } from "./types.ts";

/** A status whose host gives these answers in turn; the last repeats. */
function status(answers: readonly (SiteState | null | Error)[]): { readonly status: SiteStatus; readonly shown: () => string } {
  const element = document.createElement("p");
  element.hidden = true;
  let asked = 0;
  const ask = (): Promise<SiteState | null> => {
    const answer = answers[Math.min(asked++, answers.length - 1)] ?? null;
    return answer instanceof Error ? Promise.reject(answer) : Promise.resolve(answer);
  };
  return {
    status: new SiteStatus(element, ask, () => Promise.resolve()),
    shown: () => element.hidden ? "" : `${element.className}: ${element.textContent}`,
  };
}

const updated = "site-status updated: The site is up to date.";
const failed = "site-status failed: The site could not be updated. It is as before. Details ↗";

test("follows what was published until the site has it, although a request fails", async () => {
  const { status: site, shown } = status([{ state: "updating" }, new Error("offline"), { state: "updated" }]);

  const followed = site.published();
  const first = shown();
  await followed;

  assertEquals([first, shown()], ["site-status updating: Updating the site…", updated]);
});

test("says that the site was not updated, also to those who published nothing", async () => {
  const { status: site, shown } = status([{ state: "failed", url: "https://example.com/run" }]);

  await site.look();

  assertEquals(shown(), failed);
});

for (const [name, answer] of [["all is well", { state: "updated" }], ["nothing is known", null]] as const) {
  test(`says nothing when ${name}`, async () => {
    const { status: site, shown } = status([answer]);

    await site.look();

    assertEquals(shown(), "");
  });
}

test("claims nothing once no request is answered", async () => {
  const { status: site, shown } = status([new Error("signed out")]);

  await site.published();

  assertEquals(shown(), "");
});

test("takes back a failure once the site is updated", async () => {
  const { status: site, shown } = status([{ state: "failed", url: "https://example.com/run" }, { state: "updated" }]);

  await site.look();
  await site.look();

  assertEquals(shown(), updated);
});
