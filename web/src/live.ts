/** An entry as it is now, for the page of the site that shows drafts. */
export interface Draft {
  /** The URL of that page. */
  readonly page: string;
  readonly locale: string;
  readonly slug: string;
  /** The entry as the file it would be. */
  readonly content: string;
  /** The files the entry has that the site may not have yet, by URL. */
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
  readonly #giveUp: () => void;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #patience: ReturnType<typeof setTimeout> | undefined;
  #answers = true;

  readonly #patienceMs: number;

  /**
   * `current` is the entry to show when it is asked, or null for none.
   * `patienceMs` is how long the page has to load and answer.
   */
  constructor(pane: HTMLElement, current: () => Draft | null, patienceMs = 5_000) {
    this.#patienceMs = patienceMs;
    const frame = pane.querySelector("iframe");
    const note = pane.querySelector(".live-note");
    if (frame === null || note === null) throw new Error("the live pane lacks its frame or its note");
    this.#frame = frame;
    this.#current = current;
    frame.addEventListener("load", () => this.#post());
    addEventListener("message", ({ source, data }: MessageEvent<{ readonly problem?: unknown }>) => {
      if (source !== frame.contentWindow) return;
      clearTimeout(this.#patience);
      this.#answers = true;
      say(typeof data.problem === "string" ? data.problem : "");
    });
    const say = (problem: string): void => {
      pane.classList.toggle("behind", problem !== "");
      note.textContent = problem === "" ? "" : `Not up to date: ${problem}`;
    };
    this.#giveUp = () => {
      this.#answers = false;
      say(`${frame.src} does not answer`);
    };
  }

  /** Has the page follow the entry, once there is a pause. */
  follow(): void {
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => this.#post(), pauseMs);
  }

  #post(): void {
    const draft = this.#current();
    if (draft === null) return;
    clearTimeout(this.#patience);
    this.#patience = setTimeout(this.#giveUp, this.#patienceMs);
    const { page, ...message } = draft;
    if (this.#frame.getAttribute("src") !== page || !this.#answers) {
      this.#answers = true;
      this.#frame.src = page; // which posts once it has loaded
      return;
    }
    this.#frame.contentWindow?.postMessage(message, new URL(this.#frame.src).origin);
  }
}
