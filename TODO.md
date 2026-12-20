# TODO

The backlog is in two places. **Issues** are the work with a number, an owner
and a definition of done. **This file** holds the rest.

This file was pruned against the code after batches 4–16 landed the whole
release-review backlog: the security findings (#44–#54, #85–#88, #96–#111),
the robustness and interface lists, and the wanted-features list. What is
left is below; everything else is done and recorded in the batch PRs
(#112–#126 series).

Nothing here is private: no keys, no secrets, no paths from anyone's machine.

## Open issues

* **#95 — extracting an archive to a chosen destination** (enhancement).
  Done in batch-16 (pending merge): confined extraction for zip and the tar
  family plus rar, unsafe/symlink/special entries skipped and counted,
  overwrite behind a confirm prompt where Enter means no.
* **#111 — repository settings checklist** (housekeeping). Branch
  protection, vulnerability alerts, code/code-scanning and secret-scanning
  settings, and tag signing. These live in GitHub's settings UI; no file in
  the repo can show or set them.
* **#114/#115** — nightly builds and update checking were filed separately
  during the cleanup; they are not part of the original backlog below.

## Security and robustness — still to fix

### The repository itself

* The GitHub-settings items in #111.
* No pull request or issue templates, and no changelog beyond what
  GoReleaser writes.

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

## Decisions recorded

These were open decisions in the old backlog; both are now settled as
"not doing", with the existing mechanisms covering the need:

* **No general configuration file.** Settings are environment variables
  (`OMAKAIJU_*`, documented in `docs/usage.md`), the session file managed
  by the app itself (pane directories, sort, hide-dotfiles), and bookmarks
  via `OMAKAIJU_BOOKMARKS`. A config file can be revisited if the env
  surface ever outgrows that.
* **No general command line.** The flags are `-v/--version`, `--default`,
  and an optional starting-directory argument. Input and search are the
  filter (`Shift+F`, with `ext:`/`kind:`/`size:`/`newer:` criteria), the
  fuzzy finder (`Shift+P`), and content search (`Alt+F`).

## Decided against, and not to be scheduled

Tabs and workspaces, resizable panes, git status badges, image previews
through Kitty or Sixel graphics, and a bare-letter or `h/j/k/l` keymap.

Deferred, not decided against: `.7z` preview and extraction (#79/#95),
until a reader exists whose dictionary allocation is hard-capped — the
current pure-Go decoder derives allocations from the archive header.
