package fs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A relative XDG_DATA_HOME is ignored, as the spec requires: accepting it
// puts the trash under the working directory.
func TestTrashRootIgnoresRelativeXDGDataHome(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "relative/data")
	t.Setenv("HOME", "/home/testuser")

	got, err := TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	if want := "/home/testuser/.local/share/Trash"; got != want {
		t.Errorf("TrashRoot() = %q, want the home fallback %q", got, want)
	}
}

// A symlinked home trash must be refused the way a symlinked topdir trash
// is: deleting then moves nothing, and the link's target stays empty.
func TestTrashRefusesSymlinkedHomeTrash(t *testing.T) {
	trash := trashEnv(t)
	victim := t.TempDir()
	symlinkOrSkip(t, victim, trash)

	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")

	if _, err := Trash(file); !errors.Is(err, ErrUnsafeTrash) {
		t.Fatalf("Trash err = %v, want ErrUnsafeTrash", err)
	}
	if got := readFile(t, file); got != "data" {
		t.Errorf("the file was moved despite the refusal: %q", got)
	}
	entries, err := os.ReadDir(victim)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the symlinked trash target received %d entries", len(entries))
	}
}

// A symlinked files/ inside an otherwise real home trash is refused too.
func TestTrashRefusesSymlinkedHomeTrashFilesDir(t *testing.T) {
	trash := trashEnv(t)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := t.TempDir()
	symlinkOrSkip(t, victim, filepath.Join(trash, "files"))

	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")

	if _, err := Trash(file); !errors.Is(err, ErrUnsafeTrash) {
		t.Fatalf("Trash err = %v, want ErrUnsafeTrash", err)
	}
	if got := readFile(t, file); got != "data" {
		t.Errorf("the file was moved despite the refusal: %q", got)
	}
}

// A group- or world-writable trash root or subdirectory is refused: anyone
// who can write there can swap its records. A normally-owned 0755 root is
// accepted (the sanity half of the same check).
func TestTrashDirsRefuseWorldWritable(t *testing.T) {
	base := t.TempDir()

	root := filepath.Join(base, ".Trash-1000")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := ensureTopdirTrash(root); !errors.Is(err, ErrUnsafeTrash) {
		t.Errorf("world-writable root: err = %v, want ErrUnsafeTrash", err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureTopdirTrash(root); err != nil {
		t.Errorf("a 0755 owned root should be accepted: %v", err)
	}

	sub := filepath.Join(root, "files")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o776); err != nil {
		t.Fatal(err)
	}
	if err := ensureTrashSubdir(sub); !errors.Is(err, ErrUnsafeTrash) {
		t.Errorf("group-writable subdir: err = %v, want ErrUnsafeTrash", err)
	}
}

// An info file named "...trashinfo" trims to the payload name "..", which
// used to resolve to the trash root itself: restoring it would move the
// whole trash. The name is refused and nothing moves.
func TestRestoreRefusesDotDotEntryName(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Trash")
	for _, sub := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	payload := filepath.Join(root, "files", "keep.txt")
	if err := os.WriteFile(payload, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	infoPath := filepath.Join(root, "info", "...trashinfo")
	if err := os.WriteFile(infoPath, []byte(trashInfoText("/tmp/somewhere/original", time.Now())), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Restore(infoPath); err == nil || !strings.Contains(err.Error(), "unsafe trash entry name") {
		t.Fatalf("Restore err = %v, want an unsafe-name refusal", err)
	}
	if got := readFile(t, payload); got != "keep" {
		t.Errorf("the trash contents moved: %q", got)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		t.Errorf("the trash root itself was moved: %v", err)
	}
}

// An info file that is a symlink is read through only if followed; restore
// refuses it instead, and the payload stays in the trash.
func TestRestoreRefusesSymlinkedInfoFile(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}
	infoPath := filepath.Join(trash, "info", "doc.txt.trashinfo")
	payload := filepath.Join(trash, "files", "doc.txt")

	record := filepath.Join(t.TempDir(), "record")
	if err := os.WriteFile(record, []byte(trashInfoText(file, time.Now())), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(infoPath); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, record, infoPath)

	if _, err := Restore(infoPath); !errors.Is(err, ErrUnsafeTrash) {
		t.Fatalf("Restore err = %v, want ErrUnsafeTrash", err)
	}
	if got := readFile(t, payload); got != "data" {
		t.Errorf("the payload moved despite the refusal: %q", got)
	}
}

// A crafted record naming the filesystem root is refused outright.
func TestRestoreRefusesFilesystemRootTarget(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}
	infoPath := filepath.Join(trash, "info", "doc.txt.trashinfo")
	if err := os.WriteFile(infoPath, []byte(trashInfoText("/", time.Now())), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Restore(infoPath); err == nil || !strings.Contains(err.Error(), "filesystem root") {
		t.Fatalf("Restore err = %v, want a filesystem-root refusal", err)
	}
	if got := readFile(t, filepath.Join(trash, "files", "doc.txt")); got != "data" {
		t.Errorf("the payload moved despite the refusal: %q", got)
	}
}

// A files/ directory swapped for a symlink after trashing must not redirect
// the restore: the opened-without-following descriptor refuses it.
func TestRestoreRefusesSymlinkedFilesDir(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}
	infoPath := filepath.Join(trash, "info", "doc.txt.trashinfo")

	filesDir := filepath.Join(trash, "files")
	realFiles := filepath.Join(trash, "files-real")
	if err := os.Rename(filesDir, realFiles); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, realFiles, filesDir)

	if _, err := Restore(infoPath); err == nil {
		t.Fatal("restore through a symlinked files directory should be refused")
	}
	if got := readFile(t, filepath.Join(realFiles, "doc.txt")); got != "data" {
		t.Errorf("the payload moved despite the refusal: %q", got)
	}
}
