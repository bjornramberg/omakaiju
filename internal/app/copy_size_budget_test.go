package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The pre-paste size walk's budget counts directories as well as files: a
// tree of empty directories has to stop the walk just as a tree of files
// does, or the estimate walks it in full before the paste even starts.
func TestDirContentSizeCountsDirectoriesTowardTheBudget(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "payload"), make([]byte, 5), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b", "payload"), make([]byte, 7), 0o644); err != nil {
		t.Fatal(err)
	}

	// Entries in walk order: a, a/payload, b, b/payload. A budget of two
	// therefore reaches only a/payload; counting files alone would reach
	// both payloads and report 12.
	budget := 2
	got := dirContentSize(dir, &budget)
	if got != 5 {
		t.Errorf("dirContentSize = %d, want 5 (only the payload the budget reached)", got)
	}
	if budget != 0 {
		t.Errorf("budget = %d after the walk, want 0 (exhausted)", budget)
	}
}

// A listing that stopped at the read cap has to say so on screen: the pane
// shows a prefix of the directory, and presenting it as whole would hide
// every entry past the cap.
func TestTruncatedListingIsReported(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 100, 30

	m = updateModel(t, m, dirLoadedMsg{pane: 0, path: m.leftPath, files: m.leftFiles, truncated: true})
	if !m.listTruncatedOf(0) {
		t.Fatal("the pane did not record the truncated listing")
	}

	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "listing truncated") {
		t.Errorf("the view does not say the listing is truncated, got:\n%s", view)
	}

	// A later whole listing clears the report again.
	m = updateModel(t, m, dirLoadedMsg{pane: 0, path: m.leftPath, files: m.leftFiles})
	if m.listTruncatedOf(0) {
		t.Error("a whole listing after a truncated one must clear the report")
	}
}
