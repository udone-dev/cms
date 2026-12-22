# Changelog

## [Unreleased]

## [v0.1.0] - 2026-12-23

Initial release of `udone-cms`.

- Sveltia / Decap `config.yml` compatibility subset parser into normalized `Schema IR`.
- `LocalGitStore` with automatic local Git commits, optional remote `git push`, build-before-commit rollback on failure, and schema field key-order preservation in YAML front matter.
- Pure-Go SQLite (`modernc.org/sqlite`, zero CGO) for isolated draft → preview → publish workflows and email magic-link + Passkey (WebAuthn) authentication.
- Unconditional CSRF and `Origin` / `Host` validation, even when `-auth` is disabled.
- Embedded admin UI built with Udone (bilingual row-aligned Compare view, browser-native `marked` + `DOMPurify` Markdown preview, inline editable auto-generated slugs).
- `/preview/` and `/draft-preview/` static preview servers.
- `udone-cms types` TypeScript `.d.ts` generator and `udone-cms version` subcommand.
