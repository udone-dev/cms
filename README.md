# udone-cms

A lightweight, standalone Go single-binary CMS designed for static sites and the [Udone](https://udone.dev) ecosystem.

- Reads a Sveltia / Decap `config.yml` compatibility subset into an internal normalized `Schema IR`.
- Stores content as Markdown + YAML front matter files (`LocalGitStore`) with automatic local Git commits.
- Runs any configured build command on save (defaulting to your static site build such as `udone build`).
- Embeds a zero-dependency admin UI directly in the Go binary — no Node.js, external database, or Docker required.

## Quick start

```bash
go build -o udone-cms ./cmd/udone-cms
./udone-cms \
  -root /path/to/site \
  -config admin/config.yml \
  -build "udone build" \
  -dist dist \
  -addr 127.0.0.1:4199
```

Open `http://127.0.0.1:4199/` to edit content and `http://127.0.0.1:4199/preview/` to view the built site.

## Flags

| Flag | Default | Description |
|---|---|---|
| `-root` | `.` | Site repository root directory |
| `-config` | `admin/config.yml` | Path to CMS config relative to `-root` |
| `-addr` | `127.0.0.1:4199` | HTTP listen address |
| `-build` | `""` | Optional shell command run after each save (e.g. `udone build`) |
| `-dist` | `""` | Optional built output directory relative to `-root`, served at `/preview/` |
| `-commit` | `true` | Automatically commit saved changes to local Git |
| `-site-id` | `default` | Internal site identifier (reserves multi-tenant isolation boundary) |

## Architecture

- `internal/schema` — Normalized `Schema IR` and Sveltia / Decap `config.yml` parser + validator.
- `internal/store` — Front matter codec and `LocalGitStore` (filesystem via `os.Root`, local Git commit, build hook, media uploads).
- `internal/server` — JSON API, embedded admin UI handler, and optional `/preview/` static server.
- `internal/ui` — Zero-dependency static admin UI embedded into the binary via `go:embed`.
- `cmd/udone-cms` — CLI entrypoint with graceful shutdown.

## Roadmap

- **Milestone 1 (done):** `config.yml` compat subset → `Schema IR`, `LocalGitStore` + auto-commit + build hook, embedded schema-driven Admin UI, `/preview/`.
- **Milestone 2 (next):** Embedded SQLite for email magic-link auth, draft → preview → publish workflow, optional remote Git sync.
- **Milestone 3:** Public OSS release (MIT), TypeScript `.d.ts` generation from `Schema IR`, optional `GitHubAPIStore` / PR review mode.

## License

MIT — see [LICENSE](./LICENSE).
