import type { PublicationResponse } from "./types.ts";

/** How often the site's host is asked, and for how long. */
const pollMs = 5_000;
const giveUpMs = 15 * 60_000;

/** What a reader is told about the site since the last publish. */
interface Notice {
  readonly kind: "running" | "ok" | "err";
  readonly text: string;
  /** A page that says more. */
  readonly url?: string;
}

const publishing: Notice = { kind: "running", text: "Publishing… The site is being updated." };

function noticeOf(found: PublicationResponse): Notice {
  switch (found.state) {
    case "running":
      return publishing;
    case "passed":
      return { kind: "ok", text: "Published. The site is up to date." };
    case "failed":
      return { kind: "err", text: "The site could not be updated. It is as before.", url: found.url };
    case "stopped":
      return { kind: "err", text: "The update was stopped, by someone or for a newer one.", url: found.url };
    default: {
      const missed: never = found.state;
      return missed;
    }
  }
}

/** Says in an element how the site's host gets on with what was published last. */
export class Publication {
  readonly #element: HTMLElement;
  readonly #ask: (commit: string) => Promise<PublicationResponse>;
  readonly #wait: (ms: number) => Promise<void>;
  #commit = "";

  constructor(
    element: HTMLElement,
    ask: (commit: string) => Promise<PublicationResponse>,
    wait: (ms: number) => Promise<void> = (ms) => new Promise((done) => setTimeout(done, ms)),
  ) {
    this.#element = element;
    this.#ask = ask;
    this.#wait = wait;
  }

  /** Follows a commit to its end, or until another is followed. */
  async follow(commit: string): Promise<void> {
    this.#commit = commit;
    this.#say(publishing);
    for (let waited = 0; waited < giveUpMs; waited += pollMs) {
      await this.#wait(pollMs);
      if (this.#commit !== commit) return;
      let notice: Notice;
      try {
        notice = noticeOf(await this.#ask(commit));
      } catch {
        // reason: a request that fails says nothing about the site; the next may not.
        continue;
      }
      if (this.#commit !== commit) return;
      this.#say(notice);
      if (notice.kind !== "running") return;
    }
    this.#say({ kind: "err", text: "Sent, but it is not known whether the site was updated." });
  }

  #say(notice: Notice): void {
    this.#element.hidden = false;
    this.#element.className = `publication ${notice.kind}`;
    this.#element.replaceChildren(notice.text);
    if (notice.url === undefined) return;
    const link = document.createElement("a");
    link.href = notice.url;
    link.target = "_blank";
    link.rel = "noopener";
    link.textContent = "Details ↗";
    this.#element.append(" ", link);
  }
}
