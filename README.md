# UdoneCMS

A lightweight, standalone Go single-binary CMS designed for static sites and the [Udone](https://udone.dev) ecosystem.

- Reads a Sveltia / Decap `config.yml` compatibility subset into an internal normalized `Schema IR`.
- Stores content as Markdown + YAML front matter files (`LocalGitStore`) with automatic local Git commits and optional remote `git push`.
- Embeds pure-Go SQLite (`modernc.org/sqlite`, zero CGO) for **email magic-link + Passkey (WebAuthn) authentication**, when you turn it on.
- Keeps **drafts in the browser** as you type, and nowhere else until you publish or share them.
- In a site built with [Udone](https://udone.dev), shows the entry **on the site's own page as you type**, beside the editor, with nothing to add to the site.
- Runs any configured build command on publish/draft-preview (e.g. `udone build`).
- Embeds an admin UI built with [Udone](https://udone.dev) (Markdown that is styled as you type, with [CodeMirror](https://codemirror.net)) directly in the Go binary — no Deno, Node.js, external database, or Docker required.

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

## Drafts

What you write is kept in this browser at each keystroke, new entries too: go to another entry, close the tab, and it is there when you come back. "Discard draft", under `···`, goes back to what is published. A draft is in one browser alone: it is not on your other computers, and goes with the browser's data for this address.

[In the browser alone](#in-the-browser-alone), "Share draft", also under `···`, puts it where everyone who writes to the site can go on with it. It is then marked "Shared" in the list, and opens as it was shared last. Your later edits are yours until "Share changes"; if someone shared theirs meanwhile, you choose which to keep. Publishing or discarding it ends the sharing, language by language.

## The live page

The page of the open entry can be beside the editor, in the site's own design, and follow what you type. The site shows it with its own components, so there is nothing to build. Drag its edge to change its width; Ctrl+P hides and shows it. Without one, the editor has a plain preview of the Markdown in its place.

Give the site a page that shows drafts, and name it:

```yaml
site_url: https://example.com
collections:
  - name: news
    draft_path: /draft/
```

The editor has that page in a frame, and posts it the entry at each pause:

```ts
addEventListener("message", ({ origin, source, data }) => {
  if (origin !== "http://127.0.0.1:4199") return; // the editor's
  // data.content is the Markdown file; data.locale and data.slug name it, and
  // data.uploads has the files that are not on the site yet, as Blobs by URL.
  const problem = show(data); // why it cannot be shown, or null
  source.postMessage({ problem }, { targetOrigin: origin });
});
```

[foalk.co.jp](https://foalk.co.jp) is edited this way. What you type goes from one frame of your browser to another, and nowhere else.

## Sites built with Udone

A site whose `package.json` has `"udone"` needs no `build`: without it, `udone build` and `dist` are used.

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
| `-db` | `.udone-cms.db` | SQLite database of the accounts, made with `-auth` |
| `-auth` | `false` | Enable email magic-link + Passkey authentication |
| `-admin-email` | `""` | Seed initial admin user email (implies `-auth`) |
| `-origin` | `http://<addr>` | Public origin URL for cookies and WebAuthn |
| `-rp-id` | origin host | WebAuthn Relying Party ID |
| `-smtp-host` / `-smtp-port` / `-smtp-user` / `-smtp-pass` / `-smtp-from` | — | SMTP settings for magic-link delivery (logs to stderr when omitted) |
| `-site-id` | directory's name | Name of the site in the editor; its drafts go by it |

## In the browser alone

`udonecms serve` runs on the computer of whoever writes. The same editor can also be a page that people sign in to, with nothing to install and no GitHub account of theirs: a Cloudflare Worker, in [`web/src/worker`](./web/src/worker), reads the site's content from GitHub and commits what is published. It has no database: drafts stay in each browser until they are shared, and [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/) signs people in.

It publishes by a commit to the branch, so the site needs a host or a workflow that builds it from there. It runs no `build` of `config.yml`. A commit names whoever published as its co-author, by the email address they signed in with: in a public repository, anyone can read it. An upload is a commit too, whose headline ends in `[skip ci]`: the site needs the file only once an entry with it is published.

A shared draft is a branch, named after its entry: `cms/news/hello`. It is the site with that draft, in one commit that names who shared it. **In a public repository anyone can read it**, and its author's email address, before it is published; the branch goes when the sharing ends, but GitHub may still show the commit to those who have its ID. A host that builds every branch builds these too: use that as a preview, or leave out `cms/**`.

To set it up, change the address in [`cloudflare/app.jsonc`](./cloudflare/app.jsonc), and:

1. Register a [GitHub App](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app) with the permissions "Contents: Read and write" and "Checks: Read-only", and no webhook. The second is for the editor to say whether the site was updated. Install it on the repositories of the sites alone, and make a private key.
2. In Cloudflare Access, add a self-hosted application for the address and its path `app`, with a policy that names who may write. They may write to every site of the Worker. To let people in by a code sent to their email address, add the login method "One-time PIN".
3. Run the [App workflow](./.github/workflows/app.yml), and give the Worker these variables, the key as a secret. Until then it answers no one.

| Variable | Value |
| --- | --- |
| `SITES` | Each site as `owner/name`, or `owner/name@branch` if it is not built from `main`, with spaces between, and each repository once. The editor has a choice of them |
| `GITHUB_APP_ID` | The app's ID |
| `GITHUB_APP_KEY` | The app's private key, the whole file |
| `ACCESS_TEAM` | `https://<team>.cloudflareaccess.com` |
| `ACCESS_AUD` | The Access application's AUD tag |

## Architecture

- `internal/schema` — Normalized `Schema IR` and Sveltia / Decap `config.yml` parser + validator.
- `internal/db` — Pure-Go SQLite connection and idempotent migrations.
- `internal/auth` — Magic-link tokens, sessions, rate limiting, SMTP/Log mailers, and WebAuthn Passkeys.
- `internal/store` — Front matter codec and `LocalGitStore` (`os.Root`, Git commit/push, isolated draft builds).
- `internal/server` — JSON API, CSRF guard, session middleware, embedded admin UI, `/preview/`, and `/draft-preview/`.
- `web/` — Strict TypeScript + semantic CSS admin UI (CodeMirror to write Markdown; `marked` + `DOMPurify` to preview it), checked, tested, and built with `udone` (no Deno / no Node.js) into `internal/ui/assets/`.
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
