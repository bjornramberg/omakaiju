package app

import (
	"fmt"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// openTrash opens the modal trash overlay and starts reading the home trash.
// The listing is filesystem work that can stall on a slow mount, so it runs in
// a command; the overlay shows a loading state until the receipt lands.
//
// Only the home trash is listed: the fs package does not walk the mount table
// to find per-filesystem trashes, so there is no one directory that could
// stand in for all of them.
func (m Model) openTrash() (tea.Model, tea.Cmd) {
	m.trashActive = true
	m.trashEntries = nil
	m.trashCursor = 0
	m.trashLoading = true
	m.trashConfirmEmpty = false
	m.trashGen++
	return m, trashListCmd(m.trashGen)
}

// trashListMsg reports the home trash listing the overlay shows. gen
// identifies the listing run so a result that lands after the overlay closed
// or a newer reload is dropped.
type trashListMsg struct {
	gen     int
	root    string
	entries []fs.TrashEntry
	err     error
}

// trashListCmd resolves the home trash root and lists its entries off the
// event loop. Reading info files and checking payloads are disk work that must
// not block Update.
func trashListCmd(gen int) tea.Cmd {
	return safeCmd("trash-read", func() tea.Msg {
		root, err := fs.TrashRoot()
		if err != nil {
			return trashListMsg{gen: gen, err: fmt.Errorf("trash: %w", err)}
		}
		entries, err := fs.ListTrashAt(root)
		if err != nil {
			return trashListMsg{gen: gen, root: root, err: fmt.Errorf("trash %s: %w", root, err)}
		}
		return trashListMsg{gen: gen, root: root, entries: entries}
	})
}

// trashRestoreMsg reports the outcome of restoring one entry from the trash.
type trashRestoreMsg struct {
	name   string
	target string
	err    error
}

// restoreTrashCmd restores a trashed entry to the path its info record names,
// off the event loop. The returned path is where the payload landed.
func restoreTrashCmd(entry fs.TrashEntry) tea.Cmd {
	return safeCmd("trash-restore", func() tea.Msg {
		target, err := fs.Restore(entry.InfoPath)
		return trashRestoreMsg{name: entry.Name, target: target, err: err}
	})
}

// trashEmptyResultMsg reports the outcome of emptying the home trash from the
// overlay. Unlike the quit-time receipt it never ends the session.
type trashEmptyResultMsg struct {
	err error
}

// trashEmptyCmd empties the home trash off the event loop for the overlay.
func trashEmptyCmd() tea.Cmd {
	return safeCmd("trash-empty-overlay", func() tea.Msg {
		return trashEmptyResultMsg{err: fs.EmptyTrash()}
	})
}

// trashCountMsg reports how many entries the home trash holds, for the quit
// decision. A listing failure is reported separately so it can hold the quit
// up no longer than a success does.
type trashCountMsg struct {
	count int
	err   error
}

// trashCountCmd checks the home trash off the event loop. The listing reads
// info files and payloads, so on a stalled mount it is exactly the kind of
// work that must not freeze the interface on the way out.
func trashCountCmd() tea.Cmd {
	return safeCmd("trash-list", func() tea.Msg {
		entries, err := fs.ListTrash()
		return trashCountMsg{count: len(entries), err: err}
	})
}

// requestQuit is the quit key's way out. When the home trash holds something,
// the session does not end straight away: the user is asked whether it should
// be emptied first, and the answer decides what happens.
//
// A trash that cannot be listed is reported and does not hold the quit up:
// the user asked to leave, and a listing failure is no reason to trap them.
// The check runs in a command; its receipt continues the quit decision.
func (m Model) requestQuit() (tea.Model, tea.Cmd) {
	if m.quitPending {
		// A quit decision is already in flight. A second quit press must not
		// start another trash listing racing the first.
		return m, nil
	}
	m.quitPending = true
	return m, trashCountCmd()
}

// handleConfirmEmptyTrash answers the question asked on the way out.
//
// Enter is "no": it is the key people press to dismiss a prompt, and a question
// that was not read must not empty the trash. No and Esc also quit without
// touching the trash; Esc means "no" here, not "stay", because the user has
// already asked to quit.
func (m Model) handleConfirmEmptyTrash(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch keyID(msg) {
	case "y", "Y":
		m.confirmEmptyTrash = false
		m.quitPending = true
		return m, emptyTrashCmd()
	case "n", "N", "esc", "enter":
		m.confirmEmptyTrash = false
		return m.quit()
	}
	return m, nil
}

// emptyTrashResultMsg reports the outcome of emptying the home trash on the
// way out. The receipt records the outcome and then quits.
type emptyTrashResultMsg struct {
	err error
}

// emptyTrashCmd empties the home trash off the event loop. The empty removes
// every payload and record, which on a large trash or a stalled mount would
// otherwise freeze the interface so the quit looked broken.
func emptyTrashCmd() tea.Cmd {
	return safeCmd("trash-empty", func() tea.Msg {
		return emptyTrashResultMsg{err: fs.EmptyTrash()}
	})
}

// quit ends the session, closing the watchers the model owns.
func (m Model) quit() (tea.Model, tea.Cmd) {
	if m.themeWatcher != nil {
		m.themeWatcher.Close()
	}
	if m.dirWatcher != nil {
		m.dirWatcher.Close()
	}
	return m, tea.Quit
}
