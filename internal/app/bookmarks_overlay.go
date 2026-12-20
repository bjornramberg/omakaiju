package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// homeBookmarkRow resolves the derived $HOME entry the overlay always shows
// first, unless it was deleted for this session. It is not stored in the
// model's bookmark slice, so deleting it only sets homeBookmarkHidden.
func (m Model) homeBookmarkRow() (config.Bookmark, bool) {
	if m.homeBookmarkHidden {
		return config.Bookmark{}, false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return config.Bookmark{}, false
	}
	return config.Bookmark{Label: "home", Path: home}, true
}

// bookmarkRows is the list the overlay draws and walks: the derived home
// entry first, then the session's runtime bookmarks in insertion order.
func (m Model) bookmarkRows() []config.Bookmark {
	rows := make([]config.Bookmark, 0, len(m.bookmarks)+1)
	if home, ok := m.homeBookmarkRow(); ok {
		rows = append(rows, home)
	}
	rows = append(rows, m.bookmarks...)
	return rows
}

// openBookmarks opens the modal bookmarks overlay. Its list is model state,
// so no command runs until Enter jumps to a directory.
func (m Model) openBookmarks() (tea.Model, tea.Cmd) {
	m.bookmarksActive = true
	m.bookmarksCursor = 0
	return m, nil
}

// closeBookmarks dismisses the overlay and forgets the cursor. The session's
// bookmarks and the home-hidden flag are left as they are.
func (m *Model) closeBookmarks() {
	m.bookmarksActive = false
	m.bookmarksCursor = 0
}

// handleBookmarksKeys drives the bookmarks overlay, modal like the trash and
// properties panels. The arrows (and pgup/pgdown/home/end) walk the list,
// 'a' adds the active pane's directory without a prompt (labelled with its
// base name), 'd' removes the selected entry for this session, Enter jumps
// the active pane to the selected directory, and Esc/q close the panel.
//
// A jump to a directory that has vanished closes the overlay and reports the
// failure through opErr: the panel is a launcher, not a place to stay while
// the pane stays where it was.
func (m Model) handleBookmarksKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.bookmarkRows()
	switch keyID(msg) {
	case "esc", "q":
		m.closeBookmarks()
		return m, nil
	case "up":
		m.moveBookmarksCursor(-1)
	case "down":
		m.moveBookmarksCursor(1)
	case "pgup":
		m.moveBookmarksCursor(-m.bookmarksPageSize())
	case "pgdown":
		m.moveBookmarksCursor(m.bookmarksPageSize())
	case "home":
		m.moveBookmarksCursor(-len(rows))
	case "end":
		m.moveBookmarksCursor(len(rows))
	case "a":
		dir := m.rawPath(m.activePane)
		if dir == "" {
			return m, nil
		}
		label := filepath.Base(dir)
		next := make([]config.Bookmark, 0, len(m.bookmarks)+1)
		next = append(next, m.bookmarks...)
		next = append(next, config.Bookmark{Label: label, Path: dir})
		m.bookmarks = next
		m.bookmarksCursor = len(m.bookmarkRows()) - 1
		m.opErr = nil
		m.opResult = "added " + label
	case "d":
		if len(rows) == 0 {
			return m, nil
		}
		cursor := m.bookmarksCursor
		if cursor >= len(rows) {
			cursor = len(rows) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		selected := rows[cursor]
		_, homeShown := m.homeBookmarkRow()
		if homeShown && cursor == 0 {
			m.homeBookmarkHidden = true
		} else {
			index := cursor
			if homeShown {
				index--
			}
			if index < 0 || index >= len(m.bookmarks) {
				return m, nil
			}
			next := make([]config.Bookmark, 0, len(m.bookmarks)-1)
			next = append(next, m.bookmarks[:index]...)
			next = append(next, m.bookmarks[index+1:]...)
			m.bookmarks = next
		}
		m.moveBookmarksCursor(0)
		m.opErr = nil
		m.opResult = "removed " + selected.Label
	case "enter":
		if len(rows) == 0 {
			return m, nil
		}
		cursor := m.bookmarksCursor
		if cursor >= len(rows) {
			cursor = len(rows) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		selected := rows[cursor]
		m.closeBookmarks()
		info, err := os.Stat(selected.Path)
		if err != nil {
			m.opErr = fmt.Errorf("bookmark %s: %w", selected.Path, err)
			m.opResult = ""
			return m, nil
		}
		if !info.IsDir() {
			m.opErr = fmt.Errorf("bookmark %s: not a directory", selected.Path)
			m.opResult = ""
			return m, nil
		}
		m.opErr = nil
		m.opResult = ""
		return m, m.beginLoad(m.activePane, selected.Path)
	}
	return m, nil
}

// moveBookmarksCursor walks the list, stopping at the edges rather than
// wrapping so the highlight never vanishes on a short list.
func (m *Model) moveBookmarksCursor(step int) {
	n := len(m.bookmarkRows())
	if n == 0 {
		m.bookmarksCursor = 0
		return
	}
	cursor := m.bookmarksCursor + step
	if cursor >= n {
		cursor = n - 1
	}
	if cursor < 0 {
		cursor = 0
	}
	m.bookmarksCursor = cursor
}

// bookmarksPageSize is how many bookmarks fit in the panel, used by
// pgup/pgdown and by the list window. Each bookmark takes two rows: its label
// and its path.
func (m Model) bookmarksPageSize() int {
	budget := m.height - 4
	if budget < 1 {
		budget = 1
	}
	// Header, a blank separator, and the footer are always drawn. The result
	// or error line and the two overflow markers take rows as well.
	chrome := 3 + 2
	if m.opErr != nil || m.opResult != "" {
		chrome += 2
	}
	rows := (budget - chrome) / 2
	if rows < 1 {
		rows = 1
	}
	if rows > 10 {
		rows = 10
	}
	return rows
}

// bookmarkRowsWindow returns the slice of bookmarks the panel draws and
// whether the list continues above or below it.
func (m Model) bookmarkRowsWindow(total int) (start, end int, above, below bool) {
	rows := m.bookmarksPageSize()
	if total <= rows {
		return 0, total, false, false
	}
	start = m.bookmarksCursor - rows/2
	if start < 0 {
		start = 0
	}
	if start > total-rows {
		start = total - rows
	}
	end = start + rows
	return start, end, start > 0, end < total
}

// renderBookmarksOverlay draws the bookmarks panel in the same bordered panel
// style as the trash overlay. Long labels end-truncate and long paths
// left-truncate so the deepest part of the directory stays readable at narrow
// widths.
func (m Model) renderBookmarksOverlay() string {
	style := m.theme.PreviewPanelFocused().Padding(1, 1)
	width := m.overlayBoxWidth()
	contentWidth := m.overlayContentWidth()

	header := m.theme.AccentText().Bold(true).Render(" bookmarks ")
	lines := []string{header, ""}

	rows := m.bookmarkRows()
	switch {
	case len(rows) == 0:
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd("no bookmarks", contentWidth)))
	default:
		cursor := m.bookmarksCursor
		if cursor >= len(rows) {
			cursor = len(rows) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		start, end, above, below := m.bookmarkRowsWindow(len(rows))
		if above {
			lines = append(lines, m.theme.StatusText().Render("  ..."))
		}
		for i := start; i < end; i++ {
			lines = append(lines, m.renderBookmarkRow(rows[i], i == cursor, contentWidth)...)
		}
		if below {
			lines = append(lines, m.theme.StatusText().Render("  ..."))
		}
	}

	if m.opErr != nil {
		msg := ui.TruncateEnd("Error: "+ui.SanitizeName(m.opErr.Error()), contentWidth)
		lines = append(lines, m.theme.ErrorText().Render(msg))
	} else if m.opResult != "" {
		msg := ui.TruncateEnd(ui.SanitizeName(m.opResult), contentWidth)
		lines = append(lines, m.theme.AccentText().Render(msg))
	}

	lines = append(lines, "", m.theme.StatusText().Render(m.bookmarksFooter(contentWidth)))

	// On a short terminal blank separators are the only rows that can go;
	// dropping them keeps the header, entries and footer on screen.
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

// renderBookmarkRow draws one bookmark on two rows: its label with the
// selection marker, then its path indented beneath it. Splitting them keeps
// both readable at the minimum width where a single line would cut the path
// down to almost nothing.
func (m Model) renderBookmarkRow(bm config.Bookmark, active bool, width int) []string {
	label := ui.SanitizeName(bm.Label)
	marker := "  "
	if active {
		marker = "▸ "
	}
	labelText := marker + ui.TruncateName(label, width-2)
	style := m.theme.FileItem()
	if active {
		style = m.theme.FileItemActive()
	}
	first := style.UnsetPaddingLeft().UnsetPaddingRight().Render(labelText)

	path := ui.SanitizeName(bm.Path)
	const indent = "  "
	avail := width - len(indent)
	if avail < 1 {
		avail = 1
	}
	second := m.theme.StatusText().Render(ui.TruncateEnd(indent+ui.TrimPathLeft(path, avail), width))
	return []string{first, second}
}

// bookmarksFooter holds the key hints, dropping the movement hint on narrow
// panels rather than letting the footer wrap or lose how to close.
func (m Model) bookmarksFooter(width int) string {
	hint := "up/down a:add d:delete enter:jump esc:close"
	if ui.DisplayWidth(hint) > width {
		hint = "a:add d:delete enter:jump esc:close"
	}
	if ui.DisplayWidth(hint) > width {
		hint = "a:add d:delete enter:jump"
	}
	return ui.TruncateEnd(hint, width)
}
