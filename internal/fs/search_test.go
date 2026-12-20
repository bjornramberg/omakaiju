package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A match is found by content, case-insensitively, in a nested file and is
// reported relative to the search root.
func TestSearchContentFindsCaseInsensitiveNested(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "Notes.TXT"), []byte("some text\nHaYnEs is here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("nothing to see"), 0o644); err != nil {
		t.Fatal(err)
	}

	matches, stats, err := SearchContent(context.Background(), dir, "haynes")
	if err != nil {
		t.Fatalf("SearchContent: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %+v, want one match", matches)
	}
	if want := filepath.Join("nested", "Notes.TXT"); matches[0].Path != want {
		t.Errorf("match path = %q, want %q", matches[0].Path, want)
	}
	if stats.Scanned != 2 || stats.Skipped != 0 || stats.Truncated {
		t.Errorf("stats = %+v, want 2 scanned, 0 skipped, not truncated", stats)
	}
}

// A file with a NUL byte in its first 8 KiB is binary and is skipped and
// counted, even when the query appears in its bytes.
func TestSearchContentSkipsBinary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte("needle\x00needle"), 0o644); err != nil {
		t.Fatal(err)
	}

	matches, stats, err := SearchContent(context.Background(), dir, "needle")
	if err != nil {
		t.Fatalf("SearchContent: %v", err)
	}
	if len(matches) != 0 {
		t.Errorf("matches = %+v, want binary file skipped", matches)
	}
	if stats.Scanned != 1 || stats.Skipped != 1 {
		t.Errorf("stats = %+v, want 1 scanned and 1 skipped", stats)
	}
}

// A file over the size cap is skipped and counted, and a file under it is
// still searched.
func TestSearchContentSkipsOversize(t *testing.T) {
	old := maxSearchFileSize
	maxSearchFileSize = 32
	t.Cleanup(func() { maxSearchFileSize = old })

	dir := t.TempDir()
	big := strings.Repeat("a", 40) + "needle"
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("needle"), 0o644); err != nil {
		t.Fatal(err)
	}

	matches, stats, err := SearchContent(context.Background(), dir, "needle")
	if err != nil {
		t.Fatalf("SearchContent: %v", err)
	}
	if len(matches) != 1 || matches[0].Path != "small.txt" {
		t.Errorf("matches = %+v, want only small.txt", matches)
	}
	if stats.Scanned != 2 || stats.Skipped != 1 {
		t.Errorf("stats = %+v, want 2 scanned and 1 skipped", stats)
	}
}

// The match cap bounds how many matches are returned and marks the result
// truncated.
func TestSearchContentCapsMatches(t *testing.T) {
	old := maxSearchMatches
	maxSearchMatches = 2
	t.Cleanup(func() { maxSearchMatches = old })

	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		name := filepath.Join(dir, "match"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("needle"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	matches, stats, err := SearchContent(context.Background(), dir, "needle")
	if err != nil {
		t.Fatalf("SearchContent: %v", err)
	}
	if len(matches) != maxSearchMatches {
		t.Fatalf("matches = %d, want cap %d", len(matches), maxSearchMatches)
	}
	if !stats.Truncated {
		t.Error("hitting the match cap must mark the result truncated")
	}
}

// Cancellation partway through returns the context error rather than a partial
// result.
func TestSearchContentCancelledMidSearch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("needle"), 0o644); err != nil {
		t.Fatal(err)
	}

	// SearchContent checks once before walking, WalkDirCtx once at entry and
	// once per visited path (root and a.txt), so four checks let the walk
	// finish and the next check cancels inside the file scan loop.
	ctx := &cancelAfterChecks{Context: context.Background(), remaining: 4}
	matches, _, err := SearchContent(ctx, dir, "needle")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(matches) != 0 {
		t.Errorf("cancelled search returned matches = %+v, want none", matches)
	}
}

// An unreadable regular file is skipped and counted rather than failing the
// search for the files beside it.
func TestSearchContentSkipsUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a 0o000 file")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(dir, "locked.txt")
	if err := os.WriteFile(locked, []byte("needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o644) })

	matches, stats, err := SearchContent(context.Background(), dir, "needle")
	if err != nil {
		t.Fatalf("SearchContent: %v", err)
	}
	if len(matches) != 1 || matches[0].Path != "ok.txt" {
		t.Errorf("matches = %+v, want only ok.txt", matches)
	}
	if stats.Scanned != 2 || stats.Skipped != 1 {
		t.Errorf("stats = %+v, want 2 scanned and 1 skipped", stats)
	}
}
