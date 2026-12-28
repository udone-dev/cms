import type { SiteState } from "../types.ts";
import type { Repository } from "./github.ts";

/** How long GitHub may take to begin what it runs for a commit. */
const beginMs = 2 * 60_000;

/**
 * How what builds the site, as GitHub Actions or its host, gets on with the
 * newest commit that it builds; null if it builds none, or may not be read.
 */
export async function siteState(repository: Repository, now: number = Date.now()): Promise<SiteState | null> {
  for (const { id, message, date } of await repository.recent()) {
    if (message.includes("[skip ci]")) continue;
    const checks = await repository.checks(id);
    if (checks === null) return null;
    if (checks.length === 0) {
      if (now - date < beginMs) return { state: "updating" };
      continue;
    }
    // The last run of each: the site may have been built again since one failed.
    const last = [...new Map(checks.toSorted((a, b) => a.started - b.started).map((check) => [check.name, check])).values()];
    const failed = last.find(({ conclusion }) => conclusion !== null && !passed.has(conclusion));
    if (failed) return { state: "failed", url: failed.url };
    return { state: last.every(({ conclusion }) => conclusion !== null) ? "updated" : "updating" };
  }
  return null;
}

const passed: ReadonlySet<string> = new Set(["success", "neutral", "skipped"]);
