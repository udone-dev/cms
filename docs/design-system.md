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

1. Use `minmax(0, 1fr)` instead of bare `1fr` on grid tracks (`.shell`, `.editor-panes.comparing`, `.md-editor-wrap.md-split`).
2. Apply `min-width: 0` to grid items and flex children that wrap content or inputs (`.sidebar`, `.workspace`, `.editor-panes`, `.editor-form`, `.reference-pane`, `.field`, `.ref-field`, `.list-item`, `.md-editor-wrap`, `.md-preview`).
3. Apply `overflow-wrap: anywhere` to containers rendering user-authored text so long URLs, paths, or CJK/Latin strings never trigger horizontal overflow.

## Responsive Breakpoints

- **`<= 1120px`**: Side-by-side Compare panes and Markdown split editors stack vertically into a single `minmax(0, 1fr)` column; `.reference-pane` stops sticking.
- **`<= 820px`**: `.shell` stacks sidebar above workspace; card and workspace padding tighten for narrower viewports.

## Layout Width Tokens

- `--sidebar-w: 260px`
- `--editor-max-w: 860px` (standard single-column Google Forms-inspired editing width)
- `--focus-max-w: 1120px` (sidebar hidden via `.shell.focus-mode`)
- `--compare-max-w: 1380px` (side-by-side Compare editing width)
