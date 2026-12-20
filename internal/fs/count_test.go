package fs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CountDirEntries counts every entry in a directory without building entries.
func TestCountDirEntriesCountsAllEntries(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	count, truncated, err := CountDirEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	if count != 4 {
		t.Errorf("count = %d, want 4", count)
	}
	if truncated {
		t.Error("a directory under the cap is not truncated")
	}
}

// A directory with more entries than the read cap counts a bounded prefix and
// reports that there is more, mirroring ReadDirCapped.
func TestCountDirEntriesStopsAtTheLimit(t *testing.T) {
	old := readDirLimit
	readDirLimit = 3
	defer func() { readDirLimit = old }()

	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	count, truncated, err := CountDirEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	if count != readDirLimit {
		t.Errorf("count = %d, want the limit of %d", count, readDirLimit)
	}
	if !truncated {
		t.Error("a count that stopped at the limit must say so")
	}
}

// A directory holding exactly the limit is a whole directory, not a truncated
// one: the cap must not report truncation at the boundary.
func TestCountDirEntriesExactLimitIsNotTruncated(t *testing.T) {
	old := readDirLimit
	readDirLimit = 5
	defer func() { readDirLimit = old }()

	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	count, truncated, err := CountDirEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	if count != 5 {
		t.Errorf("count = %d, want 5", count)
	}
	if truncated {
		t.Error("a directory holding exactly the limit is not truncated")
	}
}

// A path that is not a directory is an error rather than a count of nothing.
func TestCountDirEntriesRejectsNonDirectory(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := CountDirEntries(file); err == nil {
		t.Fatal("counting a regular file must fail")
	} else if !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("error = %q, want it to say the path is not a directory", err)
	}
}
