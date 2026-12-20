package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	// ThemePath is the palette file the app renders its colours from.
	ThemePath string
	// NoIcons turns off the Nerd Font glyphs in the file rows, the top bar,
	// and the archive listing. The font is optional, so a terminal without
	// it can read clean rows instead of a tofu box in every one. It is read
	// from OMAKAIJU_NO_ICONS and is off by default, which keeps the icons
	// that the people who have the font expect.
	NoIcons bool
	// Mouse turns on the terminal's mouse reporting: a left click focuses the
	// pane under the pointer and selects the row it landed on, and the wheel
	// scrolls the pane beneath it. It is on by default, because a file
	// manager whose mouse does nothing is broken for anyone who reaches for
	// it. OMAKAIJU_NO_MOUSE=1 turns it off for the sake of the terminal's
	// own drag-to-select, which a terminal in mouse-reporting mode swallows.
	Mouse bool
	// HideDotfiles starts the session with entries whose names begin with a
	// dot filtered out of both panes. It is off by default so the listing
	// shows everything the directory holds; OMAKAIJU_HIDE_DOTFILES=1 turns
	// it on, and alt+h toggles it for the session.
	HideDotfiles bool
	// Bookmarks are the saved directories the bookmarks overlay starts with,
	// read from OMAKAIJU_BOOKMARKS. The overlay adds $HOME as "home" and
	// lets the session add or remove entries without touching this list.
	Bookmarks []Bookmark
	// ThemeWatchDirs are the directories to watch for palette changes. A theme
	// switch swaps a symlink rather than rewriting the file, so both the
	// resolved theme directory and its parent are watched.
	ThemeWatchDirs []string
	// OmarchyStateDir is the root whose changes signal a theme switch.
	OmarchyStateDir string
	// SessionPath is where the session state (pane directories, active pane,
	// sort modes and dotfile visibility) is saved on exit and restored on
	// launch. It is empty when OMAKAIJU_NO_SESSION disables saving.
	SessionPath string
}

// Bookmark is one saved directory in the bookmarks overlay.
type Bookmark struct {
	Label string
	Path  string
}

func Load() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}

	// Omarchy renders each theme into ~/.local/state/omarchy/current/theme, and
	// `current` is a symlink re-pointed on every theme switch. This is the same
	// path omarchy's own omarchy-theme-color helper reads.
	colorsFile := filepath.Join(home, ".local", "state", "omarchy", "current", "theme", "colors.toml")
	if env := os.Getenv("OMARCHY_COLORS"); env != "" {
		colorsFile = env
	}

	// Older setups render a per-application template instead.
	if _, err := os.Stat(colorsFile); err != nil {
		legacy := filepath.Join(home, ".config", "omarchy", "fm.toml")
		if _, lerr := os.Stat(legacy); lerr == nil {
			colorsFile = legacy
		}
	}

	state := filepath.Join(home, ".local", "state", "omarchy")
	cfg := Config{
		ThemePath:       colorsFile,
		OmarchyStateDir: state,
		NoIcons:         iconsDisabled(),
		Mouse:           !mouseDisabled(),
		HideDotfiles:    hideDotfilesEnabled(),
		Bookmarks:       bookmarksFromEnv(),
		SessionPath:     SessionPath(),
	}
	cfg.ThemeWatchDirs = watchDirs(home, colorsFile)
	return cfg, nil
}

// noIconsEnv is the environment variable that turns the icons off. It follows
// the same pattern as OMAKAIJU_COLORS and XDG_DATA_HOME rather than adding a
// settings file: it is one setting, and the environment is the lightest way to
// carry it.
const noIconsEnv = "OMAKAIJU_NO_ICONS"

// iconsDisabled reads OMAKAIJU_NO_ICONS. An unset or empty value keeps the
// icons on. A value that parses as a boolean follows the bool; anything else
// is treated as a request to turn them off, so `OMAKAIJU_NO_ICONS=yes` works
// as a reader would expect.
func iconsDisabled() bool {
	v := strings.TrimSpace(os.Getenv(noIconsEnv))
	if v == "" {
		return false
	}
	off, err := strconv.ParseBool(v)
	if err != nil {
		return true
	}
	return off
}

// mouseEnv is the environment variable that turns mouse reporting off. Like
// OMAKAIJU_NO_ICONS it is a single setting with no config file behind it.
const mouseEnv = "OMAKAIJU_NO_MOUSE"

// mouseDisabledEnv is the older spelling, kept because it is the one the
// first release of the mouse documented. It turns the mouse off as well, so
// a shell that already carries it keeps working.
const mouseDisabledEnv = "OMAKAIJU_MOUSE"

// mouseDisabled reads the settings that turn the mouse off.
//
// The mouse is on by default: a file manager whose mouse does nothing is
// broken for anyone who reaches for it, and the terminal keeps its own
// drag-to-select only while the application leaves the pointer alone. A
// terminal in mouse-reporting mode swallows that selection, so the way out
// has to be easy: OMAKAIJU_NO_MOUSE=1 releases the pointer, and
// OMAKAIJU_MOUSE=0 does the same for the shells that carry the older name.
// A value that parses as a boolean follows the bool; anything else is a
// request to turn the mouse off, so OMAKAIJU_NO_MOUSE=yes works as a reader
// would expect.
func mouseDisabled() bool {
	for _, env := range []string{mouseEnv, mouseDisabledEnv} {
		v := strings.TrimSpace(os.Getenv(env))
		if v == "" {
			continue
		}
		off, err := strconv.ParseBool(v)
		if err != nil {
			return true
		}
		if off {
			return true
		}
	}
	return false
}

// hideDotfilesEnv is the environment variable that starts the app with
// dotfiles hidden. Like the other single-setting switches it lives in the
// environment rather than a settings file.
const hideDotfilesEnv = "OMAKAIJU_HIDE_DOTFILES"

// hideDotfilesEnabled reads OMAKAIJU_HIDE_DOTFILES. An unset or empty value
// leaves dotfiles visible. A value that parses as a boolean follows the bool;
// anything else is treated as a request to hide them, so
// OMAKAIJU_HIDE_DOTFILES=yes works as a reader would expect.
func hideDotfilesEnabled() bool {
	v := strings.TrimSpace(os.Getenv(hideDotfilesEnv))
	if v == "" {
		return false
	}
	on, err := strconv.ParseBool(v)
	if err != nil {
		return true
	}
	return on
}

// sessionFileEnv overrides where the session state is stored.
const sessionFileEnv = "OMAKAIJU_SESSION_FILE"

// noSessionEnv disables session saving and restoring entirely.
const noSessionEnv = "OMAKAIJU_NO_SESSION"

// SessionPath resolves the file the session state is saved to and restored
// from. OMAKAIJU_SESSION_FILE names an explicit file and wins over the state
// directory; otherwise $XDG_STATE_HOME/omakaiju/session.json is used, falling
// back to $HOME/.local/state/omakaiju/session.json. A relative XDG_STATE_HOME
// is ignored, as the base-directory spec requires. OMAKAIJU_NO_SESSION
// disables the session and yields an empty path.
func SessionPath() string {
	if sessionDisabled() {
		return ""
	}
	if path := strings.TrimSpace(os.Getenv(sessionFileEnv)); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	if state := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); state != "" && filepath.IsAbs(state) {
		return filepath.Join(state, "omakaiju", "session.json")
	}
	return filepath.Join(home, ".local", "state", "omakaiju", "session.json")
}

// sessionDisabled reads OMAKAIJU_NO_SESSION with the same bool-ish parsing as
// the other switches: empty or false leaves the session on, true turns it
// off, and an unparseable value is taken as a request to turn it off.
func sessionDisabled() bool {
	v := strings.TrimSpace(os.Getenv(noSessionEnv))
	if v == "" {
		return false
	}
	off, err := strconv.ParseBool(v)
	if err != nil {
		return true
	}
	return off
}

// bookmarksEnv is the environment variable that seeds the bookmarks overlay.
// Entries are separated by ':' and each is either "label=/absolute/path" or
// a bare "/absolute/path" whose label is the path's base name. Entries that
// are empty or name a relative path are skipped silently: the overlay's
// hint that paths must be absolute would be wrong to replace with an error
// at startup, and a typo in a shell profile should not stop the app loading.
const bookmarksEnv = "OMAKAIJU_BOOKMARKS"

// bookmarksFromEnv parses OMAKAIJU_BOOKMARKS into the overlay's starting
// list. A bare path is recognised by its leading separator, so '=' inside an
// absolute path is kept as part of the path rather than read as a label
// separator.
func bookmarksFromEnv() []Bookmark {
	raw := strings.TrimSpace(os.Getenv(bookmarksEnv))
	if raw == "" {
		return nil
	}
	var bookmarks []Bookmark
	for _, entry := range strings.Split(raw, ":") {
		if entry == "" {
			continue
		}
		label := ""
		path := entry
		if !filepath.IsAbs(entry) {
			if i := strings.Index(entry, "="); i >= 0 {
				label = entry[:i]
				path = entry[i+1:]
			}
		}
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		if label == "" {
			label = filepath.Base(path)
		}
		bookmarks = append(bookmarks, Bookmark{Label: label, Path: path})
	}
	return bookmarks
}

// watchDirs returns the directories whose contents can signal a palette change.
func watchDirs(home, colorsFile string) []string {
	seen := map[string]bool{}
	var dirs []string

	add := func(dir string) {
		if dir == "" || dir == "." || seen[dir] {
			return
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}

	// The directory holding the palette file catches edits in place.
	add(filepath.Dir(colorsFile))

	// `current` is a symlink into the theme store; watching its parent catches
	// the symlink being re-pointed when the theme changes.
	current := filepath.Join(home, ".local", "state", "omarchy", "current")
	if filepath.Dir(colorsFile) != current {
		add(current)
		add(filepath.Dir(current))
	}
	return dirs
}
