package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// handlePropertiesKeys drives the modal properties overlay. It is a reference
// panel, so every key it does not use is swallowed rather than reaching the
// panes behind it; esc, enter and q close it.
func (m Model) handlePropertiesKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch keyID(msg) {
	case "esc", "enter", "q":
		m.propertiesActive = false
		m.properties = fs.PropertyInfo{}
		return m, nil
	}
	return m, nil
}

// propertyKind names the entry kind the overlay's header shows. A symlink is
// described as a symlink even when it points at a directory: the properties
// come from Lstat, so the link itself is what is being described.
func propertyKind(p fs.PropertyInfo) string {
	switch {
	case p.IsLink:
		return "symlink"
	case p.IsDir:
		return "directory"
	case p.IsRegular:
		return "regular file"
	default:
		return "special file"
	}
}

// renderPropertiesOverlay draws the properties panel in the same bordered
// panel style as the trash overlay. Lines are truncated to the panel's inner
// width so a long name or path cannot wrap and break the frame; at the
// minimum terminal height rows past the screen simply clip.
func (m Model) renderPropertiesOverlay() string {
	p := m.properties
	style := m.theme.PreviewPanelFocused().Padding(1, 1)
	width := m.overlayBoxWidth()
	contentWidth := m.overlayContentWidth()

	header := " properties: " + propertyKind(p)
	const hint = "  esc/enter/q: close"
	if ui.DisplayWidth(header)+ui.DisplayWidth(hint) <= contentWidth {
		header += hint
	}
	lines := []string{m.theme.AccentText().Bold(true).Render(ui.TruncateEnd(header, contentWidth))}

	addField := func(label, value string) {
		prefix := label + ": "
		value = ui.SanitizeName(value)
		avail := contentWidth - ui.DisplayWidth(prefix)
		if avail < 1 {
			avail = 1
		}
		line := prefix + value
		if ui.DisplayWidth(line) > contentWidth {
			line = prefix + ui.TruncateEnd(value, avail)
		}
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd(line, contentWidth)))
	}
	addPath := func(label, value string) {
		prefix := label + ": "
		value = ui.SanitizeName(value)
		avail := contentWidth - ui.DisplayWidth(prefix)
		if avail < 1 {
			avail = 1
		}
		line := prefix + ui.TrimPathLeft(value, avail)
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd(line, contentWidth)))
	}

	addField("Name", p.Name)
	addPath("Path", p.Path)
	addField("Size", fmt.Sprintf("%d bytes", p.Size))
	addField("Mode", fmt.Sprintf("%s (%s)", p.ModeString, p.ModeOctal))
	addField("Owner", fmt.Sprintf("%s:%s (%d:%d)", p.Owner, p.Group, p.UID, p.GID))
	addField("Inode", fmt.Sprintf("%d  Dev: %d  Links: %d", p.Inode, p.Device, p.Nlink))
	addTime := func(label string, t time.Time) {
		if t.IsZero() {
			return
		}
		addField(label, t.Local().Format("2006-01-02 15:04:05"))
	}
	addTime("Modified", p.ModTime)
	addTime("Changed", p.ChangeTime)
	addTime("Accessed", p.AccessTime)
	if p.IsLink && p.LinkTarget != "" {
		addPath("Target", p.LinkTarget)
	}
	if p.DirEntriesKnown {
		entries := fmt.Sprintf("%d entries", p.DirEntries)
		if p.DirEntriesTruncated {
			entries = fmt.Sprintf("%d+ entries", p.DirEntries)
		}
		addField("Entries", entries)
	}

	return style.
		Width(width).
		MaxWidth(width).
		Render(strings.Join(lines, "\n"))
}
