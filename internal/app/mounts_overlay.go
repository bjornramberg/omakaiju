package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// listMounts and unmountMount are package seams so overlay tests can supply a
// mount table and an unmount result without reading /proc/mounts or touching
// the host's real mount points.
var (
	listMounts   = fs.Mounts
	unmountMount = func(mountpoint string) error {
		return unix.Unmount(mountpoint, 0)
	}
)

// mountsListMsg reports the mount table the overlay shows. gen identifies the
// listing run so a result that lands after the overlay closed or reloaded is
// dropped.
type mountsListMsg struct {
	gen    int
	mounts []fs.Mount
	err    error
}

// mountsUnmountMsg reports the outcome of an unmount request.
type mountsUnmountMsg struct {
	mountpoint string
	err        error
}

// mountsListCmd reads the mount table off the event loop. Reading /proc/mounts
// is usually quick, but the overlay shows a loading state while it runs.
func mountsListCmd(gen int) tea.Cmd {
	return safeCmd("mounts-read", func() tea.Msg {
		mounts, err := listMounts()
		return mountsListMsg{gen: gen, mounts: mounts, err: err}
	})
}

// unmountCmd unmounts mountpoint off the event loop. A failure such as EPERM
// or EBUSY comes back in the receipt and is reported plainly.
func unmountCmd(mountpoint string) tea.Cmd {
	return safeCmd("mounts-unmount", func() tea.Msg {
		return mountsUnmountMsg{mountpoint: mountpoint, err: unmountMount(mountpoint)}
	})
}

// openMounts opens the modal mounts overlay and starts reading the mount
// table in a command, showing the loading state until the receipt lands.
func (m Model) openMounts() (tea.Model, tea.Cmd) {
	m.mountsActive = true
	m.mountsLoading = true
	m.mounts = nil
	m.mountsCursor = 0
	m.mountsConfirm = ""
	m.mountsGen++
	return m, mountsListCmd(m.mountsGen)
}

// closeMounts dismisses the overlay, forgets the listing and any armed
// unmount, and moves the generation on so an in-flight listing is dropped.
func (m *Model) closeMounts() {
	m.mountsActive = false
	m.mountsLoading = false
	m.mounts = nil
	m.mountsCursor = 0
	m.mountsConfirm = ""
	m.mountsGen++
}

// selectedMount returns the highlighted mount, clamping a cursor left past
// the end of a reloaded list.
func (m Model) selectedMount() (fs.Mount, bool) {
	if len(m.mounts) == 0 {
		return fs.Mount{}, false
	}
	cursor := m.mountsCursor
	if cursor >= len(m.mounts) {
		cursor = len(m.mounts) - 1
	}
	if cursor < 0 {
		cursor = 0
	}
	return m.mounts[cursor], true
}

// moveMountsCursor walks the list, stopping at the edges rather than wrapping
// so the highlight never vanishes on a short mount table.
func (m *Model) moveMountsCursor(step int) {
	n := len(m.mounts)
	if n == 0 {
		m.mountsCursor = 0
		return
	}
	cursor := m.mountsCursor + step
	if cursor >= n {
		cursor = n - 1
	}
	if cursor < 0 {
		cursor = 0
	}
	m.mountsCursor = cursor
}

// handleMountsKeys drives the mounts overlay, modal like the trash and
// bookmarks panels. The arrows walk the mount table, Enter moves the active
// pane to the selected mountpoint, u arms and then unmounts the selected
// mountpoint, and Esc/q close the panel.
//
// Unmounting is two steps: the first u only opens the question, and only a
// second u unmounts. Enter and Esc cancel the question, so Enter stays the
// safe answer. "/" is never unmounted.
func (m Model) handleMountsKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keyStr := keyID(msg)

	if m.mountsConfirm != "" {
		switch keyStr {
		case "u":
			mountpoint := m.mountsConfirm
			m.mountsConfirm = ""
			m.opErr = nil
			m.opResult = "unmounting " + mountpoint + "..."
			return m, unmountCmd(mountpoint)
		case "enter", "esc":
			m.mountsConfirm = ""
			m.opResult = "cancelled"
			return m, nil
		}
		return m, nil
	}

	switch keyStr {
	case "esc", "q":
		m.closeMounts()
		return m, nil
	case "up":
		m.moveMountsCursor(-1)
	case "down":
		m.moveMountsCursor(1)
	case "pgup":
		m.moveMountsCursor(-m.mountsPageSize())
	case "pgdown":
		m.moveMountsCursor(m.mountsPageSize())
	case "home":
		m.moveMountsCursor(-len(m.mounts))
	case "end":
		m.moveMountsCursor(len(m.mounts))
	case "enter":
		if m.mountsLoading {
			return m, nil
		}
		selected, ok := m.selectedMount()
		if !ok {
			return m, nil
		}
		m.closeMounts()
		info, err := os.Stat(selected.Mountpoint)
		if err != nil {
			m.opErr = fmt.Errorf("mount %s: %w", selected.Mountpoint, err)
			m.opResult = ""
			return m, nil
		}
		if !info.IsDir() {
			m.opErr = fmt.Errorf("mount %s: not a directory", selected.Mountpoint)
			m.opResult = ""
			return m, nil
		}
		m.opErr = nil
		m.opResult = ""
		return m, m.beginLoad(m.activePane, selected.Mountpoint)
	case "u":
		if m.mountsLoading {
			return m, nil
		}
		selected, ok := m.selectedMount()
		if !ok {
			return m, nil
		}
		if selected.Mountpoint == "/" {
			m.opErr = fmt.Errorf("cannot unmount /")
			m.opResult = ""
			return m, nil
		}
		m.mountsConfirm = selected.Mountpoint
		m.opErr = nil
		m.opResult = ""
	}
	return m, nil
}

// mountsPageSize is how many mount rows fit in the panel, used by pgup/pgdown
// and by the list window. Each mount takes one row.
func (m Model) mountsPageSize() int {
	budget := m.height - 4
	if budget < 1 {
		budget = 1
	}
	// Header, a blank separator, and the footer are always drawn. The result,
	// error or confirm line and the two overflow markers take rows as well.
	chrome := 3 + 2
	if m.mountsConfirm != "" || m.opErr != nil || m.opResult != "" {
		chrome++
	}
	rows := budget - chrome
	if rows < 1 {
		rows = 1
	}
	if rows > 10 {
		rows = 10
	}
	return rows
}

// mountsWindow returns the slice of mounts the panel draws and whether the
// list continues above or below it.
func (m Model) mountsWindow() (start, end int, above, below bool) {
	rows := m.mountsPageSize()
	total := len(m.mounts)
	if total <= rows {
		return 0, total, false, false
	}
	start = m.mountsCursor - rows/2
	if start < 0 {
		start = 0
	}
	if start > total-rows {
		start = total - rows
	}
	end = start + rows
	return start, end, start > 0, end < total
}

// renderMountsOverlay draws the mounts panel in the same bordered panel style
// as the trash and bookmarks overlays.
func (m Model) renderMountsOverlay() string {
	style := m.theme.PreviewPanelFocused().Padding(1, 1)
	width := m.overlayBoxWidth()
	contentWidth := m.overlayContentWidth()

	header := m.theme.AccentText().Bold(true).Render(" mounts ")
	lines := []string{header, ""}

	switch {
	case m.mountsLoading:
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd("loading mounts...", contentWidth)))
	case len(m.mounts) == 0:
		lines = append(lines, m.theme.StatusText().Render(ui.TruncateEnd("no mounts", contentWidth)))
	default:
		cursor := m.mountsCursor
		if cursor >= len(m.mounts) {
			cursor = len(m.mounts) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		start, end, above, below := m.mountsWindow()
		if above {
			lines = append(lines, m.theme.StatusText().Render("  ..."))
		}
		for i := start; i < end; i++ {
			lines = append(lines, m.renderMountRow(m.mounts[i], i == cursor, contentWidth))
		}
		if below {
			lines = append(lines, m.theme.StatusText().Render("  ..."))
		}
	}

	if m.mountsConfirm != "" {
		question := "press u again to unmount " + ui.SanitizeName(m.mountsConfirm)
		for _, line := range wrapOverlayText(question, contentWidth) {
			lines = append(lines, m.theme.AccentText().Render(line))
		}
	} else if m.opErr != nil {
		msg := ui.TruncateEnd("Error: "+ui.SanitizeName(m.opErr.Error()), contentWidth)
		lines = append(lines, m.theme.ErrorText().Render(msg))
	} else if m.opResult != "" {
		msg := ui.TruncateEnd(ui.SanitizeName(m.opResult), contentWidth)
		lines = append(lines, m.theme.AccentText().Render(msg))
	}

	lines = append(lines, "", m.theme.StatusText().Render(m.mountsFooter(contentWidth)))

	// On a short terminal blank separators are the only rows that can go;
	// dropping them keeps the header, mounts, confirm and footer on screen.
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

// renderMountRow draws one mount on a single line: the selection marker and
// left-truncated mountpoint, then the filesystem type and an ro/rw marker.
// The ro/rw marker is kept even at narrow widths, where the fstype may drop.
func (m Model) renderMountRow(mount fs.Mount, active bool, width int) string {
	marker := "  "
	if active {
		marker = "▸ "
	}
	access := "rw"
	if mount.ReadOnly {
		access = "ro"
	}
	tail := "  " + access
	fstype := ui.SanitizeName(mount.Fstype)
	pathBudget := width - ui.DisplayWidth(marker) - ui.DisplayWidth(tail)
	mid := ""
	if pathBudget > 0 && ui.DisplayWidth(fstype)+2+1 <= pathBudget {
		mid = "  " + fstype
		pathBudget -= 2 + ui.DisplayWidth(fstype)
	}
	if pathBudget < 1 {
		pathBudget = 1
	}
	path := ui.TrimPathLeft(ui.SanitizeName(mount.Mountpoint), pathBudget)
	line := marker + path + mid + tail
	style := m.theme.FileItem()
	if active {
		style = m.theme.FileItemActive()
	}
	return style.UnsetPaddingLeft().UnsetPaddingRight().Render(ui.TruncateEnd(line, width))
}

// mountsFooter holds the key hints, dropping the optional hints on narrow
// panels rather than letting the footer wrap.
func (m Model) mountsFooter(width int) string {
	if m.mountsConfirm != "" {
		hint := "enter/esc: cancel  u: confirm"
		if ui.DisplayWidth(hint) > width {
			hint = "enter/esc: cancel"
		}
		return ui.TruncateEnd(hint, width)
	}
	hint := "up/down enter:jump u:unmount esc:close"
	if ui.DisplayWidth(hint) > width {
		hint = "enter:jump u:unmount esc:close"
	}
	if ui.DisplayWidth(hint) > width {
		hint = "enter:jump esc:close"
	}
	return ui.TruncateEnd(hint, width)
}
