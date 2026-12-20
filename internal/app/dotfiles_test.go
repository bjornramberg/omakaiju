package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
)

// dotfileFixture builds a model over a directory that holds both visible
// entries and dotfiles, so hiding can be observed in state and in the view.
func dotfileFixture(t *testing.T) (Model, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"alpha.txt", "beta.txt", ".hidden", ".dotdir"} {
		path := filepath.Join(dir, name)
		if name == ".dotdir" {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, config.Config{ThemePath: filepath.Join(dir, "nonexistent.toml")})
	m.width, m.height = 100, 30
	m.previewHidden = true
	m.leftPath, m.leftFiles = dir, files
	m.rightPath, m.rightFiles = dir, files
	return m, dir
}

// Alt+H hides dotfiles from visibleFiles, the pane data, and View, keeps the
// count in agreement, and shows them again on the next press.
func TestAltHTogglesDotfiles(t *testing.T) {
	m, _ := dotfileFixture(t)
	m.leftCursor = indexOf(m.visibleFiles(0), ".hidden")
	m.rightCursor = 0

	if got := len(m.visibleFiles(0)); got != 4 {
		t.Fatalf("setup: visibleFiles = %d, want 4 entries including dotfiles", got)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, ".hidden") {
		t.Fatalf("setup: View should show .hidden:\n%s", view)
	}

	updated, _ := m.Update(termKey("alt+h"))
	m = updated.(Model)

	if !m.hideDotfiles {
		t.Fatal("alt+h should turn hiding on")
	}
	if m.opResult != "dotfiles hidden" {
		t.Errorf("opResult = %q, want the hidden notice", m.opResult)
	}
	files := m.visibleFiles(0)
	if len(files) != 2 || len(m.visibleFiles(1)) != 2 {
		t.Fatalf("visibleFiles = %d/%d, want only the 2 visible entries",
			len(files), len(m.visibleFiles(1)))
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name, ".") {
			t.Errorf("dotfile %q is still visible", f.Name)
		}
	}
	if m.visibleCount(0) != len(files) || m.visibleCount(1) != len(m.visibleFiles(1)) {
		t.Errorf("visibleCount disagrees with visibleFiles: %d/%d vs %d/%d",
			m.visibleCount(0), m.visibleCount(1), len(files), len(m.visibleFiles(1)))
	}
	if paneFiles := m.paneViews(m.layout())[0].Files; len(paneFiles) != 2 {
		t.Errorf("pane data has %d entries, want 2", len(paneFiles))
	}
	if m.leftCursor < 0 || m.leftCursor >= len(files) {
		t.Errorf("cursor %d left outside the %d visible rows", m.leftCursor, len(files))
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if strings.Contains(view, ".hidden") || strings.Contains(view, ".dotdir") {
		t.Errorf("View still draws a dotfile:\n%s", view)
	}
	if !strings.Contains(view, "alpha.txt") {
		t.Errorf("View lost the visible entries:\n%s", view)
	}

	updated, _ = m.Update(termKey("alt+h"))
	m = updated.(Model)

	if m.hideDotfiles {
		t.Fatal("a second alt+h should show dotfiles again")
	}
	if m.opResult != "dotfiles shown" {
		t.Errorf("opResult = %q, want the shown notice", m.opResult)
	}
	if got := len(m.visibleFiles(0)); got != 4 {
		t.Fatalf("visibleFiles after showing = %d, want 4", got)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, ".hidden") {
		t.Errorf("View did not show .hidden again:\n%s", view)
	}
}

// The hidden state starts from the config setting.
func TestNewModelStartsWithHideDotfilesFromConfig(t *testing.T) {
	dir := t.TempDir()
	m := testModel(t, config.Config{
		ThemePath:    filepath.Join(dir, "nonexistent.toml"),
		HideDotfiles: true,
	})
	if !m.hideDotfiles {
		t.Error("NewModel should start with dotfiles hidden when the config says so")
	}

	m2 := testModel(t, config.Config{ThemePath: filepath.Join(dir, "nonexistent.toml")})
	if m2.hideDotfiles {
		t.Error("NewModel should show dotfiles by default")
	}
}

// Hiding and the substring filter compose: a dotfile is hidden even when the
// filter matches its name, and a visible match still appears under the filter.
func TestHideDotfilesComposesWithFilter(t *testing.T) {
	m, _ := dotfileFixture(t)
	m.setFilter(0, "alpha")
	m.hideDotfiles = true
	if got := m.visibleFiles(0); len(got) != 1 || got[0].Name != "alpha.txt" {
		t.Fatalf("filter + hide = %v, want only alpha.txt", got)
	}
	if m.visibleCount(0) != 1 {
		t.Errorf("visibleCount = %d, want 1", m.visibleCount(0))
	}

	m.setFilter(0, "hidden")
	if got := m.visibleFiles(0); len(got) != 0 {
		t.Errorf("filter matching a hidden dotfile = %v, want none while hiding", got)
	}
	if m.visibleCount(0) != 0 {
		t.Errorf("visibleCount = %d, want 0", m.visibleCount(0))
	}

	m.hideDotfiles = false
	if got := m.visibleFiles(0); len(got) != 1 || got[0].Name != ".hidden" {
		t.Errorf("filter matching a shown dotfile = %v, want .hidden", got)
	}
}

// The hide toggle is view-only state like the sort mode, so it works while a
// pane's load is pending instead of being refused like an action on the rows.
func TestHideDotfilesToggleAllowedWhileLoadPending(t *testing.T) {
	m, target := pendingLoadFixture(t)

	updated, _ := m.Update(termKey("alt+h"))
	m = updated.(Model)

	if !m.hideDotfiles {
		t.Fatal("alt+h should toggle while the pane load is pending")
	}
	if m.opErr != nil {
		t.Errorf("opErr = %v, want the view-only toggle not refused", m.opErr)
	}
	if m.leftPending != target {
		t.Errorf("leftPending = %q, want the pending load %q untouched", m.leftPending, target)
	}
}
