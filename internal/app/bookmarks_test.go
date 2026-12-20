package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
)

// bookmarksFixture builds a model whose active pane is in work, with home set
// to a test directory and the given bookmarks seeded the way config.Load
// would have seeded them.
func bookmarksFixture(t *testing.T, seeded []config.Bookmark) (Model, string, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	work := filepath.Join(root, "work")
	for _, dir := range []string{home, work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)

	files, err := fs.ReadDir(work)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, config.Config{
		ThemePath: filepath.Join(root, "none.toml"),
		Bookmarks: seeded,
	})
	m.leftPath, m.leftFiles = work, files
	m.rightPath, m.rightFiles = work, files
	m.width, m.height = 120, 40
	return m, home, work
}

// openBookmarks presses alt+b and checks the overlay opened without running a
// command.
func openBookmarks(t *testing.T, m Model) Model {
	t.Helper()
	updated, cmd := m.Update(termKey("alt+b"))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("alt+b should open the overlay without a command")
	}
	if !m.bookmarksActive {
		t.Fatal("alt+b should open the bookmarks overlay")
	}
	return m
}

// The overlay lists home first, then the environment entries and the entries
// added during the session with 'a'. Adding does not prompt, picks the active
// pane's base name as the label, and leaves the seeded slice untouched.
func TestBookmarksOverlayListsHomeEnvAndRuntimeAdd(t *testing.T) {
	root := t.TempDir()
	envDir := filepath.Join(root, "envdir")
	if err := os.MkdirAll(envDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seeded := []config.Bookmark{{Label: "envdir", Path: envDir}}
	m, home, work := bookmarksFixture(t, seeded)
	m = openBookmarks(t, m)

	rows := m.bookmarkRows()
	if len(rows) != 2 {
		t.Fatalf("initial bookmark rows = %d, want 2 (home + env)", len(rows))
	}
	if rows[0].Label != "home" || rows[0].Path != home {
		t.Fatalf("first row = %+v, want home %q", rows[0], home)
	}
	if rows[1].Label != "envdir" || rows[1].Path != envDir {
		t.Fatalf("second row = %+v, want envdir %q", rows[1], envDir)
	}

	updated, cmd := m.Update(key('a'))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("adding a bookmark should not run a command")
	}
	if want := "added work"; m.opResult != want {
		t.Fatalf("opResult = %q, want %q", m.opResult, want)
	}
	if len(m.bookmarks) != 2 {
		t.Fatalf("runtime bookmarks = %d, want 2 (seeded + added)", len(m.bookmarks))
	}
	if got := m.bookmarks[1]; got.Label != "work" || got.Path != work {
		t.Fatalf("added bookmark = %+v, want work at %q", got, work)
	}
	if len(seeded) != 1 {
		t.Fatalf("seeded slice was mutated: len = %d, want 1", len(seeded))
	}
	if m.bookmarksCursor != 2 {
		t.Errorf("cursor = %d, want the newly added row", m.bookmarksCursor)
	}

	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"home", home, "envdir", envDir, "work", work, "added work"} {
		if !strings.Contains(view, want) {
			t.Errorf("overlay should show %q, got:\n%s", want, view)
		}
	}
}

// 'd' removes the selected bookmark for the session, including the seeded and
// home entries, and the removal sticks until the session ends without touching
// the config's slice.
func TestBookmarksOverlayDeleteIsSessionOnly(t *testing.T) {
	root := t.TempDir()
	envDir := filepath.Join(root, "envdir")
	if err := os.MkdirAll(envDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seeded := []config.Bookmark{{Label: "envdir", Path: envDir}}
	m, _, _ := bookmarksFixture(t, seeded)
	m = openBookmarks(t, m)

	// Select and delete the environment entry.
	updated, _ := m.Update(termKey("down"))
	m = updated.(Model)
	if m.bookmarksCursor != 1 {
		t.Fatalf("cursor = %d, want 1 on envdir", m.bookmarksCursor)
	}
	updated, cmd := m.Update(key('d'))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("deleting a bookmark should not run a command")
	}
	if want := "removed envdir"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if rows := m.bookmarkRows(); len(rows) != 1 || rows[0].Label != "home" {
		t.Fatalf("rows after deleting env = %+v, want only home", rows)
	}
	if len(seeded) != 1 {
		t.Errorf("seeded slice changed: len = %d, want 1", len(seeded))
	}

	// Delete the derived home entry too; it is hidden for the rest of the
	// session and the list reports itself empty.
	updated, _ = m.Update(key('d'))
	m = updated.(Model)
	if !m.homeBookmarkHidden {
		t.Fatal("deleting home should hide it for the session")
	}
	if rows := m.bookmarkRows(); len(rows) != 0 {
		t.Fatalf("rows after deleting home = %+v, want empty", rows)
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "no bookmarks") {
		t.Errorf("empty overlay should say so, got:\n%s", view)
	}

	// Closing and reopening keeps the session deletions.
	updated, _ = m.Update(termKey("esc"))
	m = updated.(Model)
	if m.bookmarksActive {
		t.Fatal("esc should close the overlay")
	}
	m = openBookmarks(t, m)
	if rows := m.bookmarkRows(); len(rows) != 0 {
		t.Fatalf("reopened rows = %+v, want the session's deletions kept", rows)
	}
	if !slices.Equal(m.bookmarks, []config.Bookmark{}) {
		t.Errorf("runtime bookmarks = %+v, want empty", m.bookmarks)
	}
}

// Enter jumps the active pane to the selected bookmark and closes the overlay.
func TestBookmarksOverlayEnterJumps(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	m, _, work := bookmarksFixture(t, []config.Bookmark{{Label: "target", Path: target}})
	m = openBookmarks(t, m)

	// Move from home to the seeded entry.
	updated, _ := m.Update(termKey("down"))
	m = updated.(Model)
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("enter on a bookmark should dispatch the load")
	}
	if m.bookmarksActive {
		t.Fatal("enter should close the overlay")
	}
	if got := m.targetPath(m.activePane); got != target {
		t.Fatalf("targetPath = %q, want %q", got, target)
	}
	m, _ = feedCmd(t, m, cmd)
	if got := m.rawPath(m.activePane); got != target {
		t.Fatalf("pane path = %q, want %q", got, target)
	}
	if want := []string{work}; !slices.Equal(m.leftBack, want) {
		t.Errorf("history back = %v, want %v", m.leftBack, want)
	}
}

// A bookmark whose directory has vanished closes the overlay and reports the
// failure as a plain operation error without moving the pane.
func TestBookmarksOverlayEnterMissingDirectoryReportsError(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "gone")
	m, _, work := bookmarksFixture(t, []config.Bookmark{{Label: "gone", Path: missing}})
	m = openBookmarks(t, m)

	updated, _ := m.Update(termKey("down"))
	m = updated.(Model)
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("jumping to a missing directory must not dispatch a load")
	}
	if m.bookmarksActive {
		t.Fatal("the overlay should close on the failed jump")
	}
	if m.opErr == nil {
		t.Fatal("a missing bookmark directory should be reported in opErr")
	}
	if !strings.Contains(m.opErr.Error(), "bookmark") || !strings.Contains(m.opErr.Error(), missing) {
		t.Errorf("opErr = %q, want it to name the bookmark path", m.opErr)
	}
	if got := m.rawPath(m.activePane); got != work {
		t.Errorf("pane moved to %q, want %q", got, work)
	}
}

// Esc and q close the overlay without moving the pane or changing the
// bookmarks.
func TestBookmarksOverlayClosesWithEscAndQ(t *testing.T) {
	for _, id := range []string{"esc", "q"} {
		t.Run(id, func(t *testing.T) {
			root := t.TempDir()
			other := filepath.Join(root, "other")
			if err := os.MkdirAll(other, 0o755); err != nil {
				t.Fatal(err)
			}
			m, _, work := bookmarksFixture(t, []config.Bookmark{{Label: "other", Path: other}})
			m = openBookmarks(t, m)

			updated, cmd := m.Update(termKey(id))
			m = updated.(Model)
			if cmd != nil {
				t.Error("closing the overlay should not dispatch anything")
			}
			if m.bookmarksActive {
				t.Error("the overlay should be closed")
			}
			if got := m.rawPath(m.activePane); got != work {
				t.Errorf("closing moved the pane to %q", got)
			}
			if len(m.bookmarks) != 1 {
				t.Errorf("closing changed the bookmarks: %+v", m.bookmarks)
			}
		})
	}
}
