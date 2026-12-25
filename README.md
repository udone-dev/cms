# UdoneCMS

A lightweight, standalone Go single-binary CMS designed for static sites and the [Udone](https://udone.dev) ecosystem.

- Reads a Sveltia / Decap `config.yml` compatibility subset into an internal normalized `Schema IR`.
- Stores content as Markdown + YAML front matter files (`LocalGitStore`) with automatic local Git commits and optional remote `git push`.
- Embeds pure-Go SQLite (`modernc.org/sqlite`, zero CGO) for **email magic-link + Passkey (WebAuthn) authentication** and **draft → preview → publish** workflows.
- In a site built with [Udone](https://udone.dev), shows the entry **on the site's own page as you type**, beside the editor, with nothing to add to the site.
- Runs any configured build command on publish/draft-preview (e.g. `udone build`).
- Embeds an admin UI built with [Udone](https://udone.dev) (browser-native CommonMark/GFM preview via `marked` + `DOMPurify`) directly in the Go binary — no Deno, Node.js, external database, or Docker required.

## Install

```bash
curl -fsSL https://cms.udone.dev/install.sh | sh      # macOS, Linux
irm https://cms.udone.dev/install.ps1 | iex           # Windows (PowerShell)
```

The installer puts the binary from the [latest release](https://github.com/udone-dev/cms/releases/latest) in `~/.udone/bin`, after checking it against the release's `SHA256SUMS`. Set `UDONE_CMS_VERSION` to install another version. With Go, `go install github.com/udone-dev/cms/cmd/udonecms@latest` works too.

## Quick start

In your site's `admin/config.yml`, say how the site is built and what to edit:

```yaml
build:
  command: udone build   # run on publish and draft preview; any shell command
  output: dist           # what it writes, inside the site

collections:
  - name: posts
    folder: content/posts
    create: true
    fields:
      - { name: title, widget: string }
      - { name: body, widget: markdown }
```

Then, in the site's folder:

```bash
udonecms serve
```

There is no login on your own machine. For email magic-link + Passkey auth, name the first admin (in local dev, magic links are logged to stderr unless `-smtp-host` is configured):

```bash
udonecms serve -admin-email you@example.com
```

`build.command` runs in your shell, as an npm script would: `udonecms serve` prints it at startup, so look at it before editing a repository you do not trust.

Open `http://127.0.0.1:4199/` to edit content, `/draft-preview/` for isolated draft builds, and `/preview/` for the live built site.

## The live page

In a site built with Udone, one whose `package.json` has `"udone"`, the page of the open entry is beside the editor, in the site's own design, and follows what you type. `udonecms serve` makes a copy of the site in the system's temporary directory and runs `udone dev` on it, so your files and Git stay as they are until you publish. It needs `udone` on the `PATH` or in `~/.udone/bin`.

- The page is at `/<collection>/<slug>/`, below `/<locale>/` for other than the default locale. If yours is elsewhere, set the collection's `preview_path`, as `/{{locale}}/blog/{{slug}}/`.
- An entry that lacks a required field is not shown yet; the bar above the page says which.
- The copy is made at the start: after changing the site's own code, start the editor again.
- If there can be no live page, as without `udone`, the editor says why at the start and works without it.
- There is none with sign-in on, or when the editor is opened at another address than this computer's own: `udone dev` asks nobody who they are.

Such a site needs no `build` either: without it, `udone build` and `dist` are used.

## Authors

List the people who write, and give a collection an `authors` field:

```yaml
authors:
  - { id: hanako, name: Hanako Yamada }
  - { id: taro, name: Taro Sato }

collections:
  - name: posts
    fields:
      - { name: authors, widget: authors, required: false, i18n: duplicate }
```

Entries store the IDs, as `authors: [hanako, taro]` would, and the site decides how to show them. Everyone picks who they are once, under "You write as": with sign-in it is kept with the account, without it in the browser. New entries then start with that author. Co-authors are added by hand; editing an entry does not make anyone its author.

## Flags of `udonecms serve`

| Flag | Default | Description |
|---|---|---|
| `-root` | `.` | Site repository root directory |
| `-config` | `admin/config.yml` | Path to CMS config relative to `-root` |
| `-addr` | `127.0.0.1:4199` | HTTP listen address |
| `-build` | `build.command` | Shell command run on publish and draft preview (empty turns it off) |
| `-dist` | `build.output` | Built output directory relative to `-root`, served at `/preview/` |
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
- `internal/live` — Runs `udone dev` on the copy of the site behind the live page.
- `internal/server` — JSON API, CSRF guard, session middleware, embedded admin UI, `/preview/`, and `/draft-preview/`.
- `web/` — Strict TypeScript + semantic CSS admin UI (`marked` + `DOMPurify` in-browser preview), checked, tested, and built with `udone` (no Deno / no Node.js) into `internal/ui/assets/`.
- `internal/ui` — Built admin UI assets embedded into the binary via `go:embed`.
- `cmd/udonecms` — CLI entrypoint with graceful shutdown.

See [docs/design-system.md](./docs/design-system.md) for the admin UI stylesheet architecture (`@layer` + `:root` design tokens, no Tailwind).

## Commands

- `udonecms serve` — Serve the editor (flags above).
- `udonecms types [-root .] [-config admin/config.yml] [-out path]` — Generate TypeScript `.d.ts` interfaces from the CMS schema.
- `udonecms version` — Print the version and build date.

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
- **Milestone 3 (in progress):** `udonecms types` TypeScript `.d.ts` generation (done), public OSS release (MIT, done), optional `GitHubAPIStore` / PR review mode.

## License

MIT — see [LICENSE](./LICENSE).
