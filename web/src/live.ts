/** An entry as it is now, and the page of the site that shows it. */
export interface LiveEntry {
  /** The page's URL, or "" if it has none. */
  readonly page: string;
  /** Writes the entry into the copy of the site that the page is served from. */
  readonly write: () => Promise<void>;
}

/** Whether the page shows the entry as it is, or why it does not. */
type LiveStatus =
  | { readonly kind: "current" }
  | { readonly kind: "behind"; readonly reason: string };

/** How long typing pauses before the page follows. */
const pauseMs = 120;

/**
 * The site's own page of the entry being written, in a pane: `pane` holds an
 * iframe, and elements with the classes live-path and live-note.
 */
export class LivePage {
  readonly #pane: HTMLElement;
  readonly #current: () => LiveEntry | null;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #writing = false;

  /** `current` is the entry to show when it is asked, or null for none. */
  constructor(pane: HTMLElement, current: () => LiveEntry | null) {
    this.#pane = pane;
    this.#current = current;
  }

  /** Has the page follow the entry, once there is a pause. */
  follow(): void {
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => void this.#update(), pauseMs);
  }

  async #update(): Promise<void> {
    // One at a time, so that an older one never comes last.
    if (this.#writing) return this.follow();
    const entry = this.#current();
    if (entry === null) return;
    this.#writing = true;
    try {
      await entry.write();
      this.#open(entry.page);
      this.#say({ kind: "current" });
    } catch (error) {
      // An entry half written, as with no title yet. Its own page stays as it
      // was; another entry's would be taken for it.
      if (this.#frame().src !== entry.page) this.#open("");
      this.#say({ kind: "behind", reason: error instanceof Error ? error.message : String(error) });
    } finally {
      this.#writing = false;
    }
  }

  /**
   * Shows the page, or none for "", in a frame of its own: the page before may
   * be about to reload for the same change, which would undo a new address in
   * its frame.
   */
  #open(page: string): void {
    const frame = this.#frame();
    if (frame.src === page) return;
    const next = document.createElement("iframe");
    next.className = frame.className;
    next.title = frame.title;
    if (page !== "") next.src = page;
    frame.replaceWith(next);
    this.#part(".live-path").textContent = page === "" ? "" : new URL(page).pathname;
  }

  #say(status: LiveStatus): void {
    this.#pane.classList.toggle("behind", status.kind === "behind");
    this.#part(".live-note").textContent = status.kind === "behind" ? `Not up to date: ${status.reason}` : "";
  }

  #frame(): HTMLIFrameElement {
    const frame = this.#pane.querySelector("iframe");
    if (frame === null) throw new Error("the live pane has no iframe");
    return frame;
  }

  #part(selector: string): Element {
    const part = this.#pane.querySelector(selector);
    if (part === null) throw new Error(`the live pane has no ${selector}`);
    return part;
  }
}
