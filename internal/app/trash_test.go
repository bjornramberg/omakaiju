package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// trashModel builds a model whose trash is a directory of its own, so a test
// never looks at (or empties) the real user's trash.
func trashModel(t *testing.T) (Model, string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	m, dir := fixture(t)
	m.width, m.height = 120, 40
	return m, dir
}

// trashOne moves a file from dir into the home trash.
func trashOne(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Trash(path); err != nil {
		t.Fatalf("trashing %s: %v", name, err)
	}
}

// feedCmd executes a command and feeds its message back into the model,
// returning the model and whatever next command the receipt asked for.
func feedCmd(t *testing.T, m Model, cmd tea.Cmd) (Model, tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command, got nil")
	}
	msg := cmd()
	if msg == nil {
		t.Fatal("command returned a nil message")
	}
	updated, next := m.Update(msg)
	return updated.(Model), next
}

// assertQuits runs the command and checks that it ends the session.
func assertQuits(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected the app to quit, got no command")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("expected a quit message, got nil")
	} else if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("expected a quit message, got %T", msg)
	}
}

// openTrashOverlay presses Shift+T and feeds the listing receipt back, so
// the overlay is open with its entries loaded.
func openTrashOverlay(t *testing.T, m Model) Model {
	t.Helper()
	updated, cmd := m.Update(shiftKey('t'))
	m = updated.(Model)
	if !m.trashActive {
		t.Fatal("shift+t should open the trash overlay")
	}
	if !m.trashLoading {
		t.Fatal("the overlay should show a loading state until the listing lands")
	}
	if cmd == nil {
		t.Fatal("shift+t should read the trash in a command")
	}
	msg := cmd()
	if _, ok := msg.(trashListMsg); !ok {
		t.Fatalf("shift+t dispatched %T, want trashListMsg", msg)
	}
	updated, next := m.Update(msg)
	m = updated.(Model)
	if next != nil {
		t.Fatalf("listing the trash should not dispatch more work, got %T", next())
	}
	if m.trashLoading {
		t.Fatal("the loading state should clear once the listing lands")
	}
	return m
}

// applyTrashCommands runs a command (flattening batches) and feeds every
// message back into the model, so a test sees the reloads a receipt asks for.
func applyTrashCommands(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	if msg == nil {
		return m
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = applyTrashCommands(t, m, c)
		}
		return m
	}
	updated, _ := m.Update(msg)
	return updated.(Model)
}

// seedTrashInfo writes a trash entry with a known origin and deletion date
// directly, so the overlay can be checked against fixed text.
func seedTrashInfo(t *testing.T, name, origin, deleted string) {
	t.Helper()
	root, err := fs.TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "files", name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	info := "[Trash Info]\nPath=" + origin + "\nDeletionDate=" + deleted + "\n"
	if err := os.WriteFile(filepath.Join(root, "info", name+".trashinfo"), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
}

// seedTrashOrphan writes a payload with no info record, the crash orphan from
// #109 whose origin is unknown.
func seedTrashOrphan(t *testing.T, name string) {
	t.Helper()
	root, err := fs.TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "files", name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Shift+T opens the modal trash overlay: the active pane stays where it was,
// a loading state shows until the command lands, and the list names each
// payload with its origin and deletion date.
func TestShiftTOpensTrashOverlayWithEntries(t *testing.T) {
	m, dir := trashModel(t)
	origin := filepath.Join(dir, "alpha.txt")
	seedTrashInfo(t, "alpha.txt", origin, "2026-01-02T03:04:05")
	before := m.rawPath(m.activePane)

	updated, cmd := m.Update(shiftKey('t'))
	m = updated.(Model)
	if !m.trashActive || !m.trashLoading {
		t.Fatalf("setup: trashActive=%v loading=%v, want the overlay loading", m.trashActive, m.trashLoading)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "loading trash") {
		t.Errorf("the overlay should say it is loading, got:\n%s", view)
	}
	if cmd == nil {
		t.Fatal("shift+t should read the trash in a command")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	if m.rawPath(m.activePane) != before {
		t.Errorf("active pane moved to %q; the trash should be an overlay", m.rawPath(m.activePane))
	}
	if len(m.trashEntries) != 1 {
		t.Fatalf("trash entries = %d, want 1", len(m.trashEntries))
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"alpha.txt", origin, "2026-01-02"} {
		if !strings.Contains(view, want) {
			t.Errorf("the overlay should show %q, got:\n%s", want, view)
		}
	}
}

// An orphan payload has no origin record; the overlay shows "origin unknown"
// and refuses to restore it with a plain message.
func TestTrashOverlayListsOrphanAndRefusesRestore(t *testing.T) {
	m, _ := trashModel(t)
	seedTrashOrphan(t, "lost.txt")
	m = openTrashOverlay(t, m)

	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "origin unknown") {
		t.Errorf("the orphan should say origin unknown, got:\n%s", view)
	}

	updated, cmd := m.Update(key('r'))
	m = updated.(Model)
	if cmd != nil {
		t.Error("restoring an orphan must not dispatch a restore command")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "origin unknown") {
		t.Errorf("opErr = %v, want an origin-unknown refusal", m.opErr)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "cannot restore lost.txt") {
		t.Errorf("the refusal should be on screen, got:\n%s", view)
	}
}

// Restoring the selected entry puts it back at its recorded origin, records
// the result line, reloads the panes, and refreshes the list.
func TestTrashOverlayRestorePutsFileBackAndRefreshes(t *testing.T) {
	m, dir := trashModel(t)
	origin := filepath.Join(dir, "alpha.txt")
	trashOne(t, dir, "alpha.txt")
	if _, err := os.Stat(origin); !os.IsNotExist(err) {
		t.Fatalf("setup: %s still at origin", origin)
	}
	m = openTrashOverlay(t, m)
	if len(m.trashEntries) != 1 {
		t.Fatalf("setup: trash entries = %d, want 1", len(m.trashEntries))
	}

	updated, cmd := m.Update(key('r'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("r should restore the selected entry in a command")
	}
	msg := cmd()
	if _, ok := msg.(trashRestoreMsg); !ok {
		t.Fatalf("r dispatched %T, want trashRestoreMsg", msg)
	}
	updated, next := m.Update(msg)
	m = updated.(Model)
	if want := "restored alpha.txt to " + origin; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if _, err := os.Stat(origin); err != nil {
		t.Errorf("the restored file is not back at its origin: %v", err)
	}
	m = applyTrashCommands(t, m, next)
	if len(m.trashEntries) != 0 {
		t.Errorf("trash entries = %d after restoring the only entry, want 0", len(m.trashEntries))
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "trash is empty") {
		t.Errorf("the overlay should show the refreshed empty list, got:\n%s", view)
	}
	if !strings.Contains(view, "alpha.txt") {
		t.Errorf("the restored file should reappear in its origin pane, got:\n%s", view)
	}
}

// Emptying from the overlay is two steps: the first Shift+E only arms the
// question, Enter cancels it safely, and only a second Shift+E empties the
// trash without quitting the session.
func TestTrashOverlayEmptyIsTwoStepsAndDoesNotQuit(t *testing.T) {
	m, dir := trashModel(t)
	trashOne(t, dir, "alpha.txt")
	m = openTrashOverlay(t, m)

	updated, cmd := m.Update(shiftKey('e'))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("the first shift+e must only open the question, not empty")
	}
	if !m.trashConfirmEmpty {
		t.Fatal("shift+e should arm the empty-trash question")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "press shift+e again to empty permanently") {
		t.Errorf("the question should say how to confirm, got:\n%s", view)
	}

	// Enter is the safe answer: it cancels and leaves the trash alone.
	updated, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd != nil {
		t.Error("Enter must not dispatch an empty")
	}
	if m.trashConfirmEmpty {
		t.Error("Enter should dismiss the question")
	}
	if entries, err := fs.ListTrash(); err != nil || len(entries) != 1 {
		t.Errorf("Enter touched the trash: entries=%d err=%v", len(entries), err)
	}

	// Arm again, then confirm.
	updated, _ = m.Update(shiftKey('e'))
	m = updated.(Model)
	updated, cmd = m.Update(shiftKey('e'))
	m = updated.(Model)
	if m.trashConfirmEmpty {
		t.Error("the confirming shift+e should close the question")
	}
	if cmd == nil {
		t.Fatal("the confirming shift+e should dispatch the empty")
	}
	msg := cmd()
	if _, ok := msg.(trashEmptyResultMsg); !ok {
		t.Fatalf("confirming dispatched %T, want trashEmptyResultMsg", msg)
	}
	updated, next := m.Update(msg)
	m = updated.(Model)
	if next == nil {
		t.Fatal("emptying should reload the overlay list")
	}
	if _, quit := next().(tea.QuitMsg); quit {
		t.Fatal("emptying from the overlay must not quit the session")
	}
	m = applyTrashCommands(t, m, next)
	if m.opResult != "trash emptied" {
		t.Errorf("opResult = %q, want %q", m.opResult, "trash emptied")
	}
	if entries, err := fs.ListTrash(); err != nil || len(entries) != 0 {
		t.Errorf("trash still holds %d entry/entries after confirming (err=%v)", len(entries), err)
	}
	view = plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "trash is empty") {
		t.Errorf("the overlay should show the emptied list, got:\n%s", view)
	}
}

// The overlay's destructive question and its answer stay readable at the
// minimum terminal size.
func TestTrashEmptyQuestionFitsMinimumWidth(t *testing.T) {
	m, dir := trashModel(t)
	m.width, m.height = ui.MinWidth, ui.MinHeight
	trashOne(t, dir, "alpha.txt")
	m = openTrashOverlay(t, m)

	updated, _ := m.Update(shiftKey('e'))
	m = updated.(Model)
	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"Empty the home trash?", "press shift+e again to empty permanently", "enter/esc: cancel"} {
		if !strings.Contains(view, want) {
			t.Errorf("%dx%d: question missing %q, got:\n%s", ui.MinWidth, ui.MinHeight, want, view)
		}
	}
}

// Esc and q close the overlay without touching the pane or the trash.
func TestTrashOverlayClosesWithEscAndQ(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  tea.KeyMsg
	}{
		{"esc", tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape})},
		{"q", key('q')},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, dir := trashModel(t)
			trashOne(t, dir, "alpha.txt")
			m = openTrashOverlay(t, m)
			before := m.rawPath(m.activePane)

			updated, cmd := m.Update(tc.msg)
			m = updated.(Model)
			if cmd != nil {
				t.Error("closing the overlay should not dispatch anything")
			}
			if m.trashActive {
				t.Error("the overlay should be closed")
			}
			if m.rawPath(m.activePane) != before {
				t.Errorf("closing moved the pane to %q", m.rawPath(m.activePane))
			}
			if entries, err := fs.ListTrash(); err != nil || len(entries) != 1 {
				t.Errorf("closing touched the trash: entries=%d err=%v", len(entries), err)
			}
		})
	}
}

// Quitting with a non-empty trash does not quit at once: the question is
// asked and the session stays up until it is answered.
func TestQuitWithANonEmptyTrashAsksFirst(t *testing.T) {
	m, dir := trashModel(t)
	trashOne(t, dir, "alpha.txt")

	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("quitting should check the trash in a command")
	}
	msg := cmd()
	if _, ok := msg.(trashCountMsg); !ok {
		t.Fatalf("quit dispatched %T, want trashCountMsg", msg)
	}
	updated, next := m.Update(msg)
	m = updated.(Model)
	if next != nil {
		t.Fatal("the app quit before the trash question was answered")
	}
	if !m.confirmEmptyTrash {
		t.Fatal("quitting with a non-empty trash should ask about emptying it")
	}

	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "Empty the trash before quitting?") {
		t.Errorf("the question should be on screen, got:\n%s", view)
	}
	if !strings.Contains(view, "(y)es / (n)o") {
		t.Errorf("the answers should be on screen, got:\n%s", view)
	}
}

// At the advertised minimum width the question and its answer are both
// readable: the bar must not keep only the tail of a long sentence.
func TestQuitQuestionFitsMinimumWidth(t *testing.T) {
	m, dir := trashModel(t)
	m.width, m.height = 44, 24
	trashOne(t, dir, "alpha.txt")

	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	m, _ = feedCmd(t, m, cmd)

	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "Empty the trash before quitting?") {
		t.Errorf("the question is not readable at the minimum width, got:\n%s", view)
	}
	if !strings.Contains(view, "(y)es / (n)o") {
		t.Errorf("the answer is not readable at the minimum width, got:\n%s", view)
	}
}

// Enter is the key people press to dismiss a question. It must not be the
// answer that empties the trash.
func TestQuitEnterLeavesTheTrashAlone(t *testing.T) {
	m, dir := trashModel(t)
	trashOne(t, dir, "alpha.txt")

	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	m, _ = feedCmd(t, m, cmd)

	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	assertQuits(t, cmd)

	entries, err := fs.ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("Enter emptied the trash: %d entry/entries left", len(entries))
	}
}

// Answering yes empties the home trash and then quits.
func TestQuitAnsweringYesEmptiesTheTrash(t *testing.T) {
	m, dir := trashModel(t)
	trashOne(t, dir, "alpha.txt")

	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	m, _ = feedCmd(t, m, cmd)

	updated, cmd = m.Update(key('y'))
	m = updated.(Model)
	if m.confirmEmptyTrash {
		t.Error("the question should be closed after the answer")
	}
	if cmd == nil {
		t.Fatal("answering yes should empty the trash in a command")
	}
	msg := cmd()
	if _, ok := msg.(emptyTrashResultMsg); !ok {
		t.Fatalf("answering yes dispatched %T, want emptyTrashResultMsg", msg)
	}
	updated, quitCmd := m.Update(msg)
	m = updated.(Model)
	assertQuits(t, quitCmd)
	if m.opResult != "trash emptied" {
		t.Errorf("opResult = %q, want %q", m.opResult, "trash emptied")
	}

	entries, err := fs.ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("trash still holds %d entry/entries after answering yes", len(entries))
	}
}

// Answering no, or pressing Esc, quits and leaves the trash exactly as it
// was.
func TestQuitAnsweringNoLeavesTheTrashAlone(t *testing.T) {
	answers := []struct {
		name string
		msg  tea.KeyMsg
	}{
		{"n", key('n')},
		{"esc", tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape})},
	}

	for _, answer := range answers {
		t.Run(answer.name, func(t *testing.T) {
			m, dir := trashModel(t)
			trashOne(t, dir, "alpha.txt")

			updated, cmd := m.Update(key('q'))
			m = updated.(Model)
			m, _ = feedCmd(t, m, cmd)

			updated, cmd = m.Update(answer.msg)
			m = updated.(Model)
			assertQuits(t, cmd)
			if m.confirmEmptyTrash {
				t.Error("the question was not dismissed by the answer")
			}

			entries, err := fs.ListTrash()
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("trash holds %d entry/entries, want the one that was left alone", len(entries))
			}
		})
	}
}

// With nothing in the trash, quitting asks nothing and quits at once.
func TestQuitWithAnEmptyTrashAsksNothing(t *testing.T) {
	emptyTrash := []struct {
		name string
		make func(t *testing.T)
	}{
		{"no trash directory", func(t *testing.T) {}},
		{"empty trash directory", func(t *testing.T) {
			root, err := fs.TrashRoot()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(root, "info"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(root, "files"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	}

	for _, tc := range emptyTrash {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := trashModel(t)
			tc.make(t)

			updated, cmd := m.Update(key('q'))
			m = updated.(Model)
			if cmd == nil {
				t.Fatal("quitting should check the trash in a command")
			}
			m, quitCmd := feedCmd(t, m, cmd)
			assertQuits(t, quitCmd)
			if m.confirmEmptyTrash {
				t.Error("an empty trash should not be asked about")
			}
		})
	}
}

// A trash that cannot be emptied is reported, and the quit the user asked for
// still happens.
func TestQuitReportsAFailedEmptyAndStillQuits(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)
	m, _ := fixture(t)
	m.width, m.height = 120, 40

	// A trash whose files directory is a symlink is refused by fs.EmptyTrash.
	// The info file still makes the entry listable, so the question is asked
	// and the answer reaches the failing empty.
	root := filepath.Join(base, "Trash")
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(outside, "doomed.txt")
	if err := os.WriteFile(payload, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "files")); err != nil {
		t.Fatal(err)
	}
	info := "[Trash Info]\nPath=" + payload + "\nDeletionDate=2026-01-02T03:04:05\n"
	if err := os.WriteFile(filepath.Join(root, "info", "doomed.txt.trashinfo"), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}

	entries, err := fs.ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("test setup: ListTrash returned %d entries, want 1", len(entries))
	}

	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	m, _ = feedCmd(t, m, cmd)
	if !m.confirmEmptyTrash {
		t.Fatal("the question should be asked when the trash is not empty")
	}

	updated, cmd = m.Update(key('y'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("answering yes should empty the trash in a command")
	}
	updated, quitCmd := feedCmd(t, m, cmd)
	m = updated.(Model)
	assertQuits(t, quitCmd)
	if m.opErr == nil {
		t.Error("a trash that cannot be emptied must be reported")
	} else if !strings.Contains(m.opErr.Error(), "empty trash") {
		t.Errorf("the report should name the failed empty, got %q", m.opErr)
	}
}
