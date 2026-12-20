package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// searchContentResultMsg carries the result of a content search run in the
// background. gen identifies the run so a result from a search that was
// cancelled, closed or superseded is dropped instead of overwriting the
// overlay.
type searchContentResultMsg struct {
	gen     int
	results []fs.ContentMatch
	stats   fs.SearchStats
	err     error
}

// searchContentCmd runs SearchContent off the event loop with ctx, so Esc can
// cancel the walk and the file reads instead of letting them finish for an
// overlay the user has already left.
func searchContentCmd(ctx context.Context, root, query string, gen int) tea.Cmd {
	return safeCmd("content-search", func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		matches, stats, err := fs.SearchContent(ctx, root, query)
		if ctx.Err() != nil {
			return nil
		}
		return searchContentResultMsg{gen: gen, results: matches, stats: stats, err: err}
	})
}

// openSearch opens the modal content search overlay with an empty query.
// The search itself does not run until Enter: typing edits the query, and the
// walk starts against whichever directory the active pane is showing then.
func (m Model) openSearch() (tea.Model, tea.Cmd) {
	m.cancelSearch()
	m.searchActive = true
	m.searchInput = ""
	m.searchResults = nil
	m.searchCursor = 0
	m.searchRunning = false
	m.searchDone = false
	m.searchRoot = m.rawPath(m.activePane)
	m.searchStats = fs.SearchStats{}
	m.searchHint = ""
	m.searchGen++
	return m, nil
}

// cancelSearch stops the search in flight, if any, and forgets its cancel
// function. Closing the overlay or cancelling the run calls it so the walk
// and its reads stop.
func (m *Model) cancelSearch() {
	if m.searchCancel != nil {
		m.searchCancel()
		m.searchCancel = nil
	}
}

// clearSearch dismisses the overlay, cancels any run and drops the results so
// the memory can be collected. The generation moves on so a result still in
// flight cannot repopulate a closed overlay.
func (m *Model) clearSearch() {
	m.cancelSearch()
	m.searchActive = false
	m.searchInput = ""
	m.searchResults = nil
	m.searchCursor = 0
	m.searchRunning = false
	m.searchDone = false
	m.searchRoot = ""
	m.searchStats = fs.SearchStats{}
	m.searchHint = ""
	m.searchGen++
}

// returnToSearchInput leaves the results view for the query input, keeping
// the query text so the user can edit it and search again.
func (m *Model) returnToSearchInput() {
	m.searchDone = false
	m.searchResults = nil
	m.searchCursor = 0
	m.searchStats = fs.SearchStats{}
	m.searchHint = ""
	m.searchGen++
}

// startSearch begins a new search for the typed query over the active pane's
// current directory. The generation identifies this run; cancelling or starting
// another run moves it on so the old result is discarded.
func (m *Model) startSearch() tea.Cmd {
	m.cancelSearch()
	m.searchGen++
	gen := m.searchGen
	m.searchRoot = m.rawPath(m.activePane)
	root := m.searchRoot
	query := m.searchInput
	m.searchResults = nil
	m.searchCursor = 0
	m.searchStats = fs.SearchStats{}
	m.searchDone = false
	m.searchRunning = true
	m.searchHint = ""

	ctx, cancel := context.WithCancel(context.Background())
	m.searchCancel = cancel
	return searchContentCmd(ctx, root, query, gen)
}

// handleSearchKeys drives the content search overlay. In the query input,
// printable keys edit the query, Enter runs the search (an empty query only
// shows a hint) and Esc closes. While the search runs, Esc cancels it and
// returns to the query with a cancelled note. In the results list, the arrows
// and ctrl+j/k move, Enter jumps to the selected file and Esc/backspace returns
// to the query.
func (m Model) handleSearchKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keyStr := keyID(msg)

	if m.searchRunning {
		if keyStr == "esc" {
			m.cancelSearch()
			m.searchGen++
			m.searchRunning = false
			m.searchHint = "cancelled"
			return m, nil
		}
		return m, nil
	}

	if m.searchDone {
		switch keyStr {
		case "esc", "backspace":
			m.returnToSearchInput()
		case "enter":
			if m.searchCursor < 0 || m.searchCursor >= len(m.searchResults) {
				return m, nil
			}
			selected := m.searchResults[m.searchCursor]
			full := filepath.Join(m.searchRoot, selected.Path)
			dir := filepath.Dir(full)
			// Land the cursor on the matched file, not the top of its
			// directory: the pending listing commits the path and restores
			// the name once its rows arrive, as the fuzzy finder does.
			m.setRestore(m.activePane, filepath.Base(full))
			m.clearSearch()
			return m, m.beginLoad(m.activePane, dir)
		case "down", "ctrl+j":
			if m.searchCursor < len(m.searchResults)-1 {
				m.searchCursor++
			}
		case "up", "ctrl+k":
			if m.searchCursor > 0 {
				m.searchCursor--
			}
		}
		return m, nil
	}

	switch keyStr {
	case "esc":
		m.clearSearch()
		return m, nil
	case "enter":
		if strings.TrimSpace(m.searchInput) == "" {
			m.searchHint = "type a query"
			return m, nil
		}
		return m, m.startSearch()
	case "backspace":
		if r := []rune(m.searchInput); len(r) > 0 {
			m.searchInput = string(r[:len(r)-1])
		}
		m.searchHint = ""
		return m, nil
	}

	if r, ok := printableKeyRune(msg); ok {
		m.searchInput += string(r)
		m.searchHint = ""
	}
	return m, nil
}

// searchPageSize is how many result rows fit in the panel, used by the list
// window. The header, separators, stats line, footer and overflow markers take
// the rest of the height.
func (m Model) searchPageSize() int {
	budget := m.height - 4
	if budget < 1 {
		budget = 1
	}
	// Header, blank separator, stats line, blank separator and footer, plus
	// room for the two overflow markers.
	chrome := 5 + 2
	rows := budget - chrome
	if rows < 1 {
		rows = 1
	}
	if rows > 10 {
		rows = 10
	}
	return rows
}

// searchWindow returns the slice of results the panel draws and whether the
// list continues above or below it.
func (m Model) searchWindow() (start, end int, above, below bool) {
	rows := m.searchPageSize()
	total := len(m.searchResults)
	if total <= rows {
		return 0, total, false, false
	}
	start = m.searchCursor - rows/2
	if start < 0 {
		start = 0
	}
	if start > total-rows {
		start = total - rows
	}
	end = start + rows
	return start, end, start > 0, end < total
}

// searchStatsLine is the one-line summary under the results, in the app's
// voice: how many matches were found and how much of the tree was covered.
func (m Model) searchStatsLine() string {
	line := fmt.Sprintf("%d matches in %d files scanned (%d skipped)",
		len(m.searchResults), m.searchStats.Scanned, m.searchStats.Skipped)
	if m.searchStats.Truncated {
		line += " (partial)"
	}
	return line
}

// renderSearchOverlay draws the content search panel in the same bordered box
// as the trash and mounts overlays. The query input is shown until Enter runs
// a search; the results then replace it, with the relative paths and a stats
// line.
func (m Model) renderSearchOverlay() string {
	style := m.theme.PreviewPanelFocused().Padding(1, 1)
	width := m.overlayBoxWidth()
	contentWidth := m.overlayContentWidth()

	header := m.theme.AccentText().Bold(true).Render(" search content ")
	lines := []string{header, ""}

	if m.searchDone {
		if len(m.searchResults) == 0 {
			lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd("no matches", contentWidth)))
		} else {
			cursor := m.searchCursor
			if cursor >= len(m.searchResults) {
				cursor = len(m.searchResults) - 1
			}
			if cursor < 0 {
				cursor = 0
			}
			start, end, above, below := m.searchWindow()
			if above {
				lines = append(lines, m.theme.StatusText().Render("  ..."))
			}
			for i := start; i < end; i++ {
				lines = append(lines, m.renderSearchRow(m.searchResults[i].Path, i == cursor, contentWidth))
			}
			if below {
				lines = append(lines, m.theme.StatusText().Render("  ..."))
			}
		}
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd(m.searchStatsLine(), contentWidth)))
		if m.searchHint != "" {
			lines = append(lines, m.theme.AccentText().Render(ui.TruncateEnd(ui.SanitizeName(m.searchHint), contentWidth)))
		}
	} else {
		prompt := m.theme.AccentText().Render("> ")
		inputWidth := contentWidth - 2
		if inputWidth < 1 {
			inputWidth = 1
		}
		input := m.theme.Text().Render(ui.TruncateEnd(m.searchInput, inputWidth))
		lines = append(lines, prompt+input)
		switch {
		case m.searchRunning:
			label := "searching"
			if m.searchRoot != "" {
				label += " " + ui.SanitizeName(m.searchRoot)
			}
			lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd(label, contentWidth)))
		case m.searchHint != "":
			lines = append(lines, m.theme.AccentText().Render(ui.TruncateEnd(ui.SanitizeName(m.searchHint), contentWidth)))
		}
	}

	lines = append(lines, "", m.theme.StatusText().Render(m.searchFooter(contentWidth)))

	// On a short terminal the blank separators are the only rows that can go;
	// dropping them keeps the header, input/results, stats and footer on
	// screen.
	budget := m.height - 4
	if budget < 1 {
		budget = 1
	}
	for len(lines) > budget {
		dropped := false
		for i := len(lines) - 2; i >= 0; i-- {
			if lines[i] == "" {
				lines = append(lines[:i], lines[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			break
		}
	}

	return style.
		Width(width).
		MaxWidth(width).
		Render(strings.Join(lines, "\n"))
}

// renderSearchRow draws one result path, selected or not. The path is relative
// to the search root and is shortened from the left at narrow widths so the
// filename and its nearest directories stay visible.
func (m Model) renderSearchRow(path string, active bool, width int) string {
	marker := "  "
	if active {
		marker = "▸ "
	}
	avail := width - ui.DisplayWidth(marker)
	if avail < 1 {
		avail = 1
	}
	text := marker + ui.TrimPathLeft(ui.SanitizeName(path), avail)
	style := m.theme.FileItem()
	if active {
		style = m.theme.FileItemActive()
	}
	return style.UnsetPaddingLeft().UnsetPaddingRight().Render(ui.TruncateEnd(text, width))
}

// searchFooter holds the key hints, dropping optional hints on narrow panels
// rather than letting the footer wrap or lose how to cancel.
func (m Model) searchFooter(width int) string {
	if m.searchRunning {
		return ui.TruncateEnd("esc:cancel", width)
	}
	if m.searchDone {
		hint := "up/down enter:jump esc:back"
		if ui.DisplayWidth(hint) > width {
			hint = "enter:jump esc:back"
		}
		if ui.DisplayWidth(hint) > width {
			hint = "esc:back"
		}
		return ui.TruncateEnd(hint, width)
	}
	hint := "enter:search esc:close"
	if ui.DisplayWidth(hint) > width {
		hint = "esc:close"
	}
	return ui.TruncateEnd(hint, width)
}
