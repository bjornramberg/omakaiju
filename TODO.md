# TODO

The backlog is in two places. **Issues** are the work with a number, an owner
and a definition of done. **This file** holds the rest: the findings that are
real but not urgent, the things the repository is missing, and the features
that are wanted but not planned.

Pruned against the code at the batch-3 merge (2026-12-19), then again for
the batch-4 quick wins (#96–#100: SECURITY.md, SHA-pinned CI actions,
actionlint, `-trimpath`, bidi neutralisation, plus the docs fixes, error
ellipsis and minimum-height rows). Gone from here because they are done: the theme cap and watcher debounce (#46), the move
destination race (#86), trash checking (#47) and the hostile-filename work in
the prompts (#44), the destructive-action wording (#51), bulk delete on the
marked set (#42), page/home/end navigation (#43), the Go 1.27.5 bump, and
mouse support (on by default; `OMAKAIJU_NO_MOUSE=1` turns it off).

Nothing here is private: no keys, no secrets, no paths from anyone's machine.

## Open issues

#49 and #54 are done in batch-4/batch-5 (pending merge). #79 remains open.
The un-numbered remainder below grew numbers in the same cleanup: the
security findings are #101–#111, extraction is #95.

* **#49 — the installer must only install what it verified** (security). Done in batch-5: fail-closed signature fetch (only 404 reaches the unsigned branch), symlink-member refusal (the unfixed #50 half), HTTPS-only base URL with a loopback test seam, honest signed/unsigned wording with the tarball SHA-256, and the docs example applying the opt-out to `sh`. The unsigned opt-out itself stays, but can no longer be entered by accident through a network failure.

* **#54 — the release pipeline still fetches its tooling at run time** (security). Done: batch-4 made CI call the pinned `make vuln`/`make static`; batch-5 replaced the goreleaser-action with a direct tarball download pinned by SHA-256 (`ebc3194a…`, fail-closed) for v2.19.0. Cosign/Sigstore was not adopted — digest pinning plus the existing publish-job signature verification covers the hole; dropping GoReleaser for plain `go build` remains possible later.

* **#79 — compression and decompression** (enhancement wanted; no label yet).
  Preview listing already works for `.zip`, `.tar`, `.tar.gz`/`.tgz` within
  the existing entry and byte budgets. Remaining: `.tar.xz` and `.rar` (and
  `.tar.bz2`, which stdlib `compress/bzip2` makes cheap), `.txz`/`.tbz2`
  detection, and wiring the friendlier unsupported-archive notice into the
  preview instead of a generic error. `.7z` is deferred: its decoder costs
  several MiB and carries an unbounded-allocation concern. Extraction is a
  separate feature (right-click/key command with a destination prompt) and
  should be split out so preview work can close independently.

## Security and robustness — still to fix

### The repository itself

* GitHub settings no file in the repo can show (#111), all free on a public
  repo and worth a settings-page pass: branch protection on `main` (no force pushes,
  no deletions), vulnerability alerts, code scanning, non-provider secret
  scanning with validity checks, and tag signing. No review is required,
  which is deliberate for a one-person project. `CODEOWNERS` exists; what is
  unverified is whether anything enforces it.
  (`docs/security.md` covers signing, not reporting.)
  `upload-artifact@v7`) while the other workflows pin commit SHAs. Tags can
  be moved; commits cannot. This also contradicts the claim in
  `dependabot.yml` that pinning is by SHA.
  workflow at an action that no longer exists and nothing noticed.
* No pull request or issue templates, and no changelog beyond what
  GoReleaser writes.

### In the app

* **Readers can still block on a FIFO.** Copy, theme and trash now open with
  `O_NONBLOCK` and check the opened file; the listing, preview and archive
  readers still stat a path and then open it, so a swap in between blocks
  forever. Reuse the copy path's pattern there.
* **A crash report is printed unsanitised**, so a panic whose message
  contains a filename can put escape sequences into the terminal.
* **The terminal restore is escape-only.** It does not put the terminal back
  from raw mode, and it is written to stderr — so a redirected stderr leaves
  the terminal in raw mode with the alternate screen up.
  `report.pdf` can appear as `report.txt`. The format characters
  (U+202A–2069 and friends) are not neutralised by the sanitiser yet.
* **A file whose name is 246 to 255 bytes cannot be trashed**: the name of
  its record file is longer than the filesystem allows.
* **There is no limit on the number of files a copy will queue**, and one
  unreadable source aborts the whole batch rather than that one entry.
* **Blocking filesystem calls happen on the event loop (#106)**: a stat, a trash
  listing, emptying a trash, the per-event preview stamp. On a stalled mount
  the whole interface freezes and quitting looks broken.
* **Preview and fuzzy work cannot be cancelled (#107).** Holding the cursor key over
  a slow directory starts a read per movement, none of them cancellable; the
  stale result is discarded after the fact, but the work still runs.
* **Nothing sweeps up after a crash.** A killed copy leaves its scratch
  files, staged links and hard-link backups behind, and a payload moved to
  the trash before its record was written is invisible to the trash listing
  (emptying the trash does still remove it).
* **The move source check is size and timestamp only**, so a source changed
  in place with both preserved is treated as unchanged. (The destination
  side of the move race is fixed; the directory rename fallback on
  filesystems without `rename2` is the remaining check-then-rename.)
  a user pastes into an issue carries the builder's filesystem layout. The
  Makefile and CI use it; GoReleaser does not.
* **The file listing is copied on every frame (#108)**, so a directory with a
  hundred thousand entries costs a copy per frame and per key press. (The
  200k-entry read cap bounds this; it does not remove the copy.)
* **The preview reads a whole directory to count its entries (#108)**, duplicating
  what the pane already knows (now capped at 200k entries, still a separate
  read per preview).

### Accepted risks, noted so they are not re-filed

* A setuid/setgid bit is copied verbatim. Harmless as an ordinary user; it
  matters only if the app is ever run as root. Tests assert preservation.
* The agent workflow's action installs its own binary with `curl … | bash`
  when it runs. That is the action's own behaviour and cannot be pinned from
  here (the action itself is pinned by commit).
* The repository's `opencode.json` allows the agent to work outside the
  repository (`external_directory: allow`). It is left alone on purpose: it
  is what lets local sessions work, and on a CI runner there is nothing
  secret on disk for it to read.

## The interface

  ellipsis, so a failure across several files loses most of what it said.
  (The confirm prompt already truncates with an ellipsis; errors do not.)
  more rows than the minimum allows, so the app looks like an empty
  directory.
* `Shift+E` gives no acknowledgement, so on a slow disk it looks like a hang.
* A refresh, a listing and an operation can disagree: after moving into a
  slow directory, the old directory's rows are still on screen and an
  operation acts on it.
* Messages are cleared by the next key press, so a failure being read
  disappears.
  first-minute snippet does not match what the bar draws.
  excluding the debug pane (`Shift+B`) from it.
  space-jump "wraps" when it restarts the scan instead.
* The marked rows use an ASCII `*` while the focused pane uses `▸`; an
  executable looks like any other file even though an exec icon exists; the
  hostname in the top bar reads as a stray word.
* The design document at the repository root is scratch that describes a
  program that does not exist (tabs, resizable panes, graphics previews, git
  badges, an old keymap). `docs/` is canonical now; the root file should be
  deleted or replaced with a pointer.

## Features that are wanted

Ordered by how much they cost the user, with the rough size of each.
(Extraction and the remaining archive formats are tracked in #79;
page/home/end navigation and mouse support are done.)

* **Restore from the trash, and a trash that shows where things came from**
  (small — the functions are written and tested; the interface does not call
  them, and the trash view only knows the home trash).
* **Bulk copy honours the marked set** (small to medium). Bulk delete does
  (#42); yank still takes only the cursor entry, so marking fifty files and
  pasting copies one.
* **Open a file in an editor or a pager** (medium). On a machine with no
  desktop handler there is currently no way to read or edit a file.
* **Select all, select a range, invert, clear the marks** (small).
* **Directory history: back and forward** (medium).
* **The fuzzy finder should find directories** (small; the walk skips them
  deliberately today).
* **Sorting by date and by kind** (small to medium; name and size exist).
* **A preview that scrolls** (small to medium).
* **The paste should say which source it is using** — marks or the yank
  clipboard (small).
* **Emptying every filesystem's trash from the interface** (small once the
  trash view works; the home trash has a quit-time prompt today).
* **Bookmarks and places** (small).
* **A properties overlay** — owner, group, inode, link target (small to
  medium).
* **Changing permissions, and creating a symlink** (small).
* **A way to hide dotfiles** (small), and remembering the panes, sort and
  flags between runs — that last one needs the config decision below.
* **Mounts, and unmounting a removable disk** (medium).
* **A configuration file, and a way to restore the last session** (small to
  medium; the project prefers environment variables for small settings, so a
  configuration file is a decision rather than an oversight).
* **A starting directory, and returning to the shell's directory on exit**
  (small).
* **A command line** (medium; the project has decided against a general
  command line, so this is a decision to revisit).
* **Searching by content, date, size or kind** (medium).
* **Decided against, and not to be scheduled:** tabs and workspaces,
  resizable panes, git status badges, image previews through Kitty or Sixel
  graphics, and a bare-letter or `h/j/k/l` keymap.

## Suggested order

1. **Quick, safe wins.** Done in batch-4 (#96–#100), including CI calling the
   pinned `make vuln`/`make static` instead of `@latest` (the small half
   of #54). Remaining in this batch: nothing.
2. **Installer and release (#49, #54).** Done in batch-5 (installer) and
   batch-4 (CI pins). GoReleaser is pinned by SHA-256 rather than removed.
3. **App robustness.** FIFO-safe readers, sanitised crash reports
  , real terminal restore and long-name trashing done
   in batch-6. Remaining: copy queue cap with per-entry failures,
   the move source check, crash sweep, then the async work
   (#106, #107, #108). Copy queue/per-entry failures, the move
   source check and the crash sweep with orphan trash listing
   done in batch-7.
4. **Interface honesty.** `Shift+E` acknowledgement, persistent errors,
   operations held or redirected while a listing is in flight, paste naming
   its source.
5. **Features, cheapest first.** Trash restore UI, marked-set copy, mark
   bulk actions, fuzzy finds directories, hide-dotfiles toggle, sort by
   date/kind, scrolling preview, editor/pager opening, properties overlay,
   chmod/symlink, then the larger items (history, bookmarks, config/session,
   search, mounts) and the two open decisions (config file, command line).
   Archive formats and extraction ride along in #79.
