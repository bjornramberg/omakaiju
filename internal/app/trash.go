package app

import (
	"errors"
	"fmt"
	"os"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// openTrash navigates the active pane to the home trash so the user can look
// at what is in it and put entries back by hand.
//
// Only the home trash is reachable: the fs package does not walk the mount
// table to find per-filesystem trashes, so there is no one directory that
// could stand in for all of them. A trash that does not exist yet is said
// plainly rather than presented as a directory that is not there.
func (m Model) openTrash() (tea.Model, tea.Cmd) {
	return m, openTrashCmd(m.activePane)
}

// trashOpenMsg reports the result of checking the home trash before navigating
// to it. root is set whenever TrashRoot succeeded, including when the trash
// does not exist yet, so the notice can name the path.
type trashOpenMsg struct {
	pane    int
	root    string
	noTrash bool
	err     error
}

// openTrashCmd checks the home trash off the event loop: resolving the root and
// statting it are filesystem work that can stall on a slow mount.
func openTrashCmd(pane int) tea.Cmd {
	return safeCmd("trash-open", func() tea.Msg {
		root, err := fs.TrashRoot()
		if err != nil {
			return trashOpenMsg{pane: pane, err: fmt.Errorf("trash: %w", err)}
		}
		msg := trashOpenMsg{pane: pane, root: root}
		info, err := os.Stat(root)
		if errors.Is(err, os.ErrNotExist) {
			msg.noTrash = true
			return msg
		}
		if err != nil {
			msg.err = fmt.Errorf("trash %s: %w", root, err)
			return msg
		}
		if !info.IsDir() {
			msg.err = fmt.Errorf("trash %s is not a directory", root)
		}
		return msg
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
