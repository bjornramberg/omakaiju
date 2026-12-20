package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// previewScrollFixture builds a model with two long text files, sized so the
// preview shows 16 lines of a 120-line file and has a long scroll range.
func previewScrollFixture(t *testing.T) Model {
	t.Helper()
	dir := t.TempDir()
	var body strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&body, "line %03d\n", i)
	}
	for _, name := range []string{"alpha.txt", "beta.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	m := testModel(t, config.Config{ThemePath: filepath.Join(dir, "none.toml")})
	m.cfg.Mouse = true
	m.width, m.height = 100, 30
	m.leftPath, m.leftFiles = dir, files
	m.rightPath, m.rightFiles = dir, files
	m = settlePreview(t, m)
	if m.previewContent.Kind != ui.KindText || m.previewCachePath != m.previewPath {
		t.Fatalf("setup: preview not settled for a text file (kind=%v path=%q cache=%q)",
			m.previewContent.Kind, m.previewPath, m.previewCachePath)
	}
	return m
}

// alt+down scrolls the preview three lines and alt+up brings it back. The
// rendered footer follows the offset, which also proves the render cache does
// not hand back the previous page.
func TestPreviewKeysScrollAndReturn(t *testing.T) {
	m := previewScrollFixture(t)

	if out := stripTestANSI(m.View().Content); !strings.Contains(out, "lines 1-16 of 120") {
		t.Fatalf("top of preview footer missing:\n%s", out)
	}

	m = updateModel(t, m, termKey("alt+down"))
	if m.previewScroll != 3 {
		t.Errorf("alt+down: previewScroll = %d, want 3", m.previewScroll)
	}
	if out := stripTestANSI(m.View().Content); !strings.Contains(out, "lines 4-19 of 120") {
		t.Errorf("scrolled preview footer missing:\n%s", out)
	}

	m = updateModel(t, m, termKey("alt+up"))
	if m.previewScroll != 0 {
		t.Errorf("alt+up: previewScroll = %d, want 0", m.previewScroll)
	}
	if out := stripTestANSI(m.View().Content); !strings.Contains(out, "lines 1-16 of 120") {
		t.Errorf("returned preview footer missing:\n%s", out)
	}
}

// Scrolling clamps at both ends, and the last page is full rather than showing
// past the end of the loaded lines.
func TestPreviewScrollClampsToLastPage(t *testing.T) {
	m := previewScrollFixture(t)

	m = updateModel(t, m, termKey("alt+up"))
	if m.previewScroll != 0 {
		t.Errorf("alt+up at the top: previewScroll = %d, want 0", m.previewScroll)
	}

	for i := 0; i < 80; i++ {
		m = updateModel(t, m, termKey("alt+down"))
	}
	if m.previewScroll != 104 {
		t.Errorf("scrolled past the end: previewScroll = %d, want 104", m.previewScroll)
	}
	if out := stripTestANSI(m.View().Content); !strings.Contains(out, "lines 105-120 of 120") {
		t.Errorf("last page footer missing:\n%s", out)
	}

	m = updateModel(t, m, termKey("alt+down"))
	if m.previewScroll != 104 {
		t.Errorf("alt+down on the last page moved to %d, want 104", m.previewScroll)
	}
}

// Moving the cursor to another file resets the preview offset: the reading
// position belongs to the file being left.
func TestPreviewScrollResetsOnCursorMove(t *testing.T) {
	m := previewScrollFixture(t)
	m = updateModel(t, m, termKey("alt+down"))
	m = updateModel(t, m, termKey("alt+down"))
	if m.previewScroll != 6 {
		t.Fatalf("setup: previewScroll = %d, want 6", m.previewScroll)
	}

	m = updateModel(t, m, arrow(tea.KeyDown))
	if m.previewScroll != 0 {
		t.Errorf("moving to another file: previewScroll = %d, want 0", m.previewScroll)
	}
	if want := filepath.Join(filepath.Dir(m.previewPath), "beta.txt"); m.previewPath != want {
		t.Errorf("previewPath = %q, want %q", m.previewPath, want)
	}
}

// The wheel over the preview scrolls the preview, not the listing, and never
// changes the focused pane.
func TestMouseWheelOverPreviewScrollsPreview(t *testing.T) {
	m := previewScrollFixture(t)
	m.activePane = 0

	got := updateModel(t, m, wheelAt(80, 10, tea.MouseWheelDown))
	if got.previewScroll != 3 {
		t.Errorf("wheel down over preview: previewScroll = %d, want 3", got.previewScroll)
	}
	if got.activePane != 0 {
		t.Errorf("wheel over preview changed activePane to %d", got.activePane)
	}
	if got.leftCursor != 0 || got.rightCursor != 0 {
		t.Errorf("wheel over preview moved cursors to %d/%d, want 0/0", got.leftCursor, got.rightCursor)
	}

	got = updateModel(t, got, wheelAt(80, 10, tea.MouseWheelUp))
	if got.previewScroll != 0 {
		t.Errorf("wheel up over preview: previewScroll = %d, want 0", got.previewScroll)
	}

	// The wheel over a pane still scrolls the listing and leaves the preview
	// offset alone.
	got = updateModel(t, got, wheelAt(3, mouseTopBarRows+mouseFirstFileRow, tea.MouseWheelDown))
	if got.leftCursor != 1 {
		t.Errorf("wheel over left pane: leftCursor = %d, want 1 (clamped to the last entry)", got.leftCursor)
	}
	if got.previewScroll != 0 {
		t.Errorf("wheel over a pane moved previewScroll to %d, want 0", got.previewScroll)
	}
}

// Keys that do not change the previewed file or palette leave the preview
// offset where the user put it, even when they re-run updatePreview.
func TestPreviewScrollPreservedAcrossUnrelatedKeys(t *testing.T) {
	m := previewScrollFixture(t)
	for i := 0; i < 10; i++ {
		m = updateModel(t, m, termKey("alt+down"))
	}
	if m.previewScroll != 30 {
		t.Fatalf("setup: previewScroll = %d, want 30", m.previewScroll)
	}

	m = updateModel(t, m, key('z'))
	m = updateModel(t, m, tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if m.previewScroll != 30 {
		t.Errorf("unrelated keys changed previewScroll to %d, want 30", m.previewScroll)
	}
}

// A palette reload rebuilds the highlighted preview, so the old reading
// position starts over at the top.
func TestPreviewScrollResetsOnThemeReload(t *testing.T) {
	m := previewScrollFixture(t)
	m = updateModel(t, m, termKey("alt+down"))
	if m.previewScroll != 3 {
		t.Fatalf("setup: previewScroll = %d, want 3", m.previewScroll)
	}

	m = updateModel(t, m, themeReloadedMsg{theme: m.theme})
	if m.previewScroll != 0 {
		t.Errorf("theme reload: previewScroll = %d, want 0", m.previewScroll)
	}
}
