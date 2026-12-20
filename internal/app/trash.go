package app

import (
	"fmt"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// trashRow is one drawable row of the trash overlay. A normal row wraps a
// trash entry with the collection it belongs to; a collection that could not
// be listed contributes one error row instead, which restore skips.
type trashRow struct {
	Root          string
	Home          bool
	Entry         fs.TrashEntry
	CollectionErr error
}

// listAllTrashes and emptyAllTrashes are package seams so overlay tests can
// exercise per-filesystem collections without touching the host's mounts.
var (
	listAllTrashes  = fs.ListAllTrashes
	emptyAllTrashes = fs.EmptyAllTrashes
)

// mergeTrashCollections builds the overlay's rows: the home entries first
// (labelled home), then each per-filesystem collection under its root in
// discovery order. A collection with Err contributes one error row whose root
// and reason are shown, and which restore skips.
func mergeTrashCollections(homeRoot string, home []fs.TrashEntry, collections []fs.TrashCollection) []trashRow {
	rows := make([]trashRow, 0, len(home))
	for _, entry := range home {
		rows = append(rows, trashRow{Root: homeRoot, Home: true, Entry: entry})
	}
	for _, collection := range collections {
		if homeRoot != "" && collection.Root == homeRoot {
			continue
		}
		if collection.Err != nil {
			rows = append(rows, trashRow{Root: collection.Root, CollectionErr: collection.Err})
			continue
		}
		for _, entry := range collection.Entries {
			rows = append(rows, trashRow{Root: collection.Root, Entry: entry})
		}
	}
	return rows
}

// trashRowsFromMsg applies a listing receipt, including a mount-table error
// as its own error row so the home trash stays visible beside it.
func trashRowsFromMsg(msg trashListMsg) []trashRow {
	collections := msg.collections
	if msg.collectionsErr != nil {
		next := make([]fs.TrashCollection, 0, len(collections)+1)
		next = append(next, collections...)
		next = append(next, fs.TrashCollection{Err: msg.collectionsErr})
		collections = next
	}
	return mergeTrashCollections(msg.root, msg.entries, collections)
}

// openTrash opens the modal trash overlay and starts reading the home trash
// plus every per-filesystem trash discovered from the mount table. The listing
// is filesystem work that can stall on a slow mount, so it runs in a command;
// the overlay shows a loading state until the receipt lands.
func (m Model) openTrash() (tea.Model, tea.Cmd) {
	m.trashActive = true
	m.trashEntries = nil
	m.trashCursor = 0
	m.trashLoading = true
	m.trashConfirmEmpty = false
	m.trashOtherRoots = 0
	m.trashGen++
	return m, trashListCmd(m.trashGen)
}

// trashListMsg reports the trash listing the overlay shows: the home trash
// plus every per-filesystem trash found from the mount table. gen identifies
// the listing run so a result that lands after the overlay closed or a newer
// reload is dropped.
type trashListMsg struct {
	gen            int
	root           string
	entries        []fs.TrashEntry
	collections    []fs.TrashCollection
	collectionsErr error
	err            error
}

// trashListCmd resolves the home trash root, lists its entries and lists every
// per-filesystem trash off the event loop. Reading info files and checking
// payloads are disk work that must not block Update.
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
		collections, collectionsErr := listAllTrashes()
		return trashListMsg{
			gen:            gen,
			root:           root,
			entries:        entries,
			collections:    collections,
			collectionsErr: collectionsErr,
		}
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

// trashEmptyResultMsg reports the outcome of emptying the home trash and the
// per-filesystem trashes from the overlay. Unlike the quit-time receipt it
// never ends the session.
type trashEmptyResultMsg struct {
	homeErr   error
	others    []fs.TrashEmptyResult
	othersErr error
}

// trashEmptyCmd empties the home trash and every per-filesystem trash off the
// event loop for the overlay, in one command so the result is one receipt.
func trashEmptyCmd() tea.Cmd {
	return safeCmd("trash-empty-overlay", func() tea.Msg {
		homeErr := fs.EmptyTrash()
		others, othersErr := emptyAllTrashes()
		return trashEmptyResultMsg{homeErr: homeErr, others: others, othersErr: othersErr}
	})
}

// trashEmptyOutcome reduces an empty receipt to the result line or the error
// shown in the overlay. The home-only case keeps its original wording.
func trashEmptyOutcome(msg trashEmptyResultMsg) (string, error) {
	if len(msg.others) == 0 && msg.othersErr == nil {
		if msg.homeErr != nil {
			return "", fmt.Errorf("empty trash: %w", msg.homeErr)
		}
		return "trash emptied", nil
	}

	successes := 0
	var failures []string
	if msg.homeErr != nil {
		failures = append(failures, fmt.Sprintf("home (%s)", readableOpError(msg.homeErr)))
	} else {
		successes++
	}
	for _, result := range msg.others {
		if result.Err != nil {
			failures = append(failures, fmt.Sprintf("%s (%s)", result.Root, readableOpError(result.Err)))
			continue
		}
		successes++
	}
	if msg.othersErr != nil {
		failures = append(failures, fmt.Sprintf("mounts (%s)", readableOpError(msg.othersErr)))
	}
	if len(failures) > 0 {
		return "", fmt.Errorf("empty trash: emptied %d, failed %d: %s", successes, len(failures), strings.Join(failures, ", "))
	}
	return fmt.Sprintf("emptied %d trashes", successes), nil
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
