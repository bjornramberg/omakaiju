package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// pastePlan is a clipboard paste held at the point where one or more
// destination names are taken. It keeps the selection exactly as staged, so
// cancelling leaves the clipboard armed for another try.
type pastePlan struct {
	clipboard Clipboard
	target    string
	// pane is the pane whose cursor the copy lands under when it finishes.
	// It is the pane the paste started in, kept here so the answer and the
	// background check restore the cursor in the pane that asked.
	pane      int
	conflicts []string
	skipped   int
}

// handlePaste drops everything into the active pane's current directory — the
// pane the user is looking at is where a paste belongs, wherever the copy was
// started. Tabbing to the other pane and pasting therefore targets that pane,
// and pasting after navigating inside the copying pane gains a fresh copy
// there. Marks outweigh the y-staged file.
//
// A destination name that is already taken is not replaced silently. The user
// is asked whether to overwrite, skip, or keep both, and the clipboard stays
// armed until that question is answered.
//
// Whatever lands is named as the target pane's next cursor position, so the
// reload that follows the operation puts the cursor on the new file rather than
// back at the top of the listing.
func (m Model) handlePaste() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.copier != nil {
		what := "copy"
		if m.copier.IsMove() {
			what = "move"
		}
		m.opResult = what + " in progress"
		return m, nil
	}
	if len(m.marked) > 0 {
		return m.pasteMarks()
	}
	if !m.clipboardOn {
		return m, nil
	}

	targetPath := m.rawPath(m.activePane)

	// Every paste the interface stages today is a copy. The move form is the
	// marked set above; it refuses an existing destination rather than
	// replacing it.
	if m.clipboard.Action != "copy" {
		return m, nil
	}

	for _, file := range m.clipboard.Files {
		dst := filepath.Join(targetPath, file.Name)
		if filepath.Clean(dst) == filepath.Clean(file.Path) {
			m.opErr = nil
			m.opResult = "already in this directory" + sourceSuffix(pasteSourceClipboard)
			return m, nil
		}
	}

	// Looking for a destination name already taken is disk work (Lstat and
	// SameFile), so it runs in a command; the receipt shows the question or
	// starts the copy once the answer is known.
	return m, pasteConflictsCmd(m.clipboard, targetPath, m.activePane)
}

// pasteConflictsMsg reports the destination names a staged paste would land
// on top of. The receipt either asks the overwrite question or starts the
// copy. The staged clipboard, target and pane travel with it so the decision
// is made for the paste that asked, not for whatever is staged when it lands.
type pasteConflictsMsg struct {
	clipboard Clipboard
	target    string
	pane      int
	conflicts []string
}

// pasteConflictsCmd checks for destination conflicts off the event loop.
func pasteConflictsCmd(clipboard Clipboard, targetPath string, pane int) tea.Cmd {
	return safeCmd("paste-conflicts", func() tea.Msg {
		return pasteConflictsMsg{
			clipboard: clipboard,
			target:    targetPath,
			pane:      pane,
			conflicts: pasteConflicts(clipboard.Files, targetPath),
		}
	})
}

// applyPasteConflicts handles the conflict check's receipt. A taken name asks
// the overwrite question with the clipboard still armed; a free destination
// starts the copy.
func (m Model) applyPasteConflicts(msg pasteConflictsMsg) (tea.Model, tea.Cmd) {
	if len(msg.conflicts) > 0 {
		m.pastePlan = &pastePlan{
			clipboard: msg.clipboard,
			target:    msg.target,
			pane:      msg.pane,
			conflicts: msg.conflicts,
		}
		m.confirmPaste = true
		m.opResult = ""
		return m, nil
	}
	return m.startClipboardCopy(msg.clipboard.Files, msg.target, msg.pane, 0, 0)
}

// pasteConflictQuestion names the choice without pretending the answer is
// obvious. A single name is worth showing; several are counted.
func pasteConflictQuestion(plan *pastePlan) string {
	if plan == nil || len(plan.conflicts) == 0 {
		return "Replace existing files?"
	}
	if len(plan.conflicts) == 1 {
		return "Replace " + plan.conflicts[0] + "?"
	}
	return fmt.Sprintf("Replace %d existing items?", len(plan.conflicts))
}

// pasteConflicts returns the destination names a paste would land on top of.
// It is deliberately about the top-level entries: choosing overwrite for a
// directory accepts the merge into what is already there, and the question
// names that directory.
func pasteConflicts(files []fs.Entry, target string) []string {
	var conflicts []string
	for _, file := range files {
		dst := filepath.Join(target, file.Name)
		// Two paths for one file are not a replacement question: copying an
		// entry onto itself has to be refused by the copy, not "overwritten".
		if same, err := fs.SameFile(file.Path, dst); err == nil && same {
			continue
		}
		if _, err := os.Lstat(dst); err == nil || !os.IsNotExist(err) {
			conflicts = append(conflicts, file.Name)
		}
	}
	return conflicts
}

// startClipboardCopy dispatches a staged copy after the destination question,
// if any, has been answered. files is the selection that will actually run;
// skipped and replaced describe what the chosen answer left out or replaced.
func (m Model) startClipboardCopy(files []fs.Entry, targetPath string, pane, skipped, replaced int) (tea.Model, tea.Cmd) {
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name)
	}

	// Snapshot the selection before disarming it: a failure re-arms this
	// exact paste so the user can retry.
	clipboard := m.clipboard
	clipboard.Files = files
	m.clipboardOn = false
	m.copyClipboard = &clipboard
	m.copyFiles = len(files)
	m.copySkipped = skipped
	m.copyReplaced = replaced
	m.copySource = pasteSourceClipboard
	m.copyGen++
	m.restoreLanded(pane, names)
	m.opErr = nil
	m.opResult = fmt.Sprintf("copying %d file(s)...", len(names))
	return m, pasteCopyCmd(files, targetPath, m.copyGen, &clipboard, skipped, replaced)
}

// handleConfirmPaste answers the question about a destination name that is
// already taken. The safe answer is the default: Enter and Esc cancel, leaving
// the clipboard armed.
func (m Model) handleConfirmPaste(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	plan := m.pastePlan
	if plan == nil {
		m.confirmPaste = false
		return m, nil
	}

	switch keyID(msg) {
	case "o", "O":
		m.closePastePrompt()
		return m.startClipboardCopy(plan.clipboard.Files, plan.target, plan.pane, plan.skipped, len(plan.conflicts))
	case "s", "S":
		files := withoutPasteConflicts(plan.clipboard.Files, plan.conflicts)
		m.closePastePrompt()
		if len(files) == 0 {
			m.opErr = nil
			m.opResult = fmt.Sprintf("skipped %d existing file(s)", len(plan.conflicts)) + sourceSuffix(pasteSourceClipboard)
			return m, nil
		}
		return m.startClipboardCopy(files, plan.target, plan.pane, plan.skipped+len(plan.conflicts), 0)
	case "k", "K":
		m.closePastePrompt()
		return m, keepBothCmd(plan)
	case "n", "N", "esc", "enter":
		m.closePastePrompt()
		m.opResult = "paste cancelled" + sourceSuffix(pasteSourceClipboard)
		return m, nil
	}
	return m, nil
}

// closePastePrompt drops the pending question without touching the clipboard.
func (m *Model) closePastePrompt() {
	m.confirmPaste = false
	m.pastePlan = nil
}

// withoutPasteConflicts removes the entries the user chose to skip.
func withoutPasteConflicts(files []fs.Entry, conflicts []string) []fs.Entry {
	if len(conflicts) == 0 {
		return files
	}
	skip := make(map[string]bool, len(conflicts))
	for _, name := range conflicts {
		skip[name] = true
	}
	kept := make([]fs.Entry, 0, len(files))
	for _, file := range files {
		if !skip[file.Name] {
			kept = append(kept, file)
		}
	}
	return kept
}

// keepBothReadyMsg reports the free names chosen for a keep-both paste. The
// receipt starts the copy with them, or the plan could not reach a name check
// without blocking the event loop.
type keepBothReadyMsg struct {
	clipboard Clipboard
	pane      int
	skipped   int
	items     []opItem
	landed    []string
}

// keepBothCmd picks a free destination name for each entry off the event loop:
// uniqueDestination stats candidate names, which can block on a slow mount.
func keepBothCmd(plan *pastePlan) tea.Cmd {
	clipboard := plan.clipboard
	target := plan.target
	pane := plan.pane
	skipped := plan.skipped
	return safeCmd("paste-keep-both", func() tea.Msg {
		files := clipboard.Files
		items := make([]opItem, 0, len(files))
		landed := make([]string, 0, len(files))
		for _, file := range files {
			dst := uniqueDestination(filepath.Join(target, file.Name), file.IsDir)
			name := filepath.Base(dst)
			items = append(items, opItem{name: name, src: file.Path, dst: dst})
			landed = append(landed, name)
		}
		return keepBothReadyMsg{clipboard: clipboard, pane: pane, skipped: skipped, items: items, landed: landed}
	})
}

// startKeepBothCopy starts the copy once the free names have been chosen. The
// new names are known before the copy runs so the cursor can land on them, and
// the copy itself checks the disk again as it writes.
func (m Model) startKeepBothCopy(msg keepBothReadyMsg) (tea.Model, tea.Cmd) {
	clipboard := msg.clipboard
	m.clipboardOn = false
	m.copyClipboard = &clipboard
	m.copyFiles = len(msg.items)
	m.copySkipped = msg.skipped
	m.copyReplaced = 0
	m.copySource = pasteSourceClipboard
	m.copyGen++
	m.restoreLanded(msg.pane, msg.landed)
	m.opErr = nil
	m.opResult = fmt.Sprintf("copying %d file(s)...", len(msg.items))

	var warns []fs.MetaWarning
	// NoReplace: the destination name was chosen as free, but a file that
	// appears under it before the copy commits must fail this entry, not be
	// silently overwritten — keep-both promised to preserve what is there.
	op := func(src, dst string) error { return fs.CopyRecursiveNoReplace(src, dst, &warns) }
	return m, attachMetaWarnings(batchOpCmd("pasted", pasteSourceClipboard, msg.items, msg.skipped, nil, &clipboard, op), &warns)
}

// uniqueDestination returns path when it is free, or the first free
// "name (1).ext" variant beside it. Keep both is meant to preserve the entry
// that is already there. The name it hands back was free when chosen;
// whether it stays free is enforced by the copy itself
// (CopyRecursiveNoReplace refuses to replace), so a name taken in between
// fails that entry instead of being overwritten.
func uniqueDestination(path string, isDir bool) string {
	if _, err := os.Lstat(path); err != nil {
		return path
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	stem, ext := base, ""
	if !isDir {
		ext = filepath.Ext(base)
		stem = strings.TrimSuffix(base, ext)
	}
	for i := 1; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Lstat(candidate); err != nil {
			return candidate
		}
	}
}

// pasteMarks moves the marked set into the active pane's current directory.
// Entries that vanished from disk, or that already sit in the destination,
// are skipped so a stale mark cannot fail the whole batch. The pane is left
// pointing at one of the entries that arrived, not at the top of the listing.
//
// A paste with nothing to move keeps the marks. They are still staged, so
// tabbing to the destination and pasting there has to work; clearing them
// made the two-step move the clipboard also supports impossible for marks.
func (m Model) pasteMarks() (tea.Model, tea.Cmd) {
	targetPath := m.rawPath(m.activePane)
	// Snapshot the marked set before the command runs: the map belongs to
	// the model, and the check below reads it in a command goroutine.
	marked := cloneMarked(m.marked)
	return m, pasteMarksCmd(targetPath, m.activePane, marked)
}

// pasteMarksReadyMsg carries the entries a marked paste will actually move
// after the existence check has run. The receipt either reports that nothing
// was movable or starts the batch move.
type pasteMarksReadyMsg struct {
	pane        int
	target      string
	items       []opItem
	landed      []string
	srcs        []string
	marks       map[string]fs.Entry
	skipped     int
	alreadyHere int
	missing     int
}

// pasteMarksCmd checks the marked entries off the event loop. Entries that
// vanished from disk, or that already sit in the destination, are skipped so a
// stale mark cannot fail the whole batch.
func pasteMarksCmd(targetPath string, pane int, marked map[string]fs.Entry) tea.Cmd {
	return safeCmd("paste-marks", func() tea.Msg {
		var items []opItem
		var landed []string
		var srcs []string
		marks := make(map[string]fs.Entry, len(marked))
		skipped := 0
		alreadyHere := 0
		missing := 0
		for _, entry := range marked {
			if _, err := os.Stat(entry.Path); err != nil {
				skipped++
				missing++
				continue
			}
			dst := filepath.Join(targetPath, entry.Name)
			if filepath.Clean(dst) == filepath.Clean(entry.Path) {
				skipped++
				alreadyHere++
				continue
			}
			items = append(items, opItem{name: entry.Name, src: entry.Path, dst: dst})
			srcs = append(srcs, entry.Path)
			landed = append(landed, entry.Name)
			marks[entry.Path] = entry
		}
		return pasteMarksReadyMsg{
			pane:        pane,
			target:      targetPath,
			items:       items,
			landed:      landed,
			srcs:        srcs,
			marks:       marks,
			skipped:     skipped,
			alreadyHere: alreadyHere,
			missing:     missing,
		}
	})
}

// applyPasteMarks handles the marked-paste check's receipt.
func (m Model) applyPasteMarks(msg pasteMarksReadyMsg) (tea.Model, tea.Cmd) {
	if len(msg.items) == 0 {
		// Nothing was consumed, so nothing is cleared. Saying the entries
		// are already here matches the clipboard path, which keeps its
		// selection in the same case.
		m.opErr = nil
		if msg.alreadyHere > 0 && msg.missing == 0 {
			m.opResult = "already in this directory" + sourceSuffix(pasteSourceMarks)
		} else {
			m.opResult = "nothing to move" + sourceSuffix(pasteSourceMarks)
		}
		return m, nil
	}

	m.marked = nil
	m.restoreLanded(msg.pane, msg.landed)

	// The moves have not run yet, so report that they are starting rather
	// than claiming they are done. The final count comes back in the batch
	// result once every move has actually been attempted. The marks ride
	// along so a move that fails can be put back for another try.
	m.opErr = nil
	m.opResult = fmt.Sprintf("moving %d file(s)...", len(msg.items))
	m.copyMarks = msg.marks
	m.copySkipped = msg.skipped
	m.copySource = pasteSourceMarks
	m.copyGen++
	return m, startMoveCmd(msg.srcs, msg.target, m.copyGen, msg.marks, msg.skipped, pasteSourceMarks)
}
