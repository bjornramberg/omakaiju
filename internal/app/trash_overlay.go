package app

import (
	"fmt"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// handleTrashOverlayKeys drives the trash overlay, modal like the fuzzy
// finder and key list. The arrows walk the entries, r restores the selected
// entry, Shift+E asks to empty the home trash and the per-filesystem trashes,
// and Esc/q close the panel.
//
// Emptying is two steps: the first Shift+E only arms the question, and only a
// second Shift+E empties the trash. Enter and Esc cancel the question, which
// matches the rule that Enter is always the safe answer.
func (m Model) handleTrashOverlayKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keyStr := keyID(msg)

	if m.trashConfirmEmpty {
		switch keyStr {
		case "shift+e":
			m.trashConfirmEmpty = false
			m.opErr = nil
			m.opResult = "emptying trash..."
			return m, trashEmptyCmd()
		case "enter", "esc":
			m.trashConfirmEmpty = false
			m.opResult = "cancelled"
			return m, nil
		}
		return m, nil
	}

	switch keyStr {
	case "esc", "q":
		m.closeTrash()
		return m, nil
	case "up":
		m.moveTrashCursor(-1)
	case "down":
		m.moveTrashCursor(1)
	case "pgup":
		m.moveTrashCursor(-m.trashPageSize())
	case "pgdown":
		m.moveTrashCursor(m.trashPageSize())
	case "home":
		m.moveTrashCursor(-len(m.trashEntries))
	case "end":
		m.moveTrashCursor(len(m.trashEntries))
	case "r":
		if m.trashLoading || len(m.trashEntries) == 0 {
			return m, nil
		}
		if m.trashCursor < 0 || m.trashCursor >= len(m.trashEntries) {
			return m, nil
		}
		row := m.trashEntries[m.trashCursor]
		if row.CollectionErr != nil {
			// An error row stands for a collection that could not be
			// listed; there is no entry to restore, so skip it.
			return m, nil
		}
		entry := row.Entry
		if entry.Path == "" || entry.InfoPath == "" {
			// An orphan payload has no record saying where it came from, so
			// Restore has nothing to put back. Refuse plainly rather than
			// handing the user a command that can only fail obscurely.
			m.opErr = fmt.Errorf("cannot restore %s: origin unknown", entry.Name)
			m.opResult = ""
			return m, nil
		}
		m.opErr = nil
		m.opResult = "restoring " + entry.Name + "..."
		return m, restoreTrashCmd(entry)
	case "shift+e":
		if m.trashLoading {
			return m, nil
		}
		m.trashConfirmEmpty = true
		m.opResult = ""
		return m, nil
	}
	return m, nil
}

// closeTrash dismisses the overlay and forgets the listing. The generation
// moves on so a listing still in flight cannot repopulate a closed panel.
func (m *Model) closeTrash() {
	m.trashActive = false
	m.trashLoading = false
	m.trashEntries = nil
	m.trashCursor = 0
	m.trashRoot = ""
	m.trashOtherRoots = 0
	m.trashConfirmEmpty = false
	m.trashGen++
}

// trashEmptyQuestion names what the armed confirm will empty: the home trash
// alone when no per-filesystem trash was discovered, or the home trash and the
// count of per-filesystem trashes.
func (m Model) trashEmptyQuestion() string {
	if m.trashOtherRoots > 0 {
		return fmt.Sprintf("empty home trash and %d per-filesystem trashes permanently?", m.trashOtherRoots)
	}
	return "Empty the home trash?"
}

// wrapOverlayText breaks text on spaces so it fits width without relying on
// lipgloss to wrap a styled line, which would change the panel's height. A
// single word wider than width is end-truncated instead.
func wrapOverlayText(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	current := ""
	for _, word := range words {
		if current == "" {
			if ui.DisplayWidth(word) > width {
				current = ui.TruncateEnd(word, width)
			} else {
				current = word
			}
			continue
		}
		if ui.DisplayWidth(current)+1+ui.DisplayWidth(word) <= width {
			current += " " + word
			continue
		}
		lines = append(lines, current)
		if ui.DisplayWidth(word) > width {
			current = ui.TruncateEnd(word, width)
		} else {
			current = word
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

// moveTrashCursor walks the listing, stopping at the edges rather than
// wrapping so the highlight never jumps to the other end.
func (m *Model) moveTrashCursor(step int) {
	n := len(m.trashEntries)
	if n == 0 {
		m.trashCursor = 0
		return
	}
	cursor := m.trashCursor + step
	if cursor >= n {
		cursor = n - 1
	}
	if cursor < 0 {
		cursor = 0
	}
	m.trashCursor = cursor
}

// overlayBoxWidth matches the fuzzy finder and key list on wide terminals and
// widens to the full terminal at the minimum width so the destructive
// question and its answers stay readable.
func (m Model) overlayBoxWidth() int {
	w := m.width - 8
	if w > 100 {
		w = 100
	}
	if w < 44 && m.width >= 44 {
		w = m.width
	}
	if w < 24 {
		w = 24
	}
	if w > m.width && m.width > 0 {
		w = m.width
	}
	return w
}

// overlayContentWidth is the space inside the border and one cell of horizontal
// padding. It is the width every row is truncated to so lipgloss never wraps
// a row onto a second line.
func (m Model) overlayContentWidth() int {
	w := m.overlayBoxWidth() - 2 /*border*/ - 2 /*padding*/
	if w < 1 {
		w = 1
	}
	return w
}

// trashPageSize is how many entries fit in the panel, used by pgup/pgdown and
// by the list window. Each entry takes two rows: its name and its origin.
func (m Model) trashPageSize() int {
	budget := m.height - 4
	if budget < 1 {
		budget = 1
	}
	// Header, a blank separator, and the footer are always drawn. The result
	// or confirm lines and the two overflow markers take rows as well.
	chrome := 3 + 2
	if m.trashConfirmEmpty || m.opErr != nil || m.opResult != "" {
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

// trashEntriesWindow returns the slice of entries the panel draws and whether
// the list continues above or below it.
func (m Model) trashEntriesWindow() (start, end int, above, below bool) {
	rows := m.trashPageSize()
	total := len(m.trashEntries)
	if total <= rows {
		return 0, total, false, false
	}
	start = m.trashCursor - rows/2
	if start < 0 {
		start = 0
	}
	if start > total-rows {
		start = total - rows
	}
	end = start + rows
	return start, end, start > 0, end < total
}

// renderTrashOverlay draws the trash panel as a bordered box meant to be
// overlaid on the live layout, the same shape as the fuzzy finder and key
// list panels. It lives in the app rather than ui because the trash view is
// app state; it reuses the theme's panel style and the ui truncation helpers.
func (m Model) renderTrashOverlay() string {
	style := m.theme.PreviewPanelFocused().Padding(1, 1)
	width := m.overlayBoxWidth()
	contentWidth := m.overlayContentWidth()

	header := m.theme.AccentText().Bold(true).Render(" trash ")
	lines := []string{header, ""}

	switch {
	case m.trashLoading:
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd("loading trash...", contentWidth)))
	case len(m.trashEntries) == 0:
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd("trash is empty", contentWidth)))
	default:
		cursor := m.trashCursor
		if cursor >= len(m.trashEntries) {
			cursor = len(m.trashEntries) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		start, end, above, below := m.trashEntriesWindow()
		if above {
			lines = append(lines, m.theme.StatusText().Render("  ..."))
		}
		for i := start; i < end; i++ {
			lines = append(lines, m.renderTrashRow(m.trashEntries[i], i == cursor, contentWidth)...)
		}
		if below {
			lines = append(lines, m.theme.StatusText().Render("  ..."))
		}
	}

	if m.trashConfirmEmpty {
		for _, line := range wrapOverlayText(m.trashEmptyQuestion(), contentWidth) {
			lines = append(lines, m.theme.AccentText().Render(line))
		}
		armed := ui.TruncateEnd("press shift+e again to empty permanently", contentWidth)
		lines = append(lines, m.theme.StatusText().Render(armed))
	} else if m.opErr != nil {
		msg := ui.TruncateEnd("Error: "+ui.SanitizeName(m.opErr.Error()), contentWidth)
		lines = append(lines, m.theme.ErrorText().Render(msg))
	} else if m.opResult != "" {
		msg := ui.TruncateEnd(ui.SanitizeName(m.opResult), contentWidth)
		lines = append(lines, m.theme.AccentText().Render(msg))
	}

	lines = append(lines, "", m.theme.StatusText().Render(m.trashFooter(contentWidth)))

	// On a short terminal blank separators are the only rows that can go;
	// dropping them keeps the header, entries, confirm and footer on screen.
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

// renderTrashRow draws one trash row. An error row is a single line naming
// the collection and why it could not be listed. An entry takes two rows: its
// payload name with the selection marker, then its collection label, origin
// and deletion date. Splitting them keeps both readable at the minimum width
// where a single line would have to cut the origin to almost nothing.
func (m Model) renderTrashRow(row trashRow, active bool, width int) []string {
	marker := "  "
	if active {
		marker = "▸ "
	}
	if row.CollectionErr != nil {
		label := row.Root
		if label == "" {
			label = "trash roots"
		}
		text := marker + ui.SanitizeName(label) + ": " + ui.SanitizeName(row.CollectionErr.Error())
		return []string{m.theme.ErrorText().Render(ui.TruncateEnd(text, width))}
	}

	entry := row.Entry
	name := ui.SanitizeName(entry.Name)
	nameText := marker + ui.TruncateName(name, width-2)
	style := m.theme.FileItem()
	if active {
		style = m.theme.FileItemActive()
	}
	first := style.UnsetPaddingLeft().UnsetPaddingRight().Render(nameText)

	orphan := entry.Path == "" && entry.DeletedAt.IsZero()
	origin := entry.Path
	if orphan || origin == "" {
		origin = "origin unknown"
	} else {
		origin = ui.SanitizeName(origin)
	}
	label := "home"
	if !row.Home {
		if row.Root != "" {
			label = ui.SanitizeName(row.Root)
		} else {
			label = "trash"
		}
	}
	date := ""
	if !entry.DeletedAt.IsZero() {
		date = entry.DeletedAt.Format("2006-01-02")
	}

	const indent = "  "
	avail := width - len(indent)
	if avail < 1 {
		avail = 1
	}
	datePart := ""
	if date != "" {
		datePart = "  " + date
	}
	originBudget := avail - ui.DisplayWidth(datePart)
	if originBudget < 1 {
		// Too narrow for both; show the date on its own row below.
		originBudget = avail
	}
	// Reserve room for the collection label, left-truncating a long root
	// path so its tail (the .Trash directory) stays visible.
	labelBudget := originBudget / 3
	if labelBudget < 1 {
		labelBudget = 1
	}
	if ui.DisplayWidth(label) > labelBudget {
		if row.Home || label == "home" {
			label = ui.TruncateEnd(label, labelBudget)
		} else {
			label = ui.TrimPathLeft(label, labelBudget)
		}
	}
	originBudget -= ui.DisplayWidth(label) + 2
	if originBudget < 1 {
		originBudget = 1
	}
	if ui.DisplayWidth(origin) > originBudget {
		if orphan || entry.Path == "" {
			origin = ui.TruncateEnd(origin, originBudget)
		} else {
			origin = ui.TrimPathLeft(origin, originBudget)
		}
	}
	second := m.theme.StatusText().Render(ui.TruncateEnd(indent+label+"  "+origin+datePart, width))
	return []string{first, second}
}

// trashFooter holds the key hints, dropping the optional movement hint on
// narrow panels rather than letting the footer wrap or lose how to cancel.
func (m Model) trashFooter(width int) string {
	if m.trashConfirmEmpty {
		hint := "enter/esc: cancel  shift+e: confirm"
		if ui.DisplayWidth(hint) > width {
			hint = "enter/esc: cancel"
		}
		return ui.TruncateEnd(hint, width)
	}
	hint := "up/down r:restore shift+e:empty esc:close"
	if ui.DisplayWidth(hint) > width {
		hint = "r:restore shift+e:empty esc:close"
	}
	return ui.TruncateEnd(hint, width)
}
