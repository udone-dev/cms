# Changelog

## [Unreleased]

- The editor can be a page that people sign in to, with nothing to install: a Cloudflare Worker that commits to GitHub. It is for one site or several. See [In the browser alone](./README.md#in-the-browser-alone). Each commit names whoever published, by the email address they signed in with. The editor says when the site is being updated, and when that failed, if the GitHub App may read checks.
- **Fixed:** publishing silently took the place of what someone else had published since the draft was begun, as from another computer. It is refused now, and the editor says so when the entry is opened or come back to; "Keep mine" publishes over it all the same.
- What the editor has to say shows in the top bar, where it is seen from anywhere in a long entry.
- Fixed: while the list of another collection loaded, Publish put the open entry into that collection.
- Fixed: an upload named only in letters a URL does not have, as `写真.png`, lost its extension.
- An entry or a collection that cannot be opened says why, and so does an upload whose entry was left meanwhile.
- Fixed: `udonecms types` wrote TypeScript that does not compile for a collection named as `2026-news` or `news & blog`, and a wrong type for an option with certain characters, as some flag emoji.
- **Fixed, security:** with `-auth`, the requests that finish a passkey had no limit of size, so anyone who could reach the server could fill its memory. They stop at 64 KiB.
- Fixed: `udonecms serve` could end in an error on Ctrl+C while a browser was connected.
- Fixed: with `-addr` on `[::1]`, the previews had an address that does not open.
- Fixed: a `-site-id` with `../` in it put the draft preview outside the temporary directory, where it deletes what it finds.
- **Fixed, security:** with `-auth`, one answer of a passkey could sign in more than once if it was sent again at the same moment. It is good once now.
- **Fixed:** in `udonecms serve`, saving or deleting an entry of several languages could fail halfway and leave some of them changed. All are put back now.
- **Fixed:** in `udonecms serve`, a time at midnight in a zone, as `2026-11-12T00:00:00+09:00`, became a date alone when its entry was saved, and a time lost its fractions of a second.
- Fixed: in `udonecms serve`, an entry with text and no fields could not be opened again.
- Fixed: an upload named as `photo.写真` had an address that ends in a dot, which Windows does not keep.
- **Fixed:** in `udonecms serve`, publishing, deleting and uploading also committed whatever else was staged in the site's repository, and pushed it with `-push`. A commit has only the files of the CMS now.
- Fixed: in `udonecms serve`, deleting an entry that was never committed said it failed, although the files were gone. If the commit of a deletion fails, the files are put back.
- **Breaking:** `udonecms serve` and `udonecms types` refuse an argument that is not a flag. They ignored it and every flag after it, so `udonecms serve site -auth` started without sign-in.
- **Fixed, security:** the previews that `udonecms serve` has on a port of their own answered to any host, so a website that found the port could read a draft through DNS rebinding. They answer only to `localhost`, `127.0.0.1` and `[::1]`.
- An entry that is not in the default language is listed too, by the first language it has, and opens in it. Until now it was not to be found in the editor.
- What is written in a language is shown in the characters of that language: Chinese was shown in the Japanese forms. For Chinese, name the locale `zh-Hans` or `zh-Hant`.
- **Fixed:** in `udonecms serve`, closing the page while Git commits a deletion no longer brings the files back, and an entry whose commit fails can be published again: its files, and the built site, are put back as they were. During a merge the editor says that it has to be finished first.
- **Fixed, security:** with `-auth`, requests of people who are not signed in no longer pile up in memory and in the database, and a fault of the database while a passkey is checked is logged, not shown.
- **Fixed:** the hosted editor opens a site whose owner on GitHub is named `health` or `auth`.
- **Fixed:** the browser asks before the page is left while it holds text that could not be kept, as when another site is chosen.
- Fixed: in `udonecms serve`, a Git hook that hangs is given up after 5 minutes. It would have kept every later publish waiting.
- Fixed: in `udonecms serve` with `-push`, a change is pushed also if the page is closed while Git commits it.
- Fixed: an older draft came back over what was published, if the browser had no room to keep the last of what was written.
- In the browser alone, a draft can be shared: whoever else writes to the site finds it in the list and goes on with it. It is a branch named after its entry, `cms/news/hello`, which goes once the draft is published or discarded. In a public repository, anyone can read it. `udonecms serve` has no sharing.
- Writing Markdown is calmer: the text has no box of its own and grows with what is written, its lines are further apart, and one bar of icons stays in reach.
- Markdown in Compare is set like an article: larger headings with room above them, more space between lines for Japanese, and columns of a table aligned as written.
- In Markdown, Enter goes on with a list, a checklist or a quote, and ends it on an empty item. A URL pasted on selected words links them. Ctrl+B, Ctrl+I and Ctrl+K (⌘ on a Mac) make text bold, italic or a link.
- Heading, List, Checklist and Quote work on whole lines, on several at once, and take the mark away again. Code block and Table get lines of their own.
- Several images can be dropped or chosen at once for Markdown, and the editor shows which is being uploaded.
- **Fixed:** the buttons of the Markdown bar, and an upload, took away what Ctrl+Z could undo.
- Fixed: the outline of a long entry showed its headings squeezed together, and led to a place near the heading, not to it.
- Markdown is styled in the field where one writes it: headings are large, bold text is bold, and the marks step back. What is saved is the Markdown as typed. Ctrl+F searches and replaces in it.
- The live page is a small window over the editor, not half of the screen. Drag it by its bar, or enlarge it to most of the screen; Escape takes it back. Ctrl+P hides and shows it. Split and Preview are gone, since the text is styled where one writes it.

## [v0.4.0] - 2026-12-27

- **Breaking:** drafts are kept in the browser as you type, and there is no "Save Draft". Nothing asks before you go to another entry, and a new entry has a draft too. Drafts saved by an earlier version are not read: publish them first. The database holds only the accounts of `-auth`, and is made only with it.
- **Breaking:** the live page is a page of the site that shows drafts, named by a collection's `draft_path`, which the editor posts the entry to. The site needs no `udone`, nothing is copied or run for it, and it works with sign-in on. A site without such a page has no live page. See the README.
- **Fixed:** an upload took the place of an earlier one of the same name, as `image.png` of each pasted screenshot. Each has a name of its own now, as `image-58e4709c.png`.
- Ctrl+S no longer publishes a new entry.
- `-site-id` is the name of the site's directory unless given.

## [v0.3.0] - 2026-12-25

- In a site built with udone, the page of the open entry shows beside the editor, in the site's own design, and follows what you type. It runs `udone dev` on a copy of the site, which needs nothing added to it. See [The live page](./README.md#the-live-page).
- A site built with udone needs no `build` in `config.yml`: `udone build` and `dist` are the default. Until now such a site published without being built; `-build ""` still does.
- **Fixed, security:** Preview took the locale of a request as it was, so someone who may edit could write a `.md` file outside the site with one like `../../x`. It is refused now, as Publish already did. This matters if others edit with sign-in; versions 0.1.0 to 0.2.0 have it.
- `udonecms serve` says at once that its address is taken, before it does anything else.

## [v0.2.0] - 2026-12-25

- **Breaking:** the command is `udonecms`, and the editor starts with `udonecms serve`. `udone-cms` is no longer released: delete it after installing this version. Drafts and accounts in `.udone-cms.db` are kept.
- Authors: list them in `config.yml` and give a collection a field with the `authors` widget. A new entry names whoever writes it, by account or, without sign-in, by browser; co-authors are added in the editor. `udonecms types` writes the IDs as a union.
- `build.command` and `build.output` in `config.yml` say how the site is built. `-build` and `-dist` still work, and win over them.
- The admin UI is built with udone 0.7.0.
- **Fixed: text could be lost after a save.** What was typed after Save Draft or Publish was on screen but not in the next save, which said it had saved. So was what was typed while a save was under way, and it was no longer marked Unsaved.
- Fixed: a field shared by every language, as a date, went to the others only on a save. Changed in one language and not saved, it was put back by saving another.
- Fixed: saving one language took away the Unsaved mark of the others, so leaving the entry discarded their changes without asking.

## [v0.1.1] - 2026-12-23

- Installers for macOS, Linux and Windows at [cms.udone.dev](https://cms.udone.dev).
- Requests for another host are refused for reads as for writes, so a website cannot read the content through DNS rebinding. To open the CMS under another name or address, set `-origin`. `/api/health` still answers any host.
- `udone-cms version` prints the version when installed with `go install`.
- The admin UI shows udone's logo.
- A binary built from a Windows checkout no longer shows a blank admin UI.

## [v0.1.0] - 2026-12-23

Initial release of `udone-cms`.

- Sveltia / Decap `config.yml` compatibility subset parser into normalized `Schema IR`.
- `LocalGitStore` with automatic local Git commits, optional remote `git push`, build-before-commit rollback on failure, and schema field key-order preservation in YAML front matter.
- Pure-Go SQLite (`modernc.org/sqlite`, zero CGO) for isolated draft → preview → publish workflows and email magic-link + Passkey (WebAuthn) authentication.
- Unconditional CSRF and `Origin` / `Host` validation, even when `-auth` is disabled.
- Embedded admin UI built with Udone (bilingual row-aligned Compare view, browser-native `marked` + `DOMPurify` Markdown preview, inline editable auto-generated slugs).
- `/preview/` and `/draft-preview/` static preview servers.
- `udone-cms types` TypeScript `.d.ts` generator and `udone-cms version` subcommand.
