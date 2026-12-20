package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/nav"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

func (m Model) rawFiles(pane int) []fs.Entry {
	if pane == 0 {
		return m.leftFiles
	}
	return m.rightFiles
}

func (m Model) rawCursor(pane int) int {
	if pane == 0 {
		return m.leftCursor
	}
	return m.rightCursor
}

// rawScroll is the index of the first row the pane draws, without keeping the
// cursor inside it. It is the same shape as rawCursor so the reconciled
// accessors have a place to read the unadjusted state from.
func (m Model) rawScroll(pane int) int {
	if pane == 0 {
		return m.leftScroll
	}
	return m.rightScroll
}

func (m *Model) setScroll(pane, scroll int) {
	if pane == 0 {
		m.leftScroll = scroll
	} else {
		m.rightScroll = scroll
	}
}

func (m Model) rawPath(pane int) string {
	if pane == 0 {
		return m.leftPath
	}
	return m.rightPath
}

func (m *Model) setPath(pane int, path string) {
	if pane == 0 {
		m.leftPath = path
	} else {
		m.rightPath = path
	}
}

// targetPath is where the pane is heading: the path of a load already in
// flight, or the committed path when nothing is pending. Navigation works
// from it so a second keypress applies to the directory the first one asked
// for, even before its listing has arrived.
func (m Model) targetPath(pane int) string {
	if pane == 0 {
		if m.leftPending != "" {
			return m.leftPending
		}
		return m.leftPath
	}
	if m.rightPending != "" {
		return m.rightPending
	}
	return m.rightPath
}

func (m *Model) setPending(pane int, path string) {
	if pane == 0 {
		m.leftPending = path
	} else {
		m.rightPending = path
	}
}

// paneLoading reports whether the pane is still waiting for a listing it
// asked for. While it is, the rows on screen belong to the directory the
// pane is leaving, so an action that reads them would act on the wrong
// entries.
func (m Model) paneLoading(pane int) bool {
	if pane == 0 {
		return m.leftPending != ""
	}
	return m.rightPending != ""
}

// refuseWhileLoading records "still loading" and reports true when the pane
// has a load in flight. Every action that would act on the pane's displayed
// entries calls this first, so the refusal is shared instead of repeated per
// key. It sets opErr rather than opResult because the action was refused, not
// performed.
func (m *Model) refuseWhileLoading(pane int) bool {
	if !m.paneLoading(pane) {
		return false
	}
	m.opErr = fmt.Errorf("still loading %s", m.targetPath(pane))
	return true
}

// refreshNotice is the status line shown while an explicit refresh is in
// flight. The listing receipt clears it once it lands.
func refreshNotice(dir string) string {
	return "refreshing " + dir + "..."
}

// beginLoad records the path a pane is heading to and dispatches the load.
// The path is not committed here: the result commits it, so a failed read
// leaves the header naming the directory whose rows are still on screen.
//
// A normal load clears any history marker left on the pane: the receipt is
// what decides whether the old directory is pushed onto the back stack.
func (m *Model) beginLoad(pane int, path string) tea.Cmd {
	m.historyDir[pane] = historyLoadNone
	m.setPending(pane, path)
	return loadDirCmd(pane, path)
}

// History stack limits and load kinds. A pane's back and forward stacks each
// hold at most historyLimit directories, dropping the oldest to make room.
// The load kind tells the dirLoadedMsg receipt whether a successful load is a
// fresh navigation (record the old directory and clear the forward stack) or
// a history step (move the stacks in the matching direction). It is reset on
// every new load and on a failed one, so a failed history step leaves both
// stacks exactly as they were.
const historyLimit = 100

const (
	historyLoadNone = iota
	historyLoadBack
	historyLoadForward
)

func (m Model) backStack(pane int) []string {
	if pane == 0 {
		return m.leftBack
	}
	return m.rightBack
}

func (m *Model) setBackStack(pane int, stack []string) {
	if pane == 0 {
		m.leftBack = stack
	} else {
		m.rightBack = stack
	}
}

func (m Model) forwardStack(pane int) []string {
	if pane == 0 {
		return m.leftForward
	}
	return m.rightForward
}

func (m *Model) setForwardStack(pane int, stack []string) {
	if pane == 0 {
		m.leftForward = stack
	} else {
		m.rightForward = stack
	}
}

// pushHistory appends path and drops the oldest entries past historyLimit.
// The result is a fresh slice so a pre-update model sharing the old backing
// array is left untouched, as the crash recovery path expects.
func pushHistory(stack []string, path string) []string {
	if path == "" {
		return stack
	}
	out := make([]string, 0, len(stack)+1)
	out = append(out, stack...)
	out = append(out, path)
	if len(out) > historyLimit {
		out = out[len(out)-historyLimit:]
	}
	return out
}

// popHistory removes the newest entry, returning it and the shortened stack.
// An empty stack yields the empty string and itself.
func popHistory(stack []string) (string, []string) {
	if len(stack) == 0 {
		return "", stack
	}
	return stack[len(stack)-1], stack[:len(stack)-1]
}

// beginHistoryLoad records that the pane is moving by one history step and
// dispatches the load. The stacks move only when the listing commits, so a
// directory that vanished while it sat in the stack does not consume the
// entry.
func (m *Model) beginHistoryLoad(pane int, path string, dir int) tea.Cmd {
	m.historyDir[pane] = dir
	m.setPending(pane, path)
	return loadDirCmd(pane, path)
}

// historyBack moves the active pane to the directory it last left, keeping
// the current one available for a forward step. An empty stack reports that
// there is nowhere to go rather than raising an error.
func (m Model) historyBack() (tea.Model, tea.Cmd) {
	pane := m.activePane
	back := m.backStack(pane)
	if len(back) == 0 {
		m.opResult = "no previous directory"
		return m, nil
	}
	target := back[len(back)-1]
	return m, m.beginHistoryLoad(pane, target, historyLoadBack)
}

// historyForward reverses a back step, moving to the directory that step
// left behind. An empty stack reports that there is nowhere to go.
func (m Model) historyForward() (tea.Model, tea.Cmd) {
	pane := m.activePane
	forward := m.forwardStack(pane)
	if len(forward) == 0 {
		m.opResult = "no next directory"
		return m, nil
	}
	target := forward[len(forward)-1]
	return m, m.beginHistoryLoad(pane, target, historyLoadForward)
}

// commitHistory updates a pane's history stacks once a new directory is
// committed. old is the directory the pane showed before, path the one now on
// screen, and dir the kind of load that produced the receipt. A load of the
// same directory — a refresh, an operation reload, or a first load that lands
// on the path the pane started in — is not a navigation and leaves the stacks
// alone; only a successful load of a different directory moves them.
//
// Cursor position is not part of the history: going back returns to the
// directory, not to the row that was selected when it was left.
func (m *Model) commitHistory(pane int, old, path string, dir int) {
	if old != "" && old != path {
		switch dir {
		case historyLoadBack:
			_, back := popHistory(m.backStack(pane))
			m.setBackStack(pane, back)
			m.setForwardStack(pane, pushHistory(m.forwardStack(pane), old))
		case historyLoadForward:
			_, forward := popHistory(m.forwardStack(pane))
			m.setForwardStack(pane, forward)
			m.setBackStack(pane, pushHistory(m.backStack(pane), old))
		default:
			m.setBackStack(pane, pushHistory(m.backStack(pane), old))
			m.setForwardStack(pane, nil)
		}
	}
	m.historyDir[pane] = historyLoadNone
}

// reloadPaneCmd refreshes a pane without abandoning a navigation already in
// flight for it.
func (m *Model) reloadPaneCmd(pane int) tea.Cmd {
	return m.beginLoad(pane, m.targetPath(pane))
}

// reloadPanesCmd refreshes both panes after a file operation. It keeps each
// pane's cursor and filter, so an operation on one entry does not throw the
// user back to the top of the listing. A restore set by the operation — the
// entry it created, renamed, or landed next to — still wins.
func (m *Model) reloadPanesCmd() tea.Cmd {
	return tea.Batch(
		loadDirPreservingCmd(0, m.targetPath(0)),
		loadDirPreservingCmd(1, m.targetPath(1)),
	)
}

// refreshPaneCmd reloads a pane after something outside the app changed its
// directory. Unlike an explicit refresh, it keeps the cursor on the entry the
// user was looking at and leaves an active filter in place: an unrelated file
// appearing on disk must not move the selection or undo a search.
func (m *Model) refreshPaneCmd(pane int) tea.Cmd {
	return loadDirPreservingCmd(pane, m.targetPath(pane))
}

// watchedPath reports the directory a pane has registered with the watcher.
func (m Model) watchedPath(pane int) string {
	if pane == 0 {
		return m.leftWatched
	}
	return m.rightWatched
}

func (m *Model) setWatchedPath(pane int, path string) {
	if pane == 0 {
		m.leftWatched = path
	} else {
		m.rightWatched = path
	}
}

// otherWatchedPath reports the directory the other pane has registered. It is
// how a directory both panes show stays watched when only one of them leaves
// it.
func (m Model) otherWatchedPath(pane int) string {
	if pane == 0 {
		return m.rightWatched
	}
	return m.leftWatched
}

// followPaneWatch points a pane's watcher at the directory it now shows. The
// old directory is dropped once neither pane is using it.
//
// Registration is best effort: a directory can vanish between the listing
// that selected it and the watch that follows it, and that is not a reason to
// turn a successful navigation into an error. The next load will try again.
func (m *Model) followPaneWatch(pane int, path string) {
	if m.dirWatcher == nil || path == "" {
		return
	}
	path = filepath.Clean(path)
	old := m.watchedPath(pane)
	other := m.otherWatchedPath(pane)
	if old == path {
		return
	}

	m.setWatchedPath(pane, path)
	if old != "" && old != other {
		_ = m.dirWatcher.Remove(old)
	}
	if path != other {
		_ = m.dirWatcher.Watch(path)
	}
}

// panesShowing reports which panes display a directory affected by a watcher
// event. fsnotify names the entry that changed, so the directory is its
// parent; an event whose own name is a pane's directory counts as well for
// changes to the directory itself.
func (m Model) panesShowing(eventPath string) []int {
	dir := filepath.Clean(filepath.Dir(eventPath))
	eventPath = filepath.Clean(eventPath)
	panes := make([]int, 0, 2)
	for _, pane := range []int{0, 1} {
		target := filepath.Clean(m.targetPath(pane))
		if dir == target || eventPath == target {
			panes = append(panes, pane)
		}
	}
	return panes
}

func (m Model) filterOf(pane int) string {
	if pane == 0 {
		return m.leftFilter
	}
	return m.rightFilter
}

func (m *Model) setFilter(pane int, q string) {
	if pane == 0 {
		m.leftFilter = q
	} else {
		m.rightFilter = q
	}
}

func (m *Model) setCursor(pane, cursor int) {
	if pane == 0 {
		m.leftCursor = cursor
	} else {
		m.rightCursor = cursor
	}
	m.reconcileScroll(pane)
}

func (m Model) sortOf(pane int) fs.SortMode {
	if pane == 0 {
		return m.leftSort
	}
	return m.rightSort
}

func (m *Model) setSort(pane int, mode fs.SortMode) {
	if pane == 0 {
		m.leftSort = mode
	} else {
		m.rightSort = mode
	}
}

// applySort re-orders a pane's raw listing by its current sort mode.
//
// The sort happens on a copy. Model is copied by value on every update, but
// a slice is a reference: sorting the model's own backing array in place
// would leak out of a failed update and corrupt the state crash recovery
// hands back.
func (m *Model) applySort(pane int) {
	if pane == 0 {
		m.leftFiles = sortEntriesCopy(m.leftFiles, m.leftSort)
	} else {
		m.rightFiles = sortEntriesCopy(m.rightFiles, m.rightSort)
	}
}

// sortEntriesCopy returns entries sorted by mode, leaving the caller's slice
// and its backing array untouched.
func sortEntriesCopy(entries []fs.Entry, mode fs.SortMode) []fs.Entry {
	out := make([]fs.Entry, len(entries))
	copy(out, entries)
	fs.SortEntriesBy(out, mode)
	return out
}

// cycleSort advances the active pane through name -> size↓ -> size↑ ->
// date↓ -> kind -> name, keeps the cursor on the same entry when it survives
// the reorder, and reports the new mode.
func (m *Model) cycleSort(pane int) fs.SortMode {
	// Remember the selected entry so the cursor can follow it across the
	// reorder instead of jumping to an unrelated row. The ".." row is not an
	// entry, so there is no name to follow when the cursor is parked on it.
	var selected string
	if files := m.visibleFiles(pane); m.rawCursor(pane) >= 0 && m.rawCursor(pane) < len(files) {
		selected = files[m.rawCursor(pane)].Path
	}
	next := m.sortOf(pane).Next()
	m.setSort(pane, next)
	m.applySort(pane)
	if selected != "" {
		for i, f := range m.visibleFiles(pane) {
			if f.Path == selected {
				m.setCursor(pane, i)
				break
			}
		}
	}
	m.clampCursor(pane)
	return next
}

// visibleFiles returns the pane's listing after hiding dotfiles and filtering.
//
// With hiding off and no filter active the pane's own backing slice is
// returned directly: copying the listing on every frame and on every key press
// was #108's cost. Hiding dotfiles allocates a slice of its own, and filtering
// allocates in nav.FilterEntries, so either is independent of the raw listing.
// An audit of every caller — the two paneViews draws and the debug count in
// view.go, mouse hit-testing and drag state, keys.go, operations.go, the
// context menu, preview.go, state.go, and the reload/receipt paths in
// update.go — found no caller that sorts, reorders, or writes into the returned
// slice; they only index, range, take entries by value, or read its length.
// ui.Pane likewise only reads Files for row math, rendering and hit-testing.
// The raw listing itself is never sorted in place: applySort replaces it with
// sortEntriesCopy, and a directory load assigns a fresh slice.
//
// Hiding and filtering compose: dotfiles are removed first, then the substring
// filter runs over what remains (the two predicates are independent, so the
// order gives the same rows). A future caller that needs to sort or modify the
// returned entries must copy first: the unfiltered slice belongs to the model,
// Model is copied by value on every update, and an in-place write would leak
// out of a failed update into the state crash recovery restores.
func (m Model) visibleFiles(pane int) []fs.Entry {
	files := m.rawFiles(pane)
	filter := m.filterOf(pane)
	if !m.hideDotfiles {
		if filter != "" {
			return nav.FilterEntries(files, filter)
		}
		return files
	}
	visible := make([]fs.Entry, 0, len(files))
	for _, f := range files {
		if !strings.HasPrefix(f.Name, ".") {
			visible = append(visible, f)
		}
	}
	if filter != "" {
		return nav.FilterEntries(visible, filter)
	}
	return visible
}

// visibleCount is how many rows the pane's listing has after hiding and
// filtering, without allocating to find out.
//
// With neither active the raw length answers it; with either on, the visible
// listing is built (its allocation belongs to the hide/filter) and measured.
func (m Model) visibleCount(pane int) int {
	if m.filterOf(pane) == "" && !m.hideDotfiles {
		return len(m.rawFiles(pane))
	}
	return len(m.visibleFiles(pane))
}

// toggleDotfiles flips whether the panes hide entries whose names start with a
// dot. It is view-only state like the sort mode: the rows on screen are read,
// not acted on, so it is allowed while a load is pending. The cursor follows
// the selected entry when it survives the toggle and clamps otherwise.
func (m *Model) toggleDotfiles() {
	pane := m.activePane
	selected := ""
	if files := m.visibleFiles(pane); m.rawCursor(pane) >= 0 && m.rawCursor(pane) < len(files) {
		selected = files[m.rawCursor(pane)].Path
	}
	m.hideDotfiles = !m.hideDotfiles
	if selected != "" {
		for i, f := range m.visibleFiles(pane) {
			if f.Path == selected {
				m.setCursor(pane, i)
				break
			}
		}
	}
	m.clampCursor(pane)
}

// parentCursor is the cursor position that means the pane is on its ".." row:
// the way back to the directory above, which is not one of the listing's
// entries and has no index among them.
//
// It is ui.ParentCursor because the pane draws the selection bar from the same
// value; two copies of the number could drift apart. A pane at the filesystem
// root has no parent row, so its cursor is never parentCursor.
const parentCursor = ui.ParentCursor

// parentPath is the directory above the one the pane shows, and the empty
// string when the pane is at the root and there is none.
//
// It is the path the pane is showing, not the one it is heading to: the pane
// draws the parent row for the directory on screen, so the row and the
// directory it leads to have to be the same one.
func (m Model) parentPath(pane int) string {
	path := filepath.Clean(m.rawPath(pane))
	parent := filepath.Dir(path)
	if parent == path {
		return ""
	}
	return parent
}

// setListTruncated records whether the pane's listing stopped at the read cap.
func (m *Model) setListTruncated(pane int, truncated bool) {
	if pane == 0 {
		m.leftTruncated = truncated
	} else {
		m.rightTruncated = truncated
	}
}

// listTruncatedOf reports whether the pane's listing is a prefix of its
// directory because the read stopped at the cap.
func (m Model) listTruncatedOf(pane int) bool {
	if pane == 0 {
		return m.leftTruncated
	}
	return m.rightTruncated
}

// listRows is how many file rows the pane's listing has room for. It must agree
// with paneViews exactly: the pane's height comes from the layout, only the
// active pane carries a status row, because the status names the marked set and
// the marks belong to the focused pane, and a pane with a parent gives a row to
// the ".." row above its listing.
func (m Model) listRows(pane int) int {
	return ui.ListRows(m.layout().PaneHeight(pane == 0), m.filterOf(pane),
		m.activePane == pane && len(m.marked) > 0, m.parentPath(pane) != "")
}

// reconcileScroll keeps the cursor inside the window the pane draws.
//
// The window is the model's state, not a function of the cursor: a pane
// scrolled to the middle of a long list must stay there when the cursor moves
// to a row inside it. The cursor rides inside the window, and the window moves
// only when the cursor would leave it.
func (m *Model) reconcileScroll(pane int) {
	visible := m.listRows(pane)
	if visible < 1 {
		visible = 1
	}
	files := m.visibleCount(pane)
	cursor := m.rawCursor(pane)
	scroll := m.rawScroll(pane)

	if scroll < 0 {
		scroll = 0
	}
	// The window cannot reach past the end of the listing.
	if maxStart := files - visible; scroll > maxStart {
		scroll = maxStart
		if scroll < 0 {
			scroll = 0
		}
	}
	// The cursor rides inside the window. A cursor that is not a row of the
	// listing — a load still in flight, or the ".." row above the listing —
	// is left alone: neither can scroll a window it does not sit in.
	if cursor >= 0 && cursor < files {
		if cursor < scroll {
			scroll = cursor
		}
		if cursor >= scroll+visible {
			scroll = cursor - visible + 1
		}
		if scroll < 0 {
			scroll = 0
		}
	}
	m.setScroll(pane, scroll)
}

// reconcileScrolls reconciles both panes' windows.
//
// A pane's row count depends on whether it carries the status row, and the
// status row belongs to the focused pane. So a change to the focus, to the
// marked set, or to the pane heights moves rows between the panes, and a
// window that was reconciled against the old geometry is no longer the window
// the pane draws.
func (m *Model) reconcileScrolls() {
	m.reconcileScroll(0)
	m.reconcileScroll(1)
}

func (m *Model) setRestore(pane int, name string) {
	if pane == 0 {
		m.leftRestore = name
	} else {
		m.rightRestore = name
	}
}

// restoreOf reports the name the pane's cursor should land on after its next
// load.
//
// The name outlives the loads that apply it rather than being consumed by the
// first one. A paste of several entries dispatches one operation per entry and
// each of them reloads the panes, so a restore that was taken on the first
// landing would leave the cursor back at the top once the rest arrive.
func (m Model) restoreOf(pane int) string {
	if pane == 0 {
		return m.leftRestore
	}
	return m.rightRestore
}

// clearRestores drops both panes' pending restores. A key press means the user
// has moved on, so a selection left over from an earlier operation must not
// survive to drag the cursor back the next time a listing loads.
func (m *Model) clearRestores() {
	m.leftRestore = ""
	m.rightRestore = ""
}

// restoreLanded points a pane at the entry an operation just put on disk, so a
// copy, move, or paste ends with the cursor on what it created.
//
// The entry is the first in name order rather than whichever operation message
// arrives last: the moves of a marked set are dispatched from a map, so their
// messages come back in no particular order, and every reload they trigger has
// to agree on the same row.
func (m *Model) restoreLanded(pane int, names []string) {
	first := ""
	for _, name := range names {
		if first == "" || name < first {
			first = name
		}
	}
	if first == "" {
		return
	}
	m.setRestore(pane, first)
}

func (m *Model) clampCursor(pane int) {
	cursor := m.rawCursor(pane)
	if cursor == parentCursor {
		// The parent row is above the listing, so it is not clamped to it.
		// A pane without a parent row has no such position at all, and is
		// moved to the first entry instead of keeping a cursor no row draws.
		if m.parentPath(pane) != "" {
			return
		}
		cursor = 0
	}
	if n := len(m.visibleFiles(pane)); cursor > n-1 {
		cursor = n - 1
	}
	if cursor < 0 {
		cursor = 0
	}
	m.setCursor(pane, cursor)
}

// loadActive refreshes the active pane after an operation. It preserves the
// pane's place, and a restore set by the operation lands the cursor on the
// entry it produced.
func (m Model) loadActive() tea.Cmd {
	return loadDirPreservingCmd(m.activePane, m.targetPath(m.activePane))
}
