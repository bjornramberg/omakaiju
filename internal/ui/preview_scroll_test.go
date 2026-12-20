package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
)

func scrollLines(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %03d", i)
	}
	return lines
}

// A scrolled text preview draws the page starting at the offset and names that
// page in the footer, while the lines above and below stay off the panel.
func TestRenderTextScrolledDrawsMiddlePage(t *testing.T) {
	lines := scrollLines(60)
	p := NewPreview(80, 16, config.DefaultTheme()).SetPath("/tmp/long.txt")
	// 16 rows minus 8 chrome rows leaves 8 body lines.
	out := stripANSI(p.RenderTextScrolled(lines, nil, 10))

	for _, want := range []string{"line 010", "line 017", "lines 11-18 of 60"} {
		if !strings.Contains(out, want) {
			t.Errorf("scrolled preview is missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"line 009", "line 018"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("scrolled preview drew %q outside the page:\n%s", unwanted, out)
		}
	}
}

// An offset past the end settles on the last full page instead of showing an
// empty panel, and a negative offset settles on the first page.
func TestRenderTextScrolledClampsToBounds(t *testing.T) {
	lines := scrollLines(60)
	p := NewPreview(80, 16, config.DefaultTheme()).SetPath("/tmp/long.txt")

	out := stripANSI(p.RenderTextScrolled(lines, nil, 1000))
	for _, want := range []string{"line 052", "line 059", "lines 53-60 of 60"} {
		if !strings.Contains(out, want) {
			t.Errorf("offset past end is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "line 051") {
		t.Errorf("offset past end drew a line before the last page:\n%s", out)
	}

	out = stripANSI(p.RenderTextScrolled(lines, nil, -5))
	if !strings.Contains(out, "lines 1-8 of 60") || !strings.Contains(out, "line 000") {
		t.Errorf("negative offset did not settle on the first page:\n%s", out)
	}
	for _, unwanted := range []string{"line 008", "line 059"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("negative offset drew %q:\n%s", unwanted, out)
		}
	}
}

// A file cut short by the load cap keeps both facts in the footer: the page is
// a page of the loaded lines, and the loaded lines are not the whole file.
func TestRenderTextScrolledTruncatedFooterStaysTruthful(t *testing.T) {
	lines := scrollLines(60)
	p := NewPreview(80, 16, config.DefaultTheme()).SetPath("/tmp/huge.txt")
	c := Content{Kind: KindText, Text: lines, TextTruncated: true}

	out := stripANSI(p.RenderContentScrolled(c, 8))
	for _, want := range []string{"lines 9-16 of 60+ (file cut short)", "line 008", "line 015"} {
		if !strings.Contains(out, want) {
			t.Errorf("truncated scrolled preview is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "... (") {
		t.Errorf("scrolled truncated footer still uses the old more-lines wording:\n%s", out)
	}
}

// The scroll bound is the app's clamp arithmetic without the renderer: a full
// last page is still visible, non-text content does not scroll, and content
// that fits has nowhere to go.
func TestPreviewMaxScroll(t *testing.T) {
	lines := scrollLines(60)
	if got := PreviewMaxScroll(Content{Kind: KindText, Text: lines}, 16); got != 52 {
		t.Errorf("PreviewMaxScroll(60 lines, height 16) = %d, want 52", got)
	}
	if got := PreviewMaxScroll(Content{Kind: KindText, Text: scrollLines(3)}, 16); got != 0 {
		t.Errorf("content that fits: PreviewMaxScroll = %d, want 0", got)
	}
	if got := PreviewMaxScroll(Content{Kind: KindDirectory, Count: 4}, 16); got != 0 {
		t.Errorf("directory preview: PreviewMaxScroll = %d, want 0", got)
	}
}
