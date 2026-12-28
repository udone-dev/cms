import type { SiteState } from "./types.ts";

const pollMs = 5_000;
/** As when the sign-in has ended. */
const failuresToGiveUp = 5;

/** Says in an element whether the site has what was published, by anyone. */
export class SiteStatus {
  readonly #element: HTMLElement;
  readonly #ask: () => Promise<SiteState | null>;
  readonly #wait: (ms: number) => Promise<void>;
  #updating = false;
  #turn = 0;

  constructor(
    element: HTMLElement,
    ask: () => Promise<SiteState | null>,
    wait: (ms: number) => Promise<void> = (ms) => new Promise((done) => setTimeout(done, ms)),
  ) {
    this.#element = element;
    this.#ask = ask;
    this.#wait = wait;
  }

  /** Follows an update that was just begun here. */
  async published(): Promise<void> {
    this.#show({ state: "updating" });
    const turn = ++this.#turn;
    await this.#wait(pollMs);
    if (turn === this.#turn) await this.look();
  }

  /** Asks once, and again for as long as the site is being updated and this page is seen. */
  async look(): Promise<void> {
    const turn = ++this.#turn;
    let failures = 0;
    do {
      try {
        const found = await this.#ask();
        if (turn !== this.#turn) return;
        this.#show(found);
        failures = 0;
      } catch {
        // reason: a request that fails says nothing about the site; the next may not.
        if (++failures === failuresToGiveUp && turn === this.#turn) this.#show(null);
      }
      if (!this.#updating) return;
      await this.#wait(pollMs);
    } while (turn === this.#turn && document.visibilityState === "visible");
  }

  #show(found: SiteState | null): void {
    const followed = this.#updating;
    this.#updating = found?.state === "updating";
    // That all is well is said to those who waited for it.
    this.#element.hidden = found === null || (found.state === "updated" && !followed && this.#element.hidden);
    if (found === null) return;
    this.#element.className = `site-status ${found.state}`;
    this.#element.replaceChildren(texts[found.state]);
    if (found.state !== "failed") return;
    const link = document.createElement("a");
    link.href = found.url;
    link.target = "_blank";
    link.rel = "noopener";
    link.textContent = "Details ↗";
    this.#element.append(" ", link);
  }
}

const texts: Readonly<Record<SiteState["state"], string>> = {
  updating: "Updating the site…",
  updated: "The site is up to date.",
  failed: "The site could not be updated. It is as before.",
};
