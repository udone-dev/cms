const state = {
  schema: null,
  collection: null,
  slug: null,
  isNew: false,
  hasDraft: false,
  draftsEnabled: false,
  draftPreviewEnabled: false,
  previewEnabled: false,
  authEnabled: false,
  user: null,
  locales: [],
  activeLocale: "default",
  data: {},
};

const els = {
  loginView: document.getElementById("login-view"),
  loginStatus: document.getElementById("login-status"),
  magicForm: document.getElementById("magic-form"),
  loginEmail: document.getElementById("login-email"),
  magicBtn: document.getElementById("magic-btn"),
  passkeyLoginBtn: document.getElementById("passkey-login-btn"),
  appShell: document.getElementById("app-shell"),
  siteId: document.getElementById("site-id"),
  collections: document.getElementById("collections"),
  entries: document.getElementById("entries"),
  newEntryBtn: document.getElementById("new-entry-btn"),
  previewLink: document.getElementById("preview-link"),
  userPanel: document.getElementById("user-panel"),
  userEmail: document.getElementById("user-email"),
  addPasskeyBtn: document.getElementById("add-passkey-btn"),
  logoutBtn: document.getElementById("logout-btn"),
  entryTitle: document.getElementById("entry-title"),
  entryBadge: document.getElementById("entry-badge"),
  entryMeta: document.getElementById("entry-meta"),
  localeTabs: document.getElementById("locale-tabs"),
  discardDraftBtn: document.getElementById("discard-draft-btn"),
  saveDraftBtn: document.getElementById("save-draft-btn"),
  previewDraftBtn: document.getElementById("preview-draft-btn"),
  saveBtn: document.getElementById("save-btn"),
  statusBanner: document.getElementById("status-banner"),
  form: document.getElementById("editor-form"),
};

function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, val] of Object.entries(attrs)) {
    if (val === undefined || val === null || val === false) continue;
    if (key === "class") node.className = val;
    else if (key.startsWith("on") && typeof val === "function") {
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

function showBanner(target, message, kind = "ok") {
  target.hidden = false;
  target.className = `status-banner ${kind}`;
  target.textContent = message;
}

function showStatus(message, kind = "ok") {
  showBanner(els.statusBanner, message, kind);
}

function clearStatus() {
  els.statusBanner.hidden = true;
}

function base64urlToBytes(b64url) {
  const padded = b64url.replaceAll("-", "+").replaceAll("_", "/").padEnd(Math.ceil(b64url.length / 4) * 4, "=");
  const bin = atob(padded);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return bytes;
}

function bytesToBase64url(buf) {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function renderSummaryTemplate(tmpl, obj, fallback) {
  if (!tmpl) return fallback;
  const out = tmpl.replace(/\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}/g, (_, key) => {
    const val = obj && typeof obj === "object" ? obj[key] : undefined;
    return val === undefined || val === null ? "" : String(val);
  }).trim();
  return out || fallback;
}

function escapeHtml(str) {
  return String(str).replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}

function renderMarkdownPreview(md) {
  const escaped = escapeHtml(md || "");
  return escaped
    .replace(/^### (.+)$/gm, "<h3>$1</h3>")
    .replace(/^## (.+)$/gm, "<h2>$1</h2>")
    .replace(/^# (.+)$/gm, "<h1>$1</h1>")
    .replace(/\*\*(.+?)\*\*/g, "<strong>$1</strong>")
    .replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noopener">$1</a>')
    .replace(/\n\n+/g, "</p><p>")
    .replace(/^/, "<p>")
    .replace(/$/, "</p>");
}

function getCollectionLocales(col) {
  if (col.i18n && state.schema.i18n && Array.isArray(state.schema.i18n.locales) && state.schema.i18n.locales.length > 0) {
    const def = state.schema.i18n.defaultLocale || state.schema.i18n.locales[0];
    return [def, ...state.schema.i18n.locales.filter((l) => l !== def)];
  }
  return ["default"];
}

async function apiJSON(url, opts = {}) {
  const method = (opts.method || "GET").toUpperCase();
  const headers = new Headers(opts.headers || {});
  if (method !== "GET" && method !== "HEAD") {
    headers.set("X-Requested-With", "udone-cms");
  }
  const res = await fetch(url, { ...opts, headers });
  const text = await res.text();
  let json = null;
  try {
    json = text ? JSON.parse(text) : null;
  } catch {
    json = null;
  }
  if (!res.ok) {
    throw new Error((json && json.error) || text || `HTTP ${res.status}`);
  }
  return json;
}

async function init() {
  try {
    const health = await apiJSON("/api/health");
    els.siteId.textContent = health.siteId || "local";
    state.previewEnabled = Boolean(health.preview);
    state.draftsEnabled = Boolean(health.drafts);
    state.draftPreviewEnabled = Boolean(health.draftPreview);
    els.previewLink.hidden = !state.previewEnabled;

    const me = await apiJSON("/api/auth/me");
    state.authEnabled = Boolean(me.authEnabled);
    state.user = me.user || null;

    if (state.authEnabled && !state.user) {
      els.loginView.hidden = false;
      els.appShell.hidden = true;
      if (new URLSearchParams(location.search).get("authError")) {
        showBanner(els.loginStatus, "Invalid or expired sign-in link.", "err");
      }
      return;
    }

    els.loginView.hidden = true;
    els.appShell.hidden = false;
    if (state.authEnabled && state.user) {
      els.userPanel.hidden = false;
      els.userEmail.textContent = state.user.email;
    } else {
      els.userPanel.hidden = true;
    }

    state.schema = await apiJSON("/api/schema");
    renderCollections();
    if (state.schema.collections && state.schema.collections.length > 0) {
      await selectCollection(state.schema.collections[0].name);
    } else {
      els.entryTitle.textContent = "No collections configured";
    }
  } catch (err) {
    els.appShell.hidden = false;
    els.entryTitle.textContent = "Failed to load CMS";
    showStatus(String(err.message || err), "err");
  }
}

async function requestMagicLink(e) {
  e.preventDefault();
  const email = els.loginEmail.value.trim();
  if (!email) return;
  els.magicBtn.disabled = true;
  try {
    await apiJSON("/api/auth/magic-link", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email }),
    });
    showBanner(els.loginStatus, "If that email is registered, a sign-in link has been sent.", "ok");
  } catch (err) {
    showBanner(els.loginStatus, String(err.message || err), "err");
  } finally {
    els.magicBtn.disabled = false;
  }
}

async function loginWithPasskey() {
  if (!window.PublicKeyCredential) {
    showBanner(els.loginStatus, "Passkeys are not supported in this browser.", "err");
    return;
  }
  try {
    const email = els.loginEmail.value.trim();
    const { challengeId, options } = await apiJSON("/api/auth/passkey/login/begin", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email }),
    });
    const pub = options.publicKey;
    pub.challenge = base64urlToBytes(pub.challenge);
    if (Array.isArray(pub.allowCredentials)) {
      pub.allowCredentials = pub.allowCredentials.map((c) => ({ ...c, id: base64urlToBytes(c.id) }));
    }
    const assertion = await navigator.credentials.get({ publicKey: pub });
    const body = {
      id: assertion.id,
      rawId: bytesToBase64url(assertion.rawId),
      type: assertion.type,
      response: {
        authenticatorData: bytesToBase64url(assertion.response.authenticatorData),
        clientDataJSON: bytesToBase64url(assertion.response.clientDataJSON),
        signature: bytesToBase64url(assertion.response.signature),
        userHandle: assertion.response.userHandle ? bytesToBase64url(assertion.response.userHandle) : null,
      },
    };
    await apiJSON(`/api/auth/passkey/login/finish?challengeId=${encodeURIComponent(challengeId)}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    location.reload();
  } catch (err) {
    showBanner(els.loginStatus, `Passkey sign-in failed: ${err.message || err}`, "err");
  }
}

async function registerPasskey() {
  if (!window.PublicKeyCredential) {
    showStatus("Passkeys are not supported in this browser.", "err");
    return;
  }
  try {
    const { challengeId, options } = await apiJSON("/api/auth/passkey/register/begin", {
      method: "POST",
    });
    const pub = options.publicKey;
    pub.challenge = base64urlToBytes(pub.challenge);
    pub.user.id = base64urlToBytes(pub.user.id);
    if (Array.isArray(pub.excludeCredentials)) {
      pub.excludeCredentials = pub.excludeCredentials.map((c) => ({ ...c, id: base64urlToBytes(c.id) }));
    }
    const cred = await navigator.credentials.create({ publicKey: pub });
    const body = {
      id: cred.id,
      rawId: bytesToBase64url(cred.rawId),
      type: cred.type,
      response: {
        attestationObject: bytesToBase64url(cred.response.attestationObject),
        clientDataJSON: bytesToBase64url(cred.response.clientDataJSON),
      },
    };
    await apiJSON(`/api/auth/passkey/register/finish?challengeId=${encodeURIComponent(challengeId)}&name=Browser`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    showStatus("Passkey registered.", "ok");
  } catch (err) {
    showStatus(`Passkey registration failed: ${err.message || err}`, "err");
  }
}

async function logout() {
  await apiJSON("/api/auth/logout", { method: "POST" });
  location.reload();
}

function renderCollections() {
  els.collections.replaceChildren(
    ...(state.schema.collections || []).map((col) =>
      el(
        "button",
        {
          type: "button",
          class: `nav-item ${state.collection && state.collection.name === col.name ? "active" : ""}`,
          onClick: () => selectCollection(col.name),
        },
        col.label || col.name,
      ),
    ),
  );
}

async function selectCollection(name) {
  clearStatus();
  const col = state.schema.collections.find((c) => c.name === name);
  if (!col) return;
  state.collection = col;
  state.locales = getCollectionLocales(col);
  state.activeLocale = state.locales[0];
  els.newEntryBtn.hidden = !col.create;
  renderCollections();

  const entries = await apiJSON(`/api/collections/${encodeURIComponent(name)}/entries`);
  renderEntries(entries);
  if (entries.length > 0) {
    await selectEntry(entries[0].slug);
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
    els.localeTabs.replaceChildren();
    els.form.replaceChildren();
  }
}

function renderEntries(entries) {
  els.entries.replaceChildren(
    ...entries.map((entry) =>
      el(
        "button",
        {
          type: "button",
          class: `nav-item ${state.slug === entry.slug ? "active" : ""}`,
          onClick: () => selectEntry(entry.slug),
        },
        el("span", {}, entry.summary || entry.slug),
        entry.hasDraft ? el("span", { class: "badge draft" }, "Draft") : null,
      ),
    ),
  );
}

async function selectEntry(slug) {
  clearStatus();
  const entry = await apiJSON(
    `/api/collections/${encodeURIComponent(state.collection.name)}/entries/${encodeURIComponent(slug)}`,
  );
  state.slug = entry.slug;
  state.isNew = false;
  state.hasDraft = Boolean(entry.hasDraft);
  state.data = entry.hasDraft && entry.draft && entry.draft.locales ? entry.draft.locales : (entry.locales || {});
  for (const loc of state.locales) {
    if (!state.data[loc]) state.data[loc] = {};
  }
  if (!state.locales.includes(state.activeLocale)) {
    state.activeLocale = state.locales[0];
  }

  const entries = await apiJSON(`/api/collections/${encodeURIComponent(state.collection.name)}/entries`);
  renderEntries(entries);
  renderEditor();
}

function startNewEntry() {
  const slug = prompt("New entry slug (letters, numbers, -, _):");
  if (!slug) return;
  clearStatus();
  state.slug = slug.trim();
  state.isNew = true;
  state.hasDraft = false;
  state.data = {};
  for (const loc of state.locales) state.data[loc] = {};
  state.activeLocale = state.locales[0];
  renderEditor();
}

function renderLocaleTabs() {
  if (state.locales.length <= 1) {
    els.localeTabs.replaceChildren();
    return;
  }
  els.localeTabs.replaceChildren(
    ...state.locales.map((loc) =>
      el(
        "button",
        {
          type: "button",
          class: `locale-tab ${state.activeLocale === loc ? "active" : ""}`,
          onClick: () => {
            state.activeLocale = loc;
            renderEditor();
          },
        },
        loc.toUpperCase(),
      ),
    ),
  );
}

function updateBadgesAndActions() {
  els.saveDraftBtn.hidden = !state.draftsEnabled || state.isNew;
  els.previewDraftBtn.hidden = !state.draftPreviewEnabled || state.isNew;
  els.discardDraftBtn.hidden = !state.hasDraft || state.isNew;
  if (state.isNew) {
    els.entryBadge.hidden = true;
  } else {
    els.entryBadge.hidden = false;
    els.entryBadge.className = `badge ${state.hasDraft ? "draft" : "published"}`;
    els.entryBadge.textContent = state.hasDraft ? "Draft" : "Published";
  }
}

function renderEditor() {
  const col = state.collection;
  const doc = state.data[state.activeLocale] || {};
  state.data[state.activeLocale] = doc;

  els.entryTitle.textContent = doc.title || state.slug || col.name;
  els.entryMeta.textContent = `${col.name} / ${state.slug} (${state.activeLocale})`;
  els.saveBtn.disabled = false;
  updateBadgesAndActions();

  renderLocaleTabs();
  els.form.replaceChildren(
    ...col.fields.map((field) => renderField(field, doc, true)),
  );
}

function renderField(field, container, topLevel) {
  const label = el(
    "label",
    { class: "field-label" },
    field.label || field.name,
    field.required ? "" : " (optional)",
  );
  const hint = field.hint ? el("p", { class: "field-hint" }, field.hint) : null;
  const wrapperClass = topLevel ? "field" : "nested-field";
  const value = container[field.name];

  switch (field.widget) {
    case "text":
      return el(
        "div",
        { class: wrapperClass },
        label,
        el("textarea", {
          onInput: (e) => { container[field.name] = e.target.value; },
        }, value ?? ""),
        hint,
      );

    case "markdown": {
      let previewing = false;
      const textarea = el("textarea", {
        class: "md-area",
        onInput: (e) => { container[field.name] = e.target.value; },
      }, value ?? "");
      const preview = el("div", { class: "md-preview", hidden: true });
      const toggleBtn = el("button", {
        type: "button",
        class: "btn-ghost",
        onClick: () => {
          previewing = !previewing;
          textarea.hidden = previewing;
          preview.hidden = !previewing;
          toggleBtn.textContent = previewing ? "Edit" : "Preview";
          if (previewing) preview.innerHTML = renderMarkdownPreview(container[field.name] || "");
        },
      }, "Preview");
      return el(
        "div",
        { class: wrapperClass },
        el("div", { class: "sidebar-row" }, label, el("div", { class: "md-toolbar" }, toggleBtn)),
        textarea,
        preview,
        hint,
      );
    }

    case "datetime": {
      const dateOnly = field.timeFormat === false;
      const inputType = dateOnly ? "date" : "datetime-local";
      const normalized = dateOnly && typeof value === "string"
        ? value.replaceAll(".", "-").replaceAll("/", "-").slice(0, 10)
        : (value ?? "");
      return el(
        "div",
        { class: wrapperClass },
        label,
        el("input", {
          type: inputType,
          value: normalized,
          onInput: (e) => { container[field.name] = e.target.value; },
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
          { onChange: (e) => { container[field.name] = e.target.value; } },
          el("option", { value: "" }, "—"),
          ...(field.options || []).map((opt) =>
            el("option", { value: opt, selected: value === opt }, opt),
          ),
        ),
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
            onChange: (e) => { container[field.name] = e.target.checked; },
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
          value: value ?? "",
          onInput: (e) => {
            container[field.name] = e.target.value === "" ? null : Number(e.target.value);
          },
        }),
        hint,
      );

    case "image": {
      const textInput = el("input", {
        type: "text",
        value: value ?? "",
        onInput: (e) => { container[field.name] = e.target.value; },
      });
      const fileInput = el("input", {
        type: "file",
        accept: "image/*",
        hidden: true,
        onChange: async (e) => {
          const file = e.target.files && e.target.files[0];
          if (!file) return;
          try {
            const form = new FormData();
            form.append("file", file);
            const res = await apiJSON("/api/media", { method: "POST", body: form });
            container[field.name] = res.url;
            textInput.value = res.url;
            showStatus(`Uploaded ${res.url}`, "ok");
          } catch (err) {
            showStatus(`Upload failed: ${err.message || err}`, "err");
          }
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
          el("button", { type: "button", class: "btn-ghost", onClick: () => fileInput.click() }, "Upload"),
          fileInput,
        ),
        hint,
      );
    }

    case "object": {
      if (!container[field.name] || typeof container[field.name] !== "object") {
        container[field.name] = {};
      }
      const obj = container[field.name];
      return el(
        "div",
        { class: wrapperClass },
        label,
        hint,
        el(
          "div",
          { class: "object-group" },
          ...(field.fields || []).map((child) => renderField(child, obj, false)),
        ),
      );
    }

    case "list": {
      if (!Array.isArray(container[field.name])) {
        container[field.name] = [];
      }
      const items = container[field.name];
      const listContainer = el("div", { class: "list-items" });

      const rerenderList = (openIndex = -1) => {
        listContainer.replaceChildren(
          ...items.map((item, idx) => {
            const body = el("div", { class: "list-item-body", hidden: idx !== openIndex });
            const obj = item && typeof item === "object" ? item : (items[idx] = {});
            const titleText = renderSummaryTemplate(
              field.summary,
              obj,
              obj.title || obj.name || obj.label || `Item ${idx + 1}`,
            );
            const titleSpan = el("span", { class: "list-item-title" }, titleText);

            if (Array.isArray(field.fields) && field.fields.length > 0) {
              body.append(...field.fields.map((cf) => renderField(cf, obj, false)));
            }
            body.addEventListener("input", () => {
              titleSpan.textContent = renderSummaryTemplate(
                field.summary,
                obj,
                obj.title || obj.name || obj.label || `Item ${idx + 1}`,
              );
            });

            const head = el(
              "div",
              {
                class: "list-item-head",
                onClick: (e) => {
                  if (e.target.closest("button")) return;
                  body.hidden = !body.hidden;
                },
              },
              titleSpan,
              el(
                "div",
                { class: "list-item-actions" },
                el("button", {
                  type: "button",
                  class: "btn-ghost",
                  onClick: () => {
                    if (idx === 0) return;
                    [items[idx - 1], items[idx]] = [items[idx], items[idx - 1]];
                    rerenderList(idx - 1);
                  },
                }, "↑"),
                el("button", {
                  type: "button",
                  class: "btn-ghost",
                  onClick: () => {
                    if (idx >= items.length - 1) return;
                    [items[idx + 1], items[idx]] = [items[idx], items[idx + 1]];
                    rerenderList(idx + 1);
                  },
                }, "↓"),
                el("button", {
                  type: "button",
                  class: "btn-ghost btn-danger",
                  onClick: () => {
                    items.splice(idx, 1);
                    rerenderList();
                  },
                }, "Delete"),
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
          label,
          el(
            "button",
            {
              type: "button",
              class: "btn-ghost",
              onClick: () => {
                items.push({});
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
          value: value ?? "",
          onInput: (e) => {
            container[field.name] = e.target.value;
            if (topLevel && field.name === "title") {
              els.entryTitle.textContent = e.target.value || state.slug;
            }
          },
        }),
        hint,
      );
  }
}

async function saveDraft() {
  if (!state.collection || !state.slug) return;
  clearStatus();
  try {
    const colName = encodeURIComponent(state.collection.name);
    await apiJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/draft`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ locales: state.data }),
    });
    state.hasDraft = true;
    updateBadgesAndActions();
    const entries = await apiJSON(`/api/collections/${colName}/entries`);
    renderEntries(entries);
    showStatus("Draft saved.", "ok");
  } catch (err) {
    showStatus(`Draft save failed: ${err.message || err}`, "err");
  }
}

async function discardDraft() {
  if (!state.collection || !state.slug) return;
  try {
    const colName = encodeURIComponent(state.collection.name);
    await apiJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/draft`, {
      method: "DELETE",
    });
    await selectEntry(state.slug);
    showStatus("Draft discarded.", "ok");
  } catch (err) {
    showStatus(`Discard failed: ${err.message || err}`, "err");
  }
}

async function previewDraft() {
  if (!state.collection || !state.slug) return;
  clearStatus();
  els.previewDraftBtn.disabled = true;
  try {
    const colName = encodeURIComponent(state.collection.name);
    const res = await apiJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/preview`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ locales: state.data }),
    });
    if (res.build && !res.build.ok) {
      showStatus(`Preview build failed:\n${res.build.output || ""}`, "err");
      return;
    }
    showStatus(`Draft preview ready (${res.build.durationMs}ms).`, "ok");
    window.open(res.previewUrl || "/draft-preview/", "_blank", "noopener");
  } catch (err) {
    showStatus(`Preview failed: ${err.message || err}`, "err");
  } finally {
    els.previewDraftBtn.disabled = false;
  }
}

async function publishCurrent() {
  if (!state.collection || !state.slug) return;
  els.saveBtn.disabled = true;
  clearStatus();
  try {
    const colName = encodeURIComponent(state.collection.name);
    const res = state.isNew
      ? await apiJSON(`/api/collections/${colName}/entries`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ slug: state.slug, locales: state.data }),
        })
      : await apiJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}/publish`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ locales: state.data }),
        });

    state.isNew = false;
    state.hasDraft = false;
    updateBadgesAndActions();
    const parts = ["Published."];
    if (res.commit) parts.push(`Commit: ${res.commit}`);
    if (res.pushed) parts.push("Pushed");
    if (res.pushError) parts.push(`Push failed: ${res.pushError}`);
    if (res.build && res.build.ran) {
      parts.push(
        res.build.ok
          ? `Build OK (${res.build.durationMs}ms)`
          : `Build FAILED (${res.build.durationMs}ms)\n${res.build.output || ""}`,
      );
    }
    showStatus(parts.join(" · "), res.build && res.build.ran && !res.build.ok ? "err" : "ok");

    const entries = await apiJSON(`/api/collections/${colName}/entries`);
    renderEntries(entries);
  } catch (err) {
    showStatus(`Publish failed: ${err.message || err}`, "err");
  } finally {
    els.saveBtn.disabled = false;
  }
}

els.magicForm.addEventListener("submit", requestMagicLink);
els.passkeyLoginBtn.addEventListener("click", loginWithPasskey);
els.addPasskeyBtn.addEventListener("click", registerPasskey);
els.logoutBtn.addEventListener("click", logout);
els.saveDraftBtn.addEventListener("click", saveDraft);
els.previewDraftBtn.addEventListener("click", previewDraft);
els.discardDraftBtn.addEventListener("click", discardDraft);
els.saveBtn.addEventListener("click", publishCurrent);
els.newEntryBtn.addEventListener("click", startNewEntry);

init();
