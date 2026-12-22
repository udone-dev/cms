# udone-cms

A lightweight, standalone Go single-binary CMS designed for static sites and the [Udone](https://udone.dev) ecosystem.

- Reads a Sveltia / Decap `config.yml` compatibility subset into an internal normalized `Schema IR`.
- Stores content as Markdown + YAML front matter files (`LocalGitStore`) with automatic local Git commits and optional remote `git push`.
- Embeds pure-Go SQLite (`modernc.org/sqlite`, zero CGO) for **email magic-link + Passkey (WebAuthn) authentication** and **draft → preview → publish** workflows.
- Runs any configured build command on publish/draft-preview (e.g. `udone build`).
- Embeds an admin UI built with [Udone](https://udone.dev) (browser-native CommonMark/GFM preview via `marked` + `DOMPurify`) directly in the Go binary — no Deno, Node.js, external database, or Docker required.

## Install

```bash
curl -fsSL https://cms.udone.dev/install.sh | sh      # macOS, Linux
irm https://cms.udone.dev/install.ps1 | iex           # Windows (PowerShell)
```

The installer puts the binary from the [latest release](https://github.com/udone-dev/cms/releases/latest) in `~/.udone/bin`, after checking it against the release's `SHA256SUMS`. Set `UDONE_CMS_VERSION` to install another version. With Go, `go install github.com/udone-dev/cms/cmd/udone-cms@latest` works too.

## Quick start

Local editing (no login required):

```bash
udone-cms \
  -root /path/to/site \
  -config admin/config.yml \
  -build "udone build" \
  -dist dist \
  -addr 127.0.0.1:4199
```

With email magic-link + Passkey auth (in local dev, magic links are logged to stderr unless `-smtp-host` is configured):

```bash
udone-cms \
  -root /path/to/site \
  -config admin/config.yml \
  -build "udone build" \
  -dist dist \
  -auth \
  -admin-email you@example.com \
  -addr 127.0.0.1:4199
```

Open `http://127.0.0.1:4199/` to edit content, `/draft-preview/` for isolated draft builds, and `/preview/` for the live built site.

## Flags

| Flag | Default | Description |
|---|---|---|
| `-root` | `.` | Site repository root directory |
| `-config` | `admin/config.yml` | Path to CMS config relative to `-root` |
| `-addr` | `127.0.0.1:4199` | HTTP listen address |
| `-build` | `""` | Optional shell command run on publish and draft preview |
| `-dist` | `""` | Optional built output directory relative to `-root`, served at `/preview/` |
| `-commit` | `true` | Automatically commit published changes to local Git |
| `-push` | `false` | Automatically run `git push` after committing published changes |
| `-db` | `.udone-cms.db` | SQLite database path (empty disables drafts and auth) |
| `-auth` | `false` | Enable email magic-link + Passkey authentication |
| `-admin-email` | `""` | Seed initial admin user email (implies `-auth`) |
| `-origin` | `http://<addr>` | Public origin URL for cookies and WebAuthn |
| `-rp-id` | origin host | WebAuthn Relying Party ID |
| `-smtp-host` / `-smtp-port` / `-smtp-user` / `-smtp-pass` / `-smtp-from` | — | SMTP settings for magic-link delivery (logs to stderr when omitted) |
| `-site-id` | `default` | Internal site identifier (multi-tenant isolation boundary) |

## Architecture

- `internal/schema` — Normalized `Schema IR` and Sveltia / Decap `config.yml` parser + validator.
- `internal/db` — Pure-Go SQLite connection and idempotent migrations.
- `internal/auth` — Magic-link tokens, sessions, rate limiting, SMTP/Log mailers, and WebAuthn Passkeys.
- `internal/store` — Front matter codec, `DraftStore`, and `LocalGitStore` (`os.Root`, Git commit/push, isolated draft builds).
- `internal/server` — JSON API, CSRF guard, session middleware, embedded admin UI, `/preview/`, and `/draft-preview/`.
- `web/` — Strict TypeScript + semantic CSS admin UI (`marked` + `DOMPurify` in-browser preview), checked, tested, and built with `udone` (no Deno / no Node.js) into `internal/ui/assets/`.
- `internal/ui` — Built admin UI assets embedded into the binary via `go:embed`.
- `cmd/udone-cms` — CLI entrypoint with graceful shutdown.

See [docs/design-system.md](./docs/design-system.md) for the admin UI stylesheet architecture (`@layer` + `:root` design tokens, no Tailwind).

## Commands

- `udone-cms` — Run the CMS HTTP server (flags below).
- `udone-cms types [-root .] [-config admin/config.yml] [-out path]` — Generate TypeScript `.d.ts` interfaces from the CMS schema.
- `udone-cms version` — Print the version and build date.

## Releases

Pushing a semver tag on `main` triggers [`.github/workflows/release.yml`](./.github/workflows/release.yml):

```bash
git tag v0.1.0
git push origin v0.1.0
```

The workflow builds `CGO_ENABLED=0` binaries for Linux, macOS, and Windows (`amd64` and `arm64`) with `SHA256SUMS` and build provenance attestations, smoke-tests them on all three operating systems, and publishes a GitHub Release using the matching section from [`CHANGELOG.md`](./CHANGELOG.md).

After publishing, it runs the installers in [`install/`](./install) against the new release on each system.

## Site

[`site/`](./site) is cms.udone.dev, one static page built with `udone build site`. [`.github/workflows/site.yml`](./.github/workflows/site.yml) publishes it with the installers when a `site-*` tag is pushed, or by hand on `main`.

## Roadmap

- **Milestone 1 (done):** `config.yml` compat subset → `Schema IR`, `LocalGitStore` + auto-commit + build hook, embedded Admin UI, `/preview/`.
- **Milestone 2 (done):** Pure-Go SQLite, email magic-link + Passkey (WebAuthn) auth, CSRF guard, isolated draft → preview → publish workflow, optional remote `git push`.
- **Milestone 3 (in progress):** `udone-cms types` TypeScript `.d.ts` generation (done), public OSS release (MIT, done), optional `GitHubAPIStore` / PR review mode.

## License

MIT — see [LICENSE](./LICENSE).
