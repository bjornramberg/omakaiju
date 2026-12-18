package ui

import (
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
)

// A directory count that stopped at the read cap is a floor, not the size,
// and the panel marks it as one instead of stating a number that is short.
func TestDirectoryPreviewMarksATruncatedCount(t *testing.T) {
	p := NewPreview(40, 16, config.DefaultTheme())
	p = p.SetPath("/tmp/somewhere")

	whole := stripANSI(p.RenderContent(Content{Kind: KindDirectory, Count: 42}))
	if !strings.Contains(whole, "42 items") || strings.Contains(whole, "42+ items") {
		t.Errorf("a whole directory's count should be stated plainly, got:\n%s", whole)
	}

	truncated := stripANSI(p.RenderContent(Content{Kind: KindDirectory, Count: 200000, DirTruncated: true}))
	if !strings.Contains(truncated, "200000+ items") {
		t.Errorf("a truncated directory's count should be marked as a floor, got:\n%d\n%s", 200000, truncated)
	}
}
