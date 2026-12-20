package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeMountsFixture points mountsFile at a temporary table for one test.
func writeMountsFixture(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mounts")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	old := mountsFile
	mountsFile = path
	t.Cleanup(func() { mountsFile = old })
}

// escapeMountpoint spells a path the way /proc/mounts does.
func escapeMountpoint(path string) string {
	path = strings.ReplaceAll(path, `\`, `\134`)
	return strings.ReplaceAll(path, " ", `\040`)
}

// makeFixtureTrashRoot creates a trash root that passes checkTrashDir, with
// one recorded entry whose info file stores storedPath.
func makeFixtureTrashRoot(t *testing.T, root, storedPath string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"files", "info"} {
		if err := os.Mkdir(filepath.Join(root, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	name := filepath.Base(storedPath)
	if err := os.WriteFile(filepath.Join(root, "files", name), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	record := trashInfoText(storedPath, time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local))
	if err := os.WriteFile(filepath.Join(root, "info", name+trashInfoSuffix), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMountsParsesReadOnlyEscapesAndSkipsMalformed(t *testing.T) {
	writeMountsFixture(t, `/dev/sda1 /mnt/data ext4 rw,relatime 0 0
/dev/sdb1 /mnt/with\040space vfat ro,noatime 0 0
/dev/sdc1 /mnt/tab\011here ext4 rw 0 0
/dev/sdd1 /mnt/back\134slash ext4 rw 0 0
/dev/sde1 /mnt/line\012break ext4 ro 0 0
/dev/sdf1 /mnt/options ext4 errors=remount-ro 0 0
not a mount line
/dev/only /mnt/short ext4 rw
`)

	mounts, err := Mounts()
	if err != nil {
		t.Fatalf("Mounts: %v", err)
	}
	want := []Mount{
		{Mountpoint: "/mnt/data", Fstype: "ext4", ReadOnly: false},
		{Mountpoint: "/mnt/with space", Fstype: "vfat", ReadOnly: true},
		{Mountpoint: "/mnt/tab\there", Fstype: "ext4", ReadOnly: false},
		{Mountpoint: "/mnt/back\\slash", Fstype: "ext4", ReadOnly: false},
		{Mountpoint: "/mnt/line\nbreak", Fstype: "ext4", ReadOnly: true},
		{Mountpoint: "/mnt/options", Fstype: "ext4", ReadOnly: false},
	}
	if len(mounts) != len(want) {
		t.Fatalf("got %d mounts, want %d: %+v", len(mounts), len(want), mounts)
	}
	for i := range want {
		if mounts[i] != want[i] {
			t.Errorf("mount %d = %+v, want %+v", i, mounts[i], want[i])
		}
	}
}

func TestMountsDedupeKeepsLastDataInFirstPosition(t *testing.T) {
	writeMountsFixture(t, `/dev/old /mnt/a ext4 rw 0 0
/dev/other /mnt/b ext4 rw 0 0
/dev/overlay /mnt/a xfs ro 0 0
`)

	mounts, err := Mounts()
	if err != nil {
		t.Fatalf("Mounts: %v", err)
	}
	want := []Mount{
		{Mountpoint: "/mnt/a", Fstype: "xfs", ReadOnly: true},
		{Mountpoint: "/mnt/b", Fstype: "ext4", ReadOnly: false},
	}
	if len(mounts) != len(want) {
		t.Fatalf("got %d mounts, want %d: %+v", len(mounts), len(want), mounts)
	}
	for i := range want {
		if mounts[i] != want[i] {
			t.Errorf("mount %d = %+v, want %+v", i, mounts[i], want[i])
		}
	}
}

func TestMountsReportsUnreadableTable(t *testing.T) {
	old := mountsFile
	mountsFile = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { mountsFile = old })

	if _, err := Mounts(); err == nil {
		t.Fatal("Mounts on a missing table should fail")
	}
}

func TestTrashRootsDiscoversVerifiedTrashDirectories(t *testing.T) {
	uid := os.Getuid()

	mp1 := t.TempDir()
	root1 := topdirTrash(mp1)
	makeFixtureTrashRoot(t, root1, "doc.txt")

	// A mount point containing a space comes back escaped from /proc/mounts.
	mp2 := filepath.Join(t.TempDir(), "with space")
	if err := os.MkdirAll(mp2, 0o755); err != nil {
		t.Fatal(err)
	}
	root2 := topdirTrash(mp2)
	makeFixtureTrashRoot(t, root2, "doc.txt")

	mpShared := t.TempDir()
	rootShared := filepath.Join(mpShared, ".Trash", strconv.Itoa(uid))
	makeFixtureTrashRoot(t, rootShared, filepath.Join(mpShared, "shared.txt"))

	mpNone := t.TempDir()

	mpSymlink := t.TempDir()
	decoy := filepath.Join(t.TempDir(), "decoy")
	makeFixtureTrashRoot(t, decoy, "x.txt")
	if err := os.Symlink(decoy, topdirTrash(mpSymlink)); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	mpWorld := t.TempDir()
	rootWorld := topdirTrash(mpWorld)
	if err := os.Mkdir(rootWorld, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rootWorld, 0o777); err != nil {
		t.Fatal(err)
	}

	mpFile := t.TempDir()
	rootFile := topdirTrash(mpFile)
	makeFixtureTrashRoot(t, rootFile, "x.txt")
	if err := os.RemoveAll(rootFile); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rootFile, "not a directory")

	writeMountsFixture(t, strings.Join([]string{
		fmt.Sprintf("/dev/sda1 %s ext4 rw 0 0", escapeMountpoint(mp1)),
		// The same mount line twice: TrashRoots must not list the root twice.
		fmt.Sprintf("/dev/sda1 %s ext4 rw 0 0", escapeMountpoint(mp1)),
		fmt.Sprintf("/dev/sdb1 %s vfat ro 0 0", escapeMountpoint(mp2)),
		fmt.Sprintf("/dev/sdc1 %s ext4 rw 0 0", escapeMountpoint(mpNone)),
		fmt.Sprintf("/dev/sdd1 %s ext4 rw 0 0", escapeMountpoint(mpShared)),
		fmt.Sprintf("/dev/sde1 %s ext4 rw 0 0", escapeMountpoint(mpSymlink)),
		fmt.Sprintf("/dev/sdf1 %s ext4 rw 0 0", escapeMountpoint(mpWorld)),
		fmt.Sprintf("/dev/sdg1 %s ext4 rw 0 0", escapeMountpoint(mpFile)),
	}, "\n")+"\n")

	roots, err := TrashRoots()
	if err != nil {
		t.Fatalf("TrashRoots: %v", err)
	}
	want := []string{root1, root2, rootShared}
	if len(roots) != len(want) {
		t.Fatalf("TrashRoots = %q, want %q", roots, want)
	}
	for i := range want {
		if roots[i] != want[i] {
			t.Errorf("root %d = %q, want %q", i, roots[i], want[i])
		}
	}
}

func TestListAllTrashesCollectsEntriesAndPerRootErrors(t *testing.T) {
	mp1 := t.TempDir()
	root1 := topdirTrash(mp1)
	makeFixtureTrashRoot(t, root1, "one.txt")

	mp2 := t.TempDir()
	root2 := topdirTrash(mp2)
	makeFixtureTrashRoot(t, root2, "two.txt")

	// A root that passes TrashRoots but cannot be listed: its info/ is a
	// symlink, which ListTrashAt refuses through openTrashSubdir.
	mpBad := t.TempDir()
	rootBad := topdirTrash(mpBad)
	if err := os.Mkdir(rootBad, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(rootBad, "info")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	writeMountsFixture(t, strings.Join([]string{
		fmt.Sprintf("/dev/sda1 %s ext4 rw 0 0", escapeMountpoint(mp1)),
		fmt.Sprintf("/dev/sdb1 %s ext4 rw 0 0", escapeMountpoint(mp2)),
		fmt.Sprintf("/dev/sdc1 %s ext4 rw 0 0", escapeMountpoint(mpBad)),
	}, "\n")+"\n")

	collections, err := ListAllTrashes()
	if err != nil {
		t.Fatalf("ListAllTrashes: %v", err)
	}
	if len(collections) != 3 {
		t.Fatalf("got %d collections, want 3: %+v", len(collections), collections)
	}

	good := []struct {
		root string
		mp   string
		name string
	}{
		{root1, mp1, "one.txt"},
		{root2, mp2, "two.txt"},
	}
	for i, g := range good {
		c := collections[i]
		if c.Root != g.root {
			t.Errorf("collection %d root = %q, want %q", i, c.Root, g.root)
		}
		if c.Err != nil {
			t.Errorf("collection %d unexpected error: %v", i, c.Err)
		}
		if len(c.Entries) != 1 {
			t.Fatalf("collection %d entries = %+v, want 1", i, c.Entries)
		}
		if c.Entries[0].Name != g.name {
			t.Errorf("collection %d entry name = %q, want %q", i, c.Entries[0].Name, g.name)
		}
		if want := filepath.Join(g.mp, g.name); c.Entries[0].Path != want {
			t.Errorf("collection %d entry path = %q, want %q", i, c.Entries[0].Path, want)
		}
	}

	bad := collections[2]
	if bad.Root != rootBad {
		t.Errorf("bad collection root = %q, want %q", bad.Root, rootBad)
	}
	if !errors.Is(bad.Err, ErrUnsafeTrash) {
		t.Errorf("bad collection error = %v, want ErrUnsafeTrash", bad.Err)
	}
	if bad.Entries != nil {
		t.Errorf("bad collection entries = %+v, want nil", bad.Entries)
	}
}

func TestEmptyAllTrashesContinuesPastBadRoot(t *testing.T) {
	mp1 := t.TempDir()
	root1 := topdirTrash(mp1)
	makeFixtureTrashRoot(t, root1, "one.txt")

	mp2 := t.TempDir()
	root2 := topdirTrash(mp2)
	makeFixtureTrashRoot(t, root2, "two.txt")

	// A root that passes TrashRoots but cannot be emptied: files/ is a
	// symlink, which EmptyTrashAt refuses rather than walking through.
	mpBad := t.TempDir()
	rootBad := topdirTrash(mpBad)
	if err := os.MkdirAll(rootBad, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rootBad, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep.txt")
	writeFile(t, keep, "keep")
	if err := os.Symlink(outside, filepath.Join(rootBad, "files")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	writeMountsFixture(t, strings.Join([]string{
		fmt.Sprintf("/dev/sda1 %s ext4 rw 0 0", escapeMountpoint(mp1)),
		fmt.Sprintf("/dev/sdb1 %s ext4 rw 0 0", escapeMountpoint(mp2)),
		fmt.Sprintf("/dev/sdc1 %s ext4 rw 0 0", escapeMountpoint(mpBad)),
	}, "\n")+"\n")

	results, err := EmptyAllTrashes()
	if err != nil {
		t.Fatalf("EmptyAllTrashes: %v", err)
	}
	wantRoots := []string{root1, root2, rootBad}
	if len(results) != len(wantRoots) {
		t.Fatalf("got %d results, want %d: %+v", len(results), len(wantRoots), results)
	}
	for i := range wantRoots {
		if results[i].Root != wantRoots[i] {
			t.Errorf("result %d root = %q, want %q", i, results[i].Root, wantRoots[i])
		}
	}
	for _, i := range []int{0, 1} {
		if results[i].Err != nil {
			t.Errorf("result for %s failed: %v", results[i].Root, results[i].Err)
		}
	}
	if results[2].Err == nil {
		t.Errorf("result for bad root %s should carry an error", results[2].Root)
	} else if !errors.Is(results[2].Err, ErrUnsafeTrash) {
		t.Errorf("bad root error = %v, want ErrUnsafeTrash", results[2].Err)
	}

	for _, root := range []string{root1, root2} {
		for _, sub := range []string{"files", "info"} {
			entries, err := os.ReadDir(filepath.Join(root, sub))
			if err != nil {
				t.Fatalf("%s/%s: %v", root, sub, err)
			}
			if len(entries) != 0 {
				t.Errorf("%s/%s still holds %v", root, sub, entries)
			}
		}
	}
	if got := readFile(t, keep); got != "keep" {
		t.Errorf("empty walked through the bad root's symlink: %q", got)
	}
}

func TestTrashDiscoveryReportsUnreadableMountTable(t *testing.T) {
	old := mountsFile
	mountsFile = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { mountsFile = old })

	if _, err := TrashRoots(); err == nil {
		t.Error("TrashRoots on a missing table should fail")
	}
	if _, err := ListAllTrashes(); err == nil {
		t.Error("ListAllTrashes on a missing table should fail")
	}
	if _, err := EmptyAllTrashes(); err == nil {
		t.Error("EmptyAllTrashes on a missing table should fail")
	}
}
