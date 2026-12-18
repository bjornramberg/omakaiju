package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// pageFixture builds a model over a directory of n files, sized so a page is
// a real step rather than the whole listing.
func pageFixture(t *testing.T, n int) (Model, string) {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < n; i++ {
		name := filepath.Join(dir, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, config.Config{ThemePath: filepath.Join(dir, "nonexistent.toml")})
	m.width, m.height = 100, 30
	m.leftPath, m.leftFiles = dir, files
	m.rightPath, m.rightFiles = dir, files
	m.updatePreview()
	return m, dir
}

func pressKey(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	updated, _ := m.Update(msg)
	got, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", updated)
	}
	return got
}

// PgDn moves a drawn page at a time and PgUp moves it back, both clamped to
// the listing: a page key at either end stays put instead of wrapping.
func TestPagingMovesAPageAtATime(t *testing.T) {
	m, _ := pageFixture(t, 60)
	page := m.listRows(m.activePane)
	if page < 2 || page >= 60 {
		t.Fatalf("setup: a page is %d rows, want a real step within 60 entries", page)
	}
	if got := m.rawCursor(m.activePane); got != 0 {
		t.Fatalf("setup: cursor = %d, want 0", got)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	if got := m.rawCursor(m.activePane); got != page {
		t.Errorf("PgDn from the top: cursor = %d, want one page (%d)", got, page)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	if got := m.rawCursor(m.activePane); got != 2*page {
		t.Errorf("second PgDn: cursor = %d, want two pages (%d)", got, 2*page)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	if got := m.rawCursor(m.activePane); got != page {
		t.Errorf("PgUp: cursor = %d, want back one page (%d)", got, page)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	if got := m.rawCursor(m.activePane); got != 0 {
		t.Errorf("PgUp past the top: cursor = %d, want clamped to 0", got)
	}
}

// Home and End land on the first and last entries, and a page key at the
// last entry stays there.
func TestHomeAndEndLandOnTheEnds(t *testing.T) {
	m, _ := pageFixture(t, 60)

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnd}))
	if got := m.rawCursor(m.activePane); got != 59 {
		t.Errorf("End: cursor = %d, want the last entry (59)", got)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	if got := m.rawCursor(m.activePane); got != 59 {
		t.Errorf("PgDn at the last entry: cursor = %d, want clamped to 59", got)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyHome}))
	if got := m.rawCursor(m.activePane); got != 0 {
		t.Errorf("Home: cursor = %d, want the first entry (0)", got)
	}
}

// The page keys keep working while the filter prompt is open, where the
// arrows already walk the narrowed list without closing the prompt.
func TestPagingWorksInTheFilterPrompt(t *testing.T) {
	m, _ := pageFixture(t, 60)
	page := m.listRows(m.activePane)

	m = pressKey(t, m, shiftKey('f'))
	if m.mode != inputFilter {
		t.Fatalf("setup: mode = %v, want the filter prompt", m.mode)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnd}))
	if m.mode != inputFilter {
		t.Error("End closed the filter prompt")
	}
	if got := m.rawCursor(m.activePane); got != 59 {
		t.Errorf("End in the filter prompt: cursor = %d, want 59", got)
	}

	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	if got := m.rawCursor(m.activePane); got != 59-page {
		t.Errorf("PgUp in the filter prompt: cursor = %d, want %d", got, 59-page)
	}
}

// Shift+Home is the bonus from the issue: it takes the pane to the home
// folder, leaving plain Home to the first entry.
func TestShiftHomeGoesToTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	m, _ := pageFixture(t, 5)
	m = pressKey(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnd}))

	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyHome, Mod: tea.ModShift}))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("shift+home dispatched no load")
	}
	if got := m.targetPath(m.activePane); got != home {
		t.Fatalf("shift+home headed for %q, want the home folder %q", got, home)
	}

	m = loadDir(t, m, 0)
	if m.leftPath != home {
		t.Errorf("after loading, leftPath = %q, want %q", m.leftPath, home)
	}
}
