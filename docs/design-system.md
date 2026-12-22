# Design System

`udone-cms` uses **one shared semantic stylesheet** ([`web/src/app.css`](../web/src/app.css), built into `internal/ui/assets/` via `udone build`) structured with **CSS Cascade Layers** and **`:root` design tokens**.

## Decision: No Tailwind / No Utility CSS Framework

We deliberately do **not** use Tailwind CSS, CSS-in-JS, or a runtime CSS build step:

- The admin UI is embedded directly into a single Go binary via `go:embed`.
- A single semantic stylesheet keeps build tooling minimal (zero Node/PostCSS/Tailwind pipeline).
- Semantic class names (`.entry-card`, `.field`, `.reference-pane`, `.status-banner`) keep markup readable and consistent across contributors.
- Design tokens in `:root` make spacing, colors, typography, and breakpoints easy to audit and evolve in one place.

## Cascade Layers

`app.css` declares four explicit layers in order of increasing precedence:

```css
@layer tokens, base, layout, components;
```

1. **`tokens`** — `:root` custom properties only (surfaces, borders, text, accent/focus, semantic status palettes, font families/sizes, spacing scale, radii, layout widths, elevation shadows).
2. **`base`** — Box sizing, `html, body` reset (`overflow-x: clip`), `[hidden]`, and default form control styles.
3. **`layout`** — Page shells, grid definitions, width constraints, and responsive `@media` breakpoints.
4. **`components`** — Styled UI components consuming `var(--token)` values. Raw hex literals are reserved for `@layer tokens`.

## Grid & Overflow Safety Rules

In CSS Grid, `1fr` implies `min-width: auto`, which allows wide form content or long unbroken strings to expand past their track and crush sibling columns (the root cause of the broken side-by-side Compare view).

Every grid layout in `app.css` follows three rules:

1. Use `minmax(0, 1fr)` instead of bare `1fr` on grid tracks (`.shell`, `.compare-header-row`, `.compare-row`, `.md-editor-wrap.md-split`).
2. Apply `min-width: 0` to grid items and flex children that wrap content or inputs (`.sidebar`, `.workspace`, `.editor-form`, `.compare-ref-card`, `.field`, `.list-item`, `.md-editor-wrap`, `.md-preview`).
3. Apply `overflow-wrap: anywhere` to containers rendering user-authored text so long URLs, paths, or CJK/Latin strings never trigger horizontal overflow.

## Responsive Breakpoints

- **`<= 1120px`**: Side-by-side Compare panes and Markdown split editors stack vertically into a single `minmax(0, 1fr)` column; `.reference-pane` stops sticking.
- **`<= 820px`**: `.shell` stacks sidebar above workspace; card and workspace padding tighten for narrower viewports.

## Typography Role Scale

All font sizes use semantic role tokens with a strict **`12px` minimum floor** (no `11px` micro-text):

- `--text-eyebrow: 12px` — uppercase tracked labels (`COLLECTIONS`, `ENTRIES`, `ID` / `FILE` / `URL` keys, `REFERENCE` / `EDITING` headers)
- `--text-caption: 13px` — badges, char counters, helper captions, entry dates, syntax cheatsheet, compact action pills, mono metadata values
- `--text-control: 14px` — buttons, selects, sidebar nav items, menu items, search input, outline items, list titles, topbar title, reference key/value rows
- `--text-code: 15px` — Markdown editor monospace textarea
- `--text-body: 16px` — body copy, field labels, inputs, textareas, reference values, Markdown preview
- `--text-subhead: 18px` — H2 inside Markdown preview
- `--text-title: 26px` — entry `h1` heading

## Layout & Control Tokens

- `--sidebar-w: 272px`
- `--control-h: 38px` (uniform height for topbar buttons, selects, icon buttons, and search input)
- `--editor-max-w: 860px` (standard single-column Google Forms-inspired editing width)
- `--expanded-max-w: 1120px` (sidebar collapsed via `.shell.sidebar-collapsed`)
- `--compare-max-w: 1380px` (side-by-side Compare editing width)
