## Keybindings

The list of what the app binds, compared with the code on every build so it
cannot drift away from what the keys actually do. The one deliberate exception
is `Shift+B`, which toggles the hidden debug pane and is left out of the tables
by design; see the Debug pane section in [Architecture](architecture.md).

### Navigation
| Key | Action |
|-----|--------|
| `↑` / `↓` | Move cursor |
| `←` | Parent directory (cursor restores to the exited dirname) |
| `→` | Enter directory only (never opens files) |
| `Enter` | Enter directory, or open file with the desktop handler (`gio open`, `xdg-open` fallback) |
| `Tab` | Toggle active pane |
| `pgup` | Page up |
| `pgdown` | Page down |
| `home` | First entry |
| `end` | Last entry |
| `Shift+Home` | Home folder |
| `alt+left` | History back (previous directory in this pane) |
| `alt+right` | History forward (reverse a back step) |
| `alt+b` | Open bookmarks overlay |
| `alt+u` | Mounts overlay (mount table, jump to a mountpoint, unmount) |

### Jump (Space + letter)
| Key | Action |
|-----|--------|
| `Space` + `a`–`z` | Jump to first file starting with letter (sorting-aware) |

### File Operations
| Key | Action |
|-----|--------|
| `Shift+C` | Copy (yank) entry under cursor, or all marked entries |
| `Shift+V` | Paste into this pane (y-staged copy, or move marked entries there). A taken destination name asks: overwrite, skip, or keep both |
| `Shift+D` | Delete prompt: `t`rash (also `y`), `p`ermanently delete (a second `y` confirms), `n`/`Esc`/`Enter` cancel |
| `Shift+M` | Mark / unmark entry (repeat to select several for bulk move) |
| `ctrl+a` | Mark all visible entries |
| `alt+i` | Invert marks on visible entries |
| `alt+c` | Clear marks on visible entries |
| `Shift+Up` | Extend marks up (marks each row entered; moving back does not unmark) |
| `Shift+Down` | Extend marks down (marks each row entered; moving back does not unmark) |
| `Shift+A` | Add file |
| `Shift+N` | Add directory |
| `Shift+R` | Rename entry under cursor |
| `Shift+T` | Open the trash overlay (restore or empty from it) |
| `alt+e` | Open in editor (`$VISUAL`, then `$EDITOR`, then `vi`, then `nano`) |
| `alt+m` | Change permissions on the entry under the cursor, or on the marked entries (prompt takes 3 or 4 octal digits) |
| `alt+enter` | Show properties overlay for the entry under the cursor (`Esc`/`Enter`/`q` closes) |
| `alt+x` | Extract archive under the cursor (`zip`, `tar`, `tar.gz`/`tgz`, `tar.bz2`/`tbz2`, `tar.xz`/`txz`, `rar`) to a chosen directory |

### Pane / View (Shift + key)
| Key | Action |
|-----|--------|
| `Shift+S` | Stack file panes vertically / restore side by side |
| `Shift+O` | Cycle sort order: name → size↓ → size↑ → date↓ → kind → name (dirs stay first) |
| `Shift+I` | Toggle preview |
| `alt+h` | Toggle hidden files (dotfiles) |
| `Shift+P` | Fuzzy find (type to search, arrows or ctrl+j/k move, enter jumps). `Enter` selects the result; `Esc` exits |
| `Shift+F` | Filter pane (per-pane, arrows keep the prompt open; supports `ext:`, `kind:`, `size:`, `newer:` and `older:` criteria) |
| `alt+f` | Search content: recursively search the active pane's directory for files whose contents contain the query (plain case-insensitive substring, no regex; binary files, unreadable files and files over 1 MiB are skipped, up to 500 matches). `Enter` runs the search, `Enter` on a result jumps to the file with the cursor on it, `Esc` cancels a running search or returns to the query |
| `Shift+G` | Goto path |
| `Shift+E` | Refresh active pane |
| `Shift+K` | Key list overlay: search across keys and descriptions, arrow keys to browse, closes with `Esc`/`Shift+K` |
| `alt+up` | Scroll preview up |
| `alt+down` | Scroll preview down |

### System
| Key | Action |
|-----|--------|
| `q` / `Shift+Q` | Quit (asks whether to empty a non-empty home trash first; `Enter` means no) |
| `Esc` | Cancel copy / dismiss prompt / clear filter |

The shifted key is the whole binding: `Shift+G` opens the goto prompt and the
unshifted `g` does nothing. In the file view only `q`, `Esc`, `Tab`, `Enter`,
the arrows, `pgup`/`pgdown`/`home`/`end` and `Space` work without a modifier — every other binding needs the
modifier the table lists (`Shift`, `Ctrl`, or `Alt`). The overlays have their own keys: typing searches in both, and the
arrows walk both lists. In the fuzzy finder `Ctrl+J`/`Ctrl+K` also move (a
terminal may send `Ctrl+J` as a newline), and `Enter` jumps to the result and
leaves the cursor on it. The trash overlay (`Shift+T`) lists the home trash
and every per-filesystem trash discovered from the mount table, grouped under
its root (home rows are labelled `home`, other rows show their root path):
arrows (and `pgup`/`pgdown`/`home`/`end`) move, `r` restores the selected
entry, `Shift+E` twice empties the home trash and the per-filesystem trashes
(the first press arms the question with the scope, `Enter`/`Esc` cancels), and
`Esc`/`q` closes it. Restoring an entry with no origin record is refused, and
a collection that could not be listed appears as an error row that restore
skips. The bookmarks overlay (`alt+b`) lists `home` first,
then entries from `OMAKAIJU_BOOKMARKS` and any added this session: arrows (and
`pgup`/`pgdown`/`home`/`end`) move, `a` adds the active pane's directory, `d`
removes the selected entry for the session, `Enter` jumps the active pane to
it, and `Esc`/`q` closes the panel. The mounts overlay (`alt+u`) lists the
mount table with each mountpoint, filesystem type and `ro`/`rw` marker:
arrows (and `pgup`/`pgdown`/`home`/`end`) move, `Enter` jumps the active pane
to the selected mountpoint, `u` arms and then confirms unmounting it (`Enter`
or `Esc` cancels the question, and `/` cannot be unmounted), and `Esc`/`q`
closes the panel. The content search overlay (`alt+f`) searches inside files:
type a query and press `Enter` to search the active pane's current directory
recursively for the case-insensitive substring (plain text, no regex), skipping
binary, unreadable and over-1 MiB files. Results replace the query and list
paths relative to the search root with a stats line; arrows (and `ctrl+j`/`ctrl+k`)
move, `Enter` jumps the active pane to the file with the cursor on it, `Esc`
returns to the query (or closes from the query), and `Esc` during a run cancels
it. This is separate from `Shift+F`, which filters the active pane listing by
name and metadata, and from `Shift+P`, which fuzzy-finds entry names under the
active pane.

Directory history is per pane: `alt+left` goes back and `alt+right` goes
forward, with up to 100 entries in each direction. History lives for the
session, and returning to a directory starts at the top of its listing rather
than restoring the cursor row.

Long copies show a progress bar; `Esc` cancels and removes only the partial
file. A move that has to cross a filesystem — onto a share, say — is a copy
followed by the removal of the original, so it gets a bar and a cancel of its
own.

A paste onto a name that is already taken does not replace it silently. It
asks whether to overwrite, skip, or keep both; the result then says how many
entries were replaced. Overwriting a folder merges into it, as before.

Quitting with items in the home trash asks whether to empty it. Answering yes
empties the home trash and quits; answering no — or pressing `Enter` or `Esc`
— quits and leaves the trash alone. Only the home trash is covered on the quit
path, so quitting never walks the mount table; use the trash overlay
(`Shift+T`) to empty the per-filesystem trashes too.

Deleting permanently is always two steps. The first key opens a question that
names what will go — a file, or a folder and everything in it — and only a
second confirmation deletes it. `Enter` is the safe answer on every
confirmation.

Opening in an editor and opening in a pager are also available from the
right-click menu, along with Change permissions, Create symlink and Properties.
Open in pager is menu-only and has no default key because terminals do not
reliably distinguish `Alt+Shift+P`. The editor and pager commands are split on
whitespace, so a command with quoted arguments cannot be expressed. The
properties overlay is a snapshot taken when it opens; at the minimum terminal
height its longest output is clipped rather than scrolled.
