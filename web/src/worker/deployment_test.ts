import { test } from "udone:test";
import { assertEquals } from "../test_assert.ts";
import { siteState } from "./deployment.ts";
import type { Check, Commit, Repository } from "./github.ts";

const now = Date.UTC(2026, 11, 28);
const old = now - 60 * 60_000;

/** A branch whose commits have these checks, the newest first; null is that they may not be read. */
function branch(...commits: readonly (Partial<Commit> & { readonly checks: readonly (string | null)[] | null })[]): Repository {
  const never = (): Promise<never> => Promise.reject(new Error("not asked for"));
  return {
    read: never,
    raw: never,
    commit: never,
    branches: never,
    propose: never,
    drop: never,
    recent: () => Promise.resolve(commits.map((commit, i) => ({ id: String(i), message: "m", date: old, ...commit }))),
    checks: (id): Promise<readonly Check[] | null> =>
      Promise.resolve(commits[Number(id)]?.checks?.map((conclusion, i) => ({ name: `check ${i}`, started: old, conclusion, url: `run ${id}` })) ?? null),
  };
}

const cases = {
  "updated once every check passed": [branch({ checks: ["success", "skipped"] }), { state: "updated" }],
  "updating while a check runs": [branch({ checks: ["success", null] }), { state: "updating" }],
  "failed with the check that did": [branch({ checks: ["success", "failure"] }), { state: "failed", url: "run 0" }],
  "updating before the checks of a new commit begin": [
    branch({ date: now - 1_000, checks: [] }, { checks: ["success"] }),
    { state: "updating" },
  ],
  "that of the commit before, when one is not built": [
    branch({ checks: [] }, { checks: ["failure"] }),
    { state: "failed", url: "run 1" },
  ],
  "that of the commit before, when an upload was just added": [
    branch({ date: now, message: "upload [skip ci]", checks: [] }, { checks: ["success"] }),
    { state: "updated" },
  ],
  "unknown when nothing builds the site": [branch({ checks: [] }), null],
  "unknown when the app may not read checks": [branch({ checks: null }), null],
} as const;

test("the site is updated once it is built again after a failure", async () => {
  const runs: readonly Check[] = [
    { name: "build", started: now, conclusion: "success", url: "nightly" },
    { name: "build", started: old, conclusion: "failure", url: "push" },
  ];

  assertEquals(await siteState({ ...branch({ checks: [] }), checks: () => Promise.resolve(runs) }, now), { state: "updated" });
});

for (const [name, [repository, expected]] of Object.entries(cases)) {
  test(`the site is ${name}`, async () => {
    assertEquals(await siteState(repository, now), expected);
  });
}
