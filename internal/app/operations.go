package app

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// copierFailures converts the entries a copy or move could not transfer
// into the failures a result reports.
//
// An entry that cannot even start — because the destination is the file
// itself, say — is reported the same way as one that failed halfway or
// whose source vanished mid-batch, so the user sees every entry that did
// not arrive in one place. Per-entry failures no longer stop a batch, so
// this list is the only place they surface.
func copierFailures(copier *fs.Copier) []opFailure {
	if copier == nil {
		return nil
	}
	failures := copier.Failures()
	out := make([]opFailure, 0, len(failures))
	for _, f := range failures {
		out = append(out, opFailure{name: f.Name, path: f.Path, err: f.Err})
	}
	return out
}

// attachMetaWarnings reports the metadata a finished command could not
// carry. The command already ran to completion inside cmd; this only adds
// the warning count to its result and the details to the debug log, so a
// transfer that landed on a filesystem without metadata support says so
// instead of pretending it is exact.
func attachMetaWarnings(cmd tea.Cmd, warns *[]fs.MetaWarning) tea.Cmd {
	if cmd == nil || warns == nil {
		return cmd
	}
	return safeCmd("paste-warnings", func() tea.Msg {
		msg := cmd()
		m, ok := msg.(fileOpMsg)
		if !ok {
			return msg
		}
		m.unkeptMeta = countUnkept(*warns)
		debugLogWarnings("paste", warnErrors(*warns))
		return m
	})
}

// countUnkept counts the distinct destinations that landed without their
// metadata. One entry can warn twice — once for the mode, once for the
// times — but it is still one entry the result reports on.
func countUnkept(warns []fs.MetaWarning) int {
	seen := make(map[string]bool, len(warns))
	for _, w := range warns {
		seen[w.Path] = true
	}
	return len(seen)
}

// warnErrors renders warnings for the debug log, where the full chain is
// kept. The bottom bar only carries the count; this names each entry.
func warnErrors(warns []fs.MetaWarning) []error {
	out := make([]error, 0, len(warns))
	for _, w := range warns {
		out = append(out, fmt.Errorf("%s: %s not kept (%v)", w.Path, w.What, w.Err))
	}
	return out
}

// recordOpResult stores the outcome of a file operation. A failure goes into
// opErr, which the bottom bar shows until a new operation starts or a later
// result succeeds; a success goes into opResult and clears opErr. Both live
// apart from loadErr so neither the pane reload that follows an operation nor
// a later listing failure can erase the other.
func (m *Model) recordOpResult(msg fileOpMsg) {
	m.opResult = ""
	// Any result ends the copy lifecycle, including a copier that never
	// started, so the retry snapshot must not outlive it. The file count was
	// set when the paste was dispatched; a simple copy that took the
	// blocking path reports through here without finishCopy having run.
	m.copyClipboard = nil
	m.copyFiles = 0
	m.copyReplaced = 0
	m.copySource = ""
	if len(msg.failures) > 0 {
		m.restoreSelection(msg)
		m.opErr = errors.New(msg.result())
		return
	}
	m.landAfterRemoval(msg)
	m.opErr = nil
	m.opResult = msg.result()
}

// landAfterRemoval keeps the cursor on the row a deleted or trashed entry
// occupied, so the listing does not jump back to the top. The entry that takes
// its place is selected; at the end of the listing the one before it is.
func (m *Model) landAfterRemoval(msg fileOpMsg) {
	if msg.succeeded != 1 || (msg.verb != "deleted" && msg.verb != "trashed") {
		return
	}
	pane := m.activePane
	files := m.visibleFiles(pane)
	cursor := m.rawCursor(pane)
	if cursor < 0 || cursor >= len(files) {
		// The cursor is not on an entry — it is on the ".." row, say — so
		// there is no row to keep. A panic here would discard the result of
		// an operation that has already happened on disk.
		return
	}
	// The operation's entry is the one that was under the cursor when it
	// started. If the user moved since, find it by name instead.
	if msg.name != "" && files[cursor].Name != msg.name {
		found := -1
		for i, f := range files {
			if f.Name == msg.name {
				found = i
				break
			}
		}
		if found < 0 {
			return
		}
		cursor = found
	}
	if cursor+1 < len(files) {
		m.setRestore(pane, files[cursor+1].Name)
	} else if cursor > 0 {
		m.setRestore(pane, files[cursor-1].Name)
	}
}

// restoreSelection puts back what a failed operation consumed: the marked
// entries it could not move, and the paste selection it used. The work that
// did land stays done; only what failed is offered for another try.
func (m *Model) restoreSelection(msg fileOpMsg) {
	if len(msg.marks) > 0 {
		paths := make([]string, 0, len(msg.failures))
		for _, f := range msg.failures {
			paths = append(paths, f.path)
		}
		m.restoreMarks(msg.marks, paths)
	}
	m.restoreClipboard(msg.clipboard)
}

// restoreMarks puts the marked entries named by paths back into the marked
// set. marks is the snapshot the transfer took, keyed by source path.
//
// The set is copied before it is extended. Model is copied by value on every
// update, but a map is a reference: writing into the model's map in place
// would survive a panic and be visible in the pre-update state Update
// restores.
func (m *Model) restoreMarks(marks map[string]fs.Entry, paths []string) {
	var next map[string]fs.Entry
	for _, path := range paths {
		entry, ok := marks[path]
		if !ok {
			continue
		}
		if next == nil {
			next = cloneMarked(m.marked)
		}
		next[entry.Path] = entry
	}
	if next != nil {
		m.marked = next
	}
}

// cloneMarked returns a marked set that can be changed without touching the
// caller's map.
func cloneMarked(marked map[string]fs.Entry) map[string]fs.Entry {
	out := make(map[string]fs.Entry, len(marked)+1)
	for path, entry := range marked {
		out[path] = entry
	}
	return out
}

// restoreClipboard re-arms a paste selection a transfer consumed. A selection
// the user staged after the transfer was dispatched is left alone.
func (m *Model) restoreClipboard(clipboard *Clipboard) {
	if clipboard != nil && !m.clipboardOn {
		m.clipboard = *clipboard
		m.clipboardOn = true
	}
}

// onParentRow reports whether the pane's cursor is on its ".." row.
//
// The operations that act on a file refuse it: the parent row is the way up,
// not an entry, and it has no index in the listing. Copying it would copy the
// directory the user is already in; deleting it would delete the very
// directory the pane is showing.
func (m Model) onParentRow(pane int) bool {
	return m.rawCursor(pane) == parentCursor
}

func (m Model) handleYank() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	// Marks collected in this pane are staged for the bulk copy instead of
	// the entry under the cursor. Listing order keeps the staged set stable
	// however the marks were made.
	if len(m.marked) > 0 {
		marked := make([]fs.Entry, 0, len(m.marked))
		for _, f := range files {
			if _, ok := m.marked[f.Path]; ok {
				marked = append(marked, f)
			}
		}
		if len(marked) > 0 {
			m.clipboard = Clipboard{
				Action: "copy",
				Files:  marked,
				Source: m.rawPath(m.activePane),
			}
			m.clipboardOn = true
			m.opResult = fmt.Sprintf("yanked %d files", len(marked))
			return m, nil
		}
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be copied"
		return m, nil
	}
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	m.clipboard = Clipboard{
		Action: "copy",
		Files:  []fs.Entry{files[cursor]},
		Source: m.rawPath(m.activePane),
	}
	m.clipboardOn = true
	m.opResult = "yanked " + files[cursor].Name
	return m, nil
}

// handleMove toggles the cursor entry in the marked set. Pressing m again on
// an already-marked entry unmarks it, so several files or folders can be staged
// before moving them into the pane under the cursor with Shift+V.
func (m Model) handleMove() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be marked"
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}

	entry := files[cursor]
	// Copy the set before changing it. Model is copied by value, but the map
	// is shared with the state Update would restore after a panic, so an
	// in-place mark or unmark would leak out of a failed update.
	m.marked = cloneMarked(m.marked)

	if _, exists := m.marked[entry.Path]; exists {
		delete(m.marked, entry.Path)
		m.opResult = fmt.Sprintf("unmarked %s (%d)", entry.Name, len(m.marked))
		// The status row names the marked set, so marking and unmarking
		// change how many rows the pane has for its listing.
		m.reconcileScroll(m.activePane)
		return m, nil
	}

	m.marked[entry.Path] = entry
	m.opResult = fmt.Sprintf("marked %s (%d)", entry.Name, len(m.marked))
	m.reconcileScroll(m.activePane)
	return m, nil
}

// handleMarkAll marks every visible entry in the active pane. Entries
// already marked from another directory or pane are left alone: the action
// acts on the rows this pane is showing.
func (m Model) handleMarkAll() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	if len(files) == 0 {
		return m, nil
	}
	next := cloneMarked(m.marked)
	added := 0
	for _, entry := range files {
		if _, exists := next[entry.Path]; !exists {
			next[entry.Path] = entry
			added++
		}
	}
	if added == 0 {
		m.opResult = fmt.Sprintf("marked %d entries (%d)", len(files), len(m.marked))
		return m, nil
	}
	m.marked = next
	m.opResult = fmt.Sprintf("marked %d entries (%d)", added, len(m.marked))
	// The status row names the marked set, so marking changes how many rows
	// the pane has for its listing.
	m.reconcileScroll(m.activePane)
	return m, nil
}

// handleInvertMarks flips the marked state of every visible entry in the
// active pane. Marks outside the current listing are untouched.
func (m Model) handleInvertMarks() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	if len(files) == 0 {
		return m, nil
	}
	next := cloneMarked(m.marked)
	for _, entry := range files {
		if _, exists := next[entry.Path]; exists {
			delete(next, entry.Path)
		} else {
			next[entry.Path] = entry
		}
	}
	m.marked = next
	m.opResult = fmt.Sprintf("inverted marks (%d)", len(m.marked))
	m.reconcileScroll(m.activePane)
	return m, nil
}

// handleClearMarks removes the marks from every visible entry in the active
// pane. Marks belonging to entries not in the current listing stay staged.
func (m Model) handleClearMarks() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	if len(files) == 0 {
		return m, nil
	}
	next := cloneMarked(m.marked)
	cleared := 0
	for _, entry := range files {
		if _, exists := next[entry.Path]; exists {
			delete(next, entry.Path)
			cleared++
		}
	}
	if cleared == 0 {
		m.opResult = fmt.Sprintf("cleared 0 marks (%d)", len(m.marked))
		return m, nil
	}
	m.marked = next
	m.opResult = fmt.Sprintf("cleared %d marks (%d)", cleared, len(m.marked))
	m.reconcileScroll(m.activePane)
	return m, nil
}

// handleExtendMark moves the cursor one row in dir and marks the row it
// entered, for Shift+Up/Shift+Down. Moving back over a row it already marked
// leaves the mark in place: the binding extends the set, it does not unmark.
func (m Model) handleExtendMark(dir int) (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	if len(files) == 0 {
		return m, nil
	}
	cursor := m.rawCursor(m.activePane)
	next := cursor
	switch {
	case cursor == parentCursor:
		if dir < 0 {
			return m, nil
		}
		next = 0
	case cursor < 0 || cursor >= len(files):
		return m, nil
	default:
		next = cursor + dir
		if next < 0 {
			if m.parentPath(m.activePane) != "" {
				m.setCursor(m.activePane, parentCursor)
				return m, m.updatePreview()
			}
			return m, nil
		}
		if next >= len(files) {
			return m, nil
		}
	}

	entry := files[next]
	m.setCursor(m.activePane, next)
	if _, exists := m.marked[entry.Path]; !exists {
		m.marked = cloneMarked(m.marked)
		m.marked[entry.Path] = entry
		m.reconcileScroll(m.activePane)
		m.opResult = fmt.Sprintf("marked %s (%d)", entry.Name, len(m.marked))
	}
	return m, m.updatePreview()
}

func (m Model) handleDelete() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be deleted"
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	m.confirmDelete = true
	m.deleteTargets = m.deleteTargetsFor(files[cursor])
	return m, nil
}

// deleteTargetsFor resolves what a delete acts on. An unmarked cursor entry
// is deleted alone, however much else is marked: the marks were made for a
// move, and deleting entries the cursor is not on in silence would remove
// things the prompt never named as the target. A marked cursor entry stands
// for the whole marked set in this pane's listing — the entries the status
// row counts — so marking several and pressing delete removes them all, as
// marking several and pasting moves them all.
func (m Model) deleteTargetsFor(cursor fs.Entry) []fs.Entry {
	if _, marked := m.marked[cursor.Path]; !marked {
		return []fs.Entry{cursor}
	}
	var targets []fs.Entry
	for _, f := range m.visibleFiles(m.activePane) {
		if _, ok := m.marked[f.Path]; ok {
			targets = append(targets, f)
		}
	}
	return targets
}

// takeDeleteTargets consumes the marked entries among targets: it returns
// the snapshot a failed entry is restored from (see restoreSelection) and
// clears those entries from the marked set, so a deleted entry does not stay
// marked as a ghost the next delete would aim at. The set is copied before
// entries are removed from it, for the same crash-recovery reason
// restoreMarks copies before extending.
func (m *Model) takeDeleteTargets(targets []fs.Entry) map[string]fs.Entry {
	var marks map[string]fs.Entry
	for _, e := range targets {
		if entry, ok := m.marked[e.Path]; ok {
			if marks == nil {
				marks = make(map[string]fs.Entry, len(targets))
			}
			marks[e.Path] = entry
		}
	}
	if marks == nil {
		return nil
	}
	next := cloneMarked(m.marked)
	for path := range marks {
		delete(next, path)
	}
	m.marked = next
	return marks
}

// anyDir reports whether any entry is a directory, so a permanent-delete
// question about several entries can say everything in them goes.
func anyDir(entries []fs.Entry) bool {
	for _, e := range entries {
		if e.IsDir {
			return true
		}
	}
	return false
}

// deleteProgress is the in-flight notice for a delete dispatch: the entry's
// name for one, the marked count for several, so the notice names what is
// being acted on either way.
func deleteProgress(verb string, targets []fs.Entry) string {
	if len(targets) == 1 {
		return verb + " " + filepath.Base(targets[0].Path) + "..."
	}
	return fmt.Sprintf("%s %d marked entries...", verb, len(targets))
}

// openCursorEntry opens what the active pane's cursor is on: the ".." row goes
// up a level, a directory is entered, and a file is handed to the desktop.
//
// It is the body the enter key has always run, lifted out so the context
// menu's Open item runs the same thing. Two implementations of "open the
// entry under the cursor" is how a menu and a key come to disagree about
// whether the parent row is an entry, or about what a file is opened with.
func (m Model) openCursorEntry() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		return m.goToParent(m.activePane)
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor >= 0 && cursor < len(files) && files[cursor].IsDir {
		return m, m.beginLoad(m.activePane, files[cursor].Path)
	}
	if cursor >= 0 && cursor < len(files) {
		return m.startOpen(files[cursor])
	}
	return m, nil
}

// startOpen hands a file to the desktop handler. Starting the open clears any
// previous operation error; the open's own result arrives as openMsg.
func (m Model) startOpen(entry fs.Entry) (tea.Model, tea.Cmd) {
	m.opErr = nil
	return m, openCmd(entry.Path, entry.Name)
}

// canOpenWith reports whether entry is something a terminal editor or pager
// can be pointed at. Directories are navigated, not edited; a symlink is
// allowed because its target is what the program will open. Devices, FIFOs and
// sockets are refused for the same reason preview and copy refuse them: a
// program reading them can block forever.
func canOpenWith(entry fs.Entry) bool {
	if entry.IsDir {
		return false
	}
	return entry.Mode.IsRegular() || entry.IsLink
}

// startOpenEditor opens the cursor entry in the user's terminal editor.
func (m Model) startOpenEditor() (tea.Model, tea.Cmd) {
	return m.startInteractive("editor", "edited")
}

// startOpenPager opens the cursor entry in the user's terminal pager.
func (m Model) startOpenPager() (tea.Model, tea.Cmd) {
	return m.startInteractive("pager", "viewed")
}

// startInteractive is the shared body of Open in editor and Open in pager.
// Resolution happens here, before the terminal is handed over, so a missing
// editor or pager is reported in the bottom bar instead of surfacing as an
// exec failure after the screen has already blanked.
func (m Model) startInteractive(tool, verb string) (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	article := "a"
	if tool == "editor" {
		article = "an"
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be opened in " + article + " " + tool
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	entry := files[cursor]
	if !canOpenWith(entry) {
		m.opResult = "only regular files can be opened in " + article + " " + tool
		return m, nil
	}

	var (
		name string
		args []string
		ok   bool
	)
	if tool == "editor" {
		name, args, ok = fs.EditorCommand()
		if !ok {
			m.opErr = errors.New("no editor: set VISUAL or EDITOR, and neither vi nor nano is on PATH")
			m.opResult = ""
			return m, nil
		}
	} else {
		name, args, ok = fs.PagerCommand()
		if !ok {
			m.opErr = errors.New("no pager: set PAGER, and neither less nor more is on PATH")
			m.opResult = ""
			return m, nil
		}
	}

	m.opErr = nil
	m.opResult = ""
	return m, interactiveCmd(tool, verb, name, args, entry.Path, entry.Name)
}

// startProperties gathers the cursor entry's metadata and opens the modal
// properties overlay. The snapshot is taken here so the panel does not stat
// the path again on every frame.
func (m Model) startProperties() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be inspected"
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	props, err := fs.Properties(files[cursor].Path)
	if err != nil {
		m.opErr = err
		m.opResult = ""
		return m, nil
	}
	m.opErr = nil
	m.opResult = ""
	m.properties = props
	m.propertiesActive = true
	return m, nil
}

// startChangePermissions opens the permissions prompt on the cursor entry, or
// on the marked set when the cursor is one of the marked entries, the same
// target rule the delete prompt uses.
func (m Model) startChangePermissions() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be changed"
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	entry := files[cursor]
	m.chmodTargets = m.deleteTargetsFor(entry)
	m.mode = inputChmod
	m.inputBuf = fs.OctalMode(entry.Mode)
	return m, nil
}

// startCreateSymlink opens the symlink prompt on the cursor entry. The link is
// created in the entry's own directory, with a default name beside it; the
// prompt edits the basename and the target is the entry's absolute path, so
// the link keeps working from wherever it is moved.
func (m Model) startCreateSymlink() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be linked"
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	entry := files[cursor]
	m.symlinkTarget = entry.Path
	m.mode = inputSymlink
	m.inputBuf = entry.Name + ".link"
	return m, nil
}

// startRename opens the rename prompt on the entry under the cursor.
//
// The ".." row is refused here rather than in the caller: it is the way up,
// not a directory on disk, and renaming it would mean renaming the parent —
// a different operation on a directory the pane is not showing. Keeping the
// refusal beside the prompt is what makes both the rename key and the menu's
// Rename item safe without either of them repeating the rule.
func (m Model) startRename() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		if cursor == parentCursor {
			m.opResult = "the parent directory cannot be renamed"
		}
		return m, nil
	}
	m.mode = inputRename
	m.inputBuf = files[cursor].Name
	m.renameTarget = files[cursor].Path
	return m, nil
}

// startAddFile opens the empty-name prompt that creates a file in the active
// pane's directory. It is the body the new-file key runs, shared with the
// menu so the prompt is reached the same way from either.
func (m Model) startAddFile() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	m.mode = inputAdd
	m.inputBuf = ""
	return m, nil
}

// startAddDir opens the prompt that creates a directory in the active pane's
// directory, shared with the menu's New directory item.
func (m Model) startAddDir() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	m.mode = inputAddDir
	m.inputBuf = ""
	return m, nil
}

// cycleSortAction advances the active pane to its next sort mode and reports
// it. The reorder and the status message are one action, so the sort key and
// the menu's Sort item cannot sort one way and report another.
func (m Model) cycleSortAction() (tea.Model, tea.Cmd) {
	mode := m.cycleSort(m.activePane)
	m.opResult = "sort: " + mode.Label()
	return m, m.updatePreview()
}

func (m Model) handleConfirmDelete(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch keyID(msg) {
	// Trash is the safe choice, so it is the one that also answers to the
	// keys people reach for out of habit. Enter is deliberately not one of
	// them: a key pressed to dismiss an unread question must not delete.
	case "t", "T", "y", "Y":
		m.confirmDelete = false
		targets := m.deleteTargets
		m.deleteTargets = nil
		marks := m.takeDeleteTargets(targets)
		m.opErr = nil
		m.opResult = deleteProgress("trashing", targets)
		return m, trashCmd(targets, marks)
	case "p", "P", "f", "F", "d", "D":
		// Permanent deletion is never one keypress. This opens the question
		// that says exactly what will go; the next answer decides.
		m.confirmDelete = false
		m.confirmPermanentDelete = true
		m.permanentTargets = m.deleteTargets
		m.deleteTargets = nil
		m.opResult = ""
		return m, nil
	case "n", "N", "esc", "enter":
		m.confirmDelete = false
		m.deleteTargets = nil
		m.opResult = "cancelled"
		return m, nil
	}
	return m, nil
}

// handleConfirmPermanentDelete answers the second, explicit question about a
// permanent deletion. Only an affirmative answer deletes; Enter is the safe
// answer, not a shortcut to the destructive one.
func (m Model) handleConfirmPermanentDelete(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch keyID(msg) {
	case "y", "Y", "p", "P", "f", "F", "d", "D":
		m.confirmPermanentDelete = false
		targets := m.permanentTargets
		m.permanentTargets = nil
		marks := m.takeDeleteTargets(targets)
		m.opErr = nil
		m.opResult = deleteProgress("deleting", targets)
		return m, deleteCmd(targets, marks)
	case "n", "N", "esc", "enter":
		m.confirmPermanentDelete = false
		m.permanentTargets = nil
		m.opResult = "cancelled"
		return m, nil
	}
	return m, nil
}
