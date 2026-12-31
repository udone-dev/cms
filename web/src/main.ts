import { Drafts, type Locales, without } from "./drafts.ts";
import { type Draft, LivePage } from "./live.ts";
import {
  ApiClient,
  ApiError,
  authorIds,
  authorName,
  base64urlToBytes,
  buildEntryFilePath,
  buildEntryPublicUrl,
  entryFile,
  bytesToBase64url,
  chooseDefaultCompareLocale,
  computeSyncedScrollTop,
  countChars,
  estimateReadingMinutes,
  extractMarkdownHeadings,
  filterEntries,
  generateDefaultSlug,
  getCollectionLocales,
  getLocaleStatus,
  isRecord,
  newEntryDoc,
  normalizeDateInput,
  renderMarkdownPreview,
  renderSummaryTemplate,
  sanitizeSlugInput,
  shareDuplicateFields,
  swapCompareLocales,
  switchActiveLocale,
  drawnAs,
  openingLocale,
  withDrafts,
  switchCompareLocale,
} from "./logic.ts";
import {
  continueLine,
  insertText,
  linkFromPaste,
  prefixLines,
  type TextEdit,
  wrapBlock,
  wrapSelection,
} from "./markdown_edit.ts";
import { SiteStatus } from "./site_state.ts";
import type {
  AuthMeResponse,
  Collection,
  EntryResponse,
  EntrySummary,
  Field,
  HealthResponse,
  MediaUploadResponse,
  PasskeyBeginResponse,
  PreviewResponse,
  SaveResult,
  Schema,
  SharedDraft,
  SiteState,
  StatusKind,
  UserInfo,
} from "./types.ts";

interface AppState {
  schema: Schema | null;
  collection: Collection | null;
  slug: string | null;
  isNew: boolean;
  draftPreviewEnabled: boolean;
  previewEnabled: boolean;
  previewUrl: string;
  authEnabled: boolean;
  user: UserInfo | null;
  /** The author new entries name: the account's, or this browser's without sign-in. */
  me: string;
  locales: readonly string[];
  activeLocale: string;
  /** The open entry as it is on the site. */
  published: Locales;
  /** Which version of each of its files that is. */
  versions: Readonly<Record<string, string>>;
  sharedDrafts: boolean;
  /** The draft of the open entry that is shared, as it was looked up last. */
  shared: SharedDraft | null;
  compareLocale: string | null;
  /** Those on the site or shared; the list has the new ones too. */
  entries: readonly EntrySummary[];
  searchQuery: string;
  draftsOnly: boolean;
  sidebarCollapsed: boolean;
  toggleMarkdownPreview: (() => void) | null;
  data: Record<string, Record<string, unknown>>;
}

const state: AppState = {
  schema: null,
  collection: null,
  slug: null,
  isNew: false,
  draftPreviewEnabled: false,
  previewEnabled: false,
  previewUrl: "",
  authEnabled: false,
  user: null,
  me: "",
  locales: [],
  activeLocale: "default",
  published: {},
  versions: {},
  sharedDrafts: false,
  shared: null,
  compareLocale: null,
  entries: [],
  searchQuery: "",
  draftsOnly: false,
  sidebarCollapsed: false,
  toggleMarkdownPreview: null,
  data: {},
};

const api = new ApiClient();

/** Of this site, once it is known which it is. */
let drafts = new Drafts(localStorage, "");

let localAuthorKey = "udonecms:author";

function requireElement<T extends HTMLElement>(id: string): T {
  const node = document.getElementById(id);
  if (node === null) {
    throw new Error(`missing required element #${id}`);
  }
  return node as T;
}

const els = {
  loginView: requireElement<HTMLElement>("login-view"),
  loginStatus: requireElement<HTMLElement>("login-status"),
  magicForm: requireElement<HTMLFormElement>("magic-form"),
  loginEmail: requireElement<HTMLInputElement>("login-email"),
  magicBtn: requireElement<HTMLButtonElement>("magic-btn"),
  passkeyLoginBtn: requireElement<HTMLButtonElement>("passkey-login-btn"),
  appShell: requireElement<HTMLElement>("app-shell"),
  siteId: requireElement<HTMLElement>("site-id"),
  siteChooser: requireElement<HTMLElement>("site-chooser"),
  siteSelect: requireElement<HTMLSelectElement>("site-select"),
  collections: requireElement<HTMLElement>("collections"),
  entries: requireElement<HTMLElement>("entries"),
  entrySearch: requireElement<HTMLInputElement>("entry-search"),
  draftsOnly: requireElement<HTMLInputElement>("drafts-only"),
  newEntryBtn: requireElement<HTMLButtonElement>("new-entry-btn"),
  previewLink: requireElement<HTMLAnchorElement>("preview-link"),
  authorPanel: requireElement<HTMLElement>("author-panel"),
  authorSelect: requireElement<HTMLSelectElement>("author-select"),
  userPanel: requireElement<HTMLElement>("user-panel"),
  userEmail: requireElement<HTMLElement>("user-email"),
  addPasskeyBtn: requireElement<HTMLButtonElement>("add-passkey-btn"),
  logoutBtn: requireElement<HTMLButtonElement>("logout-btn"),
  entryTitle: requireElement<HTMLElement>("entry-title"),
  entryBadge: requireElement<HTMLElement>("entry-badge"),
  entryMeta: requireElement<HTMLElement>("entry-meta"),
  workspace: requireElement<HTMLElement>("workspace"),
  sidebarCollapseBtn: requireElement<HTMLButtonElement>("sidebar-collapse-btn"),
  sidebarExpandBtn: requireElement<HTMLButtonElement>("sidebar-expand-btn"),
  topbar: requireElement<HTMLElement>("topbar"),
  topbarTitle: requireElement<HTMLElement>("topbar-title"),
  i18nControls: requireElement<HTMLElement>("i18n-controls"),
  localeSelect: requireElement<HTMLSelectElement>("locale-select"),
  compareToggleBtn: requireElement<HTMLButtonElement>("compare-toggle-btn"),
  topbarSep: requireElement<HTMLElement>("topbar-sep"),
  moreMenu: requireElement<HTMLDetailsElement>("more-menu"),
  deleteEntryBtn: requireElement<HTMLButtonElement>("delete-entry-btn"),
  discardDraftBtn: requireElement<HTMLButtonElement>("discard-draft-btn"),
  shareDraftBtn: requireElement<HTMLButtonElement>("share-draft-btn"),
  endSharingBtn: requireElement<HTMLButtonElement>("end-sharing-btn"),
  sharedNotice: requireElement<HTMLDivElement>("shared-notice"),
  sharedNoticeText: requireElement<HTMLSpanElement>("shared-notice-text"),
  takeSharedBtn: requireElement<HTMLButtonElement>("take-shared-btn"),
  keepOverSharedBtn: requireElement<HTMLButtonElement>("keep-over-shared-btn"),
  siteStatus: requireElement<HTMLParagraphElement>("site-status"),
  newerNotice: requireElement<HTMLDivElement>("newer-notice"),
  takeNewerBtn: requireElement<HTMLButtonElement>("take-newer-btn"),
  keepMineBtn: requireElement<HTMLButtonElement>("keep-mine-btn"),
  livePane: requireElement<HTMLElement>("live-pane"),
  liveToggleBtn: requireElement<HTMLButtonElement>("live-toggle-btn"),
  previewDraftBtn: requireElement<HTMLButtonElement>("preview-draft-btn"),
  saveBtn: requireElement<HTMLButtonElement>("save-btn"),
  statusBanner: requireElement<HTMLElement>("status-banner"),
  form: requireElement<HTMLFormElement>("editor-form"),
};

type Child = Node | string | null | undefined | false;
type Attrs = Readonly<Record<string, string | boolean | number | EventListener | undefined | null>>;

function el<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Attrs = {},
  ...children: readonly Child[]
): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  for (const [key, val] of Object.entries(attrs)) {
    if (val === undefined || val === null || val === false) continue;
    if (key === "class") {
      node.className = String(val);
    } else if (key.startsWith("on") && typeof val === "function") {
      node.addEventListener(key.slice(2).toLowerCase(), val);
    } else if (val === true) {
      node.setAttribute(key, "");
    } else {
      node.setAttribute(key, String(val));
    }
  }
  for (const child of children) {
    if (child === null || child === undefined || child === false) continue;
    node.append(child);
  }
  return node;
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

function showBannerNodes(target: HTMLElement, content: Node | string, kind: StatusKind = "ok"): void {
  target.hidden = false;
  target.className = `status-banner ${kind}`;
  const closeBtn = el("button", {
    type: "button",
    class: "status-close",
    "aria-label": "Dismiss",
    onClick: () => {
      target.hidden = true;
    },
  }, "×");
  target.replaceChildren(el("span", { class: "status-content" }, content), closeBtn);
}

function showBanner(target: HTMLElement, message: string, kind: StatusKind = "ok"): void {
  showBannerNodes(target, message, kind);
}

function showStatus(message: string, kind: StatusKind = "ok"): void {
  showBanner(els.statusBanner, message, kind);
}

function clearStatus(): void {
  els.statusBanner.hidden = true;
}

/** Keeps what is written, at each edit. */
function edited(): void {
  const { collection, slug, activeLocale } = state;
  if (collection === null || slug === null) return;
  // As it is edited, not when it is published: the other locales may be shown,
  // or published, before this one is.
  shareDuplicateFields(collection.fields, state.data, activeLocale);
  const before = draftOfEntry();
  const beside = besideShared();
  // The others too, if they are written at all: they share fields with this one.
  const written = state.locales.filter((loc) => loc === activeLocale || loc in state.published || loc in before);
  const changed = written.filter((loc) => JSON.stringify(state.data[loc]) !== JSON.stringify(state.published[loc]));
  const from: Record<string, string> = { ...draftFrom() };
  // What is shared from an outdated draft is outdated too.
  const old = outdated(activeLocale);
  for (const loc of changed) if (!(loc in before)) from[loc] = old ? "" : version(loc);
  unkept = false; // all that is on the screen is kept now, or keep says that it is not
  keep(Object.fromEntries(changed.map((loc) => [loc, ensureLocaleDoc(loc)])), from);
  if (changed.join() !== Object.keys(before).join() || besideShared() !== beside) {
    updateBadgesAndActions();
    renderLocaleTabs();
    renderEntries();
  } else if (state.isNew) {
    renderEntries(); // its title is in the list
  }
  livePage.follow();
}

/** Whether what is on the screen is nowhere else, as the browser had no room for it. */
let unkept = false;

/** Has the open entry's draft be these locales, begun from these versions; none removes it. */
function keep(locales: Locales, from: Readonly<Record<string, string>>): void {
  if (state.collection === null || state.slug === null) return;
  try {
    drafts.set(state.collection.name, state.slug, locales, from);
  } catch (err) {
    unkept = true;
    showStatus(`This browser could not keep what you wrote: ${errorMessage(err)}`, "err");
  }
}

function draftOfEntry(): Locales {
  return state.collection === null || state.slug === null ? {} : drafts.get(state.collection.name, state.slug);
}

function draftFrom(): Readonly<Record<string, string>> {
  return state.collection === null || state.slug === null ? {} : drafts.from(state.collection.name, state.slug);
}

/** The version of the open entry that is on the site; "" if it is not. */
function version(locale: string): string {
  return state.versions[locale] ?? "";
}

/** The version that what is shown in a locale was written from. A draft of 0.4.0 has none noted. */
function writtenFrom(locale: string): string {
  return locale in draftOfEntry() ? draftFrom()[locale] ?? "" : version(locale);
}

/** Whether someone published over the version that the draft in a locale was begun from. */
function outdated(locale: string): boolean {
  return writtenFrom(locale) !== version(locale);
}

/** The uploads that the entries opened so far have, by URL; null while one is fetched, or if there is none. */
const uploads = new Map<string, Blob | null>();

/** Those that a file of the site has, as far as they are here; the page follows once the others are. */
function uploadsIn(content: string): ReadonlyMap<string, Blob> {
  const found = new Map<string, Blob>();
  const folder = `/${(state.schema?.publicFolder ?? "").replace(/^\/|\/$/g, "")}/`;
  if (folder === "//") return found; // the files are not told from other links
  for (const [url] of content.matchAll(new RegExp(`${folder}[\\w.-]+`, "g"))) {
    const upload = uploads.get(url);
    if (upload) found.set(url, upload);
    if (upload !== undefined) continue;
    uploads.set(url, null);
    void fetch(`${siteApi}media/${url.slice(folder.length)}`).then(async (res) => {
      if (!res.ok) return;
      uploads.set(url, await res.blob());
      livePage.follow();
    });
  }
  return found;
}

/** Null where nothing tells how the site gets on, as with `udonecms serve`. */
let siteStatus: SiteStatus | null = null;

// Beside the editor there has to be room for it; else it is a click away.
let liveOn = matchMedia("(min-width: 1180px)").matches;
const livePage = new LivePage(els.livePane, currentDraft);

/** The URL of the site's page that shows drafts of the collection, or null. */
function draftPage(): string | null {
  const path = state.collection?.draftPath;
  const site = state.schema?.siteUrl;
  return path && site ? `${site.replace(/\/+$/, "")}/${path.replace(/^\/+/, "")}` : null;
}

function currentDraft(): Draft | null {
  const page = draftPage();
  if (page === null || !liveOn || state.slug === null) return null;
  const { slug, activeLocale: locale } = state;
  const content = entryFile(ensureLocaleDoc(locale));
  return { page, locale, slug, content, uploads: uploadsIn(content) };
}

function renderLive(): void {
  const page = draftPage();
  const shown = page !== null && liveOn && state.slug !== null;
  els.liveToggleBtn.hidden = page === null;
  els.liveToggleBtn.setAttribute("aria-pressed", String(liveOn));
  els.livePane.hidden = !shown;
  els.livePane.parentElement?.classList.toggle("live", shown);
  if (shown) livePage.follow();
}

function setSidebarCollapsed(collapsed: boolean): void {
  state.sidebarCollapsed = collapsed;
  els.appShell.classList.toggle("sidebar-collapsed", collapsed);
  els.sidebarExpandBtn.hidden = !collapsed;
  els.sidebarCollapseBtn.setAttribute("aria-expanded", String(!collapsed));
}

function autoResize(ta: HTMLTextAreaElement): void {
  ta.style.height = "auto";
  ta.style.height = `${Math.max(112, ta.scrollHeight)}px`;
}

/** Makes a change as if it was typed, so that the browser can undo it and the field hears of it. */
function typeEdit(ta: HTMLTextAreaElement, edit: TextEdit): void {
  if (document.activeElement !== ta) ta.focus({ preventScroll: true });
  ta.setSelectionRange(edit.from, edit.to);
  // Deprecated, but nothing else keeps the browser's undo.
  const done = edit.insert === ""
    ? edit.from === edit.to || document.execCommand("delete")
    : document.execCommand("insertText", false, edit.insert);
  if (!done) {
    ta.setRangeText(edit.insert, edit.from, edit.to, "end");
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  }
  ta.setSelectionRange(edit.selectFrom, edit.selectTo);
}

/** How far down in a text area the line of `offset` is: a copy of the text up to there is measured. */
function lineTop(ta: HTMLTextAreaElement, offset: number): number {
  const style = getComputedStyle(ta);
  const copy = el("div", { class: "md-measure" }, ta.value.slice(0, offset));
  copy.style.font = style.font;
  copy.style.lineHeight = style.lineHeight;
  copy.style.width = `${ta.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)}px`;
  const mark = el("span", {}, "x");
  copy.append(mark);
  document.body.append(copy);
  const top = mark.offsetTop + parseFloat(style.paddingTop);
  copy.remove();
  return top;
}

/** The pictures of the Markdown toolbar, as paths in a square of 16. */
const icons = {
  strike: "M2.5 8h11M11 4.5C10.5 3.4 9.4 3 8 3 6.3 3 5 3.8 5 5.2M5 11c.4 1.3 1.5 2 3.1 2 1.8 0 3-.9 3-2.3 0-.3 0-.5-.1-.7",
  code: "M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5",
  codeBlock: "M2 3h12v10H2zM6.5 6 4.5 8l2 2M9.5 6l2 2-2 2",
  quote: "M3 3v10M6.5 4.5H13M6.5 8H13M6.5 11.5H11",
  link: "M6.8 9.2a2.5 2.5 0 0 0 3.6 0l2.3-2.3a2.55 2.55 0 0 0-3.6-3.6l-.9.9M9.2 6.8a2.5 2.5 0 0 0-3.6 0L3.3 9.1a2.55 2.55 0 0 0 3.6 3.6l.9-.9",
  list: "M6 4h8M6 8h8M6 12h8M2.5 4h.01M2.5 8h.01M2.5 12h.01",
  task: "M2 3h10v10H2zM4.8 8l1.8 1.8L14 3.5",
  table: "M2 3h12v10H2zM2 6.5h12M2 9.8h12M7 3v10",
  image: "M2 3h12v10H2zM2 11l3.5-3.5 3 3 2-2L14 12M10.5 6h.01",
} as const;

function icon(name: keyof typeof icons): SVGSVGElement {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("class", "md-icon");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
  path.setAttribute("d", icons[name]);
  svg.append(path);
  return svg;
}

const onMac = /^(Mac|iP)/.test(navigator.platform);

function toStringValue(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return "";
}

function ensureLocaleDoc(locale: string): Record<string, unknown> {
  const existing = state.data[locale];
  if (existing !== undefined) return existing;
  const created: Record<string, unknown> = {};
  state.data[locale] = created;
  return created;
}

/** Where the server answers for the open site. */
let siteApi = "api/";

/** Opens the site that ?site= names, or else the first, and offers the others. */
function openSite({ siteId, sites }: HealthResponse): string {
  if (sites === undefined) {
    els.siteId.textContent = siteId || "local";
    return siteId;
  }
  const site = new URLSearchParams(location.search).get("site") ?? siteId;
  els.siteId.hidden = true;
  els.siteChooser.hidden = false;
  els.siteSelect.replaceChildren(...sites.map((name) => el("option", { value: name }, name)));
  els.siteSelect.value = site;
  els.siteSelect.addEventListener("change", () => {
    const chosen = els.siteSelect.value;
    els.siteSelect.value = site; // this page stays with its site, also when Back returns to it
    location.search = `?site=${chosen}`;
  });
  if (!sites.includes(site)) throw new Error(`There is no site ${site} here. Choose one of the list.`);
  siteApi = `api/${site}/`;
  localAuthorKey += `:${site}`; // each site has authors of its own
  return site;
}

async function init(): Promise<void> {
  try {
    const health = await api.requestJSON<HealthResponse>("api/health");
    const site = openSite(health);
    state.previewEnabled = health.preview;
    drafts = new Drafts(localStorage, site);
    state.sharedDrafts = health.sharedDrafts === true;
    state.draftPreviewEnabled = health.draftPreview;
    if (health.siteState) {
      siteStatus = new SiteStatus(els.siteStatus, () => api.requestJSON<SiteState | null>(`${siteApi}site`));
      void siteStatus.look();
    }
    state.previewUrl = health.previewUrl ? new URL(health.previewUrl, location.origin).href : "";
    els.previewLink.href = health.previewUrl || "/preview/";
    els.previewLink.hidden = !state.previewEnabled;

    const me = await api.requestJSON<AuthMeResponse>("api/auth/me");
    state.authEnabled = me.authEnabled;
    state.user = me.user ?? null;

    if (state.authEnabled && state.user === null) {
      els.loginView.hidden = false;
      els.appShell.hidden = true;
      if (new URLSearchParams(location.search).get("authError")) {
        showBanner(els.loginStatus, "Invalid or expired sign-in link.", "err");
      }
      return;
    }

    els.loginView.hidden = true;
    els.appShell.hidden = false;
    if (state.authEnabled && state.user !== null) {
      els.userPanel.hidden = false;
      els.userEmail.textContent = state.user.email;
    } else {
      els.userPanel.hidden = true;
    }

    const schema = await api.requestJSON<Schema>(`${siteApi}schema`);
    state.schema = schema;
    state.me = state.authEnabled
      ? state.user?.author ?? ""
      : localStorage.getItem(localAuthorKey) ?? "";
    renderAuthorPanel();
    renderCollections();
    const first = schema.collections[0];
    if (first !== undefined) {
      await selectCollection(first.name);
    } else {
      els.entryTitle.textContent = "No collections configured";
    }
  } catch (err) {
    els.appShell.hidden = false;
    els.entryTitle.textContent = "Failed to load CMS";
    showStatus(errorMessage(err), "err");
  }
}

async function requestMagicLink(e: Event): Promise<void> {
  e.preventDefault();
  const email = els.loginEmail.value.trim();
  if (email === "") return;
  els.magicBtn.disabled = true;
  try {
    await api.requestJSON<{ ok: boolean }>("api/auth/magic-link", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email }),
    });
    showBanner(els.loginStatus, "If that email is registered, a sign-in link has been sent.", "ok");
  } catch (err) {
    showBanner(els.loginStatus, errorMessage(err), "err");
  } finally {
    els.magicBtn.disabled = false;
  }
}

async function loginWithPasskey(): Promise<void> {
  if (!("PublicKeyCredential" in globalThis)) {
    showBanner(els.loginStatus, "Passkeys are not supported in this browser.", "err");
    return;
  }
  try {
    const email = els.loginEmail.value.trim();
    const begin = await api.requestJSON<PasskeyBeginResponse>("api/auth/passkey/login/begin", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email }),
    });
    const pub = begin.options.publicKey;
    const challenge = typeof pub.challenge === "string" ? base64urlToBytes(pub.challenge) : null;
    if (challenge === null) throw new Error("invalid passkey challenge");

    const allowRaw = Array.isArray(pub.allowCredentials) ? pub.allowCredentials : undefined;
    const allowCredentials: PublicKeyCredentialDescriptor[] | undefined = allowRaw?.map((item) => {
      const rec = isRecord(item) ? item : {};
      return {
        type: "public-key",
        id: base64urlToBytes(toStringValue(rec.id)),
      };
    });

    const credential = await navigator.credentials.get({
      publicKey: {
        challenge,
        rpId: typeof pub.rpId === "string" ? pub.rpId : undefined,
        timeout: typeof pub.timeout === "number" ? pub.timeout : undefined,
        allowCredentials,
      },
    });
    if (!(credential instanceof PublicKeyCredential)) {
      throw new Error("no passkey credential returned");
    }
    const resp = credential.response;
    if (!(resp instanceof AuthenticatorAssertionResponse)) {
      throw new Error("unexpected authenticator response");
    }

    const body = {
      id: credential.id,
      rawId: bytesToBase64url(credential.rawId),
      type: credential.type,
      response: {
        authenticatorData: bytesToBase64url(resp.authenticatorData),
        clientDataJSON: bytesToBase64url(resp.clientDataJSON),
        signature: bytesToBase64url(resp.signature),
        userHandle: resp.userHandle !== null ? bytesToBase64url(resp.userHandle) : null,
      },
    };
    await api.requestJSON<{ ok: boolean }>(
      `api/auth/passkey/login/finish?challengeId=${encodeURIComponent(begin.challengeId)}`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    );
    location.reload();
  } catch (err) {
    showBanner(els.loginStatus, `Passkey sign-in failed: ${errorMessage(err)}`, "err");
  }
}

async function registerPasskey(): Promise<void> {
  if (!("PublicKeyCredential" in globalThis)) {
    showStatus("Passkeys are not supported in this browser.", "err");
    return;
  }
  try {
    const begin = await api.requestJSON<PasskeyBeginResponse>("api/auth/passkey/register/begin", {
      method: "POST",
    });
    const pub = begin.options.publicKey;
    const challenge = typeof pub.challenge === "string" ? base64urlToBytes(pub.challenge) : null;
    const userObj = isRecord(pub.user) ? pub.user : null;
    const rpObj = isRecord(pub.rp) ? pub.rp : null;
    if (challenge === null || userObj === null || rpObj === null) {
      throw new Error("invalid passkey registration options");
    }

    const credParams = Array.isArray(pub.pubKeyCredParams)
      ? pub.pubKeyCredParams.map((item) => {
        const rec = isRecord(item) ? item : {};
        return {
          type: "public-key" as const,
          alg: typeof rec.alg === "number" ? rec.alg : -7,
        };
      })
      : [{ type: "public-key" as const, alg: -7 }];

    const credential = await navigator.credentials.create({
      publicKey: {
        challenge,
        rp: {
          name: toStringValue(rpObj.name) || "Udone CMS",
          id: typeof rpObj.id === "string" ? rpObj.id : undefined,
        },
        user: {
          id: base64urlToBytes(toStringValue(userObj.id)),
          name: toStringValue(userObj.name),
          displayName: toStringValue(userObj.displayName),
        },
        pubKeyCredParams: credParams,
        timeout: typeof pub.timeout === "number" ? pub.timeout : undefined,
      },
    });
    if (!(credential instanceof PublicKeyCredential)) {
      throw new Error("no passkey credential created");
    }
    const resp = credential.response;
    if (!(resp instanceof AuthenticatorAttestationResponse)) {
      throw new Error("unexpected attestation response");
    }

    const body = {
      id: credential.id,
      rawId: bytesToBase64url(credential.rawId),
      type: credential.type,
      response: {
        attestationObject: bytesToBase64url(resp.attestationObject),
        clientDataJSON: bytesToBase64url(resp.clientDataJSON),
      },
    };
    await api.requestJSON<{ ok: boolean }>(
      `api/auth/passkey/register/finish?challengeId=${
        encodeURIComponent(begin.challengeId)
      }&name=Browser`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    );
    showStatus("Passkey registered.", "ok");
  } catch (err) {
    showStatus(`Passkey registration failed: ${errorMessage(err)}`, "err");
  }
}

async function logout(): Promise<void> {
  await api.requestJSON<{ ok: boolean }>("api/auth/logout", { method: "POST" });
  location.reload();
}

function renderAuthorPanel(): void {
  const authors = state.schema?.authors ?? [];
  els.authorPanel.hidden = authors.length === 0;
  els.authorSelect.replaceChildren(
    el("option", { value: "" }, "No one"),
    ...authors.map((author) =>
      el("option", { value: author.id, selected: author.id === state.me }, author.name)
    ),
  );
}

async function chooseAuthor(author: string): Promise<void> {
  try {
    if (state.authEnabled) {
      await api.requestJSON<{ author: string }>("api/auth/me/author", {
        method: "PUT",
        body: JSON.stringify({ author }),
      });
    } else {
      localStorage.setItem(localAuthorKey, author);
    }
    state.me = author;
  } catch (err) {
    showStatus(errorMessage(err), "err");
    renderAuthorPanel();
  }
}

function renderCollections(): void {
  const schema = state.schema;
  if (schema === null) return;
  els.collections.replaceChildren(
    ...schema.collections.map((col) =>
      el(
        "button",
        {
          type: "button",
          class: `nav-item ${state.collection?.name === col.name ? "active" : ""}`,
          onClick: () => {
            if (state.collection?.name === col.name) return;
            opened(selectCollection(col.name));
          },
        },
        col.label || col.name,
      )
    ),
  );
}

/** Says so if what was clicked did not open. */
function opened(opening: Promise<void>): void {
  opening.catch((err) => showStatus(`Could not open it: ${errorMessage(err)}`, "err"));
}

async function selectCollection(name: string): Promise<void> {
  if (state.schema === null) return;
  clearStatus();
  const col = state.schema.collections.find((c) => c.name === name);
  if (col === undefined) return;

  const opening = ++openings;
  const entries = await fetchEntries(col);
  if (opening !== openings) return; // another was chosen meanwhile
  state.collection = col;
  state.entries = entries;
  state.locales = getCollectionLocales(col, state.schema);
  state.activeLocale = chosenLocale = state.locales[0] ?? "default";
  els.newEntryBtn.hidden = !col.create;
  renderCollections();

  // Closed before another opens: until then it could be taken for one of this collection.
  const firstEntry = listedEntries()[0];
  state.slug = null;
  state.shared = null;
  state.data = {};
  unkept = false;
  els.entryTitle.textContent = col.label || col.name;
  els.entryTitle.lang = els.topbarTitle.lang = configLanguage;
  els.entryBadge.hidden = true;
  els.entryMeta.textContent = firstEntry === undefined ? "No entries yet" : "";
  els.saveBtn.disabled = true;
  els.previewDraftBtn.hidden = true;
  els.newerNotice.hidden = true;
  els.sharedNotice.hidden = true;
  els.discardDraftBtn.hidden = true;
  els.moreMenu.hidden = true;
  els.i18nControls.hidden = true;
  els.topbarSep.hidden = true;
  els.topbarTitle.textContent = col.label || col.name;
  els.form.replaceChildren();
  renderLive();
  renderEntries();
  if (firstEntry !== undefined) await selectEntry(firstEntry.slug);
}

async function fetchEntries(col: Collection): Promise<readonly EntrySummary[]> {
  const entries = await api.requestJSON<readonly EntrySummary[]>(`${siteApi}collections/${encodeURIComponent(col.name)}/entries`);
  if (state.sharedDrafts) {
    const shared = new Set(entries.filter((entry) => entry.sharedBy !== undefined).map((entry) => entry.slug));
    for (const slug of drafts.of(col.name).keys()) {
      const open = state.collection === col && state.slug === slug; // someone may be typing in it
      if (!open && !shared.has(slug)) drafts.follow(col.name, slug, null);
    }
  }
  return entries;
}

async function loadEntries(): Promise<void> {
  const col = state.collection;
  if (col === null) return;
  const entries = await fetchEntries(col);
  if (state.collection !== col) return;
  state.entries = entries;
  renderEntries();
}

function listedEntries(): readonly EntrySummary[] {
  return withDrafts(state.entries, drafts.of(state.collection?.name ?? ""));
}

function renderEntries(): void {
  const visible = filterEntries(listedEntries(), state.searchQuery, state.draftsOnly);
  els.entries.replaceChildren(
    ...visible.map((entry) => {
      const note = noteOf(entry);
      return el(
        "button",
        {
          type: "button",
          class: `nav-item ${state.slug === entry.slug ? "active" : ""}`,
          onClick: () => {
            if (state.slug === entry.slug) return;
            opened(selectEntry(entry.slug));
          },
        },
        el(
          "div",
          { class: "entry-item-text" },
          el("span", { lang: drawnAs(entry.locales?.[0] ?? "", configLanguage) }, entry.summary || entry.slug),
          note === "" ? null : el("span", { class: "entry-item-date" }, note),
        ),
        entry.sharedBy !== undefined
          ? el("span", { class: "badge draft", title: `Shared by ${entry.sharedBy}` }, "Shared")
          : entry.hasDraft
          ? el("span", { class: "badge draft" }, "Draft")
          : null,
      );
    }),
  );
}

/** The date of an entry, and its languages if the main one is not among them. */
function noteOf({ date = "", locales = [] }: EntrySummary): string {
  const [main = "default"] = state.locales;
  const others = locales.includes(main) ? [] : locales.map((locale) => locale.toUpperCase());
  return [date, ...others].filter((part) => part !== "").join(" · ");
}

/** The language of labels and hints, which are the same whatever is edited. */
const configLanguage = document.documentElement.lang;

/** The language to edit in, which an entry that does not have it may open without. */
let chosenLocale = "default";

/** Edits, and compares, in these languages. To choose what to compare with is not to choose what to edit in. */
function chooseLocales({ activeLocale, compareLocale }: Pick<typeof state, "activeLocale" | "compareLocale">): void {
  if (activeLocale !== state.activeLocale) chosenLocale = activeLocale;
  state.activeLocale = activeLocale;
  state.compareLocale = compareLocale;
  renderEditor();
}

/** Counts the entries opened, so that a slow answer does not open one that was left. */
let openings = 0;

async function selectEntry(slug: string): Promise<void> {
  const col = state.collection;
  if (col === null) return;
  clearStatus();

  const opening = ++openings;
  const { locales, versions, shared = null } = state.entries.some((entry) => entry.slug === slug)
    ? await fetchEntry(col, slug)
    : { locales: {}, versions: {} };
  if (opening !== openings || state.collection !== col) return; // another was chosen meanwhile
  state.shared = shared;
  followShared(col, slug, locales);
  const held = Object.keys({ ...locales, ...drafts.get(col.name, slug) });
  state.activeLocale = openingLocale(chosenLocale, state.locales, held);
  openEntry(slug, Object.keys(versions).length === 0, locales, versions);
}

/** Takes what others shared of an entry into this browser, unless something else is written here. */
function followShared(col: Collection, slug: string, published: Locales): void {
  if (!state.sharedDrafts) return;
  try {
    drafts.follow(col.name, slug, state.shared);
    if (state.shared !== null) return;
    // Someone else may have published the draft that was shared.
    const own = Object.entries(drafts.get(col.name, slug));
    const left = own.filter(([locale, fields]) => JSON.stringify(fields) !== JSON.stringify(published[locale]));
    if (left.length < own.length) drafts.set(col.name, slug, Object.fromEntries(left), drafts.from(col.name, slug));
  } catch (err) {
    showStatus(`This browser has no room for the shared draft: ${errorMessage(err)}`, "err");
  }
}

function fetchEntry(col: Collection, slug: string): Promise<EntryResponse> {
  return api.requestJSON<EntryResponse>(
    `${siteApi}collections/${encodeURIComponent(col.name)}/entries/${encodeURIComponent(slug)}`,
  );
}

/** Shows the open entry as it was published elsewhere since it was opened, but for what is written here. */
async function lookForNewer(): Promise<void> {
  const { collection, slug, versions } = state;
  if (collection === null || slug === null || !state.entries.some((entry) => entry.slug === slug)) return;
  const opening = openings;
  const found = await fetchEntry(collection, slug);
  if (opening !== openings || versions !== state.versions) return; // it was left, or published here
  const { shared = null } = found;
  if (shared?.id === state.shared?.id && state.locales.every((loc) => (found.versions[loc] ?? "") === version(loc))) return;
  const before = JSON.stringify(draftOfEntry());
  if (shared?.id !== state.shared?.id) opened(loadEntries()); // which tells what is shared
  state.shared = shared;
  if (!unkept) followShared(collection, slug, found.locales);
  const written = draftOfEntry();
  const isNew = Object.keys(found.versions).length === 0;
  if (!unkept && (!(state.activeLocale in written) || JSON.stringify(written) !== before)) {
    openEntry(slug, isNew, found.locales, found.versions);
    return;
  }
  // The fields stay as they are: someone may be typing in one.
  state.isNew = isNew;
  state.published = structuredClone(found.locales);
  state.versions = found.versions;
  for (const [loc, doc] of Object.entries(found.locales)) {
    if (loc !== state.activeLocale && !(loc in written)) state.data[loc] = structuredClone(doc);
  }
  updateBadgesAndActions();
  renderLocaleTabs();
  renderEntryMeta(collection, slug);
}

/** Opens an entry as it is on the site, with what is written since. */
function openEntry(slug: string, isNew: boolean, published: Locales, versions: Readonly<Record<string, string>>): void {
  unkept = false;
  state.slug = slug;
  state.isNew = isNew;
  state.published = isNew ? {} : structuredClone(published);
  state.versions = versions;
  state.data = structuredClone({ ...published, ...draftOfEntry() });
  // One that is not written yet has what they share.
  const [source] = Object.keys(state.data);
  for (const loc of state.locales) {
    if (loc in state.data) continue;
    const docs = { ...(source === undefined ? {} : { [source]: ensureLocaleDoc(source) }), [loc]: ensureLocaleDoc(loc) };
    shareDuplicateFields(state.collection?.fields ?? [], docs, source ?? loc);
  }
  if (
    state.compareLocale === state.activeLocale || !state.locales.includes(state.compareLocale ?? "")
  ) {
    state.compareLocale = null;
  }
  renderEntries();
  renderEditor();
}

function randomSlugSuffix(): string {
  const bytes = new Uint8Array(3);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function startNewEntry(): void {
  clearStatus();
  openings++;
  state.shared = null;
  const doc = newEntryDoc(state.collection?.fields ?? [], state.schema?.authors ?? [], state.me);
  state.activeLocale = chosenLocale = state.locales[0] ?? "default";
  openEntry(
    generateDefaultSlug(new Date(), randomSlugSuffix()),
    true,
    Object.fromEntries(state.locales.map((loc) => [loc, structuredClone(doc)])),
    {},
  );
  const firstInput = els.form.querySelector('input[type="text"], textarea');
  if (firstInput instanceof HTMLElement) {
    firstInput.focus();
  }
}

function renderLocaleTabs(): void {
  if (state.locales.length <= 1) {
    els.i18nControls.hidden = true;
    els.topbarSep.hidden = true;
    return;
  }
  els.i18nControls.hidden = false;
  els.topbarSep.hidden = false;

  const statusSymbol = (s: string): string => {
    if (s === "published") return "●";
    if (s === "draft") return "◐";
    return "○";
  };
  const statusLabel = (s: string): string => {
    if (s === "published") return "Published";
    if (s === "draft") return "Draft";
    return "Untranslated";
  };

  els.localeSelect.replaceChildren(
    ...state.locales.map((loc) => {
      const status = getLocaleStatus(loc, Object.keys(state.published), Object.keys(draftOfEntry()));
      return el(
        "option",
        { value: loc, selected: loc === state.activeLocale },
        `${statusSymbol(status)} ${loc.toUpperCase()} — ${statusLabel(status)}`,
      );
    }),
  );
  els.localeSelect.value = state.activeLocale;

  const isComparing = state.compareLocale !== null && state.compareLocale !== state.activeLocale;
  els.compareToggleBtn.classList.toggle("active", isComparing);
  els.compareToggleBtn.setAttribute("aria-pressed", String(isComparing));
  els.compareToggleBtn.textContent = isComparing ? "Compare: On" : "Compare";
}

function renderReferenceFieldCard(
  field: Field,
  refDoc: Readonly<Record<string, unknown>>,
  refLoc: string,
  onCopy: ((val: unknown) => void) | null,
): HTMLElement {
  const val = refDoc[field.name];
  const hasValue = val !== undefined && val !== null &&
    (typeof val !== "string" || val.trim() !== "");

  const head = el(
    "div",
    { class: "compare-ref-head" },
    el("span", { class: "field-label", lang: configLanguage }, field.label || field.name),
    el(
      "div",
      { class: "compare-ref-meta" },
      el("span", { class: "compare-locale-tag" }, refLoc.toUpperCase()),
      onCopy !== null && hasValue
        ? el(
          "button",
          {
            type: "button",
            class: "btn-ghost compare-copy-btn",
            title: `Copy ${refLoc.toUpperCase()} value into ${state.activeLocale.toUpperCase()}`,
            onClick: () => onCopy(val),
          },
          "Copy →",
        )
        : null,
    ),
  );

  let body: HTMLElement;
  if (field.widget === "markdown") {
    const mdText = toStringValue(val);
    if (mdText.trim() === "") {
      body = el("p", { class: "ref-value muted" }, "—");
    } else {
      const preview = el("div", { class: "md-preview ref-md-preview" });
      preview.innerHTML = renderMarkdownPreview(mdText);
      body = preview;
    }
  } else if (field.widget === "list" && Array.isArray(val)) {
    if (val.length === 0) {
      body = el("p", { class: "ref-value muted" }, "—");
    } else {
      body = el(
        "div",
        { class: "ref-list" },
        ...val.map((item, idx) => {
          if (!isRecord(item)) {
            return el("div", { class: "ref-list-item" }, el("p", { class: "ref-value" }, String(item)));
          }
          const title = renderSummaryTemplate(
            field.summary,
            item,
            toStringValue(item.title) || toStringValue(item.name) || `Item ${idx + 1}`,
          );
          const childFields = field.fields ?? [];
          const pairs = childFields
            .map((cf) => ({ label: cf.label || cf.name, value: toStringValue(item[cf.name]) }))
            .filter((p) => p.value !== "");
          return el(
            "div",
            { class: "ref-list-item" },
            el("div", { class: "ref-list-title" }, title),
            pairs.length > 0
              ? el(
                "dl",
                { class: "ref-kv-list" },
                ...pairs.map((p) =>
                  el(
                    "div",
                    { class: "ref-kv" },
                    el("dt", { class: "ref-kv-label" }, p.label),
                    el("dd", { class: "ref-kv-val" }, p.value),
                  )
                ),
              )
              : null,
          );
        }),
      );
    }
  } else if (field.widget === "object" && isRecord(val)) {
    const childFields = field.fields ?? [];
    const pairs = childFields.length > 0
      ? childFields.map((cf) => ({ label: cf.label || cf.name, value: toStringValue(val[cf.name]) }))
      : Object.entries(val).map(([k, v]) => ({ label: k, value: toStringValue(v) }));
    const nonEmpty = pairs.filter((p) => p.value !== "");
    body = nonEmpty.length > 0
      ? el(
        "dl",
        { class: "ref-kv-list" },
        ...nonEmpty.map((p) =>
          el(
            "div",
            { class: "ref-kv" },
            el("dt", { class: "ref-kv-label" }, p.label),
            el("dd", { class: "ref-kv-val" }, p.value),
          )
        ),
      )
      : el("p", { class: "ref-value muted" }, "—");
  } else {
    const text = field.widget === "authors"
      ? authorIds(val).map((id) => authorName(state.schema?.authors ?? [], id)).join(", ")
      : toStringValue(val);
    body = el("p", { class: text === "" ? "ref-value muted" : "ref-value" }, text || "—");
  }
  body.lang = drawnAs(refLoc, configLanguage);

  return el("div", { class: "compare-ref-card" }, head, body);
}

function updateBadgesAndActions(): void {
  const activeIsDraft = state.activeLocale in draftOfEntry();
  const activeIsPublished = state.activeLocale in state.published;
  els.deleteEntryBtn.hidden = !state.collection?.delete || state.isNew || state.slug === null;
  els.previewDraftBtn.hidden = !state.draftPreviewEnabled || state.isNew;
  renderLive();
  const beside = besideShared();
  const apart = beside === "apart" && Object.keys(draftOfEntry()).length > 0;
  els.discardDraftBtn.hidden = !activeIsDraft || apart;
  els.shareDraftBtn.hidden = !state.sharedDrafts || Object.keys(draftOfEntry()).length === 0 || beside === "same" || apart;
  els.shareDraftBtn.textContent = beside === "ahead" ? "Share changes" : "Share draft";
  els.endSharingBtn.hidden = beside === null || beside === "apart";
  els.sharedNotice.hidden = !apart;
  els.sharedNoticeText.textContent =
    `${state.shared?.by ?? ""} shared another draft of this entry. Sharing yours would take the place of theirs.`;
  els.newerNotice.hidden = apart || !outdated(state.activeLocale);
  els.moreMenu.hidden = [els.discardDraftBtn, els.shareDraftBtn, els.endSharingBtn, els.deleteEntryBtn].every((item) => item.hidden);
  els.moreMenu.open = false;
  els.saveBtn.textContent = state.locales.length > 1
    ? `Publish ${state.activeLocale.toUpperCase()}`
    : "Publish";
  if (state.isNew && !activeIsDraft) {
    els.entryBadge.hidden = true;
  } else {
    els.entryBadge.hidden = false;
    const status = getLocaleStatus(
      state.activeLocale,
      activeIsPublished ? [state.activeLocale] : [],
      activeIsDraft ? [state.activeLocale] : [],
    );
    els.entryBadge.className = `badge ${status === "draft" ? "draft" : "published"}`;
    els.entryBadge.textContent = status === "draft"
      ? "Draft"
      : status === "published"
      ? "Published"
      : "Untranslated";
  }
}

/** How the draft here is to the one that is shared; null if none is. */
function besideShared(): ReturnType<Drafts["beside"]> | null {
  const { collection, slug, shared } = state;
  return collection === null || slug === null || shared === null ? null : drafts.beside(collection.name, slug, shared);
}

/**
 * Shares these locales of an entry in place of the draft that is shared of it;
 * {} ends the sharing. Returns what is shared then.
 */
function sendShared(
  col: Collection,
  slug: string,
  known: SharedDraft | null,
  locales: Locales,
  from: Readonly<Record<string, string>>,
): Promise<SharedDraft | null> {
  return api.requestJSON<SharedDraft | null>(
    `${siteApi}collections/${encodeURIComponent(col.name)}/entries/${encodeURIComponent(slug)}/draft`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ locales, from, shared: known?.id ?? "" }),
    },
  );
}

/** Takes a language out of the shared draft that the one here goes with, as it is published or discarded. */
async function withdraw(col: Collection, slug: string, shared: SharedDraft, locale: string): Promise<void> {
  const left = await sendShared(col, slug, shared, without(shared.locales, locale), shared.from);
  if (left !== null && locale in shared.locales && Object.keys(drafts.get(col.name, slug)).length > 0) {
    drafts.onto(col.name, slug, left);
  }
  if (state.collection === col && state.slug === slug) state.shared = left;
}

async function shareDraft(): Promise<void> {
  const { collection, slug, shared } = state;
  if (collection === null || slug === null) return;
  clearStatus();
  if (unkept) {
    showStatus("Not shared: this browser could not keep the last of what you wrote.", "err");
    return;
  }
  const question = "Share this draft?\n\nEveryone who writes to this site can go on with it. " +
    "Whoever can read the site's repository can read it too: anyone at all, if the repository is public.";
  if (shared === null && !confirm(question)) return;
  els.shareDraftBtn.disabled = true;
  try {
    const sent = await sendShared(collection, slug, shared, draftOfEntry(), draftFrom());
    if (sent !== null) drafts.onto(collection.name, slug, sent);
    if (state.collection === collection && state.slug === slug) {
      state.shared = sent;
      renderEntryMeta(collection, slug); // its ID stays from now on
      updateBadgesAndActions();
    }
    showStatus("Draft shared. It is not on the site until it is published.", "ok");
    await loadEntries();
  } catch (err) {
    if (err instanceof ApiError && err.status === 409) {
      await loadEntries().then(lookForNewer).catch(() => {
        // reason: that it was not shared is said in any case.
      });
    }
    showStatus(`Not shared: ${errorMessage(err)}`, "err");
  } finally {
    els.shareDraftBtn.disabled = false;
  }
}

async function endSharing(): Promise<void> {
  const { collection, slug, shared } = state;
  if (collection === null || slug === null || shared === null) return;
  if (!confirm("Stop sharing this draft? It stays in this browser, and others no longer have it.")) return;
  clearStatus();
  try {
    drafts.onto(collection.name, slug, shared); // also what others wrote of it stays here
    await sendShared(collection, slug, shared, {}, {});
    drafts.follow(collection.name, slug, null);
    if (state.collection === collection && state.slug === slug) {
      state.shared = null;
      renderEntryMeta(collection, slug);
      updateBadgesAndActions();
    }
    showStatus("The draft is in this browser alone again.", "ok");
    await loadEntries();
  } catch (err) {
    showStatus(`Still shared: ${errorMessage(err)}`, "err");
  }
}

/** Has the shared draft in place of the one that is written here. */
function takeShared(): void {
  const { collection, slug } = state;
  if (collection === null || slug === null) return;
  keep({}, {});
  followShared(collection, slug, state.published);
  openEntry(slug, state.isNew, state.published, state.versions);
}

function keepOverShared(): void {
  const { collection, slug, shared } = state;
  if (collection === null || slug === null || shared === null) return;
  drafts.onto(collection.name, slug, shared);
  updateBadgesAndActions();
}

function copyText(text: string, btn: HTMLButtonElement): void {
  if (!navigator.clipboard) return;
  navigator.clipboard.writeText(text).then(() => {
    const original = btn.textContent;
    btn.textContent = "Copied";
    globalThis.setTimeout(() => {
      btn.textContent = original;
    }, 1200);
  }).catch((err: unknown) => {
    showStatus(`Copy failed: ${errorMessage(err)}`, "err");
  });
}

function renderEntryMeta(col: Collection, slug: string): void {
  const defaultLocale = state.schema?.i18n?.defaultLocale ?? state.locales[0];
  const baseUrl = state.schema?.siteUrl || (state.previewEnabled ? state.previewUrl : "");
  const filePath = buildEntryFilePath(col, slug, state.activeLocale);
  const publicUrl = buildEntryPublicUrl(baseUrl, col, slug, state.activeLocale, defaultLocale);

  if (state.isNew) {
    const fileCode = el("code", { class: "meta-code" }, filePath);
    const urlCode = el("code", { class: "meta-code" }, publicUrl ? `${publicUrl} (after publish)` : "");
    const updatePreviewMeta = (nextSlug: string): void => {
      const nextFile = buildEntryFilePath(col, nextSlug, state.activeLocale);
      const nextUrl = buildEntryPublicUrl(baseUrl, col, nextSlug, state.activeLocale, defaultLocale);
      fileCode.textContent = nextFile;
      urlCode.textContent = nextUrl ? `${nextUrl} (after publish)` : "";
    };
    const slugInput = el("input", {
      type: "text",
      class: "meta-slug-input",
      "aria-label": "Entry slug",
      value: slug,
      placeholder: "2026-12-23-a4f9c2",
      disabled: state.shared !== null, // the shared draft goes by it
      onInput: (e) => {
        const target = e.target as HTMLInputElement;
        updatePreviewMeta(target.value.trim());
      },
      onBlur: (e) => {
        const target = e.target as HTMLInputElement;
        const next = sanitizeSlugInput(target.value);
        if (next === "" || listedEntries().some((entry) => entry.slug === next)) {
          if (next !== state.slug && next !== "") showStatus(`There is an entry ${next} already.`, "err");
        } else {
          const written = draftOfEntry();
          keep({}, {});
          state.slug = next;
          keep(written, {});
          renderEntries();
          livePage.follow();
        }
        target.value = state.slug ?? "";
        updatePreviewMeta(target.value);
      },
    });
    const newItems: HTMLElement[] = [
      el(
        "div",
        { class: "meta-item" },
        el("span", { class: "meta-key" }, "ID"),
        el(
          "span",
          { class: "meta-slug-wrap" },
          el("span", { class: "meta-slug-prefix" }, `${col.name}/`),
          slugInput,
        ),
      ),
      el(
        "div",
        { class: "meta-item" },
        el("span", { class: "meta-key" }, "File"),
        fileCode,
      ),
    ];
    if (publicUrl !== null) {
      newItems.push(
        el(
          "div",
          { class: "meta-item" },
          el("span", { class: "meta-key" }, "URL"),
          urlCode,
        ),
      );
    }
    els.entryMeta.replaceChildren(...newItems);
    return;
  }

  const idText = slug !== "" ? `${col.name}/${slug}` : `${col.name}/(auto)`;
  const items: HTMLElement[] = [
    el(
      "div",
      { class: "meta-item" },
      el("span", { class: "meta-key" }, "ID"),
      el("code", { class: "meta-code" }, idText),
      slug !== ""
        ? el(
          "button",
          {
            type: "button",
            class: "meta-copy-btn",
            onClick: (e) => copyText(idText, e.currentTarget as HTMLButtonElement),
          },
          "Copy",
        )
        : null,
    ),
  ];

  if (filePath !== "") {
    items.push(
      el(
        "div",
        { class: "meta-item" },
        el("span", { class: "meta-key" }, "File"),
        el("code", { class: "meta-code" }, filePath),
      ),
    );
  }

  if (publicUrl !== null) {
    items.push(
      el(
        "div",
        { class: "meta-item" },
        el("span", { class: "meta-key" }, "URL"),
        el(
          "a",
          { class: "meta-link", href: publicUrl, target: "_blank", rel: "noopener" },
          `${publicUrl} ↗`,
        ),
        el(
          "button",
          {
            type: "button",
            class: "meta-copy-btn",
            onClick: (e) => copyText(publicUrl, e.currentTarget as HTMLButtonElement),
          },
          "Copy",
        ),
      ),
    );
  }

  els.entryMeta.replaceChildren(...items);
}

function renderEditor(): void {
  const col = state.collection;
  if (col === null) return;
  const doc = ensureLocaleDoc(state.activeLocale);
  for (const shown of [els.form, els.entryTitle, els.topbarTitle]) shown.lang = drawnAs(state.activeLocale, configLanguage);

  const heading = toStringValue(doc.title) || state.slug || col.name;
  els.entryTitle.textContent = heading;
  els.topbarTitle.textContent = heading;
  renderEntryMeta(col, state.slug ?? "");
  els.saveBtn.disabled = false;
  updateBadgesAndActions();

  renderLocaleTabs();
  state.toggleMarkdownPreview = null;

  const refLoc = state.compareLocale !== null && state.compareLocale !== state.activeLocale
    ? state.compareLocale
    : null;
  els.workspace.classList.toggle("comparing-wide", refLoc !== null);

  if (refLoc === null) {
    els.form.replaceChildren(...col.fields.map((field) => renderField(field, doc, true)));
    return;
  }

  const refDoc = state.data[refLoc] ?? {};
  const refLabel = state.locales.length > 2
    ? el(
      "div",
      { class: "compare-ref-meta" },
      el("span", { class: "compare-col-label" }, "Reference"),
      el(
        "select",
        {
          class: "compare-ref-select",
          "aria-label": "Reference locale",
          onChange: (e) => {
            const target = e.target as HTMLSelectElement;
            chooseLocales(switchCompareLocale(
              { activeLocale: state.activeLocale, compareLocale: state.compareLocale },
              target.value,
              state.locales,
            ));
          },
        },
        ...state.locales.map((loc) =>
          el("option", { value: loc, selected: loc === refLoc }, loc.toUpperCase())
        ),
      ),
    )
    : el("div", { class: "compare-col-label" }, `Reference · ${refLoc.toUpperCase()} (read-only)`);

  const swapBtn = el(
    "button",
    {
      type: "button",
      class: "btn-ghost compare-swap-btn",
      title: "Swap reference and editing locales",
      onClick: () => {
        chooseLocales(swapCompareLocales({
          activeLocale: state.activeLocale,
          compareLocale: state.compareLocale,
        }));
      },
    },
    "⇄ Swap",
  );

  const headerRow = el(
    "div",
    { class: "compare-header-row" },
    el("div", { class: "compare-col-head" }, refLabel, swapBtn),
    el(
      "div",
      { class: "compare-col-head" },
      el("div", { class: "compare-col-label" }, `Editing · ${state.activeLocale.toUpperCase()}`),
    ),
  );
  const rows = col.fields.map((field) => {
    const canCopy = field.widget !== "list" && field.widget !== "object";
    const copyHandler = canCopy
      ? (val: unknown) => {
        doc[field.name] = structuredClone(val);
        edited();
        renderEditor();
      }
      : null;
    return el(
      "div",
      { class: "compare-row" },
      renderReferenceFieldCard(field, refDoc, refLoc, copyHandler),
      renderField(field, doc, true),
    );
  });
  els.form.replaceChildren(headerRow, ...rows);
}

function renderAuthorsInput(field: Field, container: Record<string, unknown>): HTMLElement {
  const authors = state.schema?.authors ?? [];
  const row = el("div", { class: "author-row" });

  const setAuthors = (ids: readonly string[]): void => {
    // An empty list, not a missing key, so that the other locales lose them too.
    container[field.name] = ids;
    edited();
    render();
  };
  const render = (): void => {
    const chosen = authorIds(container[field.name]);
    const others = authors.filter((author) => !chosen.includes(author.id));
    row.replaceChildren(
      ...chosen.map((id) => {
        const name = authorName(authors, id);
        return el(
          "span",
          { class: "author-chip" },
          name,
          el("button", {
            type: "button",
            class: "author-remove",
            "aria-label": `Remove ${name}`,
            onClick: () => setAuthors(chosen.filter((other) => other !== id)),
          }, "×"),
        );
      }),
    );
    if (others.length === 0) return;
    const add = el(
      "select",
      { class: "author-add", "aria-label": `Add to ${field.label || field.name}` },
      el("option", { value: "" }, "+ Add author"),
      ...others.map((author) => el("option", { value: author.id }, author.name)),
    );
    add.addEventListener("change", () => setAuthors([...chosen, add.value]));
    row.append(add);
  };
  render();
  return row;
}

function renderField(
  field: Field,
  container: Record<string, unknown>,
  topLevel: boolean,
): HTMLElement {
  const label = el(
    "label",
    { class: "field-label", lang: configLanguage },
    field.label || field.name,
    field.required ? el("span", { class: "req", "aria-hidden": "true" }, "*") : null,
  );
  const hint = field.hint ? el("p", { class: "field-hint", lang: configLanguage }, field.hint) : null;
  const wrapperClass = topLevel ? "field" : "nested-field";
  const value = container[field.name];

  switch (field.widget) {
    case "text": {
      const counter = el("span", {}, `${countChars(toStringValue(value))} chars`);
      const textarea = el(
        "textarea",
        {
          onInput: (e) => {
            const target = e.target as HTMLTextAreaElement;
            container[field.name] = target.value;
            counter.textContent = `${countChars(target.value)} chars`;
            autoResize(target);
            edited();
          },
        },
        toStringValue(value),
      );
      queueMicrotask(() => autoResize(textarea));
      return el(
        "div",
        { class: wrapperClass },
        label,
        hint,
        textarea,
        el("div", { class: "card-footer" }, counter),
      );
    }

    case "markdown": {
      type MdMode = "edit" | "split" | "preview";
      let mode: MdMode = "edit";
      let syncRafPending = false;
      let composing = false;
      const name = field.label || field.name;
      const mod = onMac ? "⌘" : "Ctrl+";

      const formatStats = (text: string): string => {
        const chars = countChars(text);
        if (chars === 0) return "0 chars";
        const mins = estimateReadingMinutes(text);
        return `${chars} chars · ~${mins} min read`;
      };

      const preview = el("div", { class: "md-preview", hidden: true });
      const counter = el("span", {}, formatStats(toStringValue(value)));
      const outlinePanel = el("nav", {
        class: "md-outline",
        "aria-label": "Document outline",
        hidden: true,
      });
      const outlineBtn = el("button", {
        type: "button",
        class: "md-tool",
        "aria-expanded": "false",
        hidden: true,
      }, "Outline");

      const textarea = el(
        "textarea",
        {
          class: "md-area",
          "aria-label": name,
          onInput: (e) => {
            const target = e.target as HTMLTextAreaElement;
            container[field.name] = target.value;
            counter.textContent = formatStats(target.value);
            edited();
            fitHeight();
            updateOutline(target.value);
            if (mode !== "edit") {
              preview.innerHTML = renderMarkdownPreview(target.value);
            }
          },
        },
        toStringValue(value),
      );

      // Where the browser does not grow a text area with its text by itself.
      const fitHeight = (): void => {
        if (CSS.supports("field-sizing", "content")) return;
        const { scrollX, scrollY } = globalThis;
        textarea.style.height = "";
        if (mode !== "edit") return;
        textarea.style.height = `${textarea.scrollHeight}px`;
        globalThis.scrollTo(scrollX, scrollY); // it may have been cut short meanwhile
      };
      if (!CSS.supports("field-sizing", "content")) {
        let width = 0;
        new ResizeObserver(() => {
          if (textarea.clientWidth === width) return;
          width = textarea.clientWidth;
          fitHeight();
        }).observe(textarea);
      }

      // Where the text begins once one has scrolled and the bars stick to the top.
      const barBottom = (): number => parseFloat(getComputedStyle(head).top) + head.offsetHeight;

      const showLine = (offset: number): void => {
        const top = lineTop(textarea, offset);
        if (mode === "split") {
          textarea.scrollTop = top;
          return;
        }
        globalThis.scrollBy({ top: textarea.getBoundingClientRect().top + top - barBottom() });
      };

      const updateOutline = (md: string): void => {
        const headings = extractMarkdownHeadings(md);
        outlineBtn.hidden = headings.length === 0;
        outlineBtn.textContent = `Outline (${headings.length})`;
        if (headings.length === 0) {
          outlineBtn.setAttribute("aria-expanded", "false");
          outlinePanel.hidden = true;
          outlinePanel.replaceChildren();
          return;
        }
        outlinePanel.replaceChildren(
          ...headings.map((h, idx) =>
            el(
              "button",
              {
                type: "button",
                class: `md-outline-item level-${Math.min(4, Math.max(1, h.level))}`,
                onClick: () => {
                  const heading = preview.querySelectorAll("h1, h2, h3, h4")[idx];
                  if (mode === "preview") {
                    if (heading === undefined) return;
                    globalThis.scrollBy({ top: heading.getBoundingClientRect().top - barBottom() });
                    return;
                  }
                  textarea.focus({ preventScroll: true });
                  textarea.setSelectionRange(h.offset, h.offset);
                  showLine(h.offset);
                },
              },
              h.text,
            )
          ),
        );
      };

      /** Has a button show and hide a panel. */
      const opens = (button: HTMLButtonElement, panel: HTMLElement): void => {
        button.addEventListener("click", () => {
          panel.hidden = !panel.hidden;
          button.setAttribute("aria-expanded", String(!panel.hidden));
        });
      };
      opens(outlineBtn, outlinePanel);

      const uploadNote = el("p", { class: "md-upload", role: "status", hidden: true });

      const uploadInlineImages = async (files: readonly File[]): Promise<void> => {
        for (const [index, file] of files.entries()) {
          uploadNote.hidden = false;
          uploadNote.textContent = files.length === 1
            ? `Uploading ${file.name}…`
            : `Uploading ${file.name} (${index + 1} of ${files.length})…`;
          await uploadInlineImage(file, index > 0);
        }
        uploadNote.hidden = true;
      };

      const uploadInlineImage = async (file: File, onNewLine: boolean): Promise<void> => {
        try {
          const form = new FormData();
          form.append("file", file);
          const res = await api.requestJSON<MediaUploadResponse>(`${siteApi}media`, {
            method: "POST",
            body: form,
          });
          const snippet = `![${file.name}](${res.url})`;
          if (composing) {
            // Text put in between would break what the input method is at.
            await new Promise((resolve) => textarea.addEventListener("compositionend", () => setTimeout(resolve), { once: true }));
          }
          if (!textarea.isConnected) {
            showStatus(`Uploaded, but its entry is no longer open. To add it there: ${snippet}`, "ok");
            return;
          }
          const writesElsewhere = document.activeElement !== textarea && document.activeElement !== document.body;
          const edit = insertText(textarea.selectionStart, textarea.selectionEnd, onNewLine ? `\n${snippet}` : snippet);
          if (writesElsewhere || textarea.hidden) {
            textarea.setRangeText(edit.insert, edit.from, edit.to, "end");
            textarea.dispatchEvent(new Event("input", { bubbles: true }));
          } else {
            typeEdit(textarea, edit);
          }
          showStatus(`Uploaded ${res.url}`, "ok");
        } catch (err) {
          showStatus(`Upload failed: ${errorMessage(err)}`, "err");
        }
      };

      const inlineImageInput = el("input", {
        type: "file",
        accept: "image/*",
        multiple: true,
        hidden: true,
        onChange: (e) => {
          const target = e.target as HTMLInputElement;
          const files = [...target.files ?? []];
          target.value = ""; // so that the same file can be chosen again
          textarea.focus({ preventScroll: true });
          void uploadInlineImages(files);
        },
      });

      const wrapIn = (before: string, after: string, placeholder: string) => (): void =>
        typeEdit(
          textarea,
          wrapSelection(textarea.value, textarea.selectionStart, textarea.selectionEnd, before, after, placeholder),
        );
      const block = (before: string, after: string, placeholder: string) => (): void =>
        typeEdit(
          textarea,
          wrapBlock(textarea.value, textarea.selectionStart, textarea.selectionEnd, before, after, placeholder),
        );
      const lines = (prefix: string, placeholder: string) => (): void =>
        typeEdit(
          textarea,
          prefixLines(textarea.value, textarea.selectionStart, textarea.selectionEnd, prefix, placeholder),
        );
      const bold = wrapIn("**", "**", "bold");
      const italic = wrapIn("*", "*", "italic");
      const link = wrapIn("[", "](https://)", "link");

      const cheatsheet = el(
        "div",
        { class: "md-cheatsheet", hidden: true },
        el("code", {}, "```ts"),
        " Code block  ·  ",
        el("code", {}, "~~text~~"),
        " Strikethrough  ·  ",
        el("code", {}, "- [ ] task"),
        " Checklist  ·  ",
        el("code", {}, "> quote"),
        " Quote  ·  ",
        el("code", {}, "| A | B |"),
        " Table  ·  ",
        el("code", {}, `${mod}B`),
        " ",
        el("code", {}, `${mod}I`),
        " ",
        el("code", {}, `${mod}K`),
        " Bold, italic, link  ·  ",
        el("code", {}, "Ctrl+P"),
        " Split preview  ·  ",
        el("code", {}, "Ctrl+\\"),
        " Toggle sidebar  ·  Paste a URL on selected words to link them  ·  Paste or drop images to upload them",
      );

      const tool = (label: string, face: Child, onClick: () => void): HTMLButtonElement =>
        el("button", { type: "button", class: "md-tool", title: label, "aria-label": label, onClick }, face);

      const syntaxBtn = el("button", {
        type: "button",
        class: "md-tool",
        title: "Markdown syntax guide",
        "aria-label": "Markdown syntax guide",
        "aria-expanded": "false",
      }, "?");
      opens(syntaxBtn, cheatsheet);

      const formatBar = el(
        "div",
        { class: "md-format-bar", role: "group", "aria-label": "Formatting" },
        tool("Heading", "H2", lines("## ", "Heading")),
        tool(`Bold (${mod}B)`, el("strong", {}, "B"), bold),
        tool(`Italic (${mod}I)`, el("em", {}, "I"), italic),
        tool("Strikethrough", icon("strike"), wrapIn("~~", "~~", "strikethrough")),
        tool(`Link (${mod}K)`, icon("link"), link),
        tool("Image", icon("image"), () => inlineImageInput.click()),
        el("span", { class: "md-tool-sep", "aria-hidden": "true" }),
        tool("List", icon("list"), lines("- ", "Item")),
        tool("Checklist", icon("task"), lines("- [ ] ", "Task")),
        tool("Quote", icon("quote"), lines("> ", "Quote")),
        tool("Code", icon("code"), wrapIn("`", "`", "code")),
        tool("Code block", icon("codeBlock"), block("```ts\n", "\n```", "// code")),
        tool(
          "Table",
          icon("table"),
          block("| Column 1 | Column 2 |\n| --- | --- |\n| ", " | Value 2 |", "Value 1"),
        ),
        syntaxBtn,
        inlineImageInput,
      );

      textarea.addEventListener("compositionstart", () => {
        composing = true;
      });
      textarea.addEventListener("compositionend", () => {
        composing = false;
      });
      textarea.addEventListener("keydown", (e) => {
        // 229 is the Enter that takes what an input method offers; Safari sends it once composing is over.
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
          if (textarea.selectionStart !== textarea.selectionEnd) return;
          const edit = continueLine(textarea.value, textarea.selectionStart);
          if (edit === null) return;
          e.preventDefault();
          typeEdit(textarea, edit);
          return;
        }
        // On a Mac, Ctrl with these letters moves the caret and deletes.
        if (!(onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey) || e.shiftKey || e.altKey) return;
        const format = { b: bold, i: italic, k: link }[e.key.toLowerCase()];
        if (format === undefined) return;
        e.preventDefault();
        format();
      });

      textarea.addEventListener("scroll", () => {
        if (mode !== "split" || syncRafPending) return;
        syncRafPending = true;
        globalThis.requestAnimationFrame(() => {
          syncRafPending = false;
          syncPreview();
        });
      });
      const syncPreview = (): void => {
        preview.scrollTop = computeSyncedScrollTop(
          textarea.scrollTop,
          textarea.scrollHeight,
          textarea.clientHeight,
          preview.scrollHeight,
          preview.clientHeight,
        );
      };

      textarea.addEventListener("dragover", (e) => {
        if (!e.dataTransfer?.types.includes("Files")) return;
        e.preventDefault();
        wrap.classList.add("md-dropping");
      });
      textarea.addEventListener("dragleave", () => wrap.classList.remove("md-dropping"));
      textarea.addEventListener("drop", (e) => {
        wrap.classList.remove("md-dropping");
        const images = [...e.dataTransfer?.files ?? []].filter((file) => file.type.startsWith("image/"));
        if (images.length === 0) return;
        e.preventDefault();
        textarea.focus({ preventScroll: true });
        void uploadInlineImages(images);
      });
      textarea.addEventListener("paste", (e) => {
        const data = e.clipboardData;
        if (data === null) return;
        const { selectionStart: from, selectionEnd: to } = textarea;
        const linked = linkFromPaste(textarea.value.slice(from, to), data.getData("text/plain"));
        if (linked !== null) {
          e.preventDefault();
          typeEdit(textarea, insertText(from, to, linked));
          return;
        }
        for (const item of data.items) {
          const file = item.type.startsWith("image/") ? item.getAsFile() : null;
          if (file === null) continue;
          e.preventDefault();
          void uploadInlineImages([file]);
          break;
        }
      });

      const wrap = el("div", { class: "md-editor-wrap" }, textarea, preview);
      const modeBtn = (label: string, to: MdMode, title: string): HTMLButtonElement =>
        el("button", { type: "button", class: "md-mode", title, onClick: () => setMode(to) }, label);
      const modeBtns: Readonly<Record<MdMode, HTMLButtonElement>> = {
        edit: modeBtn("Edit", "edit", "Write"),
        split: modeBtn("Split", "split", "Write beside the preview (Ctrl+P)"),
        preview: modeBtn("Preview", "preview", "Read it as an article"),
      };
      const head = el(
        "div",
        { class: "md-head" },
        el(
          "div",
          { class: "md-toolbar" },
          formatBar,
          el(
            "div",
            { class: "md-views" },
            outlineBtn,
            el("div", { class: "md-modes", role: "group", "aria-label": "View" }, ...Object.values(modeBtns)),
          ),
        ),
        outlinePanel,
        cheatsheet,
        uploadNote,
      );

      /** How far one has read, from 0 to 1, by what is at the top. */
      const place = (): number => {
        const shown = mode === "preview" ? preview : textarea;
        if (mode === "split") return shown.scrollTop / Math.max(1, shown.scrollHeight);
        const { top, height } = shown.getBoundingClientRect();
        return Math.max(0, Math.min(1, (barBottom() - top) / Math.max(1, height)));
      };
      const goTo = (at: number): void => {
        if (mode === "split") {
          textarea.scrollTop = at * textarea.scrollHeight;
          if (document.activeElement === textarea) {
            const caret = lineTop(textarea, textarea.selectionStart) - textarea.scrollTop;
            if (caret < 0 || caret > textarea.clientHeight * 0.9) textarea.scrollTop += caret - textarea.clientHeight / 2;
          }
          syncPreview();
          if (at > 0) globalThis.scrollBy({ top: wrap.getBoundingClientRect().top - barBottom() });
          return;
        }
        if (at === 0) return;
        const { top, height } = (mode === "preview" ? preview : textarea).getBoundingClientRect();
        globalThis.scrollBy({ top: top + at * height - barBottom() });
      };

      const setMode = (nextMode: MdMode): void => {
        const at = textarea.isConnected ? place() : 0;
        mode = nextMode;
        textarea.hidden = mode === "preview";
        preview.hidden = mode === "edit";
        formatBar.hidden = mode === "preview";
        cheatsheet.hidden = mode === "preview" || syntaxBtn.getAttribute("aria-expanded") !== "true";
        wrap.classList.toggle("md-split", mode === "split");
        if (mode !== "edit") preview.innerHTML = renderMarkdownPreview(toStringValue(container[field.name]));
        for (const [of, button] of Object.entries(modeBtns)) button.setAttribute("aria-pressed", String(of === mode));
        fitHeight();
        if (textarea.isConnected) goTo(at);
      };
      if (state.toggleMarkdownPreview === null) {
        state.toggleMarkdownPreview = () => {
          setMode(mode === "split" ? "edit" : "split");
        };
      }
      updateOutline(toStringValue(value));
      setMode("edit");

      return el(
        "div",
        { class: `${wrapperClass} md-field` },
        label,
        hint,
        el(
          "div",
          { class: "md-editor" },
          head,
          wrap,
          el("div", { class: "card-footer" }, counter),
        ),
      );
    }

    case "datetime": {
      const dateOnly = field.timeFormat === false;
      return el(
        "div",
        { class: wrapperClass },
        label,
        el("input", {
          type: dateOnly ? "date" : "datetime-local",
          value: normalizeDateInput(value, dateOnly),
          onInput: (e) => {
            const target = e.target as HTMLInputElement;
            container[field.name] = target.value;
          },
        }),
        hint,
      );
    }

    case "select":
      return el(
        "div",
        { class: wrapperClass },
        label,
        el(
          "select",
          {
            onChange: (e) => {
              const target = e.target as HTMLSelectElement;
              container[field.name] = target.value;
            },
          },
          el("option", { value: "" }, "—"),
          ...(field.options ?? []).map((opt) =>
            el("option", { value: opt, selected: value === opt }, opt)
          ),
        ),
        hint,
      );

    case "authors":
      return el(
        "div",
        { class: wrapperClass },
        label,
        renderAuthorsInput(field, container),
        hint,
      );

    case "boolean":
      return el(
        "div",
        { class: wrapperClass },
        el(
          "label",
          { class: "field-label" },
          el("input", {
            type: "checkbox",
            checked: Boolean(value),
            onChange: (e) => {
              const target = e.target as HTMLInputElement;
              container[field.name] = target.checked;
            },
          }),
          ` ${field.label || field.name}`,
        ),
        hint,
      );

    case "number":
      return el(
        "div",
        { class: wrapperClass },
        label,
        el("input", {
          type: "number",
          value: toStringValue(value),
          onInput: (e) => {
            const target = e.target as HTMLInputElement;
            container[field.name] = target.value === "" ? null : Number(target.value);
          },
        }),
        hint,
      );

    case "image": {
      const textInput = el("input", {
        type: "text",
        value: toStringValue(value),
        onInput: (e) => {
          const target = e.target as HTMLInputElement;
          container[field.name] = target.value;
        },
      });
      const fileInput = el("input", {
        type: "file",
        accept: "image/*",
        hidden: true,
        onChange: (e) => {
          const target = e.target as HTMLInputElement;
          const file = target.files?.[0];
          if (file === undefined) return;
          void (async () => {
            try {
              const form = new FormData();
              form.append("file", file);
              const res = await api.requestJSON<MediaUploadResponse>(`${siteApi}media`, {
                method: "POST",
                body: form,
              });
              if (!textInput.isConnected) {
                showStatus(`Uploaded, but its entry is no longer open. To add it there: ${res.url}`, "ok");
                return;
              }
              container[field.name] = res.url;
              textInput.value = res.url;
              edited();
              showStatus(`Uploaded ${res.url}`, "ok");
            } catch (err) {
              showStatus(`Upload failed: ${errorMessage(err)}`, "err");
            }
          })();
        },
      });
      return el(
        "div",
        { class: wrapperClass },
        label,
        el(
          "div",
          { class: "image-row" },
          textInput,
          el(
            "button",
            { type: "button", class: "btn-ghost", onClick: () => fileInput.click() },
            "Upload",
          ),
          fileInput,
        ),
        hint,
      );
    }

    case "object": {
      const rawObj = container[field.name];
      const obj = isRecord(rawObj) ? rawObj : {};
      const group = el(
        "div",
        { class: "object-group" },
        ...(field.fields ?? []).map((child) => renderField(child, obj, false)),
      );
      const attach = (): void => {
        if (container[field.name] === undefined) {
          container[field.name] = obj;
        }
      };
      group.addEventListener("input", attach);
      group.addEventListener("change", attach);
      return el("div", { class: wrapperClass }, label, hint, group);
    }

    case "list": {
      const rawList = container[field.name];
      const isScalarList = (field.fields ?? []).length === 0;
      const listContainer = el("div", { class: "list-items" });
      const countBadge = el("span", { class: "list-count" });

      if (isScalarList) {
        const items: string[] = Array.isArray(rawList)
          ? rawList.map((item) => toStringValue(item))
          : [];
        const commitItems = (): void => {
          container[field.name] = items;
          edited();
        };
        const rerenderScalar = (focusIdx = -1): void => {
          countBadge.textContent = `${items.length} ${items.length === 1 ? "item" : "items"}`;
          if (items.length === 0) {
            listContainer.replaceChildren(
              el("div", { class: "list-empty" }, "No items yet. Click “+ Add item” to create one."),
            );
            return;
          }
          listContainer.replaceChildren(
            ...items.map((val, idx) => {
              const input = el("input", {
                type: "text",
                value: val,
                onInput: () => {
                  items[idx] = input.value;
                  commitItems();
                },
              });
              if (idx === focusIdx) queueMicrotask(() => input.focus());
              return el(
                "div",
                { class: "list-item scalar-list-row" },
                input,
                el(
                  "div",
                  { class: "list-item-actions" },
                  el("button", {
                    type: "button",
                    class: "btn-ghost",
                    onClick: () => {
                      const prev = items[idx - 1];
                      if (idx === 0 || prev === undefined) return;
                      items[idx - 1] = items[idx] ?? "";
                      items[idx] = prev;
                      commitItems();
                      rerenderScalar();
                    },
                  }, "↑"),
                  el("button", {
                    type: "button",
                    class: "btn-ghost",
                    onClick: () => {
                      const next = items[idx + 1];
                      if (next === undefined) return;
                      items[idx + 1] = items[idx] ?? "";
                      items[idx] = next;
                      commitItems();
                      rerenderScalar();
                    },
                  }, "↓"),
                  el("button", {
                    type: "button",
                    class: "btn-ghost btn-danger",
                    onClick: () => {
                      items.splice(idx, 1);
                      commitItems();
                      rerenderScalar();
                    },
                  }, "Delete"),
                ),
              );
            }),
          );
        };
        rerenderScalar();
        return el(
          "div",
          { class: wrapperClass },
          el(
            "div",
            { class: "sidebar-row" },
            el("div", { class: "list-head-left" }, label, countBadge),
            el(
              "button",
              {
                type: "button",
                class: "btn-ghost",
                onClick: () => {
                  items.push("");
                  commitItems();
                  rerenderScalar(items.length - 1);
                },
              },
              "+ Add item",
            ),
          ),
          hint,
          listContainer,
        );
      }

      const items: Record<string, unknown>[] = Array.isArray(rawList)
        ? rawList.map((item) => (isRecord(item) ? item : {}))
        : [];
      const commitItems = (): void => {
        container[field.name] = items;
        edited();
      };

      const itemTitle = (obj: Readonly<Record<string, unknown>>, idx: number): string => {
        const fallback = toStringValue(obj.title) || toStringValue(obj.name) ||
          toStringValue(obj.label) || `Item ${idx + 1}`;
        return renderSummaryTemplate(field.summary, obj, fallback);
      };

      const rerenderList = (openIndex = -1): void => {
        countBadge.textContent = `${items.length} ${items.length === 1 ? "item" : "items"}`;
        if (items.length === 0) {
          listContainer.replaceChildren(
            el("div", { class: "list-empty" }, "No items yet. Click “+ Add item” to create one."),
          );
          return;
        }
        listContainer.replaceChildren(
          ...items.map((obj, idx) => {
            const isOpen = idx === openIndex;
            const body = el("div", { class: "list-item-body", hidden: !isOpen });
            const chevron = el("span", { class: "list-chevron" }, isOpen ? "▾" : "▸");
            const titleSpan = el("span", { class: "list-item-title" }, itemTitle(obj, idx));

            body.append(...(field.fields ?? []).map((cf) => renderField(cf, obj, false)));
            body.addEventListener("input", () => {
              titleSpan.textContent = itemTitle(obj, idx);
              commitItems();
            });

            const head = el(
              "div",
              {
                class: "list-item-head",
                onClick: (e) => {
                  if (e.target instanceof Element && e.target.closest("button")) return;
                  body.hidden = !body.hidden;
                  chevron.textContent = body.hidden ? "▸" : "▾";
                },
              },
              el("div", { class: "list-head-left" }, chevron, titleSpan),
              el(
                "div",
                { class: "list-item-actions" },
                el(
                  "button",
                  {
                    type: "button",
                    class: "btn-ghost",
                    onClick: () => {
                      const prev = items[idx - 1];
                      if (idx === 0 || prev === undefined) return;
                      items[idx - 1] = obj;
                      items[idx] = prev;
                      commitItems();
                      rerenderList(idx - 1);
                    },
                  },
                  "↑",
                ),
                el(
                  "button",
                  {
                    type: "button",
                    class: "btn-ghost",
                    onClick: () => {
                      const next = items[idx + 1];
                      if (next === undefined) return;
                      items[idx + 1] = obj;
                      items[idx] = next;
                      commitItems();
                      rerenderList(idx + 1);
                    },
                  },
                  "↓",
                ),
                el(
                  "button",
                  {
                    type: "button",
                    class: "btn-ghost btn-danger",
                    onClick: () => {
                      items.splice(idx, 1);
                      commitItems();
                      rerenderList();
                    },
                  },
                  "Delete",
                ),
              ),
            );
            return el("div", { class: "list-item" }, head, body);
          }),
        );
      };

      rerenderList();
      return el(
        "div",
        { class: wrapperClass },
        el(
          "div",
          { class: "sidebar-row" },
          el("div", { class: "list-head-left" }, label, countBadge),
          el(
            "button",
            {
              type: "button",
              class: "btn-ghost",
              onClick: () => {
                items.push({});
                commitItems();
                rerenderList(items.length - 1);
              },
            },
            "+ Add item",
          ),
        ),
        hint,
        listContainer,
      );
    }

    default:
      return el(
        "div",
        { class: wrapperClass },
        label,
        el("input", {
          type: "text",
          value: toStringValue(value),
          onInput: (e) => {
            const target = e.target as HTMLInputElement;
            container[field.name] = target.value;
            if (topLevel && field.name === "title") {
              els.entryTitle.textContent = target.value || state.slug || "";
            }
          },
        }),
        hint,
      );
  }
}

function activeLocalePayload(): Record<string, Record<string, unknown>> {
  return { [state.activeLocale]: ensureLocaleDoc(state.activeLocale) };
}

async function discardDraft(): Promise<void> {
  const { collection, slug, activeLocale, shared } = state;
  if (collection === null || slug === null) return;
  if (shared !== null && activeLocale in shared.locales) {
    if (!confirm("This draft is shared. Discard it for everyone?")) return;
    try {
      await withdraw(collection, slug, shared, activeLocale);
    } catch (err) {
      showStatus(`Not discarded: ${errorMessage(err)}`, "err");
      return;
    }
    if (state.collection !== collection || state.slug !== slug) return;
  }
  const rest = without(draftOfEntry(), activeLocale);
  keep(rest, draftFrom());
  if (state.shared !== null && Object.keys(rest).length > 0) drafts.onto(collection.name, slug, state.shared);
  if (state.isNew && Object.keys(rest).length === 0) {
    await selectCollection(collection.name);
  } else {
    // As it was looked up last, not again: what is typed meanwhile would keep the draft.
    openEntry(slug, state.isNew, state.published, state.versions);
    // The other drafts have the fields they share from the one that is discarded.
    if (!state.isNew && Object.keys(rest).length > 0) edited();
  }
  if (shared !== null) opened(loadEntries()); // which tells what is shared
  showStatus(`Draft discarded (${activeLocale.toUpperCase()}).`, "ok");
}

async function previewDraft(): Promise<void> {
  if (state.collection === null || state.slug === null) return;
  clearStatus();
  els.previewDraftBtn.disabled = true;
  // Open the tab synchronously inside the click gesture so popup blockers allow it.
  const previewWin = globalThis.open("", "_blank");
  if (previewWin !== null) {
    previewWin.document.title = "Building draft preview…";
    previewWin.document.body.textContent = "Building draft preview…";
  }
  try {
    const colName = encodeURIComponent(state.collection.name);
    const res = await api.requestJSON<PreviewResponse>(
      `${siteApi}collections/${colName}/entries/${encodeURIComponent(state.slug)}/preview`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ locales: activeLocalePayload() }),
      },
    );
    if (!res.build.ok) {
      previewWin?.close();
      showStatus(`Preview build failed:\n${res.build.output ?? ""}`, "err");
      return;
    }
    const targetUrl = res.previewUrl || "/draft-preview/";
    if (previewWin !== null) {
      previewWin.location.href = targetUrl;
    }
    els.statusBanner.hidden = false;
    els.statusBanner.className = "status-banner ok";
    const closeBtn = el("button", {
      type: "button",
      class: "status-close",
      "aria-label": "Dismiss",
      onClick: () => {
        els.statusBanner.hidden = true;
      },
    }, "×");
    els.statusBanner.replaceChildren(
      el(
        "span",
        { class: "status-content" },
        `Draft preview ready (${res.build.durationMs}ms). `,
        el("a", { href: targetUrl, target: "_blank", rel: "noopener" }, "Open draft preview ↗"),
      ),
      closeBtn,
    );
  } catch (err) {
    previewWin?.close();
    showStatus(`Preview failed: ${errorMessage(err)}`, "err");
  } finally {
    els.previewDraftBtn.disabled = false;
  }
}

async function publishCurrent(): Promise<void> {
  if (state.collection === null || state.slug === null) return;
  els.saveBtn.disabled = true;
  clearStatus();
  let failure = "Publish failed";
  try {
    const colName = encodeURIComponent(state.collection.name);
    // What is published, whatever is shown by the time it is.
    const { collection, slug, activeLocale: locale } = state;
    const payloadLocales = structuredClone(activeLocalePayload());
    const res = state.isNew
      ? await api.requestJSON<SaveResult>(`${siteApi}collections/${colName}/entries`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ slug, locales: payloadLocales }),
      })
      : await api.requestJSON<SaveResult>(
        `${siteApi}collections/${colName}/entries/${encodeURIComponent(slug)}/publish`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            locales: payloadLocales,
            from: { [locale]: writtenFrom(locale) },
          }),
        },
      );

    const buildFailed = Boolean(res.build?.ran && !res.build.ok);
    if (buildFailed) {
      const duration = res.build?.durationMs ?? 0;
      const output = res.build?.output ?? "";
      showStatus(
        `Build FAILED (${duration}ms) — changes were not committed and files were restored.\n${output}`,
        "err",
      );
      return;
    }

    if (res.commit) void siteStatus?.published();
    failure = "Published, but the editor is not up to date; load it again";
    // What was written since it was sent stays a draft.
    const written = drafts.get(collection.name, slug);
    const shared = collection === state.collection && slug === state.slug ? state.shared : null;
    const withdrawn = shared !== null && locale in shared.locales && drafts.beside(collection.name, slug, shared) !== "apart";
    const older = unkept && state.collection === collection && state.slug === slug; // than what was sent
    const same = JSON.stringify(written[locale]) === JSON.stringify(payloadLocales[locale]);
    drafts.set(collection.name, slug, older || same ? without(written, locale) : written, {
      ...drafts.from(collection.name, slug),
      ...res.versions,
    });
    let notWithdrawn = "";
    if (withdrawn) {
      try {
        await withdraw(collection, slug, shared, locale);
      } catch (err) {
        notWithdrawn = `The shared draft is still there: ${errorMessage(err)}`;
      }
    }
    if (state.collection !== collection || state.slug !== slug) {
      if (state.collection === collection) await loadEntries();
      return;
    }
    state.isNew = false;
    state.published = { ...state.published, ...payloadLocales };
    state.versions = { ...state.versions, ...res.versions };
    if (unkept) edited(); // keeps what is still not published, if there is room now
    updateBadgesAndActions();
    renderLocaleTabs();
    renderEntryMeta(collection, slug);
    const parts: string[] = [`Published (${locale.toUpperCase()}).`];
    if (res.commit) parts.push(`Commit: ${res.commit}`);
    if (res.pushed) parts.push("Pushed");
    if (res.pushError) parts.push(`Push failed: ${res.pushError}`);
    if (res.build?.ran) {
      parts.push(`Build OK (${res.build.durationMs}ms)`);
    }
    if (notWithdrawn !== "") parts.push(notWithdrawn);
    showStatus(parts.join(" · "), notWithdrawn === "" ? "ok" : "err");
    await loadEntries();
  } catch (err) {
    if (err instanceof ApiError && err.status === 409) {
      try {
        await loadEntries(); // which may have one of this name now
        await lookForNewer();
      } catch {
        // reason: that it was not published is said in any case.
      }
    }
    showStatus(`${failure}: ${errorMessage(err)}`, "err");
  } finally {
    els.saveBtn.disabled = false;
  }
}

async function deleteCurrentEntry(): Promise<void> {
  if (state.collection === null || state.slug === null || state.isNew) return;
  if (!confirm(`Delete "${state.slug}"?`)) return;
  clearStatus();
  try {
    const colName = state.collection.name;
    const res = await api.requestJSON<SaveResult>(
      `${siteApi}collections/${encodeURIComponent(colName)}/entries/${encodeURIComponent(state.slug)}`,
      { method: "DELETE" },
    );
    if (res.build?.ran && !res.build.ok) {
      showStatus(
        `Delete aborted — build failed (${res.build.durationMs}ms), files were restored.\n${
          res.build.output ?? ""
        }`,
        "err",
      );
      return;
    }
    void siteStatus?.published();
    drafts.set(colName, state.slug, {}, {});
    await selectCollection(colName);
    showStatus("Entry deleted.", "ok");
  } catch (err) {
    showStatus(`Delete failed: ${errorMessage(err)}`, "err");
  }
}

els.magicForm.addEventListener("submit", (e) => {
  void requestMagicLink(e);
});
els.passkeyLoginBtn.addEventListener("click", () => {
  void loginWithPasskey();
});
els.addPasskeyBtn.addEventListener("click", () => {
  void registerPasskey();
});
els.logoutBtn.addEventListener("click", () => {
  void logout();
});
els.entrySearch.addEventListener("input", () => {
  state.searchQuery = els.entrySearch.value;
  renderEntries();
});
els.draftsOnly.addEventListener("change", () => {
  state.draftsOnly = els.draftsOnly.checked;
  renderEntries();
});
els.localeSelect.addEventListener("change", () => {
  chooseLocales(switchActiveLocale(
    { activeLocale: state.activeLocale, compareLocale: state.compareLocale },
    els.localeSelect.value,
    state.locales,
  ));
});
els.compareToggleBtn.addEventListener("click", () => {
  if (state.compareLocale !== null) {
    state.compareLocale = null;
  } else {
    state.compareLocale = chooseDefaultCompareLocale(state.locales, state.activeLocale);
  }
  renderEditor();
});
els.deleteEntryBtn.addEventListener("click", () => {
  els.moreMenu.open = false;
  void deleteCurrentEntry();
});
els.liveToggleBtn.addEventListener("click", () => {
  liveOn = !liveOn;
  updateBadgesAndActions();
});
els.previewDraftBtn.addEventListener("click", () => {
  void previewDraft();
});
els.discardDraftBtn.addEventListener("click", () => {
  els.moreMenu.open = false;
  void discardDraft();
});
els.takeNewerBtn.addEventListener("click", () => {
  void discardDraft();
});
els.shareDraftBtn.addEventListener("click", () => {
  els.moreMenu.open = false;
  void shareDraft();
});
els.endSharingBtn.addEventListener("click", () => {
  els.moreMenu.open = false;
  void endSharing();
});
els.takeSharedBtn.addEventListener("click", takeShared);
els.keepOverSharedBtn.addEventListener("click", keepOverShared);
els.keepMineBtn.addEventListener("click", () => {
  keep(draftOfEntry(), { ...draftFrom(), [state.activeLocale]: version(state.activeLocale) });
  updateBadgesAndActions();
});
globalThis.addEventListener("beforeunload", (e) => {
  if (unkept) e.preventDefault(); // the browser asks before what is only on the screen is lost
});
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState !== "visible") return;
  void siteStatus?.look();
  lookForNewer().catch(() => {
    // reason: nobody asked; publishing looks again, and says so.
  });
});
document.addEventListener("click", (e) => {
  if (els.moreMenu.open && e.target instanceof Node && !els.moreMenu.contains(e.target)) {
    els.moreMenu.open = false;
  }
});
els.saveBtn.addEventListener("click", () => {
  void publishCurrent();
});
els.newEntryBtn.addEventListener("click", startNewEntry);
els.authorSelect.addEventListener("change", () => {
  void chooseAuthor(els.authorSelect.value);
});
els.sidebarCollapseBtn.addEventListener("click", () => {
  setSidebarCollapsed(true);
});
els.sidebarExpandBtn.addEventListener("click", () => {
  setSidebarCollapsed(false);
});
// What sticks below the top bar has to know how high it is, which its notices change.
new ResizeObserver(() => {
  document.documentElement.style.setProperty("--topbar-h", `${els.topbar.offsetHeight}px`);
}).observe(els.topbar);
els.form.addEventListener("input", () => edited());
els.form.addEventListener("change", () => edited()); // some fields take their value only then
globalThis.addEventListener("keydown", (e) => {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && e.key.toLowerCase() === "s") {
    e.preventDefault(); // the browser would save this page
    showStatus("What you write is kept in this browser as you type.");
    return;
  }
  if (mod && !e.shiftKey && e.key === "\\") {
    e.preventDefault();
    setSidebarCollapsed(!state.sidebarCollapsed);
    return;
  }
  if (mod && !e.shiftKey && e.key.toLowerCase() === "p" && state.toggleMarkdownPreview !== null) {
    e.preventDefault();
    state.toggleMarkdownPreview();
  }
});

void init();
