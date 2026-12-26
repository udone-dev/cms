/** An entry as it is now, for the page of the site that shows drafts. */
export interface Draft {
  /** The URL of that page. */
  readonly page: string;
  readonly locale: string;
  readonly slug: string;
  /** The entry as the file it would be. */
  readonly content: string;
  /** The files uploaded since the editor was opened, by URL: the site has none of them yet. */
  readonly uploads: ReadonlyMap<string, Blob>;
}

/** How long typing pauses before the page follows. */
const pauseMs = 100;

/**
 * The site's own page of the entry being written, in a pane: `pane` holds an
 * iframe, and an element with the class live-note. The page takes a Draft by
 * postMessage, and answers `{ problem }`: why it cannot show it, or null.
 */
export class LivePage {
  readonly #frame: HTMLIFrameElement;
  readonly #current: () => Draft | null;
  #timer: ReturnType<typeof setTimeout> | undefined;

  /** `current` is the entry to show when it is asked, or null for none. */
  constructor(pane: HTMLElement, current: () => Draft | null) {
    const frame = pane.querySelector("iframe");
    const note = pane.querySelector(".live-note");
    if (frame === null || note === null) throw new Error("the live pane lacks its frame or its note");
    this.#frame = frame;
    this.#current = current;
    frame.addEventListener("load", () => this.#post());
    addEventListener("message", ({ source, data }: MessageEvent<{ readonly problem?: unknown }>) => {
      if (source !== frame.contentWindow) return;
      const problem = typeof data.problem === "string" ? data.problem : "";
      pane.classList.toggle("behind", problem !== "");
      note.textContent = problem === "" ? "" : `Not up to date: ${problem}`;
    });
  }

  /** Has the page follow the entry, once there is a pause. */
  follow(): void {
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => this.#post(), pauseMs);
  }

  #post(): void {
    const draft = this.#current();
    if (draft === null) return;
    if (this.#frame.src !== draft.page) {
      this.#frame.src = draft.page; // which posts once it has loaded
      return;
    }
    const { page, ...message } = draft;
    this.#frame.contentWindow?.postMessage(message, new URL(page).origin);
  }
}
