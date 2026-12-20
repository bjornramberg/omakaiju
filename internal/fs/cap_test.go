package fs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A tree made of nothing but empty directories must not be walked in full:
// the visited-entry budget counts directories, so the walk stops and says so
// instead of visiting every last one.
func TestWalkDirCountsDirectoriesTowardTheLimit(t *testing.T) {
	old := walkLimit
	walkLimit = 10
	defer func() { walkLimit = old }()

	dir := t.TempDir()
	for i := 0; i < 30; i++ {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	result, err := WalkDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated {
		t.Error("a walk of nothing but directories stopped by the limit must say so")
	}
	if len(result.Files) != walkLimit {
		t.Errorf("collected %d entries, want the limit of %d directories", len(result.Files), walkLimit)
	}
}

// A directory with more entries than the read cap lists a bounded prefix and
// reports that there is more, instead of loading the whole directory.
func TestReadDirCappedStopsAtTheLimit(t *testing.T) {
	old := readDirLimit
	readDirLimit = 3
	defer func() { readDirLimit = old }()

	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		name := filepath.Join(dir, fmt.Sprintf("f%d.txt", i))
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries, truncated, err := ReadDirCapped(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != readDirLimit {
		t.Errorf("collected %d entries, want the limit of %d", len(entries), readDirLimit)
	}
	if !truncated {
		t.Error("a listing that stopped at the limit must say so")
	}
}

// A directory holding exactly the limit is a whole listing, not a truncated
// one: the cap must not cry wolf at the boundary.
func TestReadDirCappedExactLimitIsNotTruncated(t *testing.T) {
	old := readDirLimit
	readDirLimit = 5
	defer func() { readDirLimit = old }()

	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		name := filepath.Join(dir, fmt.Sprintf("f%d.txt", i))
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries, truncated, err := ReadDirCapped(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Errorf("collected %d entries, want 5", len(entries))
	}
	if truncated {
		t.Error("a directory holding exactly the limit is not truncated")
	}
}
