package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// searchFixture builds a model over a tree with a nested matching file and a
// non-matching root file, so content search has something to find and skip.
func searchFixture(t *testing.T) (Model, string, string) {
	t.Helper()
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "needle.txt"), []byte("has NEEDLE inside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("nothing here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := modelIn(t, dir)
	return m, dir, nested
}

func openContentSearch(t *testing.T, m Model) Model {
	t.Helper()
	updated, cmd := m.Update(termKey("alt+f"))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("alt+f should open the overlay without running a search")
	}
	if !m.searchActive {
		t.Fatal("alt+f should open the content search overlay")
	}
	return m
}

func typeSearchQuery(t *testing.T, m Model, query string) Model {
	t.Helper()
	for _, r := range query {
		updated, _ := m.Update(key(r))
		m = updated.(Model)
	}
	return m
}

func runContentSearch(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("enter with a query should start a search")
	}
	return m, cmd
}

func settleContentSearch(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	msg := cmd()
	if msg == nil {
		t.Fatal("a live content search returned no message")
	}
	updated, _ := m.Update(msg)
	return updated.(Model)
}

// Alt+F opens the overlay, typing edits the query, Enter runs the search in a
// command, and the landed results replace the input view with relative paths
// and a stats line.
func TestSearchOverlayRunsAndRendersResults(t *testing.T) {
	m, dir, _ := searchFixture(t)
	m = openContentSearch(t, m)
	if m.searchRoot != dir {
		t.Errorf("searchRoot = %q, want active pane directory %q", m.searchRoot, dir)
	}

	m = typeSearchQuery(t, m, "needle")
	if m.searchInput != "needle" {
		t.Fatalf("searchInput = %q, want needle", m.searchInput)
	}
	m, cmd := runContentSearch(t, m)
	if !m.searchRunning || m.searchDone {
		t.Fatalf("running = %v, done = %v, want a search in flight", m.searchRunning, m.searchDone)
	}
	m = settleContentSearch(t, m, cmd)

	if m.searchRunning || !m.searchDone {
		t.Fatalf("running = %v, done = %v, want results showing", m.searchRunning, m.searchDone)
	}
	if len(m.searchResults) != 1 {
		t.Fatalf("results = %+v, want one match", m.searchResults)
	}
	if want := filepath.Join("nested", "needle.txt"); m.searchResults[0].Path != want {
		t.Errorf("result path = %q, want %q", m.searchResults[0].Path, want)
	}
	if m.searchStats.Scanned != 2 || m.searchStats.Skipped != 0 {
		t.Errorf("stats = %+v, want 2 scanned and 0 skipped", m.searchStats)
	}

	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"search content", "needle.txt", "1 matches in 2 files scanned (0 skipped)"} {
		if !strings.Contains(view, want) {
			t.Errorf("expected %q in the results view, got:\n%s", want, view)
		}
	}
}

// A search with no hits still enters the results view and says so.
func TestSearchOverlayNoMatches(t *testing.T) {
	m, _, _ := searchFixture(t)
	m = openContentSearch(t, m)
	m = typeSearchQuery(t, m, "absent")
	m, cmd := runContentSearch(t, m)
	m = settleContentSearch(t, m, cmd)

	if !m.searchDone || len(m.searchResults) != 0 {
		t.Fatalf("done = %v, results = %+v, want empty results view", m.searchDone, m.searchResults)
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"no matches", "0 matches in 2 files scanned (0 skipped)"} {
		if !strings.Contains(view, want) {
			t.Errorf("expected %q, got:\n%s", want, view)
		}
	}
}

// Enter on an empty query does nothing but show a hint.
func TestSearchOverlayEmptyQueryHint(t *testing.T) {
	m, _, _ := searchFixture(t)
	m = openContentSearch(t, m)

	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd != nil {
		t.Error("an empty query should not start a search")
	}
	if m.searchRunning || m.searchDone {
		t.Error("an empty query should leave the input in place")
	}
	if m.searchHint != "type a query" {
		t.Errorf("searchHint = %q, want a typing hint", m.searchHint)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "type a query") {
		t.Errorf("expected the empty-query hint on screen, got:\n%s", view)
	}
}

// Enter on a result jumps the active pane to the file's directory and lands
// the cursor on the file.
func TestSearchOverlayEnterJumpsToFile(t *testing.T) {
	m, _, nested := searchFixture(t)
	if err := os.WriteFile(filepath.Join(nested, "aaa.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = openContentSearch(t, m)
	m = typeSearchQuery(t, m, "needle")
	m, cmd := runContentSearch(t, m)
	m = settleContentSearch(t, m, cmd)

	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if m.searchActive {
		t.Fatal("enter on a result should close the overlay")
	}
	if cmd == nil {
		t.Fatal("enter on a result should load its directory")
	}
	if got := m.restoreOf(m.activePane); got != "needle.txt" {
		t.Errorf("restore name = %q, want needle.txt", got)
	}
	m = loadDir(t, m, m.activePane)

	if got := m.rawPath(m.activePane); got != nested {
		t.Fatalf("pane path = %q, want %q", got, nested)
	}
	visible := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(visible) {
		t.Fatalf("cursor %d outside the %d-row listing", cursor, len(visible))
	}
	if got := visible[cursor].Name; got != "needle.txt" {
		t.Errorf("cursor landed on %q, want needle.txt", got)
	}
	if cursor == 0 {
		t.Error("cursor stayed at the top of the listing instead of landing on the match")
	}
}

// Esc during a run cancels via the context, stays open with a cancelled note,
// and a late result from the cancelled generation is discarded.
func TestSearchOverlayEscCancelsRun(t *testing.T) {
	m, _, _ := searchFixture(t)
	m = openContentSearch(t, m)
	m = typeSearchQuery(t, m, "needle")
	m, _ = runContentSearch(t, m)
	if m.searchCancel == nil {
		t.Fatal("a running search should hold a cancel function")
	}
	staleGen := m.searchGen
	cancelled := false
	m.searchCancel = func() { cancelled = true }

	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)

	if !cancelled {
		t.Error("esc during a run did not cancel the search context")
	}
	if m.searchCancel != nil {
		t.Error("searchCancel should be cleared after cancelling")
	}
	if m.searchRunning || m.searchDone || !m.searchActive {
		t.Errorf("running=%v done=%v active=%v, want input view still open",
			m.searchRunning, m.searchDone, m.searchActive)
	}
	if m.searchHint != "cancelled" {
		t.Errorf("searchHint = %q, want cancelled", m.searchHint)
	}
	if m.searchInput != "needle" {
		t.Errorf("searchInput = %q, want query kept", m.searchInput)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "cancelled") {
		t.Errorf("expected the cancelled note on screen, got:\n%s", view)
	}

	// A result from the cancelled run must not repopulate the overlay.
	updated, _ = m.Update(searchContentResultMsg{
		gen:     staleGen,
		results: nil,
	})
	m = updated.(Model)

	// Esc with no run closes the overlay.
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)
	if m.searchActive {
		t.Error("esc from the input with no run should close the overlay")
	}
}

// Esc from the results returns to the query input keeping its text; a second
// Esc closes.
func TestSearchOverlayResultsEscReturnsToQuery(t *testing.T) {
	m, dir, _ := searchFixture(t)
	m.searchActive = true
	m.searchInput = "needle"
	m.searchRoot = dir
	m.searchDone = true
	m.searchResults = []fs.ContentMatch{{Path: filepath.Join("nested", "needle.txt")}}
	m.searchCursor = 0

	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)
	if !m.searchActive || m.searchDone {
		t.Fatalf("active=%v done=%v, want query input", m.searchActive, m.searchDone)
	}
	if m.searchInput != "needle" {
		t.Errorf("searchInput = %q, want query kept", m.searchInput)
	}
	if m.searchResults != nil {
		t.Errorf("searchResults = %+v, want nil after leaving results", m.searchResults)
	}

	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)
	if m.searchActive {
		t.Error("esc from the query should close the overlay")
	}
}

// Results navigate with the arrows and ctrl+j/k, clamped at the edges.
func TestSearchOverlayResultNavigation(t *testing.T) {
	m, dir, _ := searchFixture(t)
	m.searchActive = true
	m.searchInput = "needle"
	m.searchRoot = dir
	m.searchDone = true
	m.searchResults = []fs.ContentMatch{{Path: "a.txt"}, {Path: "b.txt"}}
	m.searchCursor = 0

	updated, _ := m.Update(arrow(tea.KeyDown))
	m = updated.(Model)
	if m.searchCursor != 1 {
		t.Errorf("down: cursor = %d, want 1", m.searchCursor)
	}
	updated, _ = m.Update(arrow(tea.KeyDown))
	m = updated.(Model)
	if m.searchCursor != 1 {
		t.Errorf("down at the end: cursor = %d, want clamped at 1", m.searchCursor)
	}
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'k', Mod: tea.ModCtrl}))
	m = updated.(Model)
	if m.searchCursor != 0 {
		t.Errorf("ctrl+k: cursor = %d, want 0", m.searchCursor)
	}
	updated, _ = m.Update(arrow(tea.KeyUp))
	m = updated.(Model)
	if m.searchCursor != 0 {
		t.Errorf("up at the top: cursor = %d, want clamped at 0", m.searchCursor)
	}
}

// A result whose generation no longer matches is dropped, both while a newer
// search is in flight and after the overlay returns to the input.
func TestSearchOverlayDropsStaleResult(t *testing.T) {
	m, dir, _ := searchFixture(t)
	m.searchActive = true
	m.searchInput = "needle"
	m.searchRoot = dir
	m.searchRunning = true
	m.searchGen = 7

	updated, _ := m.Update(searchContentResultMsg{gen: 6, results: []fs.ContentMatch{{Path: "old.txt"}}})
	m = updated.(Model)
	if m.searchDone || len(m.searchResults) != 0 {
		t.Errorf("stale result applied: done=%v results=%+v", m.searchDone, m.searchResults)
	}
	if !m.searchRunning {
		t.Error("stale result cleared the newer run's loading state")
	}
}
