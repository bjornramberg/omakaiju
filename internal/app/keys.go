package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"unicode"

	"github.com/bjornramberg/omakaiju/internal/nav"

	tea "charm.land/bubbletea/v2"
)

// keyID is the canonical identity of a key press: the modifiers and the base
// key, e.g. "shift+d", "ctrl+r", "esc".
//
// It is not msg.String(). A terminal delivers a shifted letter as the
// printable character ("D"), so String() hides the shift that the binding
// table is written in, and a lookup for "shift+d" never matches. Keystroke()
// keeps the modifier and reports the base key, so the identity is the same
// whichever way the terminal delivered it.
//
// The text paths keep using String(): a prompt that takes a name has to
// receive the character that was typed, not the key that produced it.
func keyID(msg tea.KeyMsg) string {
	return msg.Key().Keystroke()
}

// printableRune returns the single printable rune a key press carries, and
// whether it carried one at all.
//
// The check is rune-based on purpose. A byte-length test rejects every
// non-ASCII character, and filenames are full of them: a file manager that
// cannot type "café" into its own filter is not much use.
func printableRune(key string) (rune, bool) {
	runes := []rune(key)
	if len(runes) != 1 {
		return 0, false
	}
	if !unicode.IsPrint(runes[0]) {
		return 0, false
	}
	return runes[0], true
}

// printableKeyRune returns the printable rune a key event carries, however the
// terminal chose to describe it, and whether it carried one at all.
//
// The text the terminal delivered comes first: that is the character the user
// typed. The String() path stays as the fallback for events that carry no
// Text, so every key that already worked keeps working. The space bar needs
// the separate check because Key.String hides its printable character behind
// the key's name: it reports "space", not " ", and a prompt that only looked
// at the string silently dropped every space.
func printableKeyRune(msg tea.KeyMsg) (rune, bool) {
	if r, ok := printableRune(msg.Key().Text); ok {
		return r, true
	}
	if r, ok := printableRune(msg.String()); ok {
		return r, true
	}
	if keyID(msg) == "space" {
		return ' ', true
	}
	return 0, false
}

// handleKey dispatches a key press that does not belong to an overlay, input
// prompt, or confirmation. It is the normal-mode key path, except that an open
// context menu claims the keyboard before any of it.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// An open menu owns the keyboard, so it is checked before anything else:
	// the arrow keys belong to its highlight rather than to the file cursor,
	// and every key the menu does not use is swallowed. q in particular must
	// not quit the app out from under a menu the user is aiming at.
	if m.menu != nil {
		return m.handleMenuKeys(msg)
	}

	// A status message reports what just happened, so it stops being
	// current once the user acts. Clearing ahead of dispatching the key
	// means a message produced by this very keypress stays visible until
	// the next one.

	// Errors are not cleared here. A failure the user has not read yet must
	// not disappear under an unrelated keypress; each one is cleared at its
	// own resolution point instead: loadErr when a listing loads, opErr when
	// a new operation starts or a result succeeds, and crashErr never (there
	// is no dismiss key; a recovered crash stays until the session ends).
	m.opResult = ""

	// The same applies to a pending cursor placement: an operation that
	// has not landed yet must not yank the cursor back to the entry it
	// named once the user has already chosen a different one. The keys
	// that set a restore of their own set it after this, so it survives.
	m.clearRestores()

	if m.confirmEmptyTrash {
		return m.handleConfirmEmptyTrash(msg)
	}

	if m.confirmPermanentDelete {
		return m.handleConfirmPermanentDelete(msg)
	}

	if m.confirmDelete {
		return m.handleConfirmDelete(msg)
	}

	if m.confirmPaste {
		return m.handleConfirmPaste(msg)
	}

	if m.confirmExtract {
		return m.handleConfirmExtract(msg)
	}

	if m.fuzzyActive {
		return m.handleFuzzyKeys(msg)
	}

	if m.searchActive {
		return m.handleSearchKeys(msg)
	}

	if m.keyListActive {
		return m.handleKeyListKeys(msg)
	}

	if m.trashActive {
		return m.handleTrashOverlayKeys(msg)
	}

	if m.propertiesActive {
		return m.handlePropertiesKeys(msg)
	}

	if m.bookmarksActive {
		return m.handleBookmarksKeys(msg)
	}

	if m.mountsActive {
		return m.handleMountsKeys(msg)
	}

	if m.mode != inputNone {
		return m.handleInputKeys(msg)
	}

	// An in-flight copy claims esc, but only once the modal prompts above
	// have had their chance.
	if m.copier != nil {
		if keyID(msg) == "esc" {
			return m.cancelCopy()
		}
		return m, nil
	}

	keyStr := keyID(msg)

	// Shift+B toggles the hidden debug pane. It is handled here rather than
	// through nav.Lookup so it never appears in the keybinding table or the
	// help overlay; the README documents it instead. Opening samples once and
	// starts the tick; closing stops both and returns no command.
	if keyStr == "shift+b" {
		m.debugActive = !m.debugActive
		if !m.debugActive {
			return m, nil
		}
		// Sampling stops the world for a frame, so it only happens when the
		// pane will actually be drawn. The tick is kept either way and takes
		// the first sample once the layout has room for the pane.
		if m.debugDrawn() {
			m.debugStats = m.sampleDebugStats()
		}
		return m, debugTickCmd()
	}

	// Handle jump mode: Space was pressed, now waiting for a letter
	if m.jumpActive {
		m.jumpActive = false
		if len(keyStr) == 1 && keyStr[0] >= 'a' && keyStr[0] <= 'z' {
			return m.handleJump(rune(keyStr[0]))
		}
		return m, nil
	}

	// Handle Space to activate jump mode
	if keyStr == "space" {
		m.jumpActive = true
		return m, nil
	}

	// Handle all other keys via nav.Lookup (includes shift+key combos)
	action := nav.Lookup(keyStr)
	switch action {
	case nav.ActionQuit:
		return m.requestQuit()
	case nav.ActionTab:
		m.activePane = 1 - m.activePane
		// The status row belongs to the focused pane, so the focus change
		// takes a row from one pane and gives it to the other.
		m.reconcileScrolls()
		return m, m.updatePreview()
	case nav.ActionStack:
		// The layout falls back to side by side when the terminal is
		// too short for the stacked layout, so the choice can always be
		// made: refusing the key here would leave a user who stacked
		// the panes in a small window unable to unstack them.
		m.panesStacked = !m.panesStacked
		// Stacking halves each pane, so both panes have a different number
		// of rows than they had a moment ago.
		m.reconcileScrolls()
		return m, nil
	case nav.ActionSort:
		return m.cycleSortAction()
	case nav.ActionUp, nav.ActionDown, nav.ActionLeft, nav.ActionRight,
		nav.ActionPageUp, nav.ActionPageDown, nav.ActionHome, nav.ActionEnd:
		return m.handleNavAction(action)
	case nav.ActionPreviewScrollUp:
		m.scrollPreview(-previewScrollRows)
		return m, nil
	case nav.ActionPreviewScrollDown:
		m.scrollPreview(previewScrollRows)
		return m, nil
	case nav.ActionHomeDir:
		return m.gotoHomeDir()
	case nav.ActionBookmarks:
		return m.openBookmarks()
	case nav.ActionMounts:
		return m.openMounts()
	case nav.ActionHistoryBack:
		return m.historyBack()
	case nav.ActionHistoryForward:
		return m.historyForward()
	case nav.ActionEnter:
		return m.openCursorEntry()
	case nav.ActionRefresh:
		// Refresh the listing and the preview: Shift+E is the way to
		// pick up a file another program has changed without moving
		// the cursor off it. The notice names the directory being
		// reloaded so a slow load is acknowledged; its receipt clears it.
		m.opResult = refreshNotice(m.targetPath(m.activePane))
		return m, tea.Batch(
			m.reloadPaneCmd(m.activePane),
			m.updatePreview(),
		)
	case nav.ActionFuzzyFind:
		root := m.rawPath(m.activePane)
		m.fuzzyActive = true
		m.fuzzyInput = ""
		m.fuzzyResults = nil
		m.fuzzyCursor = 0
		// The previous tree is dropped rather than shown while the new
		// walk runs, so results never appear to belong to the wrong root.
		m.fuzzyAllFiles = nil
		m.fuzzyLoading = true
		m.fuzzyRoot = root
		m.fuzzySpinner = 0
		m.fuzzySpinning = false
		m.fuzzyGen++
		// A walk still running from an earlier open is work for a finder
		// that is gone; cancel it before starting the new root's walk.
		m.cancelFuzzy()
		ctx, cancel := context.WithCancel(context.Background())
		m.fuzzyCancel = cancel
		return m, loadFuzzyFilesCmd(ctx, root)
	case nav.ActionSearchContent:
		return m.openSearch()
	case nav.ActionFilter:
		m.mode = inputFilter
		m.inputBuf = ""
		m.setFilter(m.activePane, "")
		m.setCursor(m.activePane, 0)
		return m, m.updatePreview()
	case nav.ActionClear:
		m.setFilter(m.activePane, "")
		m.setCursor(m.activePane, 0)
		return m, m.updatePreview()
	case nav.ActionAdd:
		return m.startAddFile()
	case nav.ActionAddDir:
		return m.startAddDir()
	case nav.ActionRename:
		return m.startRename()
	case nav.ActionCopy:
		return m.handleYank()
	case nav.ActionMark:
		return m.handleMove()
	case nav.ActionMarkAll:
		return m.handleMarkAll()
	case nav.ActionInvertMarks:
		return m.handleInvertMarks()
	case nav.ActionClearMarks:
		return m.handleClearMarks()
	case nav.ActionExtendMarkUp:
		return m.handleExtendMark(-1)
	case nav.ActionExtendMarkDown:
		return m.handleExtendMark(1)
	case nav.ActionPaste:
		return m.handlePaste()
	case nav.ActionDelete:
		return m.handleDelete()
	case nav.ActionOpenTrash:
		return m.openTrash()
	case nav.ActionOpenEditor:
		return m.startOpenEditor()
	case nav.ActionChangePermissions:
		return m.startChangePermissions()
	case nav.ActionProperties:
		return m.startProperties()
	case nav.ActionExtract:
		return m.startExtract()
	case nav.ActionTogglePreview:
		m.previewHidden = !m.previewHidden
		// Turning the preview off means cursor moves stop reading files for
		// it; turning it back on has to gather what was skipped, or show the
		// content that was already gathered.
		return m, m.updatePreview()
	case nav.ActionToggleDotfiles:
		m.toggleDotfiles()
		if m.hideDotfiles {
			m.opResult = "dotfiles hidden"
		} else {
			m.opResult = "dotfiles shown"
		}
		return m, m.updatePreview()
	case nav.ActionGoto:
		m.mode = inputGoto
		m.inputBuf = ""
		m.loadErr = nil
		return m, nil
	case nav.ActionKeyList:
		m.keyListActive = !m.keyListActive
		if m.keyListActive {
			m.keyListQuery = ""
			m.keyListCursor = 0
		}
		return m, nil
	}
	return m, nil
}

// handleJump moves the cursor to the first visible file whose name starts
// with the given letter (case-insensitive). The search starts at the top of
// the listing and takes the first match.
func (m Model) handleJump(c rune) (tea.Model, tea.Cmd) {
	files := m.visibleFiles(m.activePane)
	if len(files) == 0 {
		return m, nil
	}
	target := byte(c)
	if target >= 'a' && target <= 'z' {
		target -= 'a' - 'A' // also match uppercase
	}
	for i, f := range files {
		if len(f.Name) > 0 && (f.Name[0] == byte(c) || f.Name[0] == target) {
			m.setCursor(m.activePane, i)
			return m, m.updatePreview()
		}
	}
	return m, nil
}

// gotoHomeDir takes the active pane to the user's home folder. It is the
// shift+home binding: Home alone already means the first entry, so the
// folder is the shifted form, and the jump is the same beginLoad a goto
// commits — the pane's path commits only when its listing arrives.
func (m Model) gotoHomeDir() (tea.Model, tea.Cmd) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		m.loadErr = fmt.Errorf("home: %w", err)
		return m, nil
	}
	return m, m.beginLoad(m.activePane, home)
}

// pageCursor moves the cursor a page — the number of rows the pane draws —
// in dir's direction, clamped to the listing. It is handleNavAction's page
// step, shared so PgUp/PgDn measure a page the same way however they arrive.
func (m Model) pageCursor(dir int) (tea.Model, tea.Cmd) {
	count := m.visibleCount(m.activePane)
	if count == 0 {
		return m, m.updatePreview()
	}
	cursor := m.rawCursor(m.activePane)
	if cursor == parentCursor && dir < 0 {
		// Already on the ".." row above the first entry: a page up has
		// nowhere further to go, and clamping would drop the cursor onto
		// the first entry for no reason.
		return m, m.updatePreview()
	}
	page := m.listRows(m.activePane)
	if page < 1 {
		page = 1
	}
	next := cursor + dir*page
	if next < 0 {
		next = 0
	}
	if next > count-1 {
		next = count - 1
	}
	m.setCursor(m.activePane, next)
	return m, m.updatePreview()
}

// handleNavAction performs a cursor or directory movement. It is shared by
// normal mode and the filter prompt so the arrows behave identically in both,
// and the prompt stays open while they are used.
func (m Model) handleNavAction(action nav.Action) (tea.Model, tea.Cmd) {
	switch action {
	case nav.ActionPageUp:
		return m.pageCursor(-1)
	case nav.ActionPageDown:
		return m.pageCursor(1)
	case nav.ActionHome:
		if m.visibleCount(m.activePane) > 0 {
			m.setCursor(m.activePane, 0)
		}
		return m, m.updatePreview()
	case nav.ActionEnd:
		if count := m.visibleCount(m.activePane); count > 0 {
			m.setCursor(m.activePane, count-1)
		}
		return m, m.updatePreview()
	case nav.ActionUp:
		cursor := m.rawCursor(m.activePane)
		switch {
		case cursor > 0:
			m.setCursor(m.activePane, cursor-1)
		case cursor == 0 && m.parentPath(m.activePane) != "":
			// The ".." row sits above the listing, so it is the row before
			// the first entry rather than an entry of its own.
			m.setCursor(m.activePane, parentCursor)
		}
		return m, m.updatePreview()
	case nav.ActionDown:
		cursor := m.rawCursor(m.activePane)
		if cursor < len(m.visibleFiles(m.activePane))-1 {
			m.setCursor(m.activePane, cursor+1)
		}
		return m, m.updatePreview()
	case nav.ActionLeft:
		// The left arrow works from targetPath (where the pane is heading),
		// not rawPath: pressing it twice before the first listing lands has to
		// go up two levels, not the same one twice. goToParent — the ".."
		// row's way out, shared with Enter and the double-click — works from
		// the path on screen, because the row names the directory the user is
		// looking at.
		currentPath := m.targetPath(m.activePane)
		parent := filepath.Dir(currentPath)
		if parent != currentPath {
			// Record the directory being left so the parent listing can
			// put the cursor back on it. The name comes from the path,
			// not the current listing, which may have changed since entry.
			m.setRestore(m.activePane, filepath.Base(currentPath))
			return m, m.beginLoad(m.activePane, parent)
		}
		return m, nil
	case nav.ActionRight:
		// Entering a directory is a navigation step, but launching a file is
		// not: that belongs to enter alone, so an arrow press can never
		// unexpectedly hand a file to the desktop handler.
		//
		// The ".." row is not entered: it answers to enter and to a
		// double-click, and to nothing else.
		if m.refuseWhileLoading(m.activePane) {
			return m, nil
		}
		files := m.visibleFiles(m.activePane)
		cursor := m.rawCursor(m.activePane)
		if cursor >= 0 && cursor < len(files) && files[cursor].IsDir {
			return m, m.beginLoad(m.activePane, files[cursor].Path)
		}
		return m, nil
	}
	return m, nil
}
