package app

import (
	"strings"
	"testing"
)

// Ctrl+A marks every visible entry in the active pane and the status row
// counts them.
func TestCtrlAMarksAllVisibleEntries(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 100, 30

	updated, cmd := m.Update(termKey("ctrl+a"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("mark all should not dispatch a command")
	}
	files := m.visibleFiles(m.activePane)
	if len(m.marked) != len(files) {
		t.Fatalf("marked = %d, want all %d visible entries", len(m.marked), len(files))
	}
	for _, entry := range files {
		if _, ok := m.marked[entry.Path]; !ok {
			t.Errorf("%s should be marked", entry.Name)
		}
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "3 marked") {
		t.Errorf("the status row should show the count, got:\n%s", view)
	}
}

// Alt+I flips the marked state of the visible entries only.
func TestAltIInvertsVisibleMarks(t *testing.T) {
	m, _ := fixture(t)
	files := m.visibleFiles(m.activePane)
	m = markEntry(t, m, files[1].Name)
	if len(m.marked) != 1 {
		t.Fatalf("setup: marked = %d, want 1", len(m.marked))
	}

	updated, cmd := m.Update(termKey("alt+i"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("invert should not dispatch a command")
	}
	if len(m.marked) != len(files)-1 {
		t.Fatalf("marked = %d, want %d after inverting", len(m.marked), len(files)-1)
	}
	if _, ok := m.marked[files[1].Path]; ok {
		t.Errorf("the marked entry %s should have been unmarked", files[1].Name)
	}
	for i, entry := range files {
		if i == 1 {
			continue
		}
		if _, ok := m.marked[entry.Path]; !ok {
			t.Errorf("%s should have become marked", entry.Name)
		}
	}
}

// Alt+C clears the marks in the active pane.
func TestAltCClearsMarks(t *testing.T) {
	m, _ := fixture(t)
	m = updateModel(t, m, termKey("ctrl+a"))
	if len(m.marked) != 3 {
		t.Fatalf("setup: marked = %d, want 3", len(m.marked))
	}

	updated, cmd := m.Update(termKey("alt+c"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("clear marks should not dispatch a command")
	}
	if len(m.marked) != 0 {
		t.Errorf("marked = %d after clearing, want 0", len(m.marked))
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if strings.Contains(view, "marked") {
		t.Errorf("the status row should be gone after clearing, got:\n%s", view)
	}
}

// The bulk mark actions act on the visible (filtered) entries, not on marks
// outside the current listing.
func TestBulkMarkActionsRespectFilter(t *testing.T) {
	m, _ := fixture(t)
	m = updateModel(t, m, termKey("ctrl+a"))
	files := m.visibleFiles(m.activePane)

	// Filter to the one file: inverting it unmarks only that entry.
	m.setFilter(m.activePane, "alpha")
	m.setCursor(m.activePane, 0)
	m = updateModel(t, m, termKey("alt+i"))
	if len(m.marked) != len(files)-1 {
		t.Fatalf("invert under filter: marked = %d, want %d", len(m.marked), len(files)-1)
	}
	for _, entry := range files {
		_, marked := m.marked[entry.Path]
		if entry.Name == "alpha.txt" && marked {
			t.Error("alpha.txt should have been unmarked by the filtered invert")
		}
		if entry.Name != "alpha.txt" && !marked {
			t.Errorf("%s is outside the filter and should stay marked", entry.Name)
		}
	}

	// Mark all three again, filter, and clear: only the visible entry clears.
	m.setFilter(m.activePane, "")
	m = updateModel(t, m, termKey("ctrl+a"))
	m.setFilter(m.activePane, "alpha")
	m.setCursor(m.activePane, 0)
	m = updateModel(t, m, termKey("alt+c"))
	if len(m.marked) != len(files)-1 {
		t.Fatalf("clear under filter: marked = %d, want %d", len(m.marked), len(files)-1)
	}
	for _, entry := range files {
		_, marked := m.marked[entry.Path]
		if entry.Name == "alpha.txt" && marked {
			t.Error("alpha.txt should have been cleared by the filtered clear")
		}
		if entry.Name != "alpha.txt" && !marked {
			t.Errorf("%s is outside the filter and should stay marked", entry.Name)
		}
	}
}

// Shift+Down moves the cursor and marks each row it enters; moving back over
// a marked row leaves it marked.
func TestShiftDownExtendsMarksOverPassedRows(t *testing.T) {
	m, _ := fixture(t)
	files := m.visibleFiles(m.activePane)
	m.leftCursor = 0

	for i := 0; i < 2; i++ {
		updated, _ := m.Update(termKey("shift+down"))
		m = updated.(Model)
	}
	if got := m.rawCursor(m.activePane); got != 2 {
		t.Fatalf("cursor = %d, want 2 after two shift+down presses", got)
	}
	if len(m.marked) != 2 {
		t.Fatalf("marked = %d, want the 2 rows entered", len(m.marked))
	}
	if _, ok := m.marked[files[0].Path]; ok {
		t.Errorf("%s was the starting row, not one entered", files[0].Name)
	}
	for _, entry := range files[1:3] {
		if _, ok := m.marked[entry.Path]; !ok {
			t.Errorf("%s should have been marked as it was entered", entry.Name)
		}
	}

	// Moving back over a marked row does not unmark it.
	updated, _ := m.Update(termKey("shift+up"))
	m = updated.(Model)
	if got := m.rawCursor(m.activePane); got != 1 {
		t.Fatalf("cursor = %d, want 1 after shift+up", got)
	}
	if len(m.marked) != 2 {
		t.Errorf("marked = %d after moving back, want the existing marks kept", len(m.marked))
	}
}

// Shift+Up marks the row it enters when moving upward.
func TestShiftUpMarksEnteredRow(t *testing.T) {
	m, _ := fixture(t)
	files := m.visibleFiles(m.activePane)
	m.leftCursor = 2

	updated, _ := m.Update(termKey("shift+up"))
	m = updated.(Model)
	if got := m.rawCursor(m.activePane); got != 1 {
		t.Fatalf("cursor = %d, want 1", got)
	}
	if len(m.marked) != 1 {
		t.Fatalf("marked = %d, want 1", len(m.marked))
	}
	if _, ok := m.marked[files[1].Path]; !ok {
		t.Errorf("%s should be marked", files[1].Name)
	}
}

// The mark actions refuse while the pane's load is pending, like every other
// action that reads the displayed rows.
func TestMarkActionsRefusedWhileLoadPending(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{"mark all", "ctrl+a"},
		{"invert", "alt+i"},
		{"clear", "alt+c"},
		{"extend up", "shift+up"},
		{"extend down", "shift+down"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, target := pendingLoadFixture(t)
			updated, cmd := m.Update(termKey(tc.key))
			m = updated.(Model)
			if cmd != nil {
				t.Error("a refused action must not dispatch a command")
			}
			assertStillLoading(t, m, target)
			if len(m.marked) != 0 {
				t.Errorf("marked = %d, want nothing marked while loading", len(m.marked))
			}
		})
	}
}

// Yanking with marks staged copies every marked visible entry in listing
// order, and reports how many were yanked.
func TestBulkYankWithMarksYanksAllMarked(t *testing.T) {
	m, _ := fixture(t)
	files := m.visibleFiles(m.activePane)
	m = updateModel(t, m, termKey("ctrl+a"))
	if len(m.marked) != 3 {
		t.Fatalf("setup: marked = %d, want 3", len(m.marked))
	}

	updated, cmd := m.Update(termKey("shift+c"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("yank should not dispatch a command")
	}
	if !m.clipboardOn {
		t.Fatal("yank should arm the clipboard")
	}
	if len(m.clipboard.Files) != 3 {
		t.Fatalf("yanked %d files, want 3", len(m.clipboard.Files))
	}
	if m.opResult != "yanked 3 files" {
		t.Errorf("opResult = %q, want %q", m.opResult, "yanked 3 files")
	}
	for i, entry := range files {
		if m.clipboard.Files[i].Path != entry.Path {
			t.Errorf("clipboard[%d] = %s, want %s in listing order", i, m.clipboard.Files[i].Name, entry.Name)
		}
	}
}

// With no marks, yank still copies the single entry under the cursor.
func TestYankWithoutMarksYanksCursorEntry(t *testing.T) {
	m, _ := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")

	updated, cmd := m.Update(termKey("shift+c"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("yank should not dispatch a command")
	}
	if len(m.clipboard.Files) != 1 || m.clipboard.Files[0].Name != "alpha.txt" {
		t.Fatalf("clipboard = %+v, want alpha.txt alone", m.clipboard.Files)
	}
	if m.opResult != "yanked alpha.txt" {
		t.Errorf("opResult = %q, want %q", m.opResult, "yanked alpha.txt")
	}
}
