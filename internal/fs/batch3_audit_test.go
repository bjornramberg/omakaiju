package fs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// On a filesystem without rename2 the no-replace rename falls back: files
// link+unlink (still refusing a taken name), directories use the older
// check-then-rename. The fallback must keep the EEXIST refusal exact.
func TestRenameNoReplaceFallbackWithoutRename2(t *testing.T) {
	real := renameat2Fn
	renameat2Fn = func(oldDirfd int, oldPath string, newDirfd int, newPath string) error {
		return syscall.ENOSYS
	}
	defer func() { renameat2Fn = real }()

	base := t.TempDir()
	src := filepath.Join(base, "src.txt")
	writeBytes(t, src, 3)
	dst := filepath.Join(base, "dst.txt")
	if err := renameNoReplace(src, dst); err != nil {
		t.Fatalf("file fallback rename: %v", err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Errorf("the source should be gone after link+unlink: %v", err)
	}

	taken := filepath.Join(base, "taken.txt")
	if err := os.WriteFile(taken, []byte("taken"), 0o644); err != nil {
		t.Fatal(err)
	}
	src2 := filepath.Join(base, "src2.txt")
	writeBytes(t, src2, 2)
	if err := renameNoReplace(src2, taken); !errors.Is(err, os.ErrExist) {
		t.Fatalf("fallback onto a taken name err = %v, want ErrExist", err)
	}
	if got := readFile(t, taken); got != "taken" {
		t.Errorf("the taken destination was replaced: %q", got)
	}

	srcDir := filepath.Join(base, "srcdir")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(base, "dstdir")
	if err := renameNoReplace(srcDir, dstDir); err != nil {
		t.Fatalf("directory fallback rename: %v", err)
	}
	if _, err := os.Stat(dstDir); err != nil {
		t.Errorf("the directory should have moved by fallback: %v", err)
	}
}

// A symlink source under CopyRecursiveNoReplace must refuse a taken
// destination too — the link commit is no-replace like every other.
func TestCopyRecursiveNoReplaceSymlinkSource(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target.txt")
	if err := os.WriteFile(target, []byte("target"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(base, "link")
	symlinkOrSkip(t, target, src)

	taken := filepath.Join(base, "taken")
	if err := os.WriteFile(taken, []byte("already here"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := CopyRecursiveNoReplace(src, taken)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v, want an already-exists refusal", err)
	}
	if got := readFile(t, taken); got != "already here" {
		t.Errorf("the taken destination was replaced: %q", got)
	}

	fresh := filepath.Join(base, "fresh")
	if err := CopyRecursiveNoReplace(src, fresh); err != nil {
		t.Fatalf("copy onto a fresh name: %v", err)
	}
	got, err := os.Readlink(fresh)
	if err != nil || got != target {
		t.Errorf("the fresh copy is %q -> %q, want a link to the target", got, target)
	}
}

// A copy whose destination was absent at planning commits fresh: a file
// created under that name before the commit fails the job instead of being
// overwritten. This is the no-conflict paste race, at the Copier level.
func TestCopierFreshCopyRefusesDestinationCreatedAfterPlanning(t *testing.T) {
	base := t.TempDir()
	srcDir := filepath.Join(base, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(srcDir, "doc.txt")
	writeBytes(t, src, 6)

	dstDir := filepath.Join(base, "dst")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	c, err := NewCopier([]string{src}, dstDir)
	if err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dstDir, "doc.txt")
	if err := os.WriteFile(dst, []byte("arrived in between"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stepErr error
	for i := 0; i < 100; i++ {
		done, err := c.Step()
		if err != nil {
			stepErr = err
			break
		}
		if done {
			break
		}
	}
	if stepErr == nil || !strings.Contains(stepErr.Error(), "already exists") {
		t.Fatalf("step err = %v, want an already-exists refusal", stepErr)
	}
	if got := readFile(t, dst); got != "arrived in between" {
		t.Errorf("the intervening destination was overwritten: %q", got)
	}
}

// The chosen destination root itself is checked, not only components below
// it: swapping the tree root's name for a symlink after planning must still
// refuse a nested destination.
func TestRefuseSymlinkComponentsChecksTheRootItself(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "tree")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "sub", "file.txt")
	if err := refuseSymlinkComponents(root, dst); err != nil {
		t.Fatalf("a real tree root should pass: %v", err)
	}

	real := filepath.Join(base, "real")
	if err := os.Rename(root, real); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, real, root)

	err := refuseSymlinkComponents(root, dst)
	if err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Fatalf("err = %v, want a symlink refusal naming the root swap", err)
	}
}

// Restoring through a symlinked trash root is refused even when the info
// and payload paths inside it look ordinary.
func TestRestoreRefusesSymlinkedTrashRoot(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}

	linkRoot := filepath.Join(t.TempDir(), "linktrash")
	symlinkOrSkip(t, trash, linkRoot)

	if _, err := Restore(filepath.Join(linkRoot, "info", "doc.txt.trashinfo")); !errors.Is(err, ErrUnsafeTrash) {
		t.Fatalf("Restore err = %v, want ErrUnsafeTrash", err)
	}
	if got := readFile(t, filepath.Join(trash, "files", "doc.txt")); got != "data" {
		t.Errorf("the payload moved despite the refusal: %q", got)
	}
}

// Emptying through a symlinked trash root is refused: the payload in the
// real trash is untouched.
func TestEmptyTrashRefusesSymlinkedRoot(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}

	linkRoot := filepath.Join(t.TempDir(), "linktrash")
	symlinkOrSkip(t, trash, linkRoot)

	if err := EmptyTrashAt(linkRoot); !errors.Is(err, ErrUnsafeTrash) {
		t.Fatalf("EmptyTrashAt err = %v, want ErrUnsafeTrash", err)
	}
	if got := readFile(t, filepath.Join(trash, "files", "doc.txt")); got != "data" {
		t.Errorf("the payload was deleted through the link: %q", got)
	}
}

// A FIFO planted at the info path must be refused promptly, not block the
// open forever waiting for a writer.
func TestRestoreRefusesFIFOInfoFile(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "doc.txt")
	writeFile(t, file, "data")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}
	infoPath := filepath.Join(trash, "info", "doc.txt.trashinfo")
	if err := os.Remove(infoPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(infoPath, 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := Restore(infoPath)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnsafeTrash) {
			t.Fatalf("Restore err = %v, want ErrUnsafeTrash", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Restore blocked on a FIFO info file")
	}
}
