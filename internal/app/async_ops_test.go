package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// Looking for destination names already taken runs in a command: the keypress
// returns before the check, and executing the command produces conflicts the
// receipt turns into the overwrite question.
func TestPasteConflictCheckRunsInCommand(t *testing.T) {
	m, _, dst := twoPaneFixture(t)
	if err := os.WriteFile(filepath.Join(dst, "alpha.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	m = moveCursorTo(t, m, "alpha.txt")
	updated, _ := m.Update(shiftKey('c'))
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	m = updated.(Model)

	updated, cmd := m.Update(shiftKey('v'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("a paste should dispatch the conflict check as a command")
	}
	if m.confirmPaste {
		t.Fatal("the overwrite question opened before the check ran")
	}

	msg := cmd()
	check, ok := msg.(pasteConflictsMsg)
	if !ok {
		t.Fatalf("conflict check returned %T, want pasteConflictsMsg", msg)
	}
	if len(check.conflicts) != 1 || check.conflicts[0] != "alpha.txt" {
		t.Fatalf("conflicts = %v, want [alpha.txt]", check.conflicts)
	}

	updated, next := m.Update(msg)
	m = updated.(Model)
	if next != nil {
		t.Error("a conflicting paste must not start before the question is answered")
	}
	if !m.confirmPaste {
		t.Fatal("the conflict receipt should open the overwrite question")
	}
	if m.pastePlan == nil || m.pastePlan.conflicts[0] != "alpha.txt" {
		t.Errorf("pastePlan = %+v, want the alpha.txt conflict", m.pastePlan)
	}
}

// Checking the marked set (vanished sources and same-directory entries) runs
// in a command: the keypress returns with the marks intact, and the receipt
// decides whether a move is dispatched or nothing is to do.
func TestPasteMarksCheckRunsInCommand(t *testing.T) {
	m, src, dst := twoPaneFixture(t)

	m = moveCursorTo(t, m, "alpha.txt")
	updated, _ := m.Update(shiftKey('m'))
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	m = updated.(Model)

	updated, cmd := m.Update(shiftKey('v'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("a marked paste should dispatch the check as a command")
	}
	if len(m.marked) != 1 {
		t.Fatal("the marks were consumed before the check ran")
	}

	msg := cmd()
	plan, ok := msg.(pasteMarksReadyMsg)
	if !ok {
		t.Fatalf("marked-paste check returned %T, want pasteMarksReadyMsg", msg)
	}
	if len(plan.items) != 1 || plan.items[0].src != filepath.Join(src, "alpha.txt") || plan.skipped != 0 {
		t.Fatalf("plan = %+v, want alpha.txt ready to move", plan)
	}

	updated, moveCmd := m.Update(msg)
	m = updated.(Model)
	if moveCmd == nil {
		t.Fatal("the receipt should dispatch the move command")
	}
	if len(m.marked) != 0 {
		t.Errorf("marks = %d, want them consumed once the move starts", len(m.marked))
	}
	if m.opResult != "moving 1 file(s)..." {
		t.Errorf("opResult = %q, want the in-flight notice", m.opResult)
	}

	m = runTransfer(t, m, moveCmd)
	if m.opErr != nil {
		t.Fatalf("move failed: %v", m.opErr)
	}
	if _, err := os.Stat(filepath.Join(dst, "alpha.txt")); err != nil {
		t.Errorf("alpha.txt did not land in the destination: %v", err)
	}
}

// The cancel command's mark restore is itself async: executing the command
// reports which sources are still on disk, and the receipt puts back only
// those marks and resumes the pane reload.
func TestCancelMarksRestoreRunsInCommand(t *testing.T) {
	m, src, _ := twoPaneFixture(t)

	keep := filepath.Join(src, "alpha.txt")
	gone := filepath.Join(src, "vanished.bin")
	marks := map[string]fs.Entry{
		keep: {Name: "alpha.txt", Path: keep},
		gone: {Name: "vanished.bin", Path: gone},
	}

	cmd := restoreCanceledMarksCmd(marks)
	if cmd == nil {
		t.Fatal("restoring cancelled marks should return a command")
	}
	msg := cmd()
	result, ok := msg.(cancelMarksResultMsg)
	if !ok {
		t.Fatalf("cancel mark check returned %T, want cancelMarksResultMsg", msg)
	}
	if len(result.pending) != 1 || result.pending[0] != keep {
		t.Fatalf("pending = %v, want only the source still on disk %q", result.pending, keep)
	}

	updated, next := m.Update(msg)
	m = updated.(Model)
	if _, ok := m.marked[keep]; !ok {
		t.Error("a mark still at its source should be restored")
	}
	if _, ok := m.marked[gone]; ok {
		t.Error("a mark whose source vanished must not come back")
	}
	if next == nil {
		t.Error("the receipt should dispatch the pane reload")
	}
}
