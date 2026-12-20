package app

import (
	"context"
	"fmt"
	"os"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// previewRequest identifies the background load that is in flight.
//
// The model keeps the request so a second updatePreview for the same file and
// version does not start another load, and so a result can be recognised as
// the answer to the request that is still wanted. There is at most one; a load
// whose version is no longer the model's previewVersion belongs to a preview
// the user has left.
//
// The stamp is not part of the request: it is read from the file inside the
// load's goroutine so the event loop never waits on a stat, and it arrives
// with the result.
type previewRequest struct {
	path    string
	version int
}

// updatePreview points the preview at the file under the cursor and asks for
// it to be loaded.
//
// The load happens in the background. Reading a file and colouring it is slow
// enough to be felt — a thousand lines of source takes tens of milliseconds —
// and the user pressed an arrow key to move the cursor. Doing it here would
// make every keypress wait for the disk. The stat that identifies the file's
// version happens there too: a mount that has stalled turns a synchronous
// stat into a frozen interface, so the stamp is gathered with the load and
// returned with its result.
//
// The preview is identified by its path and its stamp (size and modification
// time). Keying it on the path alone meant a file edited, overwritten or
// replaced on disk kept showing its old contents until the cursor left it and
// came back. Since the stamp arrives with the result, updatePreview cannot
// compare it before loading. A request for the same path therefore runs a
// verification load: the command stats the file first and, when the stamp
// still matches the cached content, returns the stamp without reading or
// highlighting the file again. The receipt compares the returned stamp and
// version with the current preview and keeps what is already drawn when they
// match.
//
// The preview is also identified by previewVersion. Each change to what should
// be on screen moves the version on, so a load that was started for the old
// preview is dropped when it arrives instead of replacing the new one.
//
// Starting a load cancels the one in flight: the context travels into the
// reader and highlighter, so work for a file the cursor has left stops instead
// of finishing for a screen that is gone.
//
// Nothing is gathered while the layout has no column for the preview. The
// request is kept, so the preview is built when the terminal is wide enough
// again without the cursor having to move.
//
// The returned command must be dispatched by the caller.
func (m *Model) updatePreview() tea.Cmd {
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	path := ""
	if cursor == parentCursor {
		// The ".." row is a directory like any other: the preview shows the
		// one above, which is what the user is about to step into.
		path = m.parentPath(m.activePane)
	} else if cursor >= 0 && cursor < len(files) {
		path = files[cursor].Path
	}

	// Another file is a new preview. Moving the version on makes any load
	// still running for the previous preview stale: its colours and contents
	// were gathered for a screen that no longer exists. The reading position
	// belongs to the file being left, so the new preview starts at the top.
	if path != m.previewPath {
		m.cancelPreview()
		m.previewPath = path
		m.previewScroll = 0
		m.previewStamp = ""
		m.previewContent = ui.Content{}
		m.previewCachePath = ""
		m.previewCacheStamp = ""
		m.previewPending = previewRequest{}
		m.previewDirty = false
		m.previewVersion++

		// Nothing is drawn for an empty cursor, or for a preview the layout
		// has no column for. Recording the path is enough: when the terminal
		// grows again, the current preview is seen to have no content yet and
		// is gathered then.
		if path == "" || !m.previewDrawn() {
			m.previewLoading = false
			return nil
		}

		return m.startPreviewLoad(path)
	}

	if path == "" {
		m.previewLoading = false
		return nil
	}

	// The preview has no column at the moment, so there is nothing to gather
	// for it. It keeps the request and its content, and returns as soon as
	// the layout gives it room again.
	if !m.previewDrawn() {
		m.previewLoading = false
		return nil
	}

	// A load for exactly this preview is still running. Its stamp is read in
	// the background and may already be out of date, but starting another
	// full read and highlight per change stacks stale work faster than it can
	// finish: a copy growing beside the cursor, a download still landing. The
	// running load is marked to be checked once more when it lands instead,
	// which keeps at most one in flight. This is the old "same stamp" dedup
	// moved off the event loop: the stamp cannot be compared here without the
	// stat the background command exists to carry, so dedup is by path and
	// version and the receipt verifies the stamp.
	if m.previewPending == (previewRequest{path: path, version: m.previewVersion}) {
		m.previewDirty = true
		return nil
	}

	// This preview is current but its content has not been verified for this
	// moment: the theme was reloaded, a result was dropped, the file may have
	// changed again on disk, or the preview has just come back into view.
	// Start the load now; if the file's stamp still matches the cached stamp
	// the command returns it without reading or highlighting again.
	return m.startPreviewLoad(path)
}

// previewScrollRows is how many lines one preview scroll step moves. It uses
// the same three-line notch as the wheel's listing scroll so the keyboard and
// the wheel feel alike.
const previewScrollRows = wheelRows

// previewMaxScroll is the largest first-line offset the current preview can
// be scrolled to. Only a loaded text preview in a drawn panel scrolls; every
// other preview returns zero so the offset cannot run away on metadata or
// while a load is still arriving.
func (m Model) previewMaxScroll() int {
	if !m.previewDrawn() || m.previewPath == "" || m.previewCachePath != m.previewPath {
		return 0
	}
	return ui.PreviewMaxScroll(m.previewContent, m.layout().PreviewHeight())
}

// clampedPreviewScroll is the offset to draw with, clamped against the current
// content and panel height without changing the stored state. View uses it so
// a resized or shrunk preview never draws a blank page; scrollPreview and the
// receipt settle the stored value.
func (m Model) clampedPreviewScroll() int {
	offset := m.previewScroll
	if offset < 0 {
		offset = 0
	}
	if max := m.previewMaxScroll(); offset > max {
		offset = max
	}
	return offset
}

// clampPreviewScroll settles the stored offset after the content or geometry
// changed. A preview that is not drawn keeps its place so toggling or
// resizing it back does not lose the reading position.
func (m *Model) clampPreviewScroll() {
	if m.previewScroll < 0 {
		m.previewScroll = 0
	}
	if !m.previewDrawn() {
		return
	}
	if max := m.previewMaxScroll(); m.previewScroll > max {
		m.previewScroll = max
	}
}

// scrollPreview moves the text preview by delta lines, clamped so the last
// page always fills the panel and scrolling past either end stays put.
func (m *Model) scrollPreview(delta int) {
	if !m.previewDrawn() {
		return
	}
	max := m.previewMaxScroll()
	if max == 0 {
		m.previewScroll = 0
		return
	}
	m.previewScroll += delta
	if m.previewScroll < 0 {
		m.previewScroll = 0
	}
	if m.previewScroll > max {
		m.previewScroll = max
	}
}

// startPreviewLoad dispatches the load for path and cancels the one in flight.
//
// knownStamp is the stamp of the content already cached for path, when there
// is any. The command stats the file first; a matching stamp means the cached
// content is still current and the load returns without reading the file.
func (m *Model) startPreviewLoad(path string) tea.Cmd {
	m.cancelPreview()
	ctx, cancel := context.WithCancel(context.Background())
	m.previewCancel = cancel
	m.previewDirty = false

	knownStamp := ""
	if m.previewCachePath == path && m.previewCacheStamp != "" && m.previewCacheStamp == m.previewStamp {
		knownStamp = m.previewCacheStamp
	}
	m.previewPending = previewRequest{path: path, version: m.previewVersion}
	m.previewLoading = true
	return loadPreviewCmd(ctx, path, knownStamp, m.previewVersion, m.theme)
}

// cancelPreview stops the preview load in flight, if any, and forgets its
// cancel function.
func (m *Model) cancelPreview() {
	if m.previewCancel != nil {
		m.previewCancel()
		m.previewCancel = nil
	}
}

// previewStamp identifies a file's contents. Size and modification time are
// enough to notice an edit, an overwrite or a rename over the old file, all of
// which leave the path unchanged. It runs inside loadPreviewCmd's goroutine,
// never on the update loop.
func previewStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

// loadPreviewCmd gathers a preview in the background.
//
// The stamp is read here, off the event loop, and travels with the result so
// Update can tell whether it belongs to the file version on screen. When the
// stamp still matches the cached content the file is not read or highlighted
// again; otherwise ui.LoadCtx reads and colours it with ctx, so cancellation
// stops the work at the next chunk, line or token.
func loadPreviewCmd(ctx context.Context, path, knownStamp string, version int, theme config.Theme) tea.Cmd {
	return safeCmd("preview", func() tea.Msg {
		if ctx.Err() != nil {
			// Cancelled before the load began: there is nothing to report,
			// and the latest preview's request owns the model now.
			return nil
		}
		stamp := previewStamp(path)
		if ctx.Err() != nil {
			return nil
		}
		if knownStamp != "" && stamp == knownStamp {
			// The file still has the version whose content is cached. Return
			// the stamp so the receipt recognises it as unchanged without a
			// read and a highlight.
			return previewLoadedMsg{path: path, stamp: stamp, version: version}
		}
		content := ui.LoadCtx(ctx, path, theme)
		if ctx.Err() != nil {
			return nil
		}
		return previewLoadedMsg{path: path, stamp: stamp, version: version, content: content}
	})
}
