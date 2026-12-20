# Using omakaiju

omakaiju is built around three things you already know:

* **Arrow keys** move the cursor — up from the first row reaches the `..`
  row — and `←` walks back up to the parent directory.
* **`Tab`** switches between the two panes.
* **`Shift+K`** opens the full key list: a searchable, sectioned overlay where you can filter by key or action — type *"pane"* or *"copy"* to narrow it down.

Everything else is a **Shift + letter** combination: `Shift+C` copies, `Shift+V` pastes, `Shift+D` deletes, `Shift+F` filters the listing. The complete table lives in the [Keybindings](keybindings.md) page.

```
shift+k:keys  q:quit
```

### Which pane has the focus

The focused pane is marked three ways at once, so it stays obvious on a dim
screen and where two colours are too close to tell apart:

* a marker glyph in its header, the shape cue that needs no colour at all
* a band across its header, the theme background blended toward the accent
* a dimmed listing in the other pane, whose cursor row drops the selection bar

All three are derived from the same palette the rest of the UI draws from, so
they follow a theme switch along with everything else.

### Mouse

The mouse works, and it is on by default:

* **Left click** a file row to focus its pane and select that row. Clicking a
  pane's header or empty space focuses the pane without moving the cursor.
  The listing stays where it is: clicking a row that is already on screen
  selects it where it is, without scrolling the list.
* **Double click** opens what is under the pointer: a directory is entered, a
  file is opened with the desktop handler, and the `..` row goes to the
  directory above.
* **Wheel** over a pane scrolls it three rows a notch, and never moves the
  focus away from the pane you are working in. Over the preview it scrolls the
  preview's text instead, without moving the listing or changing focus.
* **Drag** a row onto the other pane to move that entry into the directory the
  other pane shows. Hold **Ctrl** (or **Alt**) while dropping to copy it
  instead. The target pane tints its header while the pointer is over it, and
  says whether the drop would move or copy. A press and release that never
  leaves the pane is just a click, and the `..` row cannot be dragged.
* **Right click** a row for the menu of what can be done with it: open,
  rename, copy, mark and delete, plus Open in editor, Open in pager, Change
  permissions, Create symlink, Properties, and Extract… for an archive. The
  menu opens under the pointer,
  follows it as it moves, and answers to the arrow keys as well — `Enter` runs
  the highlighted action and `Esc` closes it.

Each pane shows a `..` row above its listing — the way back to the directory
above — except at the filesystem root, where there is none. It is a real
entry: the cursor can be on it and Enter goes up a level, and a double click
does the same. It answers to nothing else: copying, marking, renaming or
deleting it is refused.

Clicks outside the two file panes — the top and bottom bars, the preview
column — do nothing. While a prompt or overlay is open the mouse is released
again, so its text can be selected.

A terminal in mouse-reporting mode stops doing its own drag-to-select, and
the preview pane is exactly the text people want to copy. `OMAKAIJU_NO_MOUSE=1`
gives the pointer back to the terminal; `OMAKAIJU_MOUSE=0` does the same for
shells carrying the older name.

### Preview scrolling

A text preview longer than its panel can be scrolled with `alt+up` and
`alt+down`, or with the wheel over the preview. The footer names the page on
screen (`lines 1-16 of 60`); a file cut short by the preview limit is marked
`lines 1-16 of 60+ (file cut short)`. Scrolling stops at the last full page,
and moving to another file starts the preview at the top again.

### Editor, pager, properties and links

`alt+e` opens the entry under the cursor in a terminal editor. The editor is
resolved from `$VISUAL`, then `$EDITOR`, then `vi`, then `nano` on `PATH`.
"Open in pager" is in the right-click menu only (no key by default); the pager
is resolved from `$PAGER`, then `less`, then `more`. Both split their command
settings on whitespace, so quoted arguments are not supported. When the editor
or pager exits, the active pane is reloaded and the preview is refreshed.

`alt+m` asks for 3 or 4 octal permission digits, prefilled with the cursor
entry's current mode (for example `644`). If the cursor entry is marked, the
change applies to the marked entries in the pane. Changing the mode of a
symlink is refused; change its target instead.

`alt+enter` opens a properties overlay with the entry's type, size, mode,
owner and group, inode, device, link count and times; a symlink also shows its
target and a directory shows its entry count. `Esc`, `Enter` or `q` closes it.
The overlay shows a snapshot from when it opened and clips at the minimum
terminal height instead of scrolling.

"Create symlink…" in the right-click menu creates a link in the entry's
directory, defaulting the name to `<entry>.link`. The target is the entry's
absolute path, so the link stays valid if moved. Existing names are never
replaced.

### Extracting archives

`alt+x` — or "Extract…" in the right-click menu of an archive-classified
file — asks for a destination directory, prefilled with the archive's own
directory. A relative destination is resolved against the active pane's
directory, and `~` and `$VAR` expand as in the goto prompt. `Enter` confirms the
destination, `Esc` cancels.

Supported formats are `zip`, `tar`, `tar.gz`/`tgz`, `tar.bz2`/`tbz2`,
`tar.xz`/`txz` and `rar`; a `.7z` is offered but fails with a plain unsupported
error because no reader is built in. Encrypted RAR archives or members fail
with an error instead of prompting for a password.

Extraction is confined to the chosen destination. Entries with absolute or
`..` names, symlinks, hardlinks, devices, FIFOs and other special members are
skipped and counted. Every parent component under the destination is checked
without following symlinks: an entry whose path would pass through a symlink
or a non-directory is skipped, leaving anything outside the destination
untouched. Files are written through a scratch file in the target directory
and renamed into place, with mode bits masked to `0777` (setuid, setgid and
sticky bits are never set from archive metadata) and the entry's mtime
applied afterwards. Directories are created `0755`.

If a safe entry would land on an existing file, a confirmation question names
the conflict count and destination before anything is replaced. `Enter` and
`Esc` mean no and leave the destination alone; an affirmative answer extracts
with replacement.

One extraction is capped at 100,000 entries and 1 GiB of file bytes. Exceeding
either cap stops the extraction with an error; files already written stay in
place. The result line reports `extracted N files to <dir>` and how many
entries were skipped. Extraction runs in the background without a progress bar
or cancel key in this version, and both panes reload when it finishes.

### Hidden files

Entries whose names begin with a dot are shown by default. `OMAKAIJU_HIDE_DOTFILES=1`
starts with them hidden, and `alt+h` toggles them on and off for the session.
Hiding is view-only: the filter composes with it, and hidden entries come back
when the toggle is pressed again.

### Filtering

`Shift+F` filters the active pane; type to edit, `Enter` commits, and `Esc`
clears. The text is split on spaces. Tokens that name a criterion match on
entry metadata:

| Criterion | Matches |
|-----------|---------|
| `ext:<ext>` | Name extension equals `<ext>`, case-insensitive, leading dot optional (`ext:go` or `ext:.GO`) |
| `kind:dir`, `kind:file` | Entry kind |
| `size:<op><n>[b\|k\|m\|g]` | Size comparison; `<op>` is `>`, `<`, `>=`, `<=`, or `=` (a plain number means equals), suffixes are 1024-based and case-insensitive |
| `newer:<n>d` | Modified within the last `n` days (`d` optional) |
| `older:<n>d` | Modified more than `n` days ago (`d` optional) |

Remaining tokens are case-insensitive substrings of the name, ANDed together
with each other and with every criterion. For example `kind:file ext:go
size:>1m newer:7d` shows large Go files changed this week. A token with a
criterion prefix but a malformed value, such as `size:abc` or `kind:banana`,
is treated as a plain substring. When no token is a valid criterion the whole
filter string is matched as one substring, spaces included, so previous
behaviour is unchanged.

### Content search

`alt+f` opens the content search overlay. Type the text to look for and press
`Enter` to search the active pane's current directory recursively. Matching is
a plain case-insensitive substring of the file text — there is no regex or word
matching. Only regular files are read; symlinks are not followed. Files larger
than 1 MiB, files with a NUL byte in their first 8 KiB (binary files), and
files that cannot be read are skipped and counted in the stats line; they never
stop the search. The walk is capped at 200,000 entries and the result at 500
matches; when either cap is reached the stats line ends with `(partial)`.

While typing, `Esc` closes the overlay. An empty query on `Enter` does nothing
and shows `type a query`. While a search is running, `Esc` cancels it via its
context and returns to the query with a `cancelled` note. Results replace the
query view: paths are shown relative to the search root (shortened from the
left on narrow panels), `up`/`down` (and `ctrl+j`/`ctrl+k`) move, and `Enter`
jumps the active pane to the file's directory with the cursor on the file;
`Esc` or `backspace` returns to the query keeping the text, and `Esc` from the
query closes. An empty result list says `no matches`, and the stats line reads
`N matches in M files scanned (K skipped)`.

Content search is distinct from `Shift+F`, which filters the active pane's
listing by entry name and metadata, and from `Shift+P`, which fuzzy-matches
entry names under the active pane without reading file contents.

### Trash

`Shift+T` opens the trash overlay. It lists the home trash first (rows
labelled `home`) and then every per-filesystem trash discovered from the mount
table, grouped under its root path. Each entry shows its name, collection
label, origin and deletion date; `up`/`down` (and `pgup`/`pgdown`/`home`/`end`)
move, `r` restores the selected entry to its recorded origin, and `Esc`/`q`
closes the panel. Restoring an entry with no origin record is refused. A trash
root that could not be listed appears as one `<root>: <error>` row and
restoring it is skipped.

`Shift+E` asks before emptying: the first press arms the question, naming the
scope ("home trash and N per-filesystem trashes" when any were discovered),
and only a second `Shift+E` empties them all in one step; `Enter` or `Esc`
cancels. The result reports how many trashes were emptied and which failed.

Quitting with items in the home trash asks whether to empty it first. That
prompt covers the home trash only, so quitting never walks the mount table;
empty the per-filesystem trashes from the trash overlay.

### Mounts

`alt+u` opens the mounts overlay, which reads the mount table and lists each
mountpoint with its filesystem type and an `ro`/`rw` marker. `up`/`down` (and
`pgup`/`pgdown`/`home`/`end`) move, `Enter` closes the overlay and moves the
active pane to the selected mountpoint, and `Esc`/`q` closes it. `u` unmounts
the selected mountpoint after a two-step confirmation: the first press shows
`press u again to unmount <mountpoint>`, and only a second `u` calls unmount;
`Enter` or `Esc` cancels the question. The root mountpoint `/` is refused, and
a failed unmount (for example `operation not permitted` without privileges or
`device or resource busy` while a file is open) is reported as the system
returned it. The list reloads after the attempt.

### Bookmarks

`alt+b` opens the bookmarks overlay. It lists `home` first, followed by the
directories in `OMAKAIJU_BOOKMARKS` and any added during the session. Entries
in the environment variable are separated by `:` and each is either
`label=/absolute/path` or a bare `/absolute/path`, whose label is the path's
base name:

```bash
export OMAKAIJU_BOOKMARKS="projects=/home/me/projects:/srv/data"
```

Paths must be absolute; empty entries and relative paths are skipped silently.
Inside the overlay, `up`/`down` (and `pgup`/`pgdown`/`home`/`end`) move, `a`
adds the active pane's current directory as a bookmark named after its base
directory without asking, `d` removes the selected bookmark for this session
(home and environment entries included), and `Enter` jumps the active pane to
the selected directory. `Esc`/`q` closes the overlay. Adding and removing
bookmarks never changes `OMAKAIJU_BOOKMARKS` or the configuration; they last
only until the session ends. Jumping to a directory that has disappeared closes
the overlay and reports the error.

### Directory history

Each pane remembers where it has been. `alt+left` returns to the previous
directory in the active pane and `alt+right` moves forward again; each
direction keeps up to 100 directories, dropping the oldest. A fresh navigation
clears the forward stack, reloading the same directory does not add an entry,
and a failed load leaves the history untouched. History is per pane and lasts
for the session only. Returning to a directory starts at the top of its
listing; the cursor row from the earlier visit is not restored.

### Starting directory and return path

`omakaiju [directory]` opens the first positional argument in the active pane;
the other pane stays in the current working directory. The directory must exist
and be a directory, or omakaiju reports the error and exits before starting the
TUI.

With `OMAKAIJU_PRINT_DIR_ON_EXIT=1`, a normal quit prints the active pane's
final directory path alone on stdout. That makes it usable from a shell:

```bash
cd "$(OMAKAIJU_PRINT_DIR_ON_EXIT=1 omakaiju)"
```

### Session restore

On exit omakaiju saves the active pane, both pane directories, each pane's
sort mode and whether hidden files are shown, and restores them on the next
launch. The saved file is `$XDG_STATE_HOME/omakaiju/session.json`, falling
back to `$HOME/.local/state/omakaiju/session.json`. `OMAKAIJU_SESSION_FILE`
names an explicit file instead, and `OMAKAIJU_NO_SESSION=1` disables saving
and restoring. A missing or corrupt session file, an unknown sort mode, or a
saved directory that no longer exists is ignored field by field and never stops
startup. The positional start-directory argument still wins for the active
pane when both are present.

---

## Configuration & Integration

### Omarchy Desktop Integration

To use `omakaiju` as your default file manager in **Omarchy Quattro** (Hyprland, Lua-based config):

1. **Verify PATH:** Ensure `omakaiju` is on your `$PATH` (`command -v omakaiju`).

2. **Make it the default:** Run `omakaiju --default` and confirm. It unbinds the stock `SUPER + SHIFT + F` file-manager shortcut and binds it to omakaiju in `~/.config/hypr/bindings.lua`. The installer offers the same choice after it installs.

   To edit the file yourself instead, add:

   ```lua
   hl.unbind("SUPER + SHIFT + F")
   o.bind("SUPER + SHIFT + F", "File manager", "omarchy launch tui omakaiju")
   ```

3. **Restore Window Bindings:** If you previously unbound `SUPER + CTRL + L` or `SUPER + CTRL + F` to resolve TUI `Ctrl+F` conflicts, remove those unbind lines—`omakaiju` uses `Shift+P` for fuzzy finding and will not conflict.

### Theming

omakaiju automatically reads colors from `~/.local/state/omarchy/current/theme/colors.toml`. Theme switches are hot-reloaded instantly. Override the path anytime by setting the `OMARCHY_COLORS` environment variable.
