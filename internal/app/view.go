package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/bjornramberg/omakaiju/internal/ui"
	"github.com/bjornramberg/omakaiju/internal/version"

	tea "charm.land/bubbletea/v2"
)

// layout builds the geometry for the current model state. It is the single
// place the app turns its state into a Layout, so what View draws and what
// updatePreview decides to gather cannot disagree about whether a column is
// on screen.
func (m Model) layout() ui.Layout {
	l := ui.NewLayout(m.width, m.height, m.theme)
	l.PanesStacked = m.panesStacked
	l.PreviewHidden = m.previewHidden
	l.DebugActive = m.debugActive
	return l
}

// previewDrawn reports whether the preview is actually drawn this frame. The
// layout yields the preview's column when keeping it would squeeze a filename
// out of the file panes, so building a preview then would be work whose result
// is thrown away.
//
// Before the first size message the terminal is still unmeasured: no layout
// has been chosen yet, so the old behaviour stands and the preview is gathered.
func (m Model) previewDrawn() bool {
	if m.width <= 0 || m.height <= 0 {
		return !m.previewHidden
	}
	l := m.layout()
	return !l.TooSmall() && l.PreviewVisible()
}

// debugDrawn reports whether the debug pane is actually drawn this frame. Like
// the preview it can be open and still not fit, in which case sampling runtime
// telemetry stops the world for a panel nobody can see.
func (m Model) debugDrawn() bool {
	if m.width <= 0 || m.height <= 0 {
		return m.debugActive
	}
	l := m.layout()
	return !l.TooSmall() && l.DebugVisible()
}

// View draws the screen and survives a panic in the renderer.
//
// The same reasoning as Update applies: a fault in one frame must not end
// the session. The frame is replaced with a plain-text notice and the next
// frame tries again, so a transient failure — a file that vanished between
// the listing and the preview, say — costs the user one frame rather than
// their whole session.
func (m Model) View() (v tea.View) {
	defer func() {
		r := recover()
		if r != nil {
			report := newCrashReport("view", r)
			// View cannot hand a model back, so a state created here would be
			// discarded. The constructor always sets one, so the history is kept
			// in every real session.
			m.crashStateFor().record(report)
			v = m.crashView(report)
		}
		// Every frame, including the crash fallback, stays in the alternate
		// screen. Quitting then restores what the terminal showed before the
		// app started instead of leaving the last frame behind.
		v.AltScreen = true
		// Mouse reporting is a per-frame property, which is what lets a modal
		// hand the terminal's own text selection back for as long as it is
		// open. A frame without the feature, or under a modal, reports None so
		// the terminal never captures the pointer in the first place.
		v.MouseMode = m.mouseMode()
	}()
	return m.view()
}

// previewSuppressedNote is shown when the preview is on but has yielded its
// column to keep the file panes readable. It is deliberately worded as a
// width problem, so it cannot be mistaken for the user having turned the
// preview off with Shift+I.
const previewSuppressedNote = "preview hidden: terminal too narrow"

// symlinkPromptLabel renders the symlink prompt's label with the entry's
// directory, trimming the directory from the left when it would crowd out the
// editable name. The proposed path is the directory shown here plus the
// basename in the prompt's input.
func symlinkPromptLabel(width int, target string) string {
	dir := filepath.Dir(target)
	label := "symlink in " + dir
	if width <= 0 {
		return label
	}
	// The bar has four cells of padding, and the input needs room for the
	// name being typed.
	budget := width - 4 - 12
	if budget < 10 {
		budget = 10
	}
	if ui.DisplayWidth(label) <= budget {
		return label
	}
	prefix := "symlink in "
	return prefix + ui.TrimPathLeft(dir, budget-ui.DisplayWidth(prefix))
}

// paneViews builds the two file panes the frame draws. It is the single source
// of the per-pane state: whether a pane has a filter or a status row decides
// how many rows the listing gets, and that decides which entry sits under the
// pointer. Render and the mouse hit-test both take these values, so they cannot
// disagree about where a row is.
func (m Model) paneViews(layout ui.Layout) [2]ui.Pane {
	markedSet := make(map[string]bool, len(m.marked))
	for path := range m.marked {
		markedSet[path] = true
	}

	panes := [2]ui.Pane{
		ui.NewPane(layout.PaneWidth(), layout.PaneHeight(true), m.activePane == 0, m.theme),
		ui.NewPane(layout.PaneWidth(), layout.PaneHeight(false), m.activePane == 1, m.theme),
	}
	paths := [2]string{m.leftPath, m.rightPath}
	filters := [2]string{m.leftFilter, m.rightFilter}
	totals := [2]int{len(m.leftFiles), len(m.rightFiles)}

	for pane := range panes {
		panes[pane].Path = paths[pane]
		panes[pane].Filter = filters[pane]
		panes[pane].Files = m.visibleFiles(pane)
		panes[pane].Cursor = m.rawCursor(pane)
		// The pane draws the window the model has scrolled to. Handing it
		// over here keeps the renderer and the hit-test on the same rows, so
		// a click can never resolve against a window the user is not seeing.
		panes[pane].Scroll = m.rawScroll(pane)
		panes[pane].TotalFiles = totals[pane]
		panes[pane].Marked = markedSet
		// The parent row is drawn for the directory the pane has committed to
		// screen, so the row and the directory it leads to always agree.
		panes[pane].Parent = m.parentPath(pane)
		// The pane under the pointer says what a release would do, so the
		// user can see which side will change — and whether it will move or
		// copy — before letting go. It is set here rather than in the drag
		// handlers so every frame agrees with the state it was drawn from.
		panes[pane].Drop = m.dropStateFor(pane)
		// The folder the pointer is over is the drop's destination, so the
		// listing can highlight it. -1 keeps the drop on the pane's own
		// directory, which is what a release over the background does.
		panes[pane].DropRow = m.dropRowFor(pane)
		// The status line names the marked count, and only the focused pane
		// carries it. It shortens that pane's listing, which is exactly why
		// the hit-test reads the same built Pane.
		if m.activePane == pane && len(m.marked) > 0 {
			panes[pane].Status = fmt.Sprintf("%d marked", len(m.marked))
		}
	}
	return panes
}

func (m Model) view() tea.View {
	if m.viewHook != nil {
		m.viewHook()
	}
	layout := m.layout()

	// Before the first WindowSizeMsg the size is still zero, and a terminal
	// dragged below the minimum has nowhere to draw. Both would otherwise hand
	// Lipgloss zero or negative dimensions and produce stray artifacts.
	if layout.TooSmall() {
		return tea.NewView(layout.TooSmallPlaceholder())
	}

	topBar := ui.NewTopBar(m.width, m.theme)
	topBar.Filter = m.filterOf(m.activePane)
	topBar.Path = m.rawPath(m.activePane)

	panes := m.paneViews(layout)
	leftRendered := panes[0].Render()
	rightRendered := panes[1].Render()

	var previewRendered string
	if layout.PreviewVisible() {
		previewWidth := layout.PreviewWidth()
		previewHeight := layout.PreviewHeight()

		// The offset is clamped against the content and height the frame draws
		// with, so a shrunk file or a resized panel still shows a full page.
		previewOffset := m.clampedPreviewScroll()

		// An unchanged preview is not redrawn. Measuring a styled line is
		// expensive, and the frame rate is wasted work when nothing about
		// the preview changed.
		if cached, ok := m.previewRender.get(m.previewPath, m.previewVersion, previewWidth, previewHeight, previewOffset); ok {
			previewRendered = cached
		} else {
			preview := ui.NewPreview(previewWidth, previewHeight, m.theme)
			preview = preview.SetPath(m.previewPath)

			switch {
			case m.previewPath == "":
				previewRendered = preview.RenderContentScrolled(ui.Content{Kind: ui.KindEmpty}, previewOffset)
			case m.previewCachePath == m.previewPath:
				previewRendered = preview.RenderContentScrolled(m.previewContent, previewOffset)
			default:
				// The preview for this file is still being gathered. The panel
				// says so rather than showing the previous file's contents.
				previewRendered = preview.RenderContentScrolled(ui.Content{Kind: ui.KindLoading}, previewOffset)
			}
			m.previewRender.put(m.previewPath, m.previewVersion, previewWidth, previewHeight, previewOffset, previewRendered)
		}
	}

	var debugRendered string
	if layout.DebugVisible() {
		debug := ui.NewDebug(layout.RightColumnWidth(), layout.DebugHeight(), m.theme)
		debug.Info = ui.DebugInfo{
			Stats:         m.debugStats,
			Version:       version.Display(),
			PID:           os.Getpid(),
			StartedAt:     m.startedAt,
			Startup:       m.startup.Elapsed(),
			ActivePath:    m.rawPath(m.activePane),
			Entries:       len(m.visibleFiles(m.activePane)),
			Cursor:        m.rawCursor(m.activePane),
			Marked:        len(m.marked),
			Sort:          m.sortOf(m.activePane).Label(),
			Filter:        m.filterOf(m.activePane),
			PreviewPath:   m.previewPath,
			PreviewHidden: m.previewHidden,
			ThemePath:     m.cfg.ThemePath,
			Width:         m.width,
			Height:        m.height,
		}
		debugRendered = debug.Render()
	}

	bottomBar := ui.NewBottomBar(m.width, m.theme)
	bottomBar.Splash = ui.Splash(m.theme, m.splashStep)
	switch m.mode {
	case inputFilter:
		bottomBar.Prompt = "filter"
		bottomBar.PromptInput = m.inputBuf
	case inputAdd:
		bottomBar.Prompt = "new file"
		bottomBar.PromptInput = m.inputBuf
	case inputAddDir:
		bottomBar.Prompt = "new directory"
		bottomBar.PromptInput = m.inputBuf
	case inputRename:
		bottomBar.Prompt = "rename"
		bottomBar.PromptInput = m.inputBuf
	case inputGoto:
		bottomBar.Prompt = "goto"
		bottomBar.PromptInput = m.inputBuf
	case inputChmod:
		bottomBar.Prompt = "permissions"
		bottomBar.PromptInput = m.inputBuf
	case inputSymlink:
		bottomBar.Prompt = symlinkPromptLabel(m.width, m.symlinkTarget)
		bottomBar.PromptInput = m.inputBuf
	case inputExtract:
		bottomBar.Prompt = "extract to"
		bottomBar.PromptInput = m.inputBuf
	default:
		if m.copier != nil {
			progress := ui.NewProgress(m.copier, m.theme)
			bottomBar.Progress = &progress
		} else if m.confirmEmptyTrash {
			bottomBar.ConfirmQuestion = "Empty the trash before quitting?"
			bottomBar.ConfirmOptions = "(y)es / (n)o"
		} else if m.confirmPermanentDelete {
			if len(m.permanentTargets) == 1 {
				name := filepath.Base(m.permanentTargets[0].Path)
				if m.permanentTargets[0].IsDir {
					bottomBar.ConfirmQuestion = "Permanently delete " + name + " (folder)?"
					bottomBar.ConfirmOptions = "everything in it — (y)es / (n)o"
				} else {
					bottomBar.ConfirmQuestion = "Permanently delete " + name + "?"
					bottomBar.ConfirmOptions = "(y)es / (n)o"
				}
			} else {
				bottomBar.ConfirmQuestion = fmt.Sprintf("Permanently delete %d marked entries?", len(m.permanentTargets))
				if anyDir(m.permanentTargets) {
					bottomBar.ConfirmOptions = "everything in them — (y)es / (n)o"
				} else {
					bottomBar.ConfirmOptions = "(y)es / (n)o"
				}
			}
		} else if m.confirmDelete {
			if len(m.deleteTargets) == 1 {
				bottomBar.ConfirmQuestion = "Delete " + filepath.Base(m.deleteTargets[0].Path) + "?"
			} else {
				bottomBar.ConfirmQuestion = fmt.Sprintf("Delete %d marked entries?", len(m.deleteTargets))
			}
			bottomBar.ConfirmOptions = "(t)rash / (p)ermanently / (n)o"
		} else if m.confirmPaste {
			bottomBar.ConfirmQuestion = pasteConflictQuestion(m.pastePlan)
			bottomBar.ConfirmOptions = "(o)verwrite / (s)kip / (k)eep both"
		} else if m.confirmExtract {
			bottomBar.ConfirmQuestion = extractConflictQuestion(m.extractPlan)
			bottomBar.ConfirmOptions = "(y)es / (n)o"
		} else if m.crashErr != nil {
			// A recovered crash outranks a load error: it is the one thing
			// the user needs to know about, and it may still be relevant.
			bottomBar.Error = m.crashErr.Error()
		} else if m.opErr != nil {
			// An operation failure is what the user just caused, so it
			// outranks a listing error. loadErr stays on the model, so the
			// next reload can show it once the operation message is gone.
			bottomBar.Error = m.opErr.Error()
		} else if m.loadErr != nil {
			bottomBar.Error = m.loadErr.Error()
		} else if m.themeErr != nil {
			// A refused palette stands until a readable one replaces it, so
			// it is shown below the transient errors but above a mere result:
			// the colours on screen are not the theme the user asked for.
			bottomBar.Error = m.themeErr.Error()
		} else if m.opResult != "" {
			bottomBar.OpResult = m.opResult
		} else if m.listTruncatedOf(m.activePane) {
			// The listing stopped at the read cap: what is on screen is a
			// prefix of the directory, and the user has to be told rather
			// than left believing the directory ends there.
			bottomBar.OpResult = fmt.Sprintf("listing truncated: showing %d entries", m.visibleCount(m.activePane))
		} else if layout.PreviewSuppressed() {
			// The preview is on, but the layout gave its column to the file
			// panes because the terminal is too narrow for both. Say so, so
			// the missing panel does not look like Shift+I's "off".
			bottomBar.OpResult = previewSuppressedNote
		}
	}
	bottomRendered := bottomBar.Render()

	view := layout.Render(topBar.Render(), leftRendered, rightRendered, previewRendered, debugRendered, bottomRendered)

	// The finder sits on top of the finished layout rather than replacing it,
	// so the panes stay visible and the terminal is not left with a blank
	// grid behind the panel.
	if m.fuzzyActive {
		finder := ui.NewFuzzyFinder(m.width, m.height, m.theme)
		finder.Focused = true
		finder.Input = m.fuzzyInput
		finder.Results = m.fuzzyResults
		finder.Cursor = m.fuzzyCursor
		finder.Loading = m.fuzzyLoading
		finder.Root = m.fuzzyRoot
		finder.Spinner = m.fuzzySpinner
		finder.Truncated = m.fuzzyTruncated
		view = ui.OverlayCentered(view, finder.Render(), m.width)
	}

	if m.searchActive {
		view = ui.OverlayCentered(view, m.renderSearchOverlay(), m.width)
	}

	if m.keyListActive {
		keyList := ui.NewKeyList(m.width, m.height, m.theme)
		keyList.Focused = true
		keyList.Input = m.keyListQuery
		keyList.Cursor = m.keyListCursor
		view = ui.OverlayCentered(view, keyList.Render(), m.width)
	}

	if m.trashActive {
		view = ui.OverlayCentered(view, m.renderTrashOverlay(), m.width)
	}

	if m.propertiesActive {
		view = ui.OverlayCentered(view, m.renderPropertiesOverlay(), m.width)
	}

	if m.bookmarksActive {
		view = ui.OverlayCentered(view, m.renderBookmarksOverlay(), m.width)
	}

	if m.mountsActive {
		view = ui.OverlayCentered(view, m.renderMountsOverlay(), m.width)
	}

	// The context menu is drawn last, over every other panel: it is the thing
	// the user is aiming at, and anything over it would hide the item about to
	// be clicked. The placement is the clamped one the mouse is hit-tested
	// against, so the panel appears exactly where a click is expected to land.
	if m.menu != nil {
		place := m.menuPlacement()
		// The overlay is told the panel's own size, not the screen's: it
		// splices the panel over the frame, and a panel sized by the screen
		// would wipe out everything to the right of the menu and leave a
		// hole the width of the terminal.
		view = ui.OverlayAt(view, place.panel.Render(), place.x, place.y, place.width, place.height)
	}

	// The frame is composed. The next write to the terminal is the one the
	// user sees, so this is the moment the startup is measured from.
	m.startup.FrameReady()

	return tea.NewView(view)
}
