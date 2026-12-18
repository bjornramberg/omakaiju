package fs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renameNoReplace is the atomic refusal a move relies on: a taken name fails
// with EEXIST and both entries keep their contents, for files and for
// directories alike, and a free name renames as usual.
func TestRenameNoReplace(t *testing.T) {
	base := t.TempDir()

	src := filepath.Join(base, "src.txt")
	writeBytes(t, src, 4)
	dst := filepath.Join(base, "dst.txt")
	if err := os.WriteFile(dst, []byte("taken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("rename onto a taken name err = %v, want ErrExist", err)
	}
	if got := readFile(t, src); got != string(make([]byte, 4)) {
		t.Errorf("the source changed: %q", got)
	}
	if got := readFile(t, dst); got != "taken" {
		t.Errorf("the existing destination was replaced: %q", got)
	}

	free := filepath.Join(base, "free.txt")
	if err := renameNoReplace(src, free); err != nil {
		t.Fatalf("rename onto a free name: %v", err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Errorf("the source should have moved: %v", err)
	}

	srcDir := filepath.Join(base, "srcdir")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(base, "dstdir")
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(srcDir, dstDir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("dir rename onto a taken name err = %v, want ErrExist", err)
	}
	if _, err := os.Stat(srcDir); err != nil {
		t.Errorf("the source directory should still be there: %v", err)
	}
}

// A copy whose destination is a symlink must be refused, not written
// through the link: dst/report -> victim is the issue's case, and the files
// must not appear inside the victim.
func TestCopyRecursiveRefusesSymlinkedFinalDestination(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "docs")
	makeSymlinkGuardTree(t, src)

	victim := filepath.Join(base, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "report")
	symlinkOrSkip(t, victim, link)

	err := CopyRecursive(src, link)
	if err == nil {
		t.Fatal("copying onto a symlinked destination should be refused")
	}
	if !strings.Contains(err.Error(), "is a symlink") {
		t.Errorf("error = %q, want it to name the symlink destination", err)
	}
	entries, readErr := os.ReadDir(victim)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Errorf("the copy wrote %d entries through the link into the victim", len(entries))
	}
	assertSymlinkGuardTreeUntouched(t, src)
}

// A symlink planted inside an existing destination tree must stop the merge
// copy at that entry: the files below the link are not written through it.
func TestCopyRecursiveRefusesNestedSymlinkInExistingDestination(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "docs")
	makeSymlinkGuardTree(t, src)

	dst := filepath.Join(base, "out", "docs")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(base, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, victim, filepath.Join(dst, "sub"))

	err := CopyRecursive(src, dst)
	if err == nil {
		t.Fatal("copying through a planted symlink in the destination tree should be refused")
	}
	if !strings.Contains(err.Error(), "is a symlink") {
		t.Errorf("error = %q, want it to name the symlink destination", err)
	}
	entries, readErr := os.ReadDir(victim)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Errorf("the copy wrote %d entries through the planted link", len(entries))
	}
	assertSymlinkGuardTreeUntouched(t, src)
}

// The steppable copier must refuse the same planted link at planning: the
// nested entry is a recorded failure, nothing lands through the link, and
// the rest of the tree still copies.
func TestCopierRefusesNestedSymlinkInExistingDestination(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "docs")
	makeSymlinkGuardTree(t, src)

	out := filepath.Join(base, "out")
	dst := filepath.Join(out, "docs")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(base, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, victim, filepath.Join(dst, "sub"))

	c, err := NewCopier([]string{src}, out)
	if err != nil {
		t.Fatal(err)
	}
	drainMover(t, c)

	entries, readErr := os.ReadDir(victim)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Errorf("the copier wrote %d entries through the planted link", len(entries))
	}
	found := false
	for _, f := range c.Failures() {
		if strings.Contains(f.Err.Error(), "is a symlink") {
			found = true
		}
	}
	if !found {
		t.Errorf("failures = %v, want a recorded symlink refusal", c.Failures())
	}
	if got := readFile(t, filepath.Join(dst, "a.txt")); got != "payload" {
		t.Errorf("the unplanted part of the tree should still copy, a.txt = %q", got)
	}
}

// A destination created after a move was planned must not be replaced when
// the move runs: the rename refuses the taken name itself, the source stays
// put, and the intervening file keeps its contents.
func TestMoverRefusesDestinationCreatedAfterPlanning(t *testing.T) {
	base := t.TempDir()
	srcDir := filepath.Join(base, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(srcDir, "movie.mkv")
	writeBytes(t, src, 8)

	dstDir := filepath.Join(base, "dst")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	c, err := NewMover([]string{src}, dstDir)
	if err != nil {
		t.Fatal(err)
	}

	// The destination appears between planning and execution.
	dst := filepath.Join(dstDir, "movie.mkv")
	if err := os.WriteFile(dst, []byte("arrived in between"), 0o644); err != nil {
		t.Fatal(err)
	}

	drainMover(t, c)

	if got := readFile(t, dst); got != "arrived in between" {
		t.Errorf("the intervening destination was replaced: %q", got)
	}
	if got := readFile(t, src); got != string(make([]byte, 8)) {
		t.Errorf("the source was damaged: %q", got)
	}
	failures := c.Failures()
	if len(failures) != 1 || !strings.Contains(failures[0].Err.Error(), "already exists") {
		t.Fatalf("failures = %v, want one already-exists refusal", failures)
	}
	if c.Moved() != 0 || c.Renamed() != 0 {
		t.Errorf("Moved() = %d Renamed() = %d, want neither to count (no-replace refusal)", c.Moved(), c.Renamed())
	}
}

// CopyRecursiveNoReplace lands on a fresh name and refuses a taken one
// without touching it — the keep-both paste contract.
func TestCopyRecursiveNoReplace(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	fresh := filepath.Join(base, "fresh.txt")
	if err := CopyRecursiveNoReplace(src, fresh); err != nil {
		t.Fatalf("copy onto a fresh name: %v", err)
	}
	if got := readFile(t, fresh); got != "payload" {
		t.Errorf("fresh copy = %q, want payload", got)
	}

	taken := filepath.Join(base, "taken.txt")
	if err := os.WriteFile(taken, []byte("already here"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := CopyRecursiveNoReplace(src, taken)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("copy onto a taken name err = %v, want already-exists refusal", err)
	}
	if got := readFile(t, taken); got != "already here" {
		t.Errorf("the taken destination was replaced: %q", got)
	}
}
