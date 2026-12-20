package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// trashEnv points the trash at a temp dir for the duration of a test.
func trashEnv(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)
	return filepath.Join(base, "Trash")
}

func TestTrashRootHonoursXDGDataHome(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)

	got, err := TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, "Trash"); got != want {
		t.Errorf("TrashRoot() = %q, want %q", got, want)
	}
}

func TestTrashRootFallsBackToHome(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/testuser")

	got, err := TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/home/testuser", ".local", "share", "Trash"); got != want {
		t.Errorf("TrashRoot() = %q, want %q", got, want)
	}
}

func TestTrashMovesFileAndWritesInfo(t *testing.T) {
	trash := trashEnv(t)
	src := t.TempDir()
	file := filepath.Join(src, "doc.txt")
	if err := os.WriteFile(file, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	dst, err := Trash(file)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("source should be gone after trashing")
	}
	if _, err := os.Stat(dst); err != nil {
		t.Errorf("payload missing from trash: %v", err)
	}
	if filepath.Dir(dst) != filepath.Join(trash, "files") {
		t.Errorf("payload landed in %q, want the files directory", filepath.Dir(dst))
	}

	info, err := os.ReadFile(filepath.Join(trash, "info", "doc.txt.trashinfo"))
	if err != nil {
		t.Fatalf("trashinfo missing: %v", err)
	}
	text := string(info)
	if !strings.HasPrefix(text, "[Trash Info]\n") {
		t.Errorf("trashinfo missing header: %q", text)
	}
	if !strings.Contains(text, "Path=") {
		t.Errorf("trashinfo missing Path: %q", text)
	}
	if !strings.Contains(text, "DeletionDate=") {
		t.Errorf("trashinfo missing DeletionDate: %q", text)
	}
}

func TestTrashDirectoryTreeMovesWhole(t *testing.T) {
	trashEnv(t)
	src := t.TempDir()
	tree := filepath.Join(src, "project")
	if err := os.MkdirAll(filepath.Join(tree, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "sub", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	dst, err := Trash(tree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "sub", "f.txt")); err != nil {
		t.Errorf("nested file should move with the tree: %v", err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Error("source tree should be gone")
	}
}

func TestTrashSuffixesOnNameCollision(t *testing.T) {
	trash := trashEnv(t)
	dir := t.TempDir()

	first := filepath.Join(dir, "a", "note.txt")
	second := filepath.Join(dir, "b", "note.txt")
	for _, f := range []string{first, second} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dst1, err := Trash(first)
	if err != nil {
		t.Fatal(err)
	}
	dst2, err := Trash(second)
	if err != nil {
		t.Fatal(err)
	}

	if dst1 == dst2 {
		t.Fatalf("both landed on %q; collision was not handled", dst1)
	}
	if filepath.Base(dst2) != "note.2.txt" {
		t.Errorf("second payload = %q, want note.2.txt", filepath.Base(dst2))
	}
	// Both entries need their own info file.
	for _, n := range []string{"note.txt", "note.2.txt"} {
		if _, err := os.Stat(filepath.Join(trash, "info", n+".trashinfo")); err != nil {
			t.Errorf("trashinfo for %s missing: %v", n, err)
		}
	}
}

func TestTrashSymlinkIsMovedNotFollowed(t *testing.T) {
	trashEnv(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	dst, err := Trash(link)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("trashed entry should remain a symlink, not be followed")
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("symlink target should be untouched: %v", err)
	}
}

func TestTrashMissingSourceErrors(t *testing.T) {
	trashEnv(t)
	if _, err := Trash(filepath.Join(t.TempDir(), "nope.txt")); err == nil {
		t.Error("trashing a missing file should error")
	}
}

func TestTrashCreatesDirectories(t *testing.T) {
	trash := trashEnv(t)
	src := t.TempDir()
	file := filepath.Join(src, "x.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// The trash root does not exist yet.
	if _, err := os.Stat(trash); !os.IsNotExist(err) {
		t.Fatal("setup: trash root should not exist yet")
	}
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"files", "info"} {
		if _, err := os.Stat(filepath.Join(trash, dir)); err != nil {
			t.Errorf("trash %s directory not created: %v", dir, err)
		}
	}
}

func TestTrashInfoEncodesPath(t *testing.T) {
	trashEnv(t)
	// A directory name with a space and a percent must be encoded.
	src := filepath.Join(t.TempDir(), "dir with space %sign")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Trash(src); err != nil {
		t.Fatal(err)
	}
	info, err := os.ReadFile(filepath.Join(trash(t), "info", "dir with space %sign.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(info), "%20") {
		t.Errorf("path not percent-encoded: %q", info)
	}
}

// trash re-reads the trash root, which the env may have changed since setup.
func trash(t *testing.T) string {
	t.Helper()
	root, err := TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestUniqueTrashPathReturnsFirstFreeName(t *testing.T) {
	dir := t.TempDir()
	got, err := uniqueTrashPath(dir, "free.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "free.txt") {
		t.Errorf("got %q, want the unmodified name", got)
	}
}

func TestIsCrossDeviceRecognisesLinkError(t *testing.T) {
	le := &os.LinkError{Op: "rename", Err: errors.New("invalid cross-device link")}
	if !isCrossDevice(le) {
		t.Error("cross-device link errors should be detected")
	}
	if isCrossDevice(errors.New("permission denied")) {
		t.Error("unrelated errors should not be treated as cross-device")
	}
}

// A payload name of 246 to 255 bytes cannot also be the record file name:
// adding ".trashinfo" would exceed NAME_MAX and Trash used to fail with
// ENAMETOOLONG. The payload must keep its full name, the record is shortened
// only for the long names, and listing and restoring still find both the
// original path and the payload. 245 is the last length that fits unshortened.
func TestTrashRestoresLongNames(t *testing.T) {
	trashEnv(t)
	for _, length := range []int{245, 246, 250} {
		t.Run(fmt.Sprintf("%d bytes", length), func(t *testing.T) {
			name := strings.Repeat("a", length)
			dir := t.TempDir()
			file := filepath.Join(dir, name)
			writeFile(t, file, "long-name payload")

			dst, err := Trash(file)
			if err != nil {
				t.Fatalf("trashing a %d-byte name: %v", length, err)
			}
			if filepath.Base(dst) != name {
				t.Errorf("payload landed as %q, want the full name (%d bytes)", filepath.Base(dst), len(filepath.Base(dst)))
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Errorf("source should be gone after trashing: %v", err)
			}

			entries, err := ListTrash()
			if err != nil {
				t.Fatalf("list trash: %v", err)
			}
			var entry TrashEntry
			found := false
			for _, e := range entries {
				if e.Path == file {
					entry, found = e, true
					break
				}
			}
			if !found {
				t.Fatalf("trash listing %+v does not report the original path %q", entries, file)
			}
			if entry.Name != name {
				t.Errorf("listed Name = %q, want the full name", entry.Name)
			}
			if filepath.Base(entry.InfoPath) != name+trashInfoSuffix && length <= maxTrashNameBytes-len(trashInfoSuffix) {
				t.Errorf("short-name info file = %q, want %q", filepath.Base(entry.InfoPath), name+trashInfoSuffix)
			}
			if len(filepath.Base(entry.InfoPath)) > maxTrashNameBytes {
				t.Errorf("info file name is %d bytes, want at most %d", len(filepath.Base(entry.InfoPath)), maxTrashNameBytes)
			}
			if _, err := os.Stat(entry.PayloadPath); err != nil {
				t.Errorf("PayloadPath is not usable: %v", err)
			}

			restored, err := Restore(entry.InfoPath)
			if err != nil {
				t.Fatalf("restoring a %d-byte name: %v", length, err)
			}
			if restored != file {
				t.Errorf("restored to %q, want %q", restored, file)
			}
			if got := readFile(t, file); got != "long-name payload" {
				t.Errorf("restored content = %q, want the original", got)
			}
			if _, err := os.Stat(entry.InfoPath); !os.IsNotExist(err) {
				t.Errorf("info file should be removed after restore: %v", err)
			}
		})
	}
}

// Long names that collide still get distinct shortened record names and the
// payload suffix the collision logic always applied, so both entries can be
// listed and restored.
func TestTrashLongNamesCollideWithoutClobbering(t *testing.T) {
	trashEnv(t)
	name := strings.Repeat("b", 250)
	base := t.TempDir()
	first := filepath.Join(base, "one", name)
	second := filepath.Join(base, "two", name)
	writeFile(t, first, "first")
	writeFile(t, second, "second")

	dst1, err := Trash(first)
	if err != nil {
		t.Fatalf("trashing first: %v", err)
	}
	dst2, err := Trash(second)
	if err != nil {
		t.Fatalf("trashing second: %v", err)
	}
	if filepath.Base(dst1) == filepath.Base(dst2) {
		t.Fatalf("both payloads landed at %q", filepath.Base(dst1))
	}
	if got := filepath.Base(dst2); got != name+".2" {
		t.Errorf("second payload = %q, want the suffixed full name", got)
	}

	entries, err := ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("listed %d entries, want 2: %+v", len(entries), entries)
	}
	if entries[0].InfoPath == entries[1].InfoPath {
		t.Errorf("both entries share the info file %q", entries[0].InfoPath)
	}
	for _, path := range []string{first, second} {
		var info string
		for _, e := range entries {
			if e.Path == path {
				info = e.InfoPath
			}
		}
		if info == "" {
			t.Fatalf("no entry for %q in %+v", path, entries)
		}
		if _, err := Restore(info); err != nil {
			t.Errorf("restoring %q: %v", path, err)
		}
	}
	if got := readFile(t, first); got != "first" {
		t.Errorf("first = %q, want first", got)
	}
	if got := readFile(t, second); got != "second" {
		t.Errorf("second = %q, want second", got)
	}
}

// A payload left in files/ with no info record — a crash between the move
// and the record — must still be visible in the listing, with its origin
// unknown. It stays in place; listing never tries to restore it.
func TestListTrashSurfacesOrphanPayloads(t *testing.T) {
	trash := trashEnv(t)
	file := filepath.Join(t.TempDir(), "report.pdf")
	writeFile(t, file, "pdf")
	if _, err := Trash(file); err != nil {
		t.Fatal(err)
	}
	filesDir := filepath.Join(trash, "files")
	orphanName := "lost.bin"
	orphan := filepath.Join(filesDir, orphanName)
	writeFile(t, orphan, "orphan payload")

	entries, err := ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("listed %d entries, want the recorded entry and the orphan: %+v", len(entries), entries)
	}
	var normal, foundOrphan *TrashEntry
	for i := range entries {
		if entries[i].Name == orphanName {
			foundOrphan = &entries[i]
		} else {
			normal = &entries[i]
		}
	}
	if normal == nil || normal.Path != file || normal.DeletedAt.IsZero() {
		t.Errorf("the recorded entry changed: %+v", normal)
	}
	if foundOrphan == nil {
		t.Fatalf("orphan payload %q not listed: %+v", orphanName, entries)
	}
	if foundOrphan.Path != "" {
		t.Errorf("orphan Path = %q, want empty (origin unknown)", foundOrphan.Path)
	}
	if !foundOrphan.DeletedAt.IsZero() {
		t.Errorf("orphan DeletedAt = %v, want zero", foundOrphan.DeletedAt)
	}
	if foundOrphan.InfoPath != "" {
		t.Errorf("orphan InfoPath = %q, want empty", foundOrphan.InfoPath)
	}
	if foundOrphan.PayloadPath != orphan {
		t.Errorf("orphan PayloadPath = %q, want %q", foundOrphan.PayloadPath, orphan)
	}
	if got := readFile(t, orphan); got != "orphan payload" {
		t.Errorf("listing changed the orphan payload: %q", got)
	}
	if _, err := os.Stat(filepath.Join(trash, "info", orphanName+trashInfoSuffix)); !os.IsNotExist(err) {
		t.Errorf("listing created a record for the orphan: %v", err)
	}

	if err := EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(orphan); !os.IsNotExist(err) {
		t.Errorf("EmptyTrash should remove the orphan payload: %v", err)
	}
}

// Orphan payloads are surfaced even before any info directory exists.
func TestListTrashSurfacesOrphansWithoutInfoDir(t *testing.T) {
	trash := trashEnv(t)
	filesDir := filepath.Join(trash, "files")
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(filesDir, "lost.bin")
	writeFile(t, orphan, "orphan payload")

	entries, err := ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "lost.bin" || entries[0].Path != "" || !entries[0].DeletedAt.IsZero() {
		t.Fatalf("entries = %+v, want one origin-unknown orphan", entries)
	}
}
