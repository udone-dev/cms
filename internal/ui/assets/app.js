const state = {
  schema: null,
  collection: null,
  slug: null,
  isNew: false,
  locales: [],
  activeLocale: "default",
  data: {},
  previewEnabled: false,
};

const els = {
  siteId: document.getElementById("site-id"),
  collections: document.getElementById("collections"),
  entries: document.getElementById("entries"),
  newEntryBtn: document.getElementById("new-entry-btn"),
  previewLink: document.getElementById("preview-link"),
  entryTitle: document.getElementById("entry-title"),
  entryMeta: document.getElementById("entry-meta"),
  localeTabs: document.getElementById("locale-tabs"),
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

function showStatus(message, kind = "ok") {
  els.statusBanner.hidden = false;
  els.statusBanner.className = `status-banner ${kind}`;
  els.statusBanner.textContent = message;
}

function clearStatus() {
  els.statusBanner.hidden = true;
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
  return String(str)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");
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

async function apiJSON(url, opts) {
  const res = await fetch(url, opts);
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
    els.previewLink.hidden = !state.previewEnabled;

    state.schema = await apiJSON("/api/schema");
    renderCollections();
    if (state.schema.collections && state.schema.collections.length > 0) {
      await selectCollection(state.schema.collections[0].name);
    } else {
      els.entryTitle.textContent = "No collections configured";
    }
  } catch (err) {
    els.entryTitle.textContent = "Failed to load CMS";
    showStatus(String(err.message || err), "err");
  }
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
    els.entryMeta.textContent = "No entries yet";
    els.saveBtn.disabled = true;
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
        entry.summary || entry.slug,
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
  state.data = entry.locales || {};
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

function renderEditor() {
  const col = state.collection;
  const doc = state.data[state.activeLocale] || {};
  state.data[state.activeLocale] = doc;

  els.entryTitle.textContent = doc.title || state.slug || col.name;
  els.entryMeta.textContent = `${col.name} / ${state.slug} (${state.activeLocale})`;
  els.saveBtn.disabled = false;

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
          value: value ?? "",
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
          {
            onChange: (e) => { container[field.name] = e.target.value; },
          },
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

async function saveCurrent() {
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
      : await apiJSON(`/api/collections/${colName}/entries/${encodeURIComponent(state.slug)}`, {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ locales: state.data }),
        });

    state.isNew = false;
    const parts = ["Saved."];
    if (res.commit) parts.push(`Commit: ${res.commit}`);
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
    showStatus(`Save failed: ${err.message || err}`, "err");
  } finally {
    els.saveBtn.disabled = false;
  }
}

els.saveBtn.addEventListener("click", saveCurrent);
els.newEntryBtn.addEventListener("click", startNewEntry);

init();
