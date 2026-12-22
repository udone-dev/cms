// src/logic.ts
var ApiError = class extends Error {
  status;
  constructor(message, status, options) {
    super(message, options);
    this.name = "ApiError";
    this.status = status;
  }
};
var FetchTransport = class {
  async request(url, init2) {
    const res = await fetch(url, init2);
    const text = await res.text();
    return {
      ok: res.ok,
      status: res.status,
      text
    };
  }
};
function isRecord(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
var ApiClient = class {
  #transport;
  constructor(transport = new FetchTransport()) {
    this.#transport = transport;
  }
  async requestJSON(url, init2 = {}) {
    const method = (init2.method ?? "GET").toUpperCase();
    const headers = new Headers(init2.headers);
    if (method !== "GET" && method !== "HEAD") {
      headers.set("X-Requested-With", "udone-cms");
    }
    const res = await this.#transport.request(url, {
      ...init2,
      headers
    });
    let parsed = null;
    if (res.text !== "") {
      try {
        parsed = JSON.parse(res.text);
      } catch {
        parsed = null;
      }
    }
    if (!res.ok) {
      const apiMsg = isRecord(parsed) && typeof parsed.error === "string" ? parsed.error : res.text || `HTTP ${res.status}`;
      throw new ApiError(apiMsg, res.status);
    }
    return parsed;
  }
};
function base64urlToBytes(b64url) {
  const padded = b64url.replaceAll("-", "+").replaceAll("_", "/").padEnd(Math.ceil(b64url.length / 4) * 4, "=");
  const bin = atob(padded);
  const buffer = new ArrayBuffer(bin.length);
  const bytes = new Uint8Array(buffer);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes;
}
function bytesToBase64url(buf) {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    const code = bytes[i];
    if (code !== void 0) {
      bin += String.fromCharCode(code);
    }
  }
  return btoa(bin).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}
function renderSummaryTemplate(tmpl, obj, fallback) {
  if (!tmpl) return fallback;
  const out = tmpl.replace(/\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}/g, (_match, key) => {
    const val = obj[key];
    return val === void 0 || val === null ? "" : String(val);
  }).trim();
  return out || fallback;
}
function escapeHtml(str) {
  return str.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}
function escapeAttr(str) {
  return escapeHtml(str).replaceAll('"', "&quot;");
}
function splitTableRow(line) {
  const trimmed = line.trim();
  const inner = trimmed.replace(/^\|/, "").replace(/\|$/, "");
  return inner.split("|").map((cell) => cell.trim());
}
function isTableDelimiterLine(line) {
  const trimmed = line.trim();
  if (!trimmed.includes("|") && !trimmed.includes("-")) return false;
  const cells = splitTableRow(trimmed);
  return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell));
}
function isHorizontalRule(line) {
  return /^(?:---+|\*\*\*+|___+)$/.test(line.trim());
}
function isUnorderedListLine(line) {
  return /^[-*]\s+/.test(line);
}
function isOrderedListLine(line) {
  return /^\d+\.\s+/.test(line);
}
function isBlockquoteLine(line) {
  return /^>\s?/.test(line);
}
function isBlockStart(lines, index) {
  const line = lines[index] ?? "";
  if (line.trim() === "") return true;
  if (/^```/.test(line.trim())) return true;
  if (/^:::(?:message(?:\s+alert)?|details(?:\s+.*)?)\s*$/.test(line.trim())) return true;
  if (/^#{1,4}\s+/.test(line)) return true;
  if (isHorizontalRule(line)) return true;
  if (isUnorderedListLine(line) || isOrderedListLine(line) || isBlockquoteLine(line)) return true;
  const next = lines[index + 1];
  if (line.includes("|") && next !== void 0 && isTableDelimiterLine(next)) return true;
  return false;
}
function renderMarkdownBlocks(raw, baseLine) {
  const lines = raw.replaceAll("\r\n", "\n").split("\n");
  const out = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();
    const lineNo = baseLine + i;
    if (trimmed === "") {
      i++;
      continue;
    }
    const fenceMatch = /^```([^\s`]*)\s*$/.exec(trimmed);
    if (fenceMatch !== null) {
      const info = fenceMatch[1] ?? "";
      const colonIdx = info.indexOf(":");
      const filename = colonIdx >= 0 ? info.slice(colonIdx + 1) : "";
      const codeLines = [];
      i++;
      while (i < lines.length && (lines[i] ?? "").trim() !== "```") {
        codeLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length && (lines[i] ?? "").trim() === "```") {
        i++;
      }
      const header = filename !== "" ? `<div class="md-code-filename">${escapeHtml(filename)}</div>` : "";
      out.push(`<div class="md-code-block" data-line="${lineNo}">${header}<pre><code>${escapeHtml(codeLines.join("\n"))}</code></pre></div>`);
      continue;
    }
    const messageMatch = /^:::message(?:\s+(alert))?\s*$/.exec(trimmed);
    if (messageMatch !== null) {
      const variant = messageMatch[1] === "alert" ? "alert" : "info";
      const bodyStart = i + 1;
      const innerLines = [];
      i++;
      while (i < lines.length && (lines[i] ?? "").trim() !== ":::") {
        innerLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length && (lines[i] ?? "").trim() === ":::") {
        i++;
      }
      const innerHtml = renderMarkdownBlocks(innerLines.join("\n"), baseLine + bodyStart);
      out.push(`<aside class="md-callout md-callout-${variant}" data-line="${lineNo}">${innerHtml}</aside>`);
      continue;
    }
    const detailsMatch = /^:::details(?:\s+(.*))?\s*$/.exec(trimmed);
    if (detailsMatch !== null) {
      const summaryText = (detailsMatch[1] ?? "").trim() || "Details";
      const bodyStart = i + 1;
      const innerLines = [];
      i++;
      while (i < lines.length && (lines[i] ?? "").trim() !== ":::") {
        innerLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length && (lines[i] ?? "").trim() === ":::") {
        i++;
      }
      const innerHtml = renderMarkdownBlocks(innerLines.join("\n"), baseLine + bodyStart);
      out.push(`<details class="md-details" data-line="${lineNo}"><summary>${formatInlineMarkdown(summaryText)}</summary><div class="md-details-body">${innerHtml}</div></details>`);
      continue;
    }
    const headingMatch = /^(#{1,4})\s+(.+)$/.exec(line);
    if (headingMatch !== null) {
      const level = (headingMatch[1] ?? "#").length;
      const text = (headingMatch[2] ?? "").trim();
      out.push(`<h${level} data-line="${lineNo}">${formatInlineMarkdown(text)}</h${level}>`);
      i++;
      continue;
    }
    if (isHorizontalRule(line)) {
      out.push(`<hr data-line="${lineNo}" />`);
      i++;
      continue;
    }
    const nextLine = lines[i + 1];
    if (line.includes("|") && nextLine !== void 0 && isTableDelimiterLine(nextLine)) {
      const headerCells = splitTableRow(line);
      const thead = `<thead><tr>${headerCells.map((cell) => `<th>${formatInlineMarkdown(cell)}</th>`).join("")}</tr></thead>`;
      i += 2;
      const bodyRows = [];
      while (i < lines.length) {
        const rowLine = lines[i] ?? "";
        if (rowLine.trim() === "" || !rowLine.includes("|")) break;
        const cells = splitTableRow(rowLine);
        bodyRows.push(`<tr>${cells.map((cell) => `<td>${formatInlineMarkdown(cell)}</td>`).join("")}</tr>`);
        i++;
      }
      const tbody = bodyRows.length > 0 ? `<tbody>${bodyRows.join("")}</tbody>` : "";
      out.push(`<div class="md-table-wrap" data-line="${lineNo}"><table class="md-table">${thead}${tbody}</table></div>`);
      continue;
    }
    if (isUnorderedListLine(line)) {
      const items = [];
      while (i < lines.length && isUnorderedListLine(lines[i] ?? "")) {
        items.push(`<li>${formatInlineMarkdown((lines[i] ?? "").replace(/^[-*]\s+/, ""))}</li>`);
        i++;
      }
      out.push(`<ul data-line="${lineNo}">${items.join("")}</ul>`);
      continue;
    }
    if (isOrderedListLine(line)) {
      const items = [];
      while (i < lines.length && isOrderedListLine(lines[i] ?? "")) {
        items.push(`<li>${formatInlineMarkdown((lines[i] ?? "").replace(/^\d+\.\s+/, ""))}</li>`);
        i++;
      }
      out.push(`<ol data-line="${lineNo}">${items.join("")}</ol>`);
      continue;
    }
    if (isBlockquoteLine(line)) {
      const quoteLines = [];
      while (i < lines.length && isBlockquoteLine(lines[i] ?? "")) {
        quoteLines.push(formatInlineMarkdown((lines[i] ?? "").replace(/^>\s?/, "")));
        i++;
      }
      out.push(`<blockquote data-line="${lineNo}">${quoteLines.join("<br>")}</blockquote>`);
      continue;
    }
    const paraLines = [];
    while (i < lines.length && (lines[i] ?? "").trim() !== "") {
      if (paraLines.length > 0 && isBlockStart(lines, i)) break;
      paraLines.push(formatInlineMarkdown(lines[i] ?? ""));
      i++;
    }
    out.push(`<p data-line="${lineNo}">${paraLines.join("<br>")}</p>`);
  }
  return out.join("");
}
function renderMarkdownPreview(md) {
  return renderMarkdownBlocks(md, 0);
}
function formatInlineMarkdown(rawText) {
  const escaped = escapeHtml(rawText);
  const segments = escaped.split(/(`[^`]+`)/g);
  return segments.map((segment, index) => {
    if (index % 2 === 1) {
      return `<code>${segment.slice(1, -1)}</code>`;
    }
    return segment.replace(/!\[([^\]]*)\]\(((?:https?:\/\/|\/)[^\s)]+)\)/g, (_match, alt, src) => `<img src="${escapeAttr(src)}" alt="${alt}" />`).replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_match, label, href) => `<a href="${escapeAttr(href)}" target="_blank" rel="noopener">${label}</a>`).replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>").replace(/~~([^~]+)~~/g, "<del>$1</del>").replace(/\*([^*]+)\*/g, "<em>$1</em>");
  }).join("");
}
function extractMarkdownHeadings(md) {
  const normalized = md.replaceAll("\r\n", "\n");
  const lines = normalized.split("\n");
  const headings = [];
  let inCodeBlock = false;
  let offset = 0;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();
    if (/^```/.test(trimmed)) {
      inCodeBlock = !inCodeBlock;
    } else if (!inCodeBlock) {
      const match = /^(#{1,4})\s+(.+)$/.exec(line);
      if (match !== null) {
        const level = (match[1] ?? "#").length;
        const text = (match[2] ?? "").trim();
        if (text !== "") {
          headings.push({
            level,
            text,
            line: i,
            offset
          });
        }
      }
    }
    offset += line.length + 1;
  }
  return headings;
}
function estimateReadingMinutes(text) {
  const chars = countChars(text.trim());
  if (chars === 0) return 0;
  return Math.max(1, Math.ceil(chars / 500));
}
function computeSyncedScrollTop(sourceScrollTop, sourceScrollHeight, sourceClientHeight, targetScrollHeight, targetClientHeight) {
  const sourceMax = sourceScrollHeight - sourceClientHeight;
  const targetMax = targetScrollHeight - targetClientHeight;
  if (sourceMax <= 0 || targetMax <= 0) return 0;
  const ratio = Math.max(0, Math.min(1, sourceScrollTop / sourceMax));
  return Math.round(ratio * targetMax);
}
function getCollectionLocales(col, schema) {
  const locales = schema.i18n?.locales;
  if (col.i18n && locales && locales.length > 0) {
    const first = locales[0] ?? "default";
    const def = schema.i18n?.defaultLocale || first;
    return [
      def,
      ...locales.filter((loc) => loc !== def)
    ];
  }
  return [
    "default"
  ];
}
function normalizeDateInput(value, dateOnly) {
  if (typeof value !== "string") return "";
  if (!dateOnly) return value;
  return value.trim().replaceAll(".", "-").replaceAll("/", "-").slice(0, 10);
}
function filterEntries(entries, query, draftsOnly) {
  const q = query.trim().toLowerCase();
  return entries.filter((entry) => {
    if (draftsOnly && !entry.hasDraft) return false;
    if (q === "") return true;
    return entry.summary.toLowerCase().includes(q) || entry.slug.toLowerCase().includes(q);
  });
}
function insertAtCursor(text, start, end, snippet) {
  const safeStart = Math.max(0, Math.min(start, text.length));
  const safeEnd = Math.max(safeStart, Math.min(end, text.length));
  return {
    value: text.slice(0, safeStart) + snippet + text.slice(safeEnd),
    cursor: safeStart + snippet.length
  };
}
function wrapSelection(text, start, end, before, after, placeholder) {
  const safeStart = Math.max(0, Math.min(start, text.length));
  const safeEnd = Math.max(safeStart, Math.min(end, text.length));
  const selected = text.slice(safeStart, safeEnd);
  const inner = selected === "" ? placeholder : selected;
  const wrapped = before + inner + after;
  return {
    value: text.slice(0, safeStart) + wrapped + text.slice(safeEnd),
    cursor: safeStart + before.length + inner.length
  };
}
function countChars(text) {
  return [
    ...text
  ].length;
}
function getLocaleStatus(locale, published, drafted) {
  if (drafted.includes(locale)) return "draft";
  if (published.includes(locale)) return "published";
  return "missing";
}
function syncDuplicateFields(fields, localesData, sourceLocale) {
  const source = localesData[sourceLocale];
  const duplicateNames = fields.filter((f) => f.i18n === "duplicate").map((f) => f.name);
  const out = {};
  for (const [loc, doc] of Object.entries(localesData)) {
    const cloned = structuredClone({
      ...doc
    });
    if (source !== void 0 && loc !== sourceLocale) {
      for (const name of duplicateNames) {
        if (name in source) {
          cloned[name] = structuredClone(source[name]);
        }
      }
    }
    out[loc] = cloned;
  }
  return out;
}

// src/main.ts
var state = {
  schema: null,
  collection: null,
  slug: null,
  isNew: false,
  dirty: false,
  hasDraft: false,
  draftsEnabled: false,
  draftPreviewEnabled: false,
  previewEnabled: false,
  authEnabled: false,
  user: null,
  locales: [],
  activeLocale: "default",
  publishedLocales: [],
  draftLocales: [],
  compareLocale: null,
  entries: [],
  searchQuery: "",
  draftsOnly: false,
  focusMode: false,
  toggleMarkdownPreview: null,
  data: {}
};
var api = new ApiClient();
function requireElement(id) {
  const node = document.getElementById(id);
  if (node === null) {
    throw new Error(`missing required element #${id}`);
  }
  return node;
}
var els = {
  loginView: requireElement("login-view"),
  loginStatus: requireElement("login-status"),
  magicForm: requireElement("magic-form"),
  loginEmail: requireElement("login-email"),
  magicBtn: requireElement("magic-btn"),
  passkeyLoginBtn: requireElement("passkey-login-btn"),
  appShell: requireElement("app-shell"),
  siteId: requireElement("site-id"),
  collections: requireElement("collections"),
  entries: requireElement("entries"),
  entrySearch: requireElement("entry-search"),
  draftsOnly: requireElement("drafts-only"),
  newEntryBtn: requireElement("new-entry-btn"),
  previewLink: requireElement("preview-link"),
  userPanel: requireElement("user-panel"),
  userEmail: requireElement("user-email"),
  addPasskeyBtn: requireElement("add-passkey-btn"),
  logoutBtn: requireElement("logout-btn"),
  entryTitle: requireElement("entry-title"),
  entryBadge: requireElement("entry-badge"),
  entryMeta: requireElement("entry-meta"),
  workspace: requireElement("workspace"),
  focusModeBtn: requireElement("focus-mode-btn"),
  topbarTitle: requireElement("topbar-title"),
  dirtyIndicator: requireElement("dirty-indicator"),
  i18nControls: requireElement("i18n-controls"),
  localeSelect: requireElement("locale-select"),
  compareSelect: requireElement("compare-select"),
  deleteEntryBtn: requireElement("delete-entry-btn"),
  discardDraftBtn: requireElement("discard-draft-btn"),
  saveDraftBtn: requireElement("save-draft-btn"),
  previewDraftBtn: requireElement("preview-draft-btn"),
  saveBtn: requireElement("save-btn"),
  statusBanner: requireElement("status-banner"),
  editorPanes: requireElement("editor-panes"),
  referencePane: requireElement("reference-pane"),
  form: requireElement("editor-form")
};
function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, val] of Object.entries(attrs)) {
    if (val === void 0 || val === null || val === false) continue;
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
    if (child === null || child === void 0 || child === false) continue;
    node.append(child);
  }
  return node;
}
function errorMessage(err) {
  return err instanceof Error ? err.message : String(err);
}
function showBanner(target, message, kind = "ok") {
  target.hidden = false;
  target.className = `status-banner ${kind}`;
  const closeBtn = el("button", {
    type: "button",
    class: "status-close",
    "aria-label": "Dismiss",
    onClick: () => {
      target.hidden = true;
    }
  }, "\xD7");
  target.replaceChildren(el("span", {
    class: "status-content"
  }, message), closeBtn);
}
function showStatus(message, kind = "ok") {
  showBanner(els.statusBanner, message, kind);
}
function clearStatus() {
  els.statusBanner.hidden = true;
}
function markDirty() {
  state.dirty = true;
  els.dirtyIndicator.hidden = false;
}
function clearDirty() {
  state.dirty = false;
  els.dirtyIndicator.hidden = true;
}
function confirmDiscardUnsaved() {
  if (!state.dirty) return true;
  return confirm("You have unsaved changes. Discard them and switch?");
}
function setFocusMode(enabled) {
  state.focusMode = enabled;
  els.appShell.classList.toggle("focus-mode", enabled);
  els.focusModeBtn.classList.toggle("active", enabled);
  els.focusModeBtn.setAttribute("aria-pressed", String(enabled));
  els.focusModeBtn.textContent = enabled ? "Exit Focus" : "Focus";
}
function autoResize(ta) {
  ta.style.height = "auto";
  ta.style.height = `${Math.max(112, ta.scrollHeight)}px`;
}
function isObjectRecord(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
function toStringValue(value) {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return "";
}
function ensureLocaleDoc(locale) {
  const existing = state.data[locale];
  if (existing !== void 0) return existing;
  const created = {};
  state.data[locale] = created;
  return created;
}
async function init() {
  try {
    const health = await api.requestJSON("/api/health");
    els.siteId.textContent = health.siteId || "local";
    state.previewEnabled = health.preview;
    state.draftsEnabled = health.drafts;
    state.draftPreviewEnabled = health.draftPreview;
    els.previewLink.href = health.previewUrl || "/preview/";
    els.previewLink.hidden = !state.previewEnabled;
    const me = await api.requestJSON("/api/auth/me");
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
    const schema = await api.requestJSON("/api/schema");
    state.schema = schema;
    renderCollections();
    const first = schema.collections[0];
    if (first !== void 0) {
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
async function requestMagicLink(e) {
  e.preventDefault();
  const email = els.loginEmail.value.trim();
  if (email === "") return;
  els.magicBtn.disabled = true;
  try {
    await api.requestJSON("/api/auth/magic-link", {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        email
      })
    });
    showBanner(els.loginStatus, "If that email is registered, a sign-in link has been sent.", "ok");
  } catch (err) {
    showBanner(els.loginStatus, errorMessage(err), "err");
  } finally {
    els.magicBtn.disabled = false;
  }
}
async function loginWithPasskey() {
  if (!("PublicKeyCredential" in globalThis)) {
    showBanner(els.loginStatus, "Passkeys are not supported in this browser.", "err");
    return;
  }
  try {
    const email = els.loginEmail.value.trim();
    const begin = await api.requestJSON("/api/auth/passkey/login/begin", {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        email
      })
    });
    const pub = begin.options.publicKey;
    const challenge = typeof pub.challenge === "string" ? base64urlToBytes(pub.challenge) : null;
    if (challenge === null) throw new Error("invalid passkey challenge");
    const allowRaw = Array.isArray(pub.allowCredentials) ? pub.allowCredentials : void 0;
    const allowCredentials = allowRaw?.map((item) => {
      const rec = isObjectRecord(item) ? item : {};
      return {
        type: "public-key",
        id: base64urlToBytes(toStringValue(rec.id))
      };
    });
    const credential = await navigator.credentials.get({
      publicKey: {
        challenge,
        rpId: typeof pub.rpId === "string" ? pub.rpId : void 0,
        timeout: typeof pub.timeout === "number" ? pub.timeout : void 0,
        allowCredentials
      }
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
        userHandle: resp.userHandle !== null ? bytesToBase64url(resp.userHandle) : null
      }
    };
    await api.requestJSON(`/api/auth/passkey/login/finish?challengeId=${encodeURIComponent(begin.challengeId)}`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify(body)
    });
    location.reload();
  } catch (err) {
    showBanner(els.loginStatus, `Passkey sign-in failed: ${errorMessage(err)}`, "err");
  }
}
async function registerPasskey() {
  if (!("PublicKeyCredential" in globalThis)) {
    showStatus("Passkeys are not supported in this browser.", "err");
    return;
  }
  try {
    const begin = await api.requestJSON("/api/auth/passkey/register/begin", {
      method: "POST"
    });
    const pub = begin.options.publicKey;
    const challenge = typeof pub.challenge === "string" ? base64urlToBytes(pub.challenge) : null;
    const userObj = isObjectRecord(pub.user) ? pub.user : null;
    const rpObj = isObjectRecord(pub.rp) ? pub.rp : null;
    if (challenge === null || userObj === null || rpObj === null) {
      throw new Error("invalid passkey registration options");
    }
    const credParams = Array.isArray(pub.pubKeyCredParams) ? pub.pubKeyCredParams.map((item) => {
      const rec = isObjectRecord(item) ? item : {};
      return {
        type: "public-key",
        alg: typeof rec.alg === "number" ? rec.alg : -7
      };
    }) : [
      {
        type: "public-key",
        alg: -7
      }
    ];
    const credential = await navigator.credentials.create({
      publicKey: {
        challenge,
        rp: {
          name: toStringValue(rpObj.name) || "Udone CMS",
          id: typeof rpObj.id === "string" ? rpObj.id : void 0
        },
        user: {
          id: base64urlToBytes(toStringValue(userObj.id)),
          name: toStringValue(userObj.name),
          displayName: toStringValue(userObj.displayName)
        },
        pubKeyCredParams: credParams,
        timeout: typeof pub.timeout === "number" ? pub.timeout : void 0
      }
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
        clientDataJSON: bytesToBase64url(resp.clientDataJSON)
      }
    };
    await api.requestJSON(`/api/auth/passkey/register/finish?challengeId=${encodeURIComponent(begin.challengeId)}&name=Browser`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify(body)
    });
    showStatus("Passkey registered.", "ok");
  } catch (err) {
    showStatus(`Passkey registration failed: ${errorMessage(err)}`, "err");
  }
}
async function logout() {
  await api.requestJSON("/api/auth/logout", {
    method: "POST"
  });
  location.reload();
}
function renderCollections() {
  const schema = state.schema;
  if (schema === null) return;
  els.collections.replaceChildren(...schema.collections.map((col) => el("button", {
    type: "button",
    class: `nav-item ${state.collection?.name === col.name ? "active" : ""}`,
    onClick: () => {
      if (state.collection?.name === col.name) return;
      if (!confirmDiscardUnsaved()) return;
      void selectCollection(col.name);
    }
  }, col.label || col.name)));
}
async function selectCollection(name) {
  if (state.schema === null) return;
  clearStatus();
  const col = state.schema.collections.find((c) => c.name === name);
  if (col === void 0) return;
  state.collection = col;
  state.locales = getCollectionLocales(col, state.schema);
  state.activeLocale = state.locales[0] ?? "default";
  els.newEntryBtn.hidden = !col.create;
  renderCollections();
  const entries = await api.requestJSON(`/api/collections/${encodeURIComponent(name)}/entries`);
  renderEntries(entries);
  const firstEntry = entries[0];
  if (firstEntry !== void 0) {
    await selectEntry(firstEntry.slug);
  } else {
    state.slug = null;
    state.data = {};
    els.entryTitle.textContent = col.label || col.name;
    els.entryBadge.hidden = true;
    els.entryMeta.textContent = "No entries yet";
    els.saveBtn.disabled = true;
    els.saveDraftBtn.hidden = true;
    els.previewDraftBtn.hidden = true;
    els.discardDraftBtn.hidden = true;
    els.i18nControls.hidden = true;
    els.topbarTitle.textContent = col.label || col.name;
    els.form.replaceChildren();
  }
}
function renderEntries(entries) {
  state.entries = entries;
  const visible = filterEntries(entries, state.searchQuery, state.draftsOnly);
  els.entries.replaceChildren(...visible.map((entry) => el("button", {
    type: "button",
    class: `nav-item ${state.slug === entry.slug ? "active" : ""}`,
    onClick: () => {
      if (state.slug === entry.slug && !state.isNew) return;
      if (!confirmDiscardUnsaved()) return;
      void selectEntry(entry.slug);
    }
  }, el("div", {
    class: "entry-item-text"
  }, el("span", {}, entry.summary || entry.slug), entry.date ? el("span", {
    class: "entry-item-date"
  }, entry.date) : null), entry.hasDraft ? el("span", {
    class: "badge draft"
  }, "Draft") : null)));
}
async function selectEntry(slug) {
  const col = state.collection;
  if (col === null) return;
  clearStatus();
  const entry = await api.requestJSON(`/api/collections/${encodeURIComponent(col.name)}/entries/${encodeURIComponent(slug)}`);
  state.slug = entry.slug;
  state.isNew = false;
  clearDirty();
  state.hasDraft = entry.hasDraft;
  state.publishedLocales = entry.publishedLocales ?? Object.keys(entry.locales);
  state.draftLocales = entry.draftLocales ?? [];
  state.data = structuredClone(entry.locales);
  if (entry.draft !== void 0) {
    for (const [loc, doc] of Object.entries(entry.draft.locales)) {
      state.data[loc] = structuredClone(doc);
    }
  }
  for (const loc of state.locales) {
    ensureLocaleDoc(loc);
  }
  if (!state.locales.includes(state.activeLocale)) {
    state.activeLocale = state.locales[0] ?? "default";
  }
  if (state.compareLocale === state.activeLocale || !state.locales.includes(state.compareLocale ?? "")) {
    state.compareLocale = null;
  }
  const entries = await api.requestJSON(`/api/collections/${encodeURIComponent(col.name)}/entries`);
  renderEntries(entries);
  renderEditor();
}
function startNewEntry() {
  if (!confirmDiscardUnsaved()) return;
  const col = state.collection;
  const promptText = col?.slug ? `New entry slug (optional; leave blank to generate from "${col.slug}"):` : "New entry slug (letters, numbers, -, _):";
  const slug = prompt(promptText);
  if (slug === null) return;
  if (slug.trim() === "" && !col?.slug) return;
  clearStatus();
  state.slug = slug.trim();
  state.isNew = true;
  markDirty();
  state.hasDraft = false;
  state.publishedLocales = [];
  state.draftLocales = [];
  state.compareLocale = null;
  state.data = {};
  for (const loc of state.locales) {
    ensureLocaleDoc(loc);
  }
  state.activeLocale = state.locales[0] ?? "default";
  renderEditor();
}
function renderLocaleTabs() {
  if (state.locales.length <= 1) {
    els.i18nControls.hidden = true;
    return;
  }
  els.i18nControls.hidden = false;
  const statusSymbol = (s) => {
    if (s === "published") return "\u25CF";
    if (s === "draft") return "\u25D0";
    return "\u25CB";
  };
  const statusLabel = (s) => {
    if (s === "published") return "Published";
    if (s === "draft") return "Draft";
    return "Untranslated";
  };
  els.localeSelect.replaceChildren(...state.locales.map((loc) => {
    const status = getLocaleStatus(loc, state.publishedLocales, state.draftLocales);
    return el("option", {
      value: loc,
      selected: loc === state.activeLocale
    }, `${statusSymbol(status)} ${loc.toUpperCase()} \u2014 ${statusLabel(status)}`);
  }));
  els.localeSelect.value = state.activeLocale;
  const others = state.locales.filter((loc) => loc !== state.activeLocale);
  els.compareSelect.replaceChildren(el("option", {
    value: ""
  }, "Compare: Off"), ...others.map((loc) => el("option", {
    value: loc,
    selected: loc === state.compareLocale
  }, `Compare: ${loc.toUpperCase()}`)));
  els.compareSelect.value = state.compareLocale ?? "";
}
function renderReferencePane() {
  const col = state.collection;
  const refLoc = state.compareLocale;
  if (col === null || refLoc === null || refLoc === state.activeLocale) {
    els.referencePane.hidden = true;
    els.editorPanes.className = "editor-panes";
    els.workspace.classList.remove("comparing-wide");
    els.referencePane.replaceChildren();
    return;
  }
  const refDoc = state.data[refLoc] ?? {};
  els.referencePane.hidden = false;
  els.editorPanes.className = "editor-panes comparing";
  els.workspace.classList.add("comparing-wide");
  els.referencePane.replaceChildren(el("div", {
    class: "reference-header"
  }, `Reference (${refLoc.toUpperCase()}) \u2014 read-only`), ...col.fields.map((field) => {
    const val = refDoc[field.name];
    if (field.widget === "markdown") {
      const preview = el("div", {
        class: "md-preview"
      });
      preview.innerHTML = renderMarkdownPreview(toStringValue(val));
      return el("div", {
        class: "ref-field"
      }, el("span", {
        class: "field-label"
      }, field.label || field.name), preview);
    }
    if (field.widget === "list" && Array.isArray(val)) {
      const lines = val.map((item, idx) => isObjectRecord(item) ? renderSummaryTemplate(field.summary, item, toStringValue(item.title) || toStringValue(item.name) || `Item ${idx + 1}`) : String(item));
      return el("div", {
        class: "ref-field"
      }, el("span", {
        class: "field-label"
      }, field.label || field.name), el("p", {
        class: "ref-value"
      }, lines.join("\n") || "\u2014"));
    }
    if (field.widget === "object" && isObjectRecord(val)) {
      const lines = Object.entries(val).map(([k, v]) => `${k}: ${toStringValue(v)}`);
      return el("div", {
        class: "ref-field"
      }, el("span", {
        class: "field-label"
      }, field.label || field.name), el("p", {
        class: "ref-value"
      }, lines.join("\n") || "\u2014"));
    }
    return el("div", {
      class: "ref-field"
    }, el("span", {
      class: "field-label"
    }, field.label || field.name), el("p", {
      class: "ref-value"
    }, toStringValue(val) || "\u2014"));
  }));
}
function updateBadgesAndActions() {
  const activeIsDraft = state.draftLocales.includes(state.activeLocale) || state.locales.length <= 1 && state.hasDraft;
  const activeIsPublished = state.publishedLocales.includes(state.activeLocale);
  els.deleteEntryBtn.hidden = !state.collection?.delete || state.isNew || state.slug === null;
  els.saveDraftBtn.hidden = !state.draftsEnabled || state.isNew;
  els.previewDraftBtn.hidden = !state.draftPreviewEnabled || state.isNew;
  els.discardDraftBtn.hidden = !activeIsDraft || state.isNew;
  els.saveBtn.textContent = state.locales.length > 1 ? `Publish ${state.activeLocale.toUpperCase()}` : "Publish";
  if (state.isNew) {
    els.entryBadge.hidden = true;
  } else {
    els.entryBadge.hidden = false;
    const status = getLocaleStatus(state.activeLocale, activeIsPublished ? [
      state.activeLocale
    ] : [], activeIsDraft ? [
      state.activeLocale
    ] : []);
    els.entryBadge.className = `badge ${status === "draft" ? "draft" : "published"}`;
    els.entryBadge.textContent = status === "draft" ? "Draft" : status === "published" ? "Published" : "Untranslated";
  }
}
function renderEditor() {
  const col = state.collection;
  if (col === null) return;
  const doc = ensureLocaleDoc(state.activeLocale);
  const heading = toStringValue(doc.title) || state.slug || col.name;
  els.entryTitle.textContent = heading;
  els.topbarTitle.textContent = heading;
  els.entryMeta.textContent = `${col.name} / ${state.slug ?? ""} (${state.activeLocale})`;
  els.saveBtn.disabled = false;
  updateBadgesAndActions();
  renderLocaleTabs();
  renderReferencePane();
  state.toggleMarkdownPreview = null;
  els.form.replaceChildren(...col.fields.map((field) => renderField(field, doc, true)));
}
function renderField(field, container, topLevel) {
  const label = el("label", {
    class: "field-label"
  }, field.label || field.name, field.required ? el("span", {
    class: "req",
    "aria-hidden": "true"
  }, "*") : null);
  const hint = field.hint ? el("p", {
    class: "field-hint"
  }, field.hint) : null;
  const wrapperClass = topLevel ? "field" : "nested-field";
  const value = container[field.name];
  switch (field.widget) {
    case "text": {
      const counter = el("span", {}, `${countChars(toStringValue(value))} chars`);
      const textarea = el("textarea", {
        onInput: (e) => {
          const target = e.target;
          container[field.name] = target.value;
          counter.textContent = `${countChars(target.value)} chars`;
          autoResize(target);
          markDirty();
        }
      }, toStringValue(value));
      queueMicrotask(() => autoResize(textarea));
      return el("div", {
        class: wrapperClass
      }, label, hint, textarea, el("div", {
        class: "card-footer"
      }, counter));
    }
    case "markdown": {
      let mode = "edit";
      let outlineOpen = false;
      let cheatsheetOpen = false;
      let syncRafPending = false;
      const formatStats = (text) => {
        const chars = countChars(text);
        if (chars === 0) return "0 chars";
        const mins = estimateReadingMinutes(text);
        return `${chars} chars \xB7 ~${mins} min read`;
      };
      const preview = el("div", {
        class: "md-preview",
        hidden: true
      });
      const counter = el("span", {}, formatStats(toStringValue(value)));
      const outlinePanel = el("nav", {
        class: "md-outline",
        "aria-label": "Document outline",
        hidden: true
      });
      const outlineBtn = el("button", {
        type: "button",
        class: "btn-ghost",
        hidden: true
      }, "Outline");
      const textarea = el("textarea", {
        class: "md-area",
        onInput: (e) => {
          const target = e.target;
          container[field.name] = target.value;
          counter.textContent = formatStats(target.value);
          markDirty();
          updateOutline(target.value);
          if (mode !== "edit") {
            preview.innerHTML = renderMarkdownPreview(target.value);
          }
        }
      }, toStringValue(value));
      const updateOutline = (md) => {
        const headings = extractMarkdownHeadings(md);
        outlineBtn.hidden = headings.length === 0;
        outlineBtn.textContent = `Outline (${headings.length})`;
        if (headings.length === 0) {
          outlineOpen = false;
          outlinePanel.hidden = true;
          outlinePanel.replaceChildren();
          return;
        }
        outlinePanel.replaceChildren(...headings.map((h) => el("button", {
          type: "button",
          class: `md-outline-item level-${Math.min(4, Math.max(1, h.level))}`,
          onClick: () => {
            textarea.focus();
            textarea.setSelectionRange(h.offset, h.offset);
            const maxScroll = Math.max(0, textarea.scrollHeight - textarea.clientHeight);
            const totalLen = Math.max(1, textarea.value.length);
            textarea.scrollTop = Math.round(h.offset / totalLen * maxScroll);
            if (mode !== "edit") {
              const targetEl = preview.querySelector(`[data-line="${h.line}"]`);
              if (targetEl instanceof HTMLElement) {
                targetEl.scrollIntoView({
                  block: "nearest",
                  behavior: "smooth"
                });
              }
            }
          }
        }, h.text)));
      };
      outlineBtn.addEventListener("click", () => {
        outlineOpen = !outlineOpen;
        outlinePanel.hidden = !outlineOpen;
        outlineBtn.classList.toggle("active", outlineOpen);
      });
      const refreshMarkdownState = (nextValue) => {
        container[field.name] = nextValue;
        counter.textContent = formatStats(nextValue);
        markDirty();
        updateOutline(nextValue);
        if (mode !== "edit") {
          preview.innerHTML = renderMarkdownPreview(nextValue);
        }
      };
      const applyEdit = (before, after, placeholder) => {
        const next = wrapSelection(textarea.value, textarea.selectionStart, textarea.selectionEnd, before, after, placeholder);
        textarea.value = next.value;
        textarea.focus();
        textarea.setSelectionRange(next.cursor, next.cursor);
        refreshMarkdownState(next.value);
      };
      const uploadInlineImage = async (file) => {
        try {
          const form = new FormData();
          form.append("file", file);
          const res = await api.requestJSON("/api/media", {
            method: "POST",
            body: form
          });
          const snippet = `![${file.name}](${res.url})`;
          const next = insertAtCursor(textarea.value, textarea.selectionStart, textarea.selectionEnd, snippet);
          textarea.value = next.value;
          textarea.setSelectionRange(next.cursor, next.cursor);
          refreshMarkdownState(next.value);
          showStatus(`Uploaded ${res.url}`, "ok");
        } catch (err) {
          showStatus(`Upload failed: ${errorMessage(err)}`, "err");
        }
      };
      const inlineImageInput = el("input", {
        type: "file",
        accept: "image/*",
        hidden: true,
        onChange: (e) => {
          const target = e.target;
          const file = target.files?.[0];
          if (file !== void 0) void uploadInlineImage(file);
        }
      });
      const cheatsheet = el("div", {
        class: "md-cheatsheet",
        hidden: true
      }, el("code", {}, "```ts:app.ts"), " Code block with filename  \xB7  ", el("code", {}, ":::message"), " Callout  \xB7  ", el("code", {}, ":::message alert"), " Alert  \xB7  ", el("code", {}, ":::details Summary"), " Accordion  \xB7  ", el("code", {}, "| A | B |"), " Table  \xB7  ", el("code", {}, "Ctrl+P"), " Split preview  \xB7  ", el("code", {}, "Ctrl+Shift+F"), " Focus mode");
      const syntaxBtn = el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        title: "Toggle Markdown syntax guide",
        onClick: () => {
          cheatsheetOpen = !cheatsheetOpen;
          cheatsheet.hidden = !cheatsheetOpen;
          syntaxBtn.classList.toggle("active", cheatsheetOpen);
        }
      }, "?");
      const formatBar = el("div", {
        class: "md-format-bar"
      }, el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("## ", "", "Heading")
      }, "H2"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("**", "**", "bold")
      }, "B"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("*", "*", "italic")
      }, "I"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("`", "`", "code")
      }, "Code"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("```ts:example.ts\n", "\n```", "// code")
      }, "Code Block"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("[", "](https://)", "link")
      }, "Link"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("- ", "", "Item")
      }, "List"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit(":::message\n", "\n:::", "Note")
      }, "Message"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit(":::message alert\n", "\n:::", "Important notice")
      }, "Alert"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit(":::details Summary\n", "\n:::", "Hidden content")
      }, "Details"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => applyEdit("| Column 1 | Column 2 |\n| --- | --- |\n| ", " | Value 2 |", "Value 1")
      }, "Table"), el("button", {
        type: "button",
        class: "btn-ghost md-format-btn",
        onClick: () => inlineImageInput.click()
      }, "Image"), syntaxBtn, inlineImageInput);
      textarea.addEventListener("scroll", () => {
        if (mode !== "split" || syncRafPending) return;
        syncRafPending = true;
        globalThis.requestAnimationFrame(() => {
          syncRafPending = false;
          preview.scrollTop = computeSyncedScrollTop(textarea.scrollTop, textarea.scrollHeight, textarea.clientHeight, preview.scrollHeight, preview.clientHeight);
        });
      });
      textarea.addEventListener("dragover", (e) => {
        e.preventDefault();
      });
      textarea.addEventListener("drop", (e) => {
        const file = e.dataTransfer?.files[0];
        if (file === void 0 || !file.type.startsWith("image/")) return;
        e.preventDefault();
        void uploadInlineImage(file);
      });
      textarea.addEventListener("paste", (e) => {
        const items = e.clipboardData?.items;
        if (items === void 0) return;
        for (const item of items) {
          if (item.type.startsWith("image/")) {
            const file = item.getAsFile();
            if (file !== null) {
              e.preventDefault();
              void uploadInlineImage(file);
              break;
            }
          }
        }
      });
      const wrap = el("div", {
        class: "md-editor-wrap"
      }, textarea, preview);
      const editBtn = el("button", {
        type: "button",
        class: "btn-ghost"
      }, "Edit");
      const splitBtn = el("button", {
        type: "button",
        class: "btn-ghost"
      }, "Split");
      const prevBtn = el("button", {
        type: "button",
        class: "btn-ghost"
      }, "Preview");
      const setMode = (nextMode) => {
        mode = nextMode;
        textarea.hidden = mode === "preview";
        preview.hidden = mode === "edit";
        formatBar.hidden = mode === "preview";
        if (mode === "preview") {
          cheatsheet.hidden = true;
        } else if (cheatsheetOpen) {
          cheatsheet.hidden = false;
        }
        wrap.className = mode === "split" ? "md-editor-wrap md-split" : "md-editor-wrap";
        if (mode !== "edit") {
          preview.innerHTML = renderMarkdownPreview(toStringValue(container[field.name]));
          if (mode === "split") {
            preview.scrollTop = computeSyncedScrollTop(textarea.scrollTop, textarea.scrollHeight, textarea.clientHeight, preview.scrollHeight, preview.clientHeight);
          }
        }
        editBtn.disabled = mode === "edit";
        splitBtn.disabled = mode === "split";
        prevBtn.disabled = mode === "preview";
      };
      editBtn.addEventListener("click", () => setMode("edit"));
      splitBtn.addEventListener("click", () => setMode("split"));
      prevBtn.addEventListener("click", () => setMode("preview"));
      if (state.toggleMarkdownPreview === null) {
        state.toggleMarkdownPreview = () => {
          setMode(mode === "split" ? "edit" : "split");
        };
      }
      updateOutline(toStringValue(value));
      setMode("edit");
      return el("div", {
        class: wrapperClass
      }, el("div", {
        class: "sidebar-row"
      }, label, el("div", {
        class: "md-toolbar"
      }, outlineBtn, editBtn, splitBtn, prevBtn)), hint, outlinePanel, formatBar, cheatsheet, wrap, el("div", {
        class: "card-footer"
      }, counter));
    }
    case "datetime": {
      const dateOnly = field.timeFormat === false;
      return el("div", {
        class: wrapperClass
      }, label, el("input", {
        type: dateOnly ? "date" : "datetime-local",
        value: normalizeDateInput(value, dateOnly),
        onInput: (e) => {
          const target = e.target;
          container[field.name] = target.value;
        }
      }), hint);
    }
    case "select":
      return el("div", {
        class: wrapperClass
      }, label, el("select", {
        onChange: (e) => {
          const target = e.target;
          container[field.name] = target.value;
        }
      }, el("option", {
        value: ""
      }, "\u2014"), ...(field.options ?? []).map((opt) => el("option", {
        value: opt,
        selected: value === opt
      }, opt))), hint);
    case "boolean":
      return el("div", {
        class: wrapperClass
      }, el("label", {
        class: "field-label"
      }, el("input", {
        type: "checkbox",
        checked: Boolean(value),
        onChange: (e) => {
          const target = e.target;
          container[field.name] = target.checked;
        }
      }), ` ${field.label || field.name}`), hint);
    case "number":
      return el("div", {
        class: wrapperClass
      }, label, el("input", {
        type: "number",
        value: toStringValue(value),
        onInput: (e) => {
          const target = e.target;
          container[field.name] = target.value === "" ? null : Number(target.value);
        }
      }), hint);
    case "image": {
      const textInput = el("input", {
        type: "text",
        value: toStringValue(value),
        onInput: (e) => {
          const target = e.target;
          container[field.name] = target.value;
        }
      });
      const fileInput = el("input", {
        type: "file",
        accept: "image/*",
        hidden: true,
        onChange: (e) => {
          const target = e.target;
          const file = target.files?.[0];
          if (file === void 0) return;
          void (async () => {
            try {
              const form = new FormData();
              form.append("file", file);
              const res = await api.requestJSON("/api/media", {
                method: "POST",
                body: form
              });
              container[field.name] = res.url;
              textInput.value = res.url;
              showStatus(`Uploaded ${res.url}`, "ok");
            } catch (err) {
              showStatus(`Upload failed: ${errorMessage(err)}`, "err");
            }
          })();
        }
      });
      return el("div", {
        class: wrapperClass
      }, label, el("div", {
        class: "image-row"
      }, textInput, el("button", {
        type: "button",
        class: "btn-ghost",
        onClick: () => fileInput.click()
      }, "Upload"), fileInput), hint);
    }
    case "object": {
      const rawObj = container[field.name];
      const obj = isObjectRecord(rawObj) ? rawObj : {};
      container[field.name] = obj;
      return el("div", {
        class: wrapperClass
      }, label, hint, el("div", {
        class: "object-group"
      }, ...(field.fields ?? []).map((child) => renderField(child, obj, false))));
    }
    case "list": {
      const rawList = container[field.name];
      const items = Array.isArray(rawList) ? rawList.map((item) => isObjectRecord(item) ? item : {}) : [];
      container[field.name] = items;
      const listContainer = el("div", {
        class: "list-items"
      });
      const countBadge = el("span", {
        class: "list-count"
      });
      const itemTitle = (obj, idx) => {
        const fallback = toStringValue(obj.title) || toStringValue(obj.name) || toStringValue(obj.label) || `Item ${idx + 1}`;
        return renderSummaryTemplate(field.summary, obj, fallback);
      };
      const rerenderList = (openIndex = -1) => {
        countBadge.textContent = `${items.length} ${items.length === 1 ? "item" : "items"}`;
        if (items.length === 0) {
          listContainer.replaceChildren(el("div", {
            class: "list-empty"
          }, "No items yet. Click \u201C+ Add item\u201D to create one."));
          return;
        }
        listContainer.replaceChildren(...items.map((obj, idx) => {
          const isOpen = idx === openIndex;
          const body = el("div", {
            class: "list-item-body",
            hidden: !isOpen
          });
          const chevron = el("span", {
            class: "list-chevron"
          }, isOpen ? "\u25BE" : "\u25B8");
          const titleSpan = el("span", {
            class: "list-item-title"
          }, itemTitle(obj, idx));
          body.append(...(field.fields ?? []).map((cf) => renderField(cf, obj, false)));
          body.addEventListener("input", () => {
            titleSpan.textContent = itemTitle(obj, idx);
            markDirty();
          });
          const head = el("div", {
            class: "list-item-head",
            onClick: (e) => {
              if (e.target instanceof Element && e.target.closest("button")) return;
              body.hidden = !body.hidden;
              chevron.textContent = body.hidden ? "\u25B8" : "\u25BE";
            }
          }, el("div", {
            class: "list-head-left"
          }, chevron, titleSpan), el("div", {
            class: "list-item-actions"
          }, el("button", {
            type: "button",
            class: "btn-ghost",
            onClick: () => {
              const prev = items[idx - 1];
              if (idx === 0 || prev === void 0) return;
              items[idx - 1] = obj;
              items[idx] = prev;
              markDirty();
              rerenderList(idx - 1);
            }
          }, "\u2191"), el("button", {
            type: "button",
            class: "btn-ghost",
            onClick: () => {
              const next = items[idx + 1];
              if (next === void 0) return;
              items[idx + 1] = obj;
              items[idx] = next;
              markDirty();
              rerenderList(idx + 1);
            }
          }, "\u2193"), el("button", {
            type: "button",
            class: "btn-ghost btn-danger",
            onClick: () => {
              items.splice(idx, 1);
              markDirty();
              rerenderList();
            }
          }, "Delete")));
          return el("div", {
            class: "list-item"
          }, head, body);
        }));
      };
      rerenderList();
      return el("div", {
        class: wrapperClass
      }, el("div", {
        class: "sidebar-row"
      }, el("div", {
        class: "list-head-left"
      }, label, countBadge), el("button", {
        type: "button",
        class: "btn-ghost",
        onClick: () => {
          items.push({});
          markDirty();
          rerenderList(items.length - 1);
        }
      }, "+ Add item")), hint, listContainer);
    }
    default:
      return el("div", {
        class: wrapperClass
      }, label, el("input", {
        type: "text",
        value: toStringValue(value),
        onInput: (e) => {
          const target = e.target;
          container[field.name] = target.value;
          if (topLevel && field.name === "title") {
            els.entryTitle.textContent = target.value || state.slug || "";
          }
        }
      }), hint);
  }
}
function activeLocalePayload() {
  const col = state.collection;
  if (col !== null) {
    state.data = syncDuplicateFields(col.fields, state.data, state.activeLocale);
  }
  const doc = ensureLocaleDoc(state.activeLocale);
  return {
    [state.activeLocale]: doc
  };
}
async function saveDraft() {
  if (state.collection === null || state.slug === null) return;
  clearStatus();
  try {
    const colName = encodeURIComponent(state.collection.name);
    await api.requestJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/draft`, {
      method: "PUT",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        locales: activeLocalePayload()
      })
    });
    state.hasDraft = true;
    clearDirty();
    if (!state.draftLocales.includes(state.activeLocale)) {
      state.draftLocales = [
        ...state.draftLocales,
        state.activeLocale
      ];
    }
    updateBadgesAndActions();
    renderLocaleTabs();
    const entries = await api.requestJSON(`/api/collections/${colName}/entries`);
    renderEntries(entries);
    showStatus(`Draft saved (${state.activeLocale.toUpperCase()}).`, "ok");
  } catch (err) {
    showStatus(`Draft save failed: ${errorMessage(err)}`, "err");
  }
}
async function discardDraft() {
  if (state.collection === null || state.slug === null) return;
  try {
    const colName = encodeURIComponent(state.collection.name);
    const locQuery = state.locales.length > 1 ? `?locale=${encodeURIComponent(state.activeLocale)}` : "";
    await api.requestJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/draft${locQuery}`, {
      method: "DELETE"
    });
    await selectEntry(state.slug);
    showStatus(`Draft discarded (${state.activeLocale.toUpperCase()}).`, "ok");
  } catch (err) {
    showStatus(`Discard failed: ${errorMessage(err)}`, "err");
  }
}
async function previewDraft() {
  if (state.collection === null || state.slug === null) return;
  clearStatus();
  els.previewDraftBtn.disabled = true;
  const previewWin = globalThis.open("", "_blank");
  if (previewWin !== null) {
    previewWin.document.title = "Building draft preview\u2026";
    previewWin.document.body.textContent = "Building draft preview\u2026";
  }
  try {
    const colName = encodeURIComponent(state.collection.name);
    const res = await api.requestJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/preview`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        locales: activeLocalePayload()
      })
    });
    if (!res.build.ok) {
      previewWin?.close();
      showStatus(`Preview build failed:
${res.build.output ?? ""}`, "err");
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
      }
    }, "\xD7");
    els.statusBanner.replaceChildren(el("span", {
      class: "status-content"
    }, `Draft preview ready (${res.build.durationMs}ms). `, el("a", {
      href: targetUrl,
      target: "_blank",
      rel: "noopener"
    }, "Open draft preview \u2197")), closeBtn);
  } catch (err) {
    previewWin?.close();
    showStatus(`Preview failed: ${errorMessage(err)}`, "err");
  } finally {
    els.previewDraftBtn.disabled = false;
  }
}
async function publishCurrent() {
  if (state.collection === null || state.slug === null) return;
  els.saveBtn.disabled = true;
  clearStatus();
  try {
    const colName = encodeURIComponent(state.collection.name);
    const payloadLocales = activeLocalePayload();
    const res = state.isNew ? await api.requestJSON(`/api/collections/${colName}/entries`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        slug: state.slug,
        locales: payloadLocales
      })
    }) : await api.requestJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/publish`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        locales: payloadLocales
      })
    });
    state.isNew = false;
    clearDirty();
    state.draftLocales = state.draftLocales.filter((loc) => loc !== state.activeLocale);
    state.hasDraft = state.draftLocales.length > 0;
    if (!state.publishedLocales.includes(state.activeLocale)) {
      state.publishedLocales = [
        ...state.publishedLocales,
        state.activeLocale
      ];
    }
    updateBadgesAndActions();
    renderLocaleTabs();
    const parts = [
      `Published (${state.activeLocale.toUpperCase()}).`
    ];
    if (res.commit) parts.push(`Commit: ${res.commit}`);
    if (res.pushed) parts.push("Pushed");
    if (res.pushError) parts.push(`Push failed: ${res.pushError}`);
    if (res.build?.ran) {
      parts.push(res.build.ok ? `Build OK (${res.build.durationMs}ms)` : `Build FAILED (${res.build.durationMs}ms)
${res.build.output ?? ""}`);
    }
    const kind = res.build?.ran && !res.build.ok ? "err" : "ok";
    showStatus(parts.join(" \xB7 "), kind);
    const entries = await api.requestJSON(`/api/collections/${colName}/entries`);
    renderEntries(entries);
  } catch (err) {
    showStatus(`Publish failed: ${errorMessage(err)}`, "err");
  } finally {
    els.saveBtn.disabled = false;
  }
}
async function deleteCurrentEntry() {
  if (state.collection === null || state.slug === null || state.isNew) return;
  if (!confirm(`Delete "${state.slug}"?`)) return;
  clearStatus();
  try {
    const colName = state.collection.name;
    await api.requestJSON(`/api/collections/${encodeURIComponent(colName)}/entries/${encodeURIComponent(state.slug)}`, {
      method: "DELETE"
    });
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
  renderEntries(state.entries);
});
els.draftsOnly.addEventListener("change", () => {
  state.draftsOnly = els.draftsOnly.checked;
  renderEntries(state.entries);
});
els.localeSelect.addEventListener("change", () => {
  state.activeLocale = els.localeSelect.value;
  if (state.compareLocale === state.activeLocale) state.compareLocale = null;
  renderEditor();
});
els.compareSelect.addEventListener("change", () => {
  const selected = els.compareSelect.value;
  state.compareLocale = selected === "" ? null : selected;
  renderReferencePane();
});
els.deleteEntryBtn.addEventListener("click", () => {
  void deleteCurrentEntry();
});
els.saveDraftBtn.addEventListener("click", () => {
  void saveDraft();
});
els.previewDraftBtn.addEventListener("click", () => {
  void previewDraft();
});
els.discardDraftBtn.addEventListener("click", () => {
  void discardDraft();
});
els.saveBtn.addEventListener("click", () => {
  void publishCurrent();
});
els.newEntryBtn.addEventListener("click", startNewEntry);
els.focusModeBtn.addEventListener("click", () => {
  setFocusMode(!state.focusMode);
});
els.form.addEventListener("input", () => markDirty());
els.form.addEventListener("change", () => markDirty());
globalThis.addEventListener("beforeunload", (e) => {
  if (state.dirty) {
    e.preventDefault();
  }
});
globalThis.addEventListener("keydown", (e) => {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && e.key.toLowerCase() === "s") {
    e.preventDefault();
    if (state.draftsEnabled && !state.isNew) {
      void saveDraft();
    } else {
      void publishCurrent();
    }
    return;
  }
  if (mod && e.shiftKey && e.key.toLowerCase() === "f") {
    e.preventDefault();
    setFocusMode(!state.focusMode);
    return;
  }
  if (mod && !e.shiftKey && e.key.toLowerCase() === "p" && state.toggleMarkdownPreview !== null) {
    e.preventDefault();
    state.toggleMarkdownPreview();
  }
});
void init();
