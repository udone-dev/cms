import { test } from "udone:test";
import { type LiveEntry, LivePage } from "./live.ts";
import { assertEquals } from "./test_assert.ts";

const first = "about:blank#first";
const second = "about:blank#second";

/** A pane, and what a reader sees of it once the page has followed an entry. */
class Pane {
  readonly element = document.createElement("aside");
  entry: LiveEntry | null = null;
  readonly #page: LivePage;

  constructor() {
    this.element.innerHTML =
      `<code class="live-path"></code><span class="live-note"></span><iframe class="live-frame" title="Page"></iframe>`;
    this.#page = new LivePage(this.element, () => this.entry);
  }

  /** Follows an entry whose write fails for the reason, if there is one. */
  async follow(page: string, reason?: string): Promise<void> {
    await new Promise<void>((written) => {
      this.entry = {
        page,
        write: () => {
          // After the page has dealt with the outcome.
          setTimeout(written);
          return reason === undefined ? Promise.resolve() : Promise.reject(new Error(reason));
        },
      };
      this.#page.follow();
    });
  }

  get shown(): { readonly page: string; readonly note: string; readonly behind: boolean } {
    return {
      page: this.element.querySelector("iframe")?.src ?? "no iframe",
      note: this.element.querySelector(".live-note")?.textContent ?? "no note",
      behind: this.element.classList.contains("behind"),
    };
  }
}

test("shows the page of an entry that is written", async () => {
  const pane = new Pane();

  await pane.follow(first);

  assertEquals(pane.shown, { page: first, note: "", behind: false });
});

test("keeps an entry's own page while it cannot be written, and says why", async () => {
  const pane = new Pane();
  await pane.follow(first);

  await pane.follow(first, "no title");

  assertEquals(pane.shown, { page: first, note: "Not up to date: no title", behind: true });
});

test("shows no other entry's page for one that cannot be written", async () => {
  const pane = new Pane();
  await pane.follow(first);

  await pane.follow(second, "no title");

  assertEquals(pane.shown, { page: "", note: "Not up to date: no title", behind: true });
});

test("is up to date again once the entry can be written", async () => {
  const pane = new Pane();
  await pane.follow(first, "no title");

  await pane.follow(first);

  assertEquals(pane.shown, { page: first, note: "", behind: false });
});

test("opens another entry in a new frame, which the old page cannot reload", async () => {
  const pane = new Pane();
  await pane.follow(first);
  const before = pane.element.querySelector("iframe");

  await pane.follow(second);

  assertEquals(pane.element.querySelector("iframe") === before, false);
  assertEquals(pane.shown.page, second);
});
