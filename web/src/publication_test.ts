import { test } from "udone:test";
import { Publication } from "./publication.ts";
import { assertEquals } from "./test_assert.ts";
import type { PublicationResponse } from "./types.ts";

/** What is shown at the end, for a host that gives these answers in turn; the last repeats. */
async function shownAfter(answers: readonly (PublicationResponse | Error)[]): Promise<string> {
  const element = document.createElement("p");
  let asked = 0;
  const publication = new Publication(
    element,
    () => {
      const answer = answers[Math.min(asked++, answers.length - 1)];
      return answer instanceof Error || answer === undefined ? Promise.reject(answer) : Promise.resolve(answer);
    },
    () => Promise.resolve(),
  );
  await publication.follow("abc1234");
  return `${element.className}: ${element.textContent} ${element.querySelector("a")?.href ?? ""}`.trim();
}

const cases = [
  {
    name: "says the site is up to date once its host is done",
    answers: [{ state: "running" }, { state: "running" }, { state: "passed" }],
    shown: "publication ok: Published. The site is up to date.",
  },
  {
    name: "links to what failed",
    answers: [{ state: "failed", url: "https://example.com/run" }],
    shown: "publication err: The site could not be updated. It is as before. Details ↗ https://example.com/run",
  },
  {
    name: "asks again when a request fails",
    answers: [new Error("offline"), { state: "passed" }],
    shown: "publication ok: Published. The site is up to date.",
  },
  {
    name: "does not claim either when the host never ends",
    answers: [{ state: "running" }],
    shown: "publication err: Sent, but it is not known whether the site was updated.",
  },
] as const;

for (const c of cases) {
  test(c.name, async () => {
    const shown = await shownAfter(c.answers);

    assertEquals(shown, c.shown);
  });
}

test("a newer publish takes the place of the one before", async () => {
  const element = document.createElement("p");
  const asked: string[] = [];
  const publication = new Publication(
    element,
    (commit) => {
      asked.push(commit);
      return Promise.resolve({ state: "passed" });
    },
    () => Promise.resolve(),
  );

  await Promise.all([publication.follow("older"), publication.follow("newer")]);

  assertEquals(asked, ["newer"]);
});
