package config

import (
	"path/filepath"
	"testing"
)

// OMAKAIJU_NO_ICONS is the opt-in switch for a terminal without a Nerd Font.
// An absent or false value keeps the icons; any true value turns them off, and
// an unparseable value is treated as a request to turn them off.
func TestIconsDisabledFromEnv(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"", false},
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{"0", false},
		{"false", false},
		{"off", true},
		{"yes", true},
	}

	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(noIconsEnv, tc.value)
			if got := iconsDisabled(); got != tc.want {
				t.Errorf("iconsDisabled() with %s=%q = %v, want %v", noIconsEnv, tc.value, got, tc.want)
			}
		})
	}
}

// Load has to carry the environment setting into the config the app reads at
// startup.
func TestLoadCarriesNoIcons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(noIconsEnv, "1")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NoIcons {
		t.Error("Load should set NoIcons when OMAKAIJU_NO_ICONS is on")
	}
}

// The mouse is on unless something says otherwise. OMAKAIJU_NO_MOUSE and the
// older OMAKAIJU_MOUSE both turn it off; a value that parses as a boolean
// follows the bool, and an unparseable value is taken as a request to turn
// the mouse off rather than a typo to be ignored.
func TestMouseDisabledFromEnv(t *testing.T) {
	cases := []struct {
		env   string
		value string
		want  bool
	}{
		{mouseEnv, "", false},
		{mouseEnv, "1", true},
		{mouseEnv, "true", true},
		{mouseEnv, "0", false},
		{mouseEnv, "false", false},
		{mouseEnv, "yes", true},
		{mouseEnv, "off", true},
		{mouseDisabledEnv, "", false},
		{mouseDisabledEnv, "1", true},
		{mouseDisabledEnv, "true", true},
		{mouseDisabledEnv, "0", false},
		{mouseDisabledEnv, "yes", true},
	}

	for _, tc := range cases {
		t.Run(tc.env+"="+tc.value, func(t *testing.T) {
			t.Setenv(mouseEnv, "")
			t.Setenv(mouseDisabledEnv, "")
			t.Setenv(tc.env, tc.value)
			if got := mouseDisabled(); got != tc.want {
				t.Errorf("mouseDisabled() with %s=%q = %v, want %v", tc.env, tc.value, got, tc.want)
			}
		})
	}
}

// Load must default the mouse on: a file manager whose mouse does nothing is
// broken for anyone who reaches for it.
func TestLoadDefaultsMouseOn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(mouseEnv, "")
	t.Setenv(mouseDisabledEnv, "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Mouse {
		t.Error("Load must leave the mouse on when nothing asks for it off")
	}
}

// The setting has to reach the config the app is built from.
func TestLoadCarriesMouse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(mouseEnv, "")
	t.Setenv(mouseDisabledEnv, "1")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mouse {
		t.Error("Load should turn the mouse off when OMAKAIJU_NO_MOUSE says so")
	}
}

// OMAKAIJU_HIDE_DOTFILES starts the listing with dotfiles hidden. It follows
// the same parsing convention as the other bool-ish environment switches:
// empty or false keeps them visible, true hides them, and an unparseable value
// is taken as a request to hide them.
func TestHideDotfilesFromEnv(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"", false},
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{"0", false},
		{"false", false},
		{"off", true},
		{"yes", true},
	}

	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(hideDotfilesEnv, tc.value)
			if got := hideDotfilesEnabled(); got != tc.want {
				t.Errorf("hideDotfilesEnabled() with %s=%q = %v, want %v", hideDotfilesEnv, tc.value, got, tc.want)
			}
		})
	}
}

// Load has to carry the environment setting into the config the app reads at
// startup.
func TestLoadCarriesHideDotfiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(hideDotfilesEnv, "1")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HideDotfiles {
		t.Error("Load should set HideDotfiles when OMAKAIJU_HIDE_DOTFILES is on")
	}
}

// OMAKAIJU_BOOKMARKS seeds the bookmarks overlay. Entries are separated by
// ':' and each is either "label=/absolute/path" or a bare absolute path whose
// label is the base name. Empty entries and relative paths are skipped
// silently rather than failing startup.
func TestBookmarksFromEnv(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []Bookmark
	}{
		{
			name: "unset",
			raw:  "",
			want: nil,
		},
		{
			name: "labeled and bare",
			raw:  "projects=/tmp/projects:/usr/share/doc",
			want: []Bookmark{
				{Label: "projects", Path: "/tmp/projects"},
				{Label: "doc", Path: "/usr/share/doc"},
			},
		},
		{
			name: "invalid entries skipped",
			raw:  "relative=/tmp/ok:bare-relative:also=relative:empty=::/tmp/also-ok",
			want: []Bookmark{
				{Label: "relative", Path: "/tmp/ok"},
				{Label: "also-ok", Path: "/tmp/also-ok"},
			},
		},
		{
			name: "equals inside bare absolute path",
			raw:  "/tmp/a=b",
			want: []Bookmark{{Label: "a=b", Path: "/tmp/a=b"}},
		},
		{
			name: "empty label falls back to basename",
			raw:  "=/tmp/plain",
			want: []Bookmark{{Label: "plain", Path: "/tmp/plain"}},
		},
		{
			name: "cleans path",
			raw:  "root=/tmp//dir/../root/",
			want: []Bookmark{{Label: "root", Path: "/tmp/root"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(bookmarksEnv, tc.raw)
			got := bookmarksFromEnv()
			if len(got) != len(tc.want) {
				t.Fatalf("bookmarksFromEnv(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("bookmark %d = %#v, want %#v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// SessionPath resolves in order: OMAKAIJU_SESSION_FILE, then an absolute
// XDG_STATE_HOME, then $HOME/.local/state; OMAKAIJU_NO_SESSION disables it.
func TestSessionPathResolution(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	cases := []struct {
		name     string
		override string
		xdg      string
		noSess   string
		want     string
	}{
		{
			name:     "explicit file wins",
			override: "/tmp/custom-session.json",
			xdg:      state,
			want:     "/tmp/custom-session.json",
		},
		{
			name: "xdg state home",
			xdg:  state,
			want: filepath.Join(state, "omakaiju", "session.json"),
		},
		{
			name: "relative xdg ignored",
			xdg:  "relative/state",
			want: filepath.Join(home, ".local", "state", "omakaiju", "session.json"),
		},
		{
			name: "home fallback",
			want: filepath.Join(home, ".local", "state", "omakaiju", "session.json"),
		},
		{
			name:   "disabled",
			noSess: "1",
			xdg:    state,
			want:   "",
		},
		{
			name:     "disabled beats override",
			override: "/tmp/custom-session.json",
			noSess:   "true",
			want:     "",
		},
		{
			name:   "unparseable disables",
			noSess: "yes",
			want:   "",
		},
		{
			name:   "false keeps session",
			noSess: "0",
			want:   filepath.Join(home, ".local", "state", "omakaiju", "session.json"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", tc.xdg)
			t.Setenv(sessionFileEnv, tc.override)
			t.Setenv(noSessionEnv, tc.noSess)
			if got := SessionPath(); got != tc.want {
				t.Errorf("SessionPath() = %q, want %q", got, tc.want)
			}
		})
	}
}

// Load has to carry the resolved session path into the config the app reads.
func TestLoadCarriesSessionPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv(sessionFileEnv, "")
	t.Setenv(noSessionEnv, "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".local", "state", "omakaiju", "session.json")
	if cfg.SessionPath != want {
		t.Errorf("cfg.SessionPath = %q, want %q", cfg.SessionPath, want)
	}
}

// Load has to carry the parsed bookmarks into the config the app is built
// from.
func TestLoadCarriesBookmarks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(bookmarksEnv, "docs=/tmp/docs:/var/log")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Bookmarks) != 2 {
		t.Fatalf("Load parsed %d bookmarks, want 2", len(cfg.Bookmarks))
	}
	if cfg.Bookmarks[0] != (Bookmark{Label: "docs", Path: "/tmp/docs"}) {
		t.Errorf("first bookmark = %#v", cfg.Bookmarks[0])
	}
	if cfg.Bookmarks[1] != (Bookmark{Label: "log", Path: "/var/log"}) {
		t.Errorf("second bookmark = %#v", cfg.Bookmarks[1])
	}
}
