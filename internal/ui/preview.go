package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/config"
)

type Preview struct {
	Width  int
	Height int
	Theme  config.Theme
	path   string
	// Focused selects the accent frame. It swaps the panel style rather than
	// wrapping the rendered panel in a second border, which would add rows and
	// columns and overflow the layout.
	Focused bool
}

func NewPreview(width, height int, theme config.Theme) Preview {
	return Preview{Width: width, Height: height, Theme: theme}
}

func (p Preview) SetPath(path string) Preview {
	p.path = path
	return p
}

// ContentWidth is the usable width inside the panel border and padding. Body
// lines must be clipped to this or they spill past the border into the
// neighbouring pane.
func (p Preview) ContentWidth() int {
	w := p.Width - 2 /*border*/ - 4 /*padding*/
	if w < 1 {
		return 1
	}
	return w
}

// clipLines bounds every line to maxCells, preserving line count so the height
// arithmetic and footer stay correct. Clipping rather than wrapping is what
// keeps one source line equal to one rendered row.
func clipLines(lines []string, maxCells int) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = TruncateEnd(l, maxCells)
	}
	return out
}

// header renders the preview title, clipped to the panel so a long filename
// cannot overflow the border on a narrow column.
func (p Preview) header(name string) string {
	return p.Theme.AccentText().Bold(true).Render(TruncateName(SanitizeName(name), p.ContentWidth()))
}

// panel renders the preview frame with a MaxWidth backstop, so even a
// miscalculated budget cannot bleed into the adjacent pane.
//
// Height pads a short preview out to its allocation, the way the file
// panes do, so a panel with little to say — "loading…", or a file's
// metadata — still has the full frame rather than a stub with a border
// around three rows. MaxHeight clips one that somehow still runs long.
func (p Preview) panel(content string) string {
	if p.Focused {
		return p.Theme.PreviewPanelFocused().
			Width(p.Width).
			MaxWidth(p.Width).
			Height(p.Height).
			MaxHeight(p.Height).
			Render(content)
	}
	return p.Theme.PreviewPanel().
		Width(p.Width).
		MaxWidth(p.Width).
		Height(p.Height).
		MaxHeight(p.Height).
		Render(content)
}

// RenderContent draws a preview from content that was gathered away from the
// render path.
//
// Nothing here touches the disk. The panel is a renderer now: it frames
// what it is given, and the reading and the colouring happen in the
// background where a slow disk cannot stall the cursor.
func (p Preview) RenderContent(c Content) string {
	return p.RenderContentScrolled(c, 0)
}

// RenderContentScrolled is RenderContent with a first-line offset for a text
// preview. The offset is clamped here so a caller can hand over whatever the
// model holds even after the content shrank: scrolling past the end shows the
// last full page rather than a blank panel. Non-text content does not scroll,
// so the offset is ignored for every other kind.
func (p Preview) RenderContentScrolled(c Content, offset int) string {
	switch c.Kind {
	case KindEmpty:
		return p.panel(p.Theme.StatusText().Render("no file selected"))
	case KindLoading:
		return p.panel(p.Theme.StatusText().Render("loading…"))
	case KindError:
		return p.RenderError(c.Err)
	case KindText:
		return p.renderText(c.Text, c.Highlighted, c.TextTruncated, offset)
	case KindBinary:
		return p.renderBinaryContent(c)
	case KindImage:
		return p.renderImageContent(c)
	case KindArchive:
		return p.RenderArchive(ArchiveLines(c.Archive, c.ArchiveTruncated, p.Theme, p.ContentWidth()))
	case KindArchiveNotice:
		return p.ArchiveNotice(p.path, archiveMessage(c.Err))
	case KindDirectory:
		return p.renderDirectoryContent(c)
	default:
		return p.renderMetadataContent(c)
	}
}

// renderBinaryContent frames a hex dump that was produced elsewhere.
//
// A hex row is a fixed 76 cells, which is wider than a narrow preview
// column, so each row is clipped before it reaches the frame. Clipping
// happens here rather than where the dump was built because it depends on
// the panel's width, and the panel can be resized without the preview
// being reloaded.
func (p Preview) renderBinaryContent(c Content) string {
	header := p.header(filepath.Base(p.path))
	hex := p.Theme.Text().Render(strings.Join(
		clipLines(strings.Split(c.Hex, "\n"), p.ContentWidth()), "\n"))
	footer := p.Theme.StatusText().Render("binary file")
	return p.panel(header + "\n\n" + hex + "\n\n" + footer)
}

// renderImageContent frames an image's metadata. Images are not rendered as
// pixels; the panel says what the file is.
func (p Preview) renderImageContent(c Content) string {
	header := p.header(filepath.Base(p.path))
	size := p.Theme.StatusText().Render(fmt.Sprintf("Size: %d bytes", c.Meta.Size))
	footer := p.Theme.StatusText().Render("image preview not available")
	return p.panel(header + "\n\n" + size + "\n\n" + footer)
}

// renderDirectoryContent frames a directory's item count.
func (p Preview) renderDirectoryContent(c Content) string {
	header := p.header(filepath.Base(p.path) + "/")
	label := fmt.Sprintf("%d items", c.Count)
	if c.DirTruncated {
		// The read stopped at its cap, so the count is a floor, not the
		// directory's size. The "+" says so in the space a count has.
		label = fmt.Sprintf("%d+ items", c.Count)
	}
	count := p.Theme.StatusText().Render(label)
	return p.panel(header + "\n\n" + count)
}

// renderMetadataContent frames a file by size, permissions and time.
func (p Preview) renderMetadataContent(c Content) string {
	header := p.header(filepath.Base(p.path))
	size := p.Theme.StatusText().Render(fmt.Sprintf("Size: %d bytes", c.Meta.Size))
	perms := p.Theme.StatusText().Render(fmt.Sprintf("Permissions: %s", c.Meta.Perms))
	modTime := p.Theme.StatusText().Render(fmt.Sprintf("Modified: %s", c.Meta.ModTime))
	return p.panel(header + "\n\n" + size + "\n" + perms + "\n" + modTime)
}

// previewBodyRows is how many body lines fit in a preview panel of this
// height: the frame, the header, the blank line under it, the blank line above
// the footer and the footer itself take eight rows.
func previewBodyRows(height int) int {
	n := height - 8
	if n < 1 {
		n = 1
	}
	return n
}

// PreviewMaxScroll is the largest first-line offset that still shows a full
// page of c in a panel of height rows. Non-text content does not scroll, and
// content that fits returns zero.
//
// The app uses it to clamp its scroll state without duplicating the panel's
// height arithmetic; the renderer clamps again so a stale offset can never
// draw an empty panel.
func PreviewMaxScroll(c Content, height int) int {
	if c.Kind != KindText {
		return 0
	}
	total := len(c.Highlighted)
	if total == 0 {
		total = len(c.Text)
	}
	if max := total - previewBodyRows(height); max > 0 {
		return max
	}
	return 0
}

// RenderText renders pre-highlighted content. lines carries the raw source for
// counting and highlighted carries the colourised text; when highlighted is
// empty the raw lines are shown unhighlighted.
func (p Preview) RenderText(lines, highlighted []string) string {
	return p.RenderTextScrolled(lines, highlighted, 0)
}

// RenderTextScrolled is RenderText starting at the given first-line offset,
// clamped to the last page when the offset is past the end.
func (p Preview) RenderTextScrolled(lines, highlighted []string, offset int) string {
	return p.renderText(lines, highlighted, false, offset)
}

// renderText is RenderText with the option to say the preview stopped at its
// load cap. The cap is applied away from the render path; the panel only
// reports it. The offset is clamped here so scrolling never shows past the end
// of what was loaded.
func (p Preview) renderText(lines, highlighted []string, truncated bool, offset int) string {
	maxVisible := previewBodyRows(p.Height)

	body := highlighted
	if len(body) == 0 {
		// Unhighlighted content is raw file bytes and must be cleaned.
		// Highlighted output is emitted by our own formatter and already
		// carries trusted ANSI colour codes, so running it through the
		// sanitizer here would strip the highlighting itself.
		body = SanitizeContentLines(lines)
	}

	totalLines := len(body)
	maxOffset := totalLines - maxVisible
	if maxOffset < 0 {
		maxOffset = 0
	}
	if offset < 0 {
		offset = 0
	}
	if offset > maxOffset {
		offset = maxOffset
	}
	end := offset + maxVisible
	if end > totalLines {
		end = totalLines
	}
	if offset < end {
		body = body[offset:end]
	} else {
		body = nil
	}
	// Clip before joining: the panel has no MaxWidth of its own on the text
	// body, so an over-long line would wrap and bleed into the next pane.
	body = clipLines(body, p.ContentWidth())

	header := p.header(filepath.Base(p.path))
	// Rendered without a wrapping foreground style so the inner ANSI colours
	// from Chroma are not overridden.
	content := strings.Join(body, "\n")

	scrollable := totalLines > maxVisible
	first, last := offset+1, offset+len(body)
	var footer string
	switch {
	case scrollable && truncated:
		// The loaded lines are a prefix of a longer file, so the total is a
		// floor and the "+" says the page count is not the file's end.
		footer = fmt.Sprintf("lines %d-%d of %d+ (file cut short)", first, last, totalLines)
	case scrollable:
		footer = fmt.Sprintf("lines %d-%d of %d", first, last, totalLines)
	case truncated:
		// The loader stopped at its byte or line cap, so even the lines it
		// did read are not the whole file.
		footer = "file cut short (preview limit)"
	default:
		footer = fmt.Sprintf("%d lines", totalLines)
	}

	return p.panel(header + "\n\n" + content + "\n\n" + p.Theme.StatusText().Render(footer))
}

// splitLines splits highlighted output into lines for height-bounded rendering.
// The formatter emits a style reset at each newline, so slicing by line keeps
// escape sequences intact.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// RenderArchive lists the contents of an archive. Entries are pre-formatted by
// the caller and cached, so this only truncates and frames them.
func (p Preview) RenderArchive(lines []string) string {
	chrome := 8
	maxVisible := p.Height - chrome
	if maxVisible < 1 {
		maxVisible = 1
	}

	totalLines := len(lines)
	body := lines
	if len(body) > maxVisible {
		body = body[:maxVisible]
	}
	// ArchiveLines budgets its rows to the panel width, but clip here as a
	// backstop: one member must stay one rendered row even if the caller's
	// budget and the panel's content width ever disagree.
	body = clipLines(body, p.ContentWidth())

	header := p.header(filepath.Base(p.path))
	content := strings.Join(body, "\n")

	var footer string
	switch {
	case totalLines > maxVisible:
		footer = p.Theme.StatusText().Render(fmt.Sprintf("... (%d more entries)", totalLines-maxVisible))
	case totalLines == 1:
		footer = p.Theme.StatusText().Render("1 entry")
	default:
		footer = p.Theme.StatusText().Render(fmt.Sprintf("%d entries", totalLines))
	}

	return p.panel(header + "\n\n" + content + "\n\n" + footer)
}

// ArchiveNotice frames a non-listable archive message in the preview panel.
func (p Preview) ArchiveNotice(path, message string) string {
	header := p.header(filepath.Base(path))
	// The message can embed an operating-system error, and those name the
	// path, which is filesystem data.
	return p.panel(header + "\n\n" + p.Theme.StatusText().Render(SanitizeName(message)))
}

func (p Preview) RenderError(err error) string {
	if err == nil {
		return p.panel("Error: unknown error")
	}
	// Operating-system errors embed the path they failed on, and a path is
	// filesystem data: it may contain control bytes that would act on the
	// terminal rather than being drawn.
	return p.panel("Error: " + SanitizeName(err.Error()))
}
