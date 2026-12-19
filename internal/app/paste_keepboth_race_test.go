package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Choosing keep both picks a name that is free when the question is answered,
// but the copy runs later. A file that takes that chosen name in between must
// make the copy fail rather than be overwritten: keep both promised to keep
// both, and the file that arrived is not the one the user chose to replace.
func TestPasteKeepBothRefusesNameTakenAfterChoosing(t *testing.T) {
	m, _, dst := twoPaneFixture(t)
	const existing = "already here"
	if err := os.WriteFile(filepath.Join(dst, "alpha.txt"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	m, _ = yankCopyIntoDst(t, m, dst)
	if !m.confirmPaste {
		t.Fatal("a paste over an existing file should ask what to do")
	}

	updated, cmd := m.Update(key('k'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("keep both should dispatch a copy command")
	}

	// The copy has not run yet, but the free name "alpha (1).txt" has already
	// been chosen and the cursor aimed at it. A racing writer takes that name
	// before the copy commits.
	const raced = "arrived in between"
	racedPath := filepath.Join(dst, "alpha (1).txt")
	if err := os.WriteFile(racedPath, []byte(raced), 0o644); err != nil {
		t.Fatal(err)
	}

	msgs := runBatch(t, cmd)
	m = applyOps(t, m, msgs)

	if data, err := os.ReadFile(filepath.Join(dst, "alpha.txt")); err != nil || string(data) != existing {
		t.Errorf("keep both changed the original: %q, %v", data, err)
	}
	if data, err := os.ReadFile(racedPath); err != nil || string(data) != raced {
		t.Errorf("the copy overwrote the file that took the chosen name: %q, %v", data, err)
	}
	if m.opErr == nil {
		t.Fatal("a copy whose chosen name was taken must be reported as a failure")
	}
	if !strings.Contains(m.opErr.Error(), "failed 1") {
		t.Errorf("opErr = %q, want the failed entry counted", m.opErr.Error())
	}
}
