package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A failure the user has not read yet must not disappear under an unrelated
// keypress. The operation error stands until a later operation resolves it;
// here an arrow key neither starts nor finishes an operation.
func TestOperationErrorSurvivesUnrelatedKeypress(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	const message = "move failed: permission denied"
	m.opErr = errors.New(message)

	updated, _ := m.Update(arrow(tea.KeyDown))
	m = updated.(Model)

	if m.opErr == nil {
		t.Fatal("an unrelated keypress cleared the operation error")
	}
	if !strings.Contains(m.View().Content, message) {
		t.Errorf("the operation error is not visible after a keypress:\n%s", m.View().Content)
	}

	// A successful result is the operation error's resolution point.
	updated, _ = m.Update(fileOpMsg{verb: "moved", succeeded: 1})
	m = updated.(Model)

	if m.opErr != nil {
		t.Errorf("opErr = %v, want nil after a successful result", m.opErr)
	}
	if m.opResult != "moved 1 file(s)" {
		t.Errorf("opResult = %q, want the successful result", m.opResult)
	}
}

// Listing and crash errors follow the same rule: a keypress is not a
// dismissal. A successful listing clears the listing error; a crash summary
// has no dismiss key and stays until the session ends.
func TestLoadAndCrashErrorsSurviveUnrelatedKeypress(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	const loadMessage = "open /missing: permission denied"
	m.loadErr = errors.New(loadMessage)

	updated, _ := m.Update(arrow(tea.KeyDown))
	m = updated.(Model)

	if m.loadErr == nil {
		t.Fatal("an unrelated keypress cleared the listing error")
	}
	if !strings.Contains(m.View().Content, loadMessage) {
		t.Errorf("the listing error is not visible after a keypress:\n%s", m.View().Content)
	}

	// The listing receipt is where the listing error resolves.
	m = loadDir(t, m, 0)
	if m.loadErr != nil {
		t.Errorf("loadErr = %v, want a successful listing to clear it", m.loadErr)
	}

	const crashMessage = "internal error in update: boom"
	m.crashErr = errors.New(crashMessage)
	updated, _ = m.Update(arrow(tea.KeyDown))
	m = updated.(Model)

	if m.crashErr == nil {
		t.Fatal("an unrelated keypress cleared the crash error")
	}
	if !strings.Contains(m.View().Content, crashMessage) {
		t.Errorf("the crash error is not visible after a keypress:\n%s", m.View().Content)
	}
}

// Shift+E acknowledges the refresh while its listing is in flight, and the
// listing receipt clears the acknowledgement.
func TestRefreshShowsAcknowledgementUntilReceipt(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 120, 40

	updated, cmd := m.Update(shiftKey('e'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Shift+E should dispatch a refresh")
	}
	if want := refreshNotice(dir); m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if !strings.Contains(m.opResult, "refreshing") || !strings.Contains(m.opResult, dir) {
		t.Errorf("opResult = %q, want the refreshing notice naming %q", m.opResult, dir)
	}
	if !strings.Contains(m.View().Content, "refreshing") {
		t.Errorf("the view does not show the refresh acknowledgement:\n%s", m.View().Content)
	}

	m = loadDir(t, m, 0)
	if m.opResult != "" {
		t.Errorf("opResult = %q, want the reload receipt to clear the acknowledgement", m.opResult)
	}
}
