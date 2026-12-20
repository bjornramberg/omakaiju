package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// View and visibleFiles must see a listing reload as soon as it lands: repeated
// frames cannot keep serving the previous listing.
func TestVisibleFilesAndViewFollowAListingReload(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 120, 40
	m.previewHidden = true

	_ = m.View()
	if len(m.visibleFiles(0)) != 3 {
		t.Fatalf("initial listing has %d entries, want 3", len(m.visibleFiles(0)))
	}

	if err := os.WriteFile(filepath.Join(dir, "gamma.txt"), []byte("g"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = loadDir(t, m, 0)

	if indexOf(m.visibleFiles(0), "gamma.txt") < 0 {
		t.Fatal("visibleFiles did not reflect the reloaded listing")
	}
	if files := m.paneViews(m.layout())[0].Files; indexOf(files, "gamma.txt") < 0 {
		t.Error("the pane data View draws did not reflect the reloaded listing")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "gamma.txt") {
		t.Errorf("View did not draw the reloaded entry:\n%s", view)
	}
	// Another frame is rendered from the same current state, not a stale one.
	_ = m.View()
	if indexOf(m.visibleFiles(0), "gamma.txt") < 0 {
		t.Error("a repeated View lost the reloaded entry")
	}
}

// Changing the filter changes both visibleFiles and what View draws at once,
// with no stale result from the previous filter.
func TestVisibleFilesAndViewFollowAFilterChange(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m.previewHidden = true

	_ = m.View()
	m.setFilter(0, "alpha")
	m.setFilter(1, "alpha")
	m.setCursor(0, 0)
	m.setCursor(1, 0)

	if got := m.visibleFiles(0); len(got) != 1 || got[0].Name != "alpha.txt" {
		t.Fatalf("filter alpha visibleFiles = %v, want only alpha.txt", got)
	}
	if files := m.paneViews(m.layout())[0].Files; len(files) != 1 || files[0].Name != "alpha.txt" {
		t.Errorf("filter alpha pane files = %v, want only alpha.txt", files)
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "alpha.txt") || strings.Contains(view, "beta.txt") {
		t.Errorf("View did not show only the alpha-filtered listing:\n%s", view)
	}

	m.setFilter(0, "beta")
	m.setFilter(1, "beta")
	m.setCursor(0, 0)
	m.setCursor(1, 0)

	if got := m.visibleFiles(0); len(got) != 1 || got[0].Name != "beta.txt" {
		t.Fatalf("filter beta visibleFiles = %v, want only beta.txt", got)
	}
	if files := m.paneViews(m.layout())[0].Files; len(files) != 1 || files[0].Name != "beta.txt" {
		t.Errorf("filter beta pane files = %v, want only beta.txt", files)
	}
	view = plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "beta.txt") || strings.Contains(view, "alpha.txt") {
		t.Errorf("View kept the stale filtered listing:\n%s", view)
	}

	m.setFilter(0, "")
	m.setFilter(1, "")
	if got := len(m.visibleFiles(0)); got != 3 {
		t.Errorf("cleared filter visibleFiles = %d, want 3", got)
	}
}
