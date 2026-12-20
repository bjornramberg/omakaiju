package app

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The result of a paste names where its selection came from. The same paste
// key moves a marked set and copies a yanked entry, and what was staged is
// invisible once the transfer starts; the outcome line has to say which.
func TestPasteFromMarksNamesItsSource(t *testing.T) {
	m, _, dst := twoPaneFixture(t)

	m = moveCursorTo(t, m, "alpha.txt")
	updated, _ := m.Update(shiftKey('m'))
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	m = updated.(Model)

	m, cmd := pasteNow(t, m)
	m = runTransfer(t, m, cmd)

	if m.opErr != nil {
		t.Fatalf("move failed: %v", m.opErr)
	}
	if want := "moved 1 file(s) (from marks)"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if _, err := os.Stat(filepath.Join(dst, "alpha.txt")); err != nil {
		t.Errorf("the marked file did not land: %v", err)
	}
}

func TestPasteFromClipboardNamesItsSource(t *testing.T) {
	m, _, dst := twoPaneFixture(t)

	m = yankCopy(t, m, "alpha.txt")
	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	m = updated.(Model)

	m, cmd := pasteNow(t, m)
	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	if want := "pasted 1 file(s) (from clipboard)"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if _, err := os.Stat(filepath.Join(dst, "alpha.txt")); err != nil {
		t.Errorf("the yanked file did not land: %v", err)
	}
}

// Keep-both is the other clipboard paste path; its result names the source
// too.
func TestKeepBothPasteNamesItsSource(t *testing.T) {
	m, _, dst := twoPaneFixture(t)
	if err := os.WriteFile(filepath.Join(dst, "alpha.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, _ = yankCopyIntoDst(t, m, dst)
	m, cmd := keepBothNow(t, m)
	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	if want := "pasted 1 file(s) (from clipboard)"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
}
