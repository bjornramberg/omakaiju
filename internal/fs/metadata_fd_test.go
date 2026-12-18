package fs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Mode and times applied through the descriptor land on the inode the copy
// wrote, even when the scratch path has been swapped for a symlink in the
// meantime: the link target's mode and times must not move.
func TestCopyMetaOnFdIgnoresASwappedScratchPath(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("victim"), 0o644); err != nil {
		t.Fatal(err)
	}
	victimInfo, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	wantTimes := copyTimes{atime: time.Unix(1_000_000, 123), mtime: time.Unix(2_000_000, 456)}
	// Give the victim a distinctive old time so any change shows.
	old := copyTimes{atime: time.Unix(500_000, 0), mtime: time.Unix(500_000, 0)}
	if err := os.Chtimes(victim, old.atime, old.mtime); err != nil {
		t.Fatal(err)
	}

	scratch := filepath.Join(dir, "scratch")
	f, err := os.Create(scratch)
	if err != nil {
		t.Fatal(err)
	}
	// A racing writer swaps the scratch path for a link to the victim,
	// between the copy's write and its metadata step.
	if err := os.Remove(scratch); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, scratch); err != nil {
		t.Fatal(err)
	}

	if err := setCopyMode(f, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := setCopyTimes(f, wantTimes); err != nil {
		t.Fatal(err)
	}
	// The inode behind the descriptor took the metadata...
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o777 {
		t.Errorf("the copied inode's mode = %04o, want 0777", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// ...and the symlink's target did not.
	after, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Mode().Perm(); got != victimInfo.Mode().Perm() {
		t.Errorf("the link target's mode changed to %04o, want it untouched at %04o", got, victimInfo.Mode().Perm())
	}
	if !after.ModTime().Equal(old.mtime) {
		t.Errorf("the link target's mtime = %v, want untouched at %v", after.ModTime(), old.mtime)
	}
}

// A directory swapped for a symlink must be refused, not followed: opening
// it without following the final component fails, and the target directory's
// mode and times do not move.
func TestSetDirMetaRefusesASymlinkPath(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "real")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}

	if err := setDirMode(link, 0o777); err == nil {
		t.Error("setting a mode through a symlinked directory path should be refused")
	}
	times := copyTimes{atime: time.Unix(1_000_000, 0), mtime: time.Unix(1_000_000, 0)}
	if err := setDirTimes(link, times); err == nil {
		t.Error("setting times through a symlinked directory path should be refused")
	}

	info, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("the link target dir's mode = %04o, want untouched 0755", got)
	}
}

// The descriptor path sets a directory's mode and times on the directory
// itself, nanoseconds included.
func TestSetDirMetaAppliesToTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	times := copyTimes{atime: time.Unix(1_000_000, 111), mtime: time.Unix(2_000_000, 222)}
	if err := setDirMode(dir, 0o751); err != nil {
		t.Fatal(err)
	}
	if err := setDirTimes(dir, times); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o751 {
		t.Errorf("mode = %04o, want 0751", got)
	}
	if !info.ModTime().Equal(times.mtime) {
		t.Errorf("mtime = %v, want %v", info.ModTime(), times.mtime)
	}
}
