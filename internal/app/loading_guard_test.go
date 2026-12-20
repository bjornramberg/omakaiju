package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// cursorAtEntry puts the active pane's cursor on the named entry without
// sending movement keys. The pending-load tests use it so the setup itself
// does not exercise the keys under test.
func cursorAtEntry(t *testing.T, m Model, name string) Model {
	t.Helper()
	idx := indexOf(m.visibleFiles(m.activePane), name)
	if idx < 0 {
		t.Fatalf("%s missing from the active listing", name)
	}
	m.setCursor(m.activePane, idx)
	return m
}

// pendingLoadFixture enters subdir without delivering its listing, so the
// active pane still shows the old directory's rows while the load is pending.
func pendingLoadFixture(t *testing.T) (Model, string) {
	t.Helper()
	m, dir := fixture(t)
	m = cursorAtEntry(t, m, "subdir")
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("setup: enter should dispatch a load")
	}
	want := filepath.Join(dir, "subdir")
	if m.leftPending != want {
		t.Fatalf("setup: leftPending = %q, want %q", m.leftPending, want)
	}
	return m, want
}

func assertStillLoading(t *testing.T, m Model, target string) {
	t.Helper()
	if m.opErr == nil {
		t.Fatal("the action was not refused with an error")
	}
	got := m.opErr.Error()
	if !strings.Contains(got, "still loading") || !strings.Contains(got, target) {
		t.Errorf("opErr = %q, want a still-loading refusal naming %q", got, target)
	}
}

// Cursor movement stays available while a load is in flight: moving the
// highlight does not act on the rows, and the user can keep looking around.
func TestCursorMovementAllowedWhileLoadPending(t *testing.T) {
	m, _ := pendingLoadFixture(t)
	before := m.rawCursor(0)

	updated, _ := m.Update(arrow(tea.KeyUp))
	m = updated.(Model)

	if m.rawCursor(0) == before {
		t.Errorf("cursor stayed at %d; movement should stay allowed while loading", before)
	}
	if m.opErr != nil {
		t.Errorf("opErr = %v, want cursor movement not refused", m.opErr)
	}
}

// Enter, yank, mark, delete, rename, add, right-arrow directory entry and a
// context-menu action all act on the displayed rows. While the pane's load is
// pending they must refuse instead of acting on the old directory.
func TestPaneActionsRefusedWhileLoadPending(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		key   tea.KeyMsg
		check func(t *testing.T, m Model)
	}{
		{
			name:  "enter directory",
			entry: "subdir",
			key:   tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}),
			check: func(t *testing.T, m Model) {
				if m.leftPending == "" {
					t.Error("the pending load was dropped")
				}
			},
		},
		{
			name:  "open file",
			entry: "alpha.txt",
			key:   tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}),
			check: func(t *testing.T, m Model) {
				if m.opResult == "opening alpha.txt..." {
					t.Error("opening a file should be refused while loading")
				}
			},
		},
		{
			name:  "yank",
			entry: "alpha.txt",
			key:   shiftKey('c'),
			check: func(t *testing.T, m Model) {
				if m.clipboardOn || len(m.clipboard.Files) != 0 {
					t.Error("yank staged a file while loading")
				}
			},
		},
		{
			name:  "mark",
			entry: "alpha.txt",
			key:   shiftKey('m'),
			check: func(t *testing.T, m Model) {
				if len(m.marked) != 0 {
					t.Errorf("marked = %d, want nothing marked while loading", len(m.marked))
				}
			},
		},
		{
			name:  "delete",
			entry: "alpha.txt",
			key:   shiftKey('d'),
			check: func(t *testing.T, m Model) {
				if m.confirmDelete || len(m.deleteTargets) != 0 {
					t.Error("the delete prompt opened while loading")
				}
			},
		},
		{
			name:  "rename",
			entry: "alpha.txt",
			key:   shiftKey('r'),
			check: func(t *testing.T, m Model) {
				if m.mode != inputNone || m.renameTarget != "" {
					t.Error("the rename prompt opened while loading")
				}
			},
		},
		{
			name:  "add file",
			entry: "alpha.txt",
			key:   shiftKey('a'),
			check: func(t *testing.T, m Model) {
				if m.mode != inputNone {
					t.Error("the add-file prompt opened while loading")
				}
			},
		},
		{
			name:  "add directory",
			entry: "alpha.txt",
			key:   shiftKey('n'),
			check: func(t *testing.T, m Model) {
				if m.mode != inputNone {
					t.Error("the add-directory prompt opened while loading")
				}
			},
		},
		{
			name:  "right arrow enters directory",
			entry: "subdir",
			key:   arrow(tea.KeyRight),
			check: func(t *testing.T, m Model) {
				if m.leftPending == "" {
					t.Error("the pending load was dropped")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, target := pendingLoadFixture(t)
			m = cursorAtEntry(t, m, tc.entry)

			updated, cmd := m.Update(tc.key)
			m = updated.(Model)

			if cmd != nil {
				t.Error("a refused action must not dispatch a command")
			}
			assertStillLoading(t, m, target)
			if m.leftPath == target {
				t.Error("the refused action changed the committed path")
			}
			tc.check(t, m)
		})
	}
}

// Paste targets the pane's directory. While that directory is still loading,
// the displayed path is the old one, so paste has to refuse and leave the
// clipboard armed for the paste that can run once the load lands.
func TestPasteRefusedWhileLoadPendingThenWorks(t *testing.T) {
	m, dir := fixture(t)

	m = cursorAtEntry(t, m, "alpha.txt")
	updated, _ := m.Update(shiftKey('c'))
	m = updated.(Model)
	if !m.clipboardOn || len(m.clipboard.Files) != 1 {
		t.Fatal("setup: yank should arm the clipboard")
	}

	sub := filepath.Join(dir, "subdir")
	m = cursorAtEntry(t, m, "subdir")
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if m.leftPending != sub {
		t.Fatalf("setup: leftPending = %q, want %q", m.leftPending, sub)
	}

	updated, cmd := m.Update(shiftKey('v'))
	m = updated.(Model)

	if cmd != nil {
		t.Error("paste dispatched a command while the pane was loading")
	}
	assertStillLoading(t, m, sub)
	if !m.clipboardOn || len(m.clipboard.Files) != 1 || m.clipboard.Files[0].Name != "alpha.txt" {
		t.Error("a refused paste must leave the clipboard armed")
	}

	// Deliver the listing; the same paste now runs.
	m = loadDir(t, m, 0)
	if m.leftPath != sub {
		t.Fatalf("leftPath = %q, want %q after the load lands", m.leftPath, sub)
	}
	m, cmd = pasteNow(t, m)
	if cmd == nil {
		t.Fatal("paste should work once the load has landed")
	}
	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)
	if _, err := os.Stat(filepath.Join(sub, "alpha.txt")); err != nil {
		t.Errorf("the file did not land after the load finished: %v", err)
	}
	if want := "pasted 1 file(s) (from clipboard)"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
}

// Delete and enter open their prompt/navigation once the pending listing has
// been committed: the refusal is only for the window in which the rows on
// screen still belong to the directory being left.
func TestDeleteAndEnterWorkAfterPendingLoadLands(t *testing.T) {
	m, dir := fixture(t)
	sub := filepath.Join(dir, "subdir")
	if err := os.WriteFile(filepath.Join(sub, "inner.txt"), []byte("i"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(sub, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Start the pending load and verify delete is refused on the old rows.
	m = cursorAtEntry(t, m, "subdir")
	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	m = cursorAtEntry(t, m, "alpha.txt")
	updated, _ = m.Update(shiftKey('d'))
	m = updated.(Model)
	if m.confirmDelete {
		t.Fatal("delete opened for the old directory's rows while loading")
	}
	assertStillLoading(t, m, sub)

	// The listing lands; the same key now acts on the new directory.
	m = loadDir(t, m, 0)
	if m.leftPath != sub {
		t.Fatalf("leftPath = %q, want %q", m.leftPath, sub)
	}
	m = cursorAtEntry(t, m, "inner.txt")
	updated, _ = m.Update(shiftKey('d'))
	m = updated.(Model)
	if !m.confirmDelete {
		t.Fatal("delete should open once the load has landed")
	}
	// Close the prompt safely before testing enter.
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)

	m = cursorAtEntry(t, m, "nested")
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("enter should dispatch a load once the previous one has landed")
	}
	if want := filepath.Join(sub, "nested"); m.leftPending != want {
		t.Errorf("leftPending = %q, want %q", m.leftPending, want)
	}
}

// Context-menu actions run through the same shared handlers, so a row action
// chosen from the menu is refused while the pane's load is pending too.
func TestContextMenuActionRefusedWhileLoadPending(t *testing.T) {
	m, target := pendingLoadFixture(t)
	m = cursorAtEntry(t, m, "alpha.txt")

	updated, cmd := m.runMenuAction(actionDelete)
	m = updated.(Model)

	if cmd != nil {
		t.Error("a menu action dispatched a command while loading")
	}
	if m.confirmDelete || len(m.deleteTargets) != 0 {
		t.Error("the menu delete action opened its prompt while loading")
	}
	assertStillLoading(t, m, target)
}

// A drag releases onto the target pane's directory; if either pane's load is
// pending, the drop must be refused rather than moving an entry into the old
// directory.
func TestDragDropRefusedWhileTargetLoadPending(t *testing.T) {
	m, src, _ := twoPaneFixture(t)
	m = cursorAtEntry(t, m, "alpha.txt")
	entry := m.visibleFiles(0)[m.rawCursor(0)]
	m.activePane = 0

	// Stage a pending load on the right pane.
	m.rightPending = m.rightPath
	drag := &dragState{pane: 0, row: m.rawCursor(0), entry: entry, target: 1, targetRow: -1}

	updated, cmd := m.dropEntry(drag)
	m = updated.(Model)

	if cmd != nil {
		t.Error("drop dispatched a transfer while the target pane was loading")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "still loading") {
		t.Errorf("opErr = %v, want a still-loading refusal", m.opErr)
	}
	if _, err := os.Stat(filepath.Join(src, "alpha.txt")); err != nil {
		t.Errorf("the source file was touched by a refused drop: %v", err)
	}
}
