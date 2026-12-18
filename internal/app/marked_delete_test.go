package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// markEntry marks the named entry, moving the cursor down to it first. The
// entries must be marked in listing order, because the cursor only walks
// down between marks.
func markEntry(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = moveCursorTo(t, m, name)
	updated, _ := m.Update(shiftKey('m'))
	return updated.(Model)
}

// Marking several entries and deleting removed only the one under the
// cursor. The whole marked set goes, and the prompt says so before it does.
func TestDeleteTrashesEveryMarkedEntry(t *testing.T) {
	m, dir := fixture(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	m.width, m.height = 100, 30

	// Listing order is subdir, alpha.txt, beta.txt; mark the two files.
	m = markEntry(t, m, "alpha.txt")
	m = markEntry(t, m, "beta.txt")
	if len(m.marked) != 2 {
		t.Fatalf("setup: marked = %d, want 2", len(m.marked))
	}

	updated, _ := m.Update(shiftKey('d'))
	m = updated.(Model)
	if !m.confirmDelete {
		t.Fatal("Shift+D should open the delete prompt")
	}
	if len(m.deleteTargets) != 2 {
		t.Fatalf("delete targets = %d entries, want the 2 marked", len(m.deleteTargets))
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "Delete 2 marked entries?") {
		t.Errorf("the prompt should name the marked set, got:\n%s", view)
	}

	updated, cmd := m.Update(key('t'))
	m = updated.(Model)
	if m.opResult != "trashing 2 marked entries..." {
		t.Errorf("opResult = %q, want the marked-set progress notice", m.opResult)
	}
	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	for _, gone := range []string{"alpha.txt", "beta.txt"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should have been trashed with the marked set", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "subdir")); err != nil {
		t.Errorf("the unmarked directory should still be there: %v", err)
	}
	if m.opResult != "trashed 2 file(s)" {
		t.Errorf("opResult = %q, want the batch result", m.opResult)
	}
	if len(m.marked) != 0 {
		t.Errorf("marked = %d after a successful delete, want none left marked", len(m.marked))
	}
}

// Permanently deleting a marked set takes the same two steps as one entry,
// and the second question says the whole trees go.
func TestPermanentDeleteOfMarkedEntries(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 100, 30

	m = markEntry(t, m, "subdir")
	m = markEntry(t, m, "alpha.txt")

	updated, _ := m.Update(shiftKey('d'))
	m = updated.(Model)

	updated, cmd := m.Update(key('p'))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("the first key must not delete permanently")
	}
	if !m.confirmPermanentDelete {
		t.Fatal("p should open the permanent-delete question")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "Permanently delete 2 marked entries?") {
		t.Errorf("the second step should name the marked set, got:\n%s", view)
	}
	if !strings.Contains(view, "everything in them") {
		t.Errorf("the second step should say the trees go, got:\n%s", view)
	}

	updated, cmd = m.Update(key('y'))
	m = updated.(Model)
	if m.opResult != "deleting 2 marked entries..." {
		t.Errorf("opResult = %q, want the marked-set progress notice", m.opResult)
	}
	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	for _, gone := range []string{"subdir", "alpha.txt"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should have been permanently deleted with the marked set", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "beta.txt")); err != nil {
		t.Errorf("the unmarked file should still be there: %v", err)
	}
	if m.opResult != "deleted 2 file(s)" {
		t.Errorf("opResult = %q, want the batch result", m.opResult)
	}
}

// Marks made for a move must not widen a delete whose cursor is not on a
// marked entry: that delete removes the cursor entry alone, and the marks
// stay for the move they were staged for.
func TestDeleteWithUnmarkedCursorDeletesOnlyTheCursorEntry(t *testing.T) {
	m, dir := fixture(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	m = markEntry(t, m, "beta.txt")
	// Step back up to alpha.txt, which is not marked.
	updated, _ := m.Update(arrow(tea.KeyUp))
	m = updated.(Model)

	updated, _ = m.Update(shiftKey('d'))
	m = updated.(Model)
	if len(m.deleteTargets) != 1 || m.deleteTargets[0].Name != "alpha.txt" {
		t.Fatalf("delete targets = %v, want alpha.txt alone", m.deleteTargets)
	}

	updated, cmd := m.Update(key('t'))
	m = updated.(Model)
	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	if _, err := os.Stat(filepath.Join(dir, "alpha.txt")); !os.IsNotExist(err) {
		t.Error("the cursor entry should have been trashed")
	}
	if _, err := os.Stat(filepath.Join(dir, "beta.txt")); err != nil {
		t.Errorf("the marked-but-uncursored file should still be there: %v", err)
	}
	if len(m.marked) != 1 {
		t.Errorf("marked = %d, want the untouched mark kept", len(m.marked))
	}
}

// A marked entry that fails to delete is put back in the marked set, so the
// user can fix the cause and retry the set instead of marking it again.
func TestFailedMarkedDeleteKeepsTheFailedEntryMarked(t *testing.T) {
	m, dir := fixture(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	m = markEntry(t, m, "alpha.txt")
	m = markEntry(t, m, "beta.txt")

	// Beta vanishes between marking and deleting, so its trash fails.
	beta := filepath.Join(dir, "beta.txt")
	if err := os.Remove(beta); err != nil {
		t.Fatal(err)
	}

	updated, _ := m.Update(shiftKey('d'))
	m = updated.(Model)
	updated, cmd := m.Update(key('t'))
	m = updated.(Model)
	m = applyOps(t, m, runBatch(t, cmd))

	if _, err := os.Stat(filepath.Join(dir, "alpha.txt")); !os.IsNotExist(err) {
		t.Error("alpha.txt should have been trashed")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "failed 1") {
		t.Errorf("opErr = %v, want the one failure reported", m.opErr)
	}
	if len(m.marked) != 1 {
		t.Fatalf("marked = %d, want only the failed entry put back", len(m.marked))
	}
	if _, ok := m.marked[beta]; !ok {
		t.Error("the failed entry should be marked again for a retry")
	}
}

// Cancelling the delete prompt consumes nothing: the marks and the files
// are exactly as they were when the prompt opened.
func TestCancellingMarkedDeleteKeepsEverything(t *testing.T) {
	m, dir := fixture(t)

	m = markEntry(t, m, "alpha.txt")
	m = markEntry(t, m, "beta.txt")

	updated, _ := m.Update(shiftKey('d'))
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)

	if cmd != nil {
		t.Error("cancelling should not dispatch a delete")
	}
	if len(m.marked) != 2 {
		t.Errorf("marked = %d after cancelling, want both marks kept", len(m.marked))
	}
	for _, kept := range []string{"alpha.txt", "beta.txt"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("cancelling must leave %s in place: %v", kept, err)
		}
	}
}
