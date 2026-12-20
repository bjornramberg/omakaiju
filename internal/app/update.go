package app

import (
	"errors"
	"fmt"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// Update dispatches a message and survives a panic in the handler.
//
// A panic here is a bug in the app, not the user's fault, and ending the
// session over one is the worst possible response: the terminal is restored
// but the user loses their place, their panes and any pending work. The
// failed update is discarded and the pre-update state is handed back, so the
// app redraws and carries on.
//
// Model is a value type, but some of its fields are references: the marked
// set, the file slices, and the fuzzy finder's result and walk slices. The
// handlers that change those copy or replace them first (handleMove and
// restoreMarks for the marks, applySort for the listing, clearFuzzy for the
// finder), and visibleFiles hands out the model's own listing only as a
// read-only view — an audit of its callers confirms none sorts or writes it,
// while a filter allocates its own slice. That is what makes the state this
// method holds genuinely untouched by a panic in update: returning it is
// exactly the state the user was in before the keypress that triggered the
// fault.
func (m Model) Update(msg tea.Msg) (model tea.Model, cmd tea.Cmd) {
	model = m
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		report := newCrashReport("update", r)
		m.ensureCrash()
		m.crash.record(report)
		m.crashErr = crashError(report, m.crash.count())
		model = m
		cmd = nil
		// A spread of unrelated failures means the state is no longer
		// trustworthy. Quitting cleanly beats limping along with a UI that
		// may be showing nonsense.
		if m.crash.exhausted() {
			cmd = tea.Quit
		}
	}()
	return m.update(msg)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.updateHook != nil {
		m.updateHook()
	}
	if m.updateAfterHook != nil {
		defer m.updateAfterHook()
	}
	switch msg := msg.(type) {
	case panicMsg:
		// A command panicked. The command's work was abandoned; the session
		// continues with the error reported in the bottom bar.
		m.ensureCrash()
		m.crash.record(msg.report)
		m.crashErr = crashError(msg.report, m.crash.count())
		if m.crash.exhausted() {
			return m, tea.Quit
		}
		return m, nil
	case previewLoadedMsg:
		// The load that just answered is no longer in flight. Anything
		// else already replaced it, so only the matching marker is
		// cleared: without this the request outlives its load, and a
		// later change to the same file is mistaken for work that is
		// still running and never picked up.
		if m.previewPending == (previewRequest{path: msg.path, version: msg.version}) {
			m.previewPending = previewRequest{}
			m.cancelPreview()
		}
		// The preview moved on while this was being gathered: the cursor
		// went elsewhere, the file changed, or the palette was reloaded.
		// The highlighted content was produced for that earlier preview —
		// with the theme current then — so drawing it would put stale
		// contents, or the old palette's colours, back on screen.
		if msg.version != m.previewVersion {
			return m, nil
		}
		// The cursor may have moved on while the preview was being
		// gathered. A preview for a file the user is no longer on is
		// stale, and showing it would put the wrong file in the panel.
		if msg.path != m.previewPath {
			return m, nil
		}
		dirty := m.previewDirty
		m.previewDirty = false
		// The load found the file still at the stamp whose content is already
		// on screen (or cached). There is nothing to redraw; if another
		// update arrived while it was checking, run that check now instead
		// of trusting a stamp read before it.
		if msg.stamp != "" && msg.stamp == m.previewStamp &&
			m.previewCachePath == msg.path && m.previewCacheStamp == msg.stamp {
			m.previewLoading = false
			if dirty {
				return m, m.startPreviewLoad(msg.path)
			}
			return m, nil
		}
		// The request this result answers is the current one, and its stamp
		// is the file version now on screen: adopt both. Moving the version
		// on invalidates any older result still in flight and the cached
		// rendered frame.
		m.previewPath = msg.path
		m.previewStamp = msg.stamp
		m.previewContent = msg.content
		m.previewCachePath = msg.path
		m.previewCacheStamp = msg.stamp
		m.previewVersion++
		m.previewLoading = false
		// The new content may hold fewer lines than the old one the offset
		// was set against, so the reading position is settled against what
		// actually arrived.
		m.clampPreviewScroll()
		if dirty {
			// A newer change arrived while this was being gathered. Its
			// check starts now; at most one load stays in flight.
			return m, m.startPreviewLoad(msg.path)
		}
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// A pane's row count changed with the height, so the stored window may
		// no longer be the window the pane draws. Reconciling both panes keeps
		// the cursor inside a window that still exists at the new size.
		m.reconcileScroll(0)
		m.reconcileScroll(1)
		// A taller or shorter preview shows a different number of lines, so
		// the reading offset may no longer leave a full last page.
		m.clampPreviewScroll()
		// The layout may have just made room for a preview that was yielding
		// its column, so ask for it again at the new size.
		return m, m.updatePreview()

	case dirLoadedMsg:
		// A load for a path the pane has since left is stale. Committing it
		// would drag the pane back to that directory — and operations would
		// then run there — even though the user's last action was to leave
		// it. Bubble Tea runs every command in its own goroutine, so the
		// results of two navigation keypresses can arrive in either order.
		if msg.path != m.targetPath(msg.pane) {
			return m, nil
		}
		// An explicit refresh's acknowledgement is cleared by the listing
		// receipt that answers it, whether the load succeeded or failed. A
		// different status line — an operation result, say — is left alone.
		if m.opResult == refreshNotice(msg.path) {
			m.opResult = ""
		}
		if msg.err != nil {
			// The listing never arrived, so the path is not committed. The
			// header keeps naming the directory whose rows are on screen,
			// and the failure is reported instead of leaving the two out of
			// step. A history step that failed leaves its stacks as they
			// were, and a fresh navigation marks nothing.
			m.setPending(msg.pane, "")
			m.historyDir[msg.pane] = historyLoadNone
			m.loadErr = msg.err
			return m, nil
		}
		// A refresh caused by an external change keeps the user's place. The
		// old selected name is taken before the listing is replaced. A cursor
		// on the ".." row has no name: there is nothing in the listing for it
		// to follow, and reading the listing with it would index past the
		// start.
		oldCursor := m.rawCursor(msg.pane)
		oldName := ""
		if files := m.visibleFiles(msg.pane); oldCursor >= 0 && oldCursor < len(files) {
			oldName = files[oldCursor].Name
		}
		m.loadErr = nil
		m.setPending(msg.pane, "")
		m.setListTruncated(msg.pane, msg.truncated)
		oldPath := m.rawPath(msg.pane)
		if msg.pane == 0 {
			m.leftPath = msg.path
			m.leftFiles = msg.files
			if !msg.preserve {
				m.leftCursor = 0
				m.leftFilter = ""
				m.setScroll(0, 0)
			}
		} else {
			m.rightPath = msg.path
			m.rightFiles = msg.files
			if !msg.preserve {
				m.rightCursor = 0
				m.rightFilter = ""
				m.setScroll(1, 0)
			}
		}
		// The new path is committed now, so this is the one place the pane's
		// history moves: a fresh navigation records the directory it left and
		// clears the forward stack, a back or forward step moves the stacks
		// instead, and a reload of the same directory changes neither.
		m.commitHistory(msg.pane, oldPath, msg.path, m.historyDir[msg.pane])
		// Re-apply the pane's sort mode: ReadDir always arrives in name
		// order, so a size mode would otherwise be lost on every reload.
		m.applySort(msg.pane)
		// Follow the directory whose rows are now on screen.
		m.followPaneWatch(msg.pane, msg.path)
		if msg.preserve {
			// An operation names the entry its result belongs on. That wins
			// over the place the pane was showing before the reload, because
			// the operation may have created, renamed or removed it.
			if name := m.restoreOf(msg.pane); name != "" {
				for i, f := range m.visibleFiles(msg.pane) {
					if f.Name == name {
						m.setCursor(msg.pane, i)
						m.clampCursor(msg.pane)
						return m, m.updatePreview()
					}
				}
			}
			placed := false
			for i, f := range m.visibleFiles(msg.pane) {
				if oldName != "" && f.Name == oldName {
					m.setCursor(msg.pane, i)
					placed = true
					break
				}
			}
			if !placed {
				// The entry is gone. Keep the same row where possible so a
				// deletion does not jump back to the top of the listing.
				m.setCursor(msg.pane, oldCursor)
			}
			m.clampCursor(msg.pane)
			return m, m.updatePreview()
		}
		// A load triggered by going up should land on the directory we came
		// from, and one triggered by a copy, move, or paste on the entry that
		// operation put there; every other load starts at the top as before.
		if name := m.restoreOf(msg.pane); name != "" {
			for i, f := range m.rawFiles(msg.pane) {
				if f.Name == name {
					m.setCursor(msg.pane, i)
					break
				}
			}
			m.clampCursor(msg.pane)
		}
		return m, m.updatePreview()

	case dirChangedMsg:
		// A watcher that was shut down has no successor. Returning no command
		// is what ends the wait for the rest of the session.
		if msg.closed {
			return m, nil
		}
		if msg.err != nil {
			// The watcher is still alive, so this is a transient failure.
			// Report it and arm the wait again rather than losing every later
			// change.
			m.loadErr = fmt.Errorf("directory watcher: %w", msg.err)
			return m, m.waitDirCmd()
		}
		panes := m.panesShowing(msg.path)
		if len(panes) == 0 {
			// The change is under a directory a pane has already left. The
			// wait still has to be re-armed, but there is nothing to redraw.
			return m, m.waitDirCmd()
		}
		cmds := make([]tea.Cmd, 0, len(panes)+2)
		cmds = append(cmds, m.waitDirCmd(), m.updatePreview())
		for _, pane := range panes {
			cmds = append(cmds, m.refreshPaneCmd(pane))
		}
		return m, tea.Batch(cmds...)

	case copyProgressMsg:
		// A message from a copy the user already cancelled belongs to a
		// copy that no longer exists. Adopting its copier would resurrect
		// the dead copy, block the keys again and report a copy that
		// never finished.
		if msg.gen != m.copyGen {
			return m, nil
		}

		// The copier is owned by the model; adopt it and drive the next step.
		m.copier = msg.copier

		if msg.err != nil {
			done := 0
			if msg.copier != nil {
				done = msg.copier.FilesDone()
			}
			name := msg.name
			if name == "" {
				name = "copy"
			}
			path := msg.path
			if path == "" {
				path = name
			}
			clipboard := m.copyClipboard
			marks := m.copyMarks
			skipped := m.copySkipped
			replaced := m.copyReplaced
			source := m.copySource
			m.finishCopy()
			verb := "copied"
			failures := []opFailure{{name: name, path: path, err: msg.err}}
			if msg.move {
				verb = "moved"
				// The mover reports the entries it could not even start,
				// and the one that stopped it is reported beside them.
				failures = append(copierFailures(msg.copier), failures...)
				done = 0
				replaced = 0
				if msg.copier != nil {
					done = msg.copier.Moved()
				}
			} else {
				// Entries that failed before the one that stopped the
				// batch are reported beside it, as for a move.
				failures = append(copierFailures(msg.copier), failures...)
			}
			m.recordOpResult(fileOpMsg{
				verb:      verb,
				source:    source,
				succeeded: done,
				failures:  failures,
				clipboard: clipboard,
				marks:     marks,
				skipped:   skipped,
				replaced:  replaced,
			})
			return m, m.reloadPanesCmd()
		}

		if msg.done {
			files := m.copyFiles
			marks := m.copyMarks
			skipped := m.copySkipped
			replaced := m.copyReplaced
			source := m.copySource
			warns := msg.copier.MetaWarnings()
			unkept := countUnkept(warns)
			m.finishCopy()
			if msg.move {
				moved := 0
				var failures []opFailure
				if msg.copier != nil {
					moved = msg.copier.Moved()
					failures = copierFailures(msg.copier)
				}
				debugLogWarnings("move", warnErrors(warns))
				m.recordOpResult(fileOpMsg{
					verb:       "moved",
					source:     source,
					succeeded:  moved,
					failures:   failures,
					marks:      marks,
					skipped:    skipped,
					unkeptMeta: unkept,
				})
				return m, m.reloadPanesCmd()
			}
			debugLogWarnings("copy", warnErrors(warns))
			m.recordOpResult(fileOpMsg{
				verb:       "copied",
				source:     source,
				succeeded:  files,
				failures:   copierFailures(msg.copier),
				skipped:    skipped,
				replaced:   replaced,
				unkeptMeta: unkept,
			})
			return m, m.reloadPanesCmd()
		}

		return m, stepCopyCmd(msg.copier, msg.gen)

	case fileOpMsg:
		// The whole batch reports back as one message, so its counts and
		// failures cannot be overwritten by a sibling result arriving
		// later. Reloading the panes must not clear the outcome: opErr
		// lives apart from loadErr precisely so the listing refresh that
		// follows an operation cannot erase the operation's error.
		m.recordOpResult(msg)
		return m, m.reloadPanesCmd()

	case themeReloadedMsg:
		if msg.err != nil {
			if msg.closed {
				// The watcher was shut down for good; keep the old theme
				// rather than blanking the UI, and stop listening.
				return m, nil
			}
			if errors.Is(msg.err, config.ErrThemeRefused) {
				// The file at the palette path is not a readable palette
				// (a FIFO, a device, over the size cap). It stands as the
				// theme error until a readable palette replaces it, rather
				// than being cleared by the next listing the way loadErr is.
				m.themeErr = msg.err
				return m, m.waitThemeCmd()
			}
			// A transient watcher failure — inotify's queue overflow on a
			// busy state directory is the realistic one — must not end
			// hot-reload for the rest of the session. Report it and listen
			// again.
			m.loadErr = fmt.Errorf("theme watcher: %w", msg.err)
			return m, m.waitThemeCmd()
		}
		m.theme = msg.theme
		m.themeErr = nil
		// Colours changed, so the highlighted preview must be rebuilt even
		// though the file has not. The version is what a load result is
		// checked against, so moving it on is what drops a result that was
		// gathered with the old palette. It also invalidates the drawn frame:
		// the render cache is keyed on the version, and an empty preview is
		// drawn too, so without a new version the cache would hand back the
		// frame the old palette produced.
		m.previewCachePath = ""
		m.previewCacheStamp = ""
		m.previewStamp = ""
		m.previewVersion++
		// The highlighted content is rebuilt in the new palette; the reading
		// position belongs to the old rendering and starts over at the top.
		m.previewScroll = 0
		// The load still in flight, if any, belongs to the old version and
		// cannot be used; the request for the new one replaces it, and the
		// old one is cancelled so it stops instead of highlighting the rest
		// of the file in a palette nobody will see.
		m.previewPending = previewRequest{}
		m.previewDirty = false
		m.cancelPreview()
		// Re-arm: the previous wait command has returned, so listening must be
		// resumed or only the first reload would ever take effect.
		return m, tea.Batch(m.updatePreview(), m.waitThemeCmd())

	case openMsg:
		if msg.err != nil {
			m.opErr = msg.err
			m.opResult = ""
		} else {
			m.opErr = nil
			m.opResult = "opening " + msg.name + "..."
		}
		// No pane reload: opening a file must not disturb the listing or move
		// the cursor.
		return m, nil

	case editorFinishedMsg:
		if msg.err != nil {
			m.opErr = fmt.Errorf("%s %s: %w", msg.tool, msg.command, msg.err)
			m.opResult = ""
			return m, nil
		}
		m.opErr = nil
		m.opResult = msg.verb + " " + msg.name + " with " + msg.command
		// The program may have changed the file or its directory while it had
		// the terminal. Refresh the active pane and re-check the preview so
		// the listing and the preview reflect what is on disk now.
		return m, tea.Batch(m.refreshPaneCmd(m.activePane), m.updatePreview())

	case searchContentResultMsg:
		// A result for a run that was cancelled, closed or superseded is
		// stale: applying it would put results back over the query input or
		// replace a newer search's matches.
		if !m.searchActive || msg.gen != m.searchGen {
			return m, nil
		}
		m.cancelSearch()
		m.searchRunning = false
		if msg.err != nil {
			m.searchHint = "search failed: " + msg.err.Error()
			return m, nil
		}
		m.searchResults = msg.results
		m.searchCursor = 0
		m.searchStats = msg.stats
		m.searchDone = true
		m.searchHint = ""
		return m, nil

	case fuzzyTickMsg:
		// A tick outliving the walk it was animating must not restart the
		// loop, so the session flags decide whether to continue.
		if !m.fuzzyActive || !m.fuzzyLoading || m.fuzzyInput == "" {
			m.fuzzySpinning = false
			return m, nil
		}
		m.fuzzySpinner++
		return m, fuzzyTickCmd()

	case debugTickMsg:
		// A tick outliving the pane it was sampling must not restart the
		// loop. The flag is the only thing that decides, so closing the pane
		// stops the work on the very next tick.
		if !m.debugActive {
			return m, nil
		}
		// The pane can be open and still have no room on screen — the
		// terminal is too narrow for the right column. Sampling then stops
		// the world for a panel nobody can see, so the tick stays alive but
		// gathers nothing until the layout draws the pane again.
		if !m.debugDrawn() {
			return m, debugTickCmd()
		}
		m.debugStats = m.sampleDebugStats()
		return m, debugTickCmd()

	case splashTickMsg:
		m.splashStep++
		if ui.SplashActive(m.splashStep) {
			return m, splashTickCmd()
		}
		return m, nil

	case fuzzyResultsMsg:
		// A result for a query the user has since changed, or for a slower
		// run that finished after a faster one, is stale. Applying it would
		// show results that do not match what is typed.
		if msg.gen != m.fuzzyGen || msg.query != m.fuzzyInput {
			return m, nil
		}
		m.fuzzyResults = msg.results
		m.fuzzyCursor = 0
		return m, nil

	case fuzzyFilesLoadedMsg:
		// A walk started elsewhere, or from a session already abandoned, must
		// not replace the current results.
		if msg.root != m.fuzzyRoot {
			return m, nil
		}
		m.cancelFuzzy()
		m.fuzzyAllFiles = msg.files
		m.fuzzyLoading = false
		m.fuzzyTruncated = msg.truncated
		// The tree has landed, so the query the user typed while it was
		// running can be applied now.
		cmd, _ := m.refilterFuzzy()
		return m, cmd

	case trashListMsg:
		if msg.gen != m.trashGen {
			return m, nil
		}
		m.trashLoading = false
		if msg.root != "" {
			m.trashRoot = msg.root
		}
		if msg.err != nil {
			m.opErr = msg.err
			return m, nil
		}
		m.trashOtherRoots = len(msg.collections)
		m.trashEntries = trashRowsFromMsg(msg)
		if m.trashCursor >= len(m.trashEntries) {
			m.trashCursor = len(m.trashEntries) - 1
		}
		if m.trashCursor < 0 {
			m.trashCursor = 0
		}
		return m, nil

	case trashRestoreMsg:
		var cmds []tea.Cmd
		if msg.err != nil {
			m.opErr = msg.err
			m.opResult = ""
		} else {
			m.opErr = nil
			m.opResult = fmt.Sprintf("restored %s to %s", msg.name, msg.target)
			cmds = append(cmds, m.reloadPanesCmd())
		}
		if m.trashActive {
			m.trashGen++
			m.trashLoading = true
			m.trashConfirmEmpty = false
			cmds = append(cmds, trashListCmd(m.trashGen))
		}
		return m, tea.Batch(cmds...)

	case trashEmptyResultMsg:
		result, err := trashEmptyOutcome(msg)
		if err != nil {
			m.opErr = err
			m.opResult = ""
		} else {
			m.opErr = nil
			m.opResult = result
		}
		if m.trashActive {
			m.trashGen++
			m.trashLoading = true
			m.trashConfirmEmpty = false
			return m, trashListCmd(m.trashGen)
		}
		return m, nil

	case trashCountMsg:
		m.quitPending = false
		if msg.err != nil {
			m.opErr = fmt.Errorf("trash: %w", msg.err)
			return m.quit()
		}
		if msg.count == 0 {
			return m.quit()
		}
		m.confirmEmptyTrash = true
		return m, nil

	case emptyTrashResultMsg:
		m.quitPending = false
		if msg.err != nil {
			// The user asked to quit; a trash that will not empty is
			// reported and does not keep the session alive.
			m.opErr = fmt.Errorf("empty trash: %w", msg.err)
		} else {
			m.opResult = "trash emptied"
		}
		return m.quit()

	case mountsListMsg:
		if msg.gen != m.mountsGen {
			return m, nil
		}
		m.mountsLoading = false
		if msg.err != nil {
			m.opErr = fmt.Errorf("mounts: %w", msg.err)
			m.mounts = nil
			m.mountsCursor = 0
			return m, nil
		}
		m.mounts = msg.mounts
		if m.mountsCursor >= len(m.mounts) {
			m.mountsCursor = len(m.mounts) - 1
		}
		if m.mountsCursor < 0 {
			m.mountsCursor = 0
		}
		return m, nil

	case mountsUnmountMsg:
		if msg.err != nil {
			m.opErr = fmt.Errorf("unmount %s: %w", msg.mountpoint, msg.err)
			m.opResult = ""
		} else {
			m.opErr = nil
			m.opResult = "unmounted " + msg.mountpoint
		}
		if m.mountsActive {
			m.mountsGen++
			m.mountsLoading = true
			m.mountsConfirm = ""
			return m, mountsListCmd(m.mountsGen)
		}
		return m, nil

	case pasteConflictsMsg:
		return m.applyPasteConflicts(msg)

	case extractConflictsMsg:
		return m.applyExtractConflicts(msg)

	case extractResultMsg:
		return m.applyExtractResult(msg)

	case keepBothReadyMsg:
		return m.startKeepBothCopy(msg)

	case pasteMarksReadyMsg:
		return m.applyPasteMarks(msg)

	case cancelMarksResultMsg:
		return m.applyCanceledMarks(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}
