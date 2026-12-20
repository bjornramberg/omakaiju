package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// A preview load whose context is cancelled before it starts returns at once
// and reports nothing, instead of reading the file for a screen that is gone.
func TestCanceledPreviewLoadReturnsQuickly(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "beta.txt")
	data := strings.Repeat("a line in a file that should never be read\n", 8000)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := loadPreviewCmd(ctx, path, "", 1, m.theme)
	if cmd == nil {
		t.Fatal("expected a load command")
	}

	start := time.Now()
	msg := cmd()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancelled preview load took %v, want a prompt abort", elapsed)
	}
	if msg != nil {
		t.Errorf("cancelled preview load returned %T, want no message", msg)
	}
}

// Starting a preview for another file cancels the load still in flight for the
// file the cursor just left.
func TestUpdatePreviewCancelsPreviousLoad(t *testing.T) {
	m, _ := fixture(t)
	if m.previewCancel == nil {
		t.Fatal("expected the fixture's preview load to hold a cancel function")
	}
	cancelled := false
	m.previewCancel = func() { cancelled = true }

	updated, _ := m.Update(arrow(tea.KeyDown))
	m = updated.(Model)

	if !cancelled {
		t.Error("moving to another file did not cancel the preview load in flight")
	}
	if m.previewCancel == nil {
		t.Error("the new preview should have its own cancel function")
	}
}

// The receipt for the current preview clears the cancel function it owned, and
// moves the returned stamp onto the model.
func TestPreviewReceiptClearsCancel(t *testing.T) {
	m, dir := fixture(t)
	m = cursorOn(t, m, "beta.txt")
	if m.previewCancel == nil {
		t.Fatal("expected a preview load in flight for beta.txt")
	}
	cancelled := false
	m.previewCancel = func() { cancelled = true }

	path := filepath.Join(dir, "beta.txt")
	stamp := previewStamp(path)
	msg := previewLoadedMsg{
		path:    path,
		stamp:   stamp,
		version: m.previewVersion,
		content: ui.Content{Kind: ui.KindText, Text: []string{"b"}},
	}
	updated, cmd := m.Update(msg)
	m = updated.(Model)

	if cmd != nil {
		t.Error("an accepted current preview should not dispatch another load")
	}
	if !cancelled {
		t.Error("the receipt did not clear the load's cancel function")
	}
	if m.previewCancel != nil {
		t.Error("previewCancel is still set after the receipt")
	}
	if m.previewPending != (previewRequest{}) {
		t.Errorf("previewPending = %+v, want cleared", m.previewPending)
	}
	if m.previewStamp != stamp {
		t.Errorf("previewStamp = %q, want the returned stamp %q", m.previewStamp, stamp)
	}
	if m.previewPath != path {
		t.Errorf("previewPath = %q, want %q", m.previewPath, path)
	}
}

// A result from a preview the user has already left must not clear the cancel
// function or pending marker of the load that replaced it.
func TestStalePreviewResultDoesNotClearNewCancel(t *testing.T) {
	m, dir := fixture(t)
	m = cursorOn(t, m, "beta.txt")
	cancelled := false
	m.previewCancel = func() { cancelled = true }
	pendingBefore := m.previewPending

	stale := previewLoadedMsg{
		path:    filepath.Join(dir, "alpha.txt"),
		stamp:   "old-stamp",
		version: m.previewVersion - 1,
		content: ui.Content{Kind: ui.KindText, Text: []string{"stale"}},
	}
	updated, _ := m.Update(stale)
	m = updated.(Model)

	if cancelled {
		t.Error("a stale result cancelled the load currently in flight")
	}
	if m.previewCancel == nil {
		t.Error("a stale result cleared the current load's cancel function")
	}
	if m.previewPending != pendingBefore {
		t.Errorf("previewPending = %+v, want %+v kept", m.previewPending, pendingBefore)
	}
}

// Starting the fuzzy finder cancels a walk that was still running.
func TestStartingFuzzyWalkCancelsPrevious(t *testing.T) {
	base := t.TempDir()
	dir := tree(t, base, "alpha", "a.go")
	m := modelIn(t, dir)
	cancelled := false
	m.fuzzyCancel = func() { cancelled = true }

	updated, cmd := m.Update(shiftKey('p'))
	m = updated.(Model)

	if !cancelled {
		t.Error("starting the finder did not cancel the previous walk")
	}
	if cmd == nil {
		t.Fatal("starting the finder should dispatch a walk")
	}
	if m.fuzzyCancel == nil {
		t.Error("the new walk should have its own cancel function")
	}
}

// The walk's receipt clears its cancel function.
func TestFuzzyWalkReceiptClearsCancel(t *testing.T) {
	base := t.TempDir()
	dir := tree(t, base, "alpha", "a.go")
	m := modelIn(t, dir)
	updated, _ := m.Update(shiftKey('p'))
	m = updated.(Model)
	if m.fuzzyCancel == nil {
		t.Fatal("expected a fuzzy walk to hold a cancel function")
	}
	cancelled := false
	m.fuzzyCancel = func() { cancelled = true }

	updated, _ = m.Update(fuzzyFilesLoadedMsg{
		files: []string{filepath.Join(dir, "a.go")},
		root:  m.fuzzyRoot,
	})
	m = updated.(Model)

	if !cancelled {
		t.Error("the walk receipt did not clear the walk's cancel function")
	}
	if m.fuzzyCancel != nil {
		t.Error("fuzzyCancel is still set after the receipt")
	}
	if m.fuzzyLoading {
		t.Error("the landed walk should clear fuzzyLoading")
	}
}

// Closing the finder cancels the walk in flight.
func TestClosingFuzzyCancelsWalk(t *testing.T) {
	base := t.TempDir()
	dir := tree(t, base, "alpha", "a.go")
	m := modelIn(t, dir)
	updated, _ := m.Update(shiftKey('p'))
	m = updated.(Model)
	if m.fuzzyCancel == nil {
		t.Fatal("expected a fuzzy walk to hold a cancel function")
	}
	cancelled := false
	m.fuzzyCancel = func() { cancelled = true }

	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)

	if !cancelled {
		t.Error("closing the finder did not cancel the walk in flight")
	}
	if m.fuzzyCancel != nil {
		t.Error("fuzzyCancel is still set after closing the finder")
	}
	if m.fuzzyActive {
		t.Error("escape should still close the finder")
	}
}
