package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPropertiesFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}

	p, err := Properties(file)
	if err != nil {
		t.Fatalf("Properties(%q): %v", file, err)
	}
	if p.Name != "note.txt" || p.Path != file {
		t.Errorf("name/path = %q/%q, want note.txt/%q", p.Name, p.Path, file)
	}
	if !p.IsRegular || p.IsDir || p.IsLink || p.IsOther {
		t.Errorf("kind = regular:%v dir:%v link:%v other:%v, want regular file only",
			p.IsRegular, p.IsDir, p.IsLink, p.IsOther)
	}
	if p.Size != int64(len("hello")) {
		t.Errorf("size = %d, want 5", p.Size)
	}
	if p.ModeString != info.Mode().String() {
		t.Errorf("mode string = %q, want %q", p.ModeString, info.Mode().String())
	}
	if p.ModeOctal != "640" {
		t.Errorf("mode octal = %q, want 640", p.ModeOctal)
	}
	if p.Inode == 0 {
		t.Error("inode is 0, want the inode number")
	}
	if p.Nlink == 0 {
		t.Error("link count is 0, want at least 1")
	}
	if p.Owner == "" || p.Group == "" {
		t.Errorf("owner/group = %q/%q, want names or numeric ids", p.Owner, p.Group)
	}
	if p.UID != uint32(os.Geteuid()) {
		t.Errorf("uid = %d, want %d", p.UID, os.Geteuid())
	}
	if p.ModTime.IsZero() {
		t.Error("modification time is zero")
	}
	if p.ChangeTime.IsZero() {
		t.Error("change time is zero")
	}
	if p.AccessTime.IsZero() {
		t.Error("access time is zero")
	}
}

func TestPropertiesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	p, err := Properties(link)
	if err != nil {
		t.Fatalf("Properties(%q): %v", link, err)
	}
	if !p.IsLink || p.IsDir || p.IsRegular {
		t.Errorf("kind = link:%v dir:%v regular:%v, want symlink", p.IsLink, p.IsDir, p.IsRegular)
	}
	if p.LinkTarget != target {
		t.Errorf("link target = %q, want %q", p.LinkTarget, target)
	}
}

func TestPropertiesDirectoryCountsEntries(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(sub, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	p, err := Properties(sub)
	if err != nil {
		t.Fatalf("Properties(%q): %v", sub, err)
	}
	if !p.IsDir || p.IsLink || p.IsRegular {
		t.Errorf("kind = dir:%v link:%v regular:%v, want directory", p.IsDir, p.IsLink, p.IsRegular)
	}
	if !p.DirEntriesKnown {
		t.Fatal("directory entry count was not gathered")
	}
	if p.DirEntries != 2 {
		t.Errorf("DirEntries = %d, want 2", p.DirEntries)
	}
	if p.DirEntriesTruncated {
		t.Error("DirEntriesTruncated = true for a small directory")
	}
}

func TestPropertiesMissingPath(t *testing.T) {
	if _, err := Properties(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("Properties on a missing path should fail")
	}
}

func TestOctalMode(t *testing.T) {
	cases := []struct {
		mode os.FileMode
		want string
	}{
		{0o644, "644"},
		{0o755, "755"},
		{0o755 | os.ModeSetuid, "4755"},
		{0o750 | os.ModeSetgid, "2750"},
		{0o777 | os.ModeSticky, "1777"},
		{0o755 | os.ModeSetuid | os.ModeSetgid | os.ModeSticky, "7755"},
	}
	for _, tc := range cases {
		if got := OctalMode(tc.mode); got != tc.want {
			t.Errorf("OctalMode(%v) = %q, want %q", tc.mode, got, tc.want)
		}
	}
}

func TestChmodChangesMode(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Chmod(file, 0o600); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", info.Mode().Perm())
	}
}

func TestChmodRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	err := Chmod(link, 0o600)
	if err == nil {
		t.Fatal("Chmod on a symlink should be refused")
	}
	if !strings.Contains(err.Error(), "is a symlink; chmod its target instead") {
		t.Errorf("error = %q, want the symlink refusal", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("target mode = %04o, want it unchanged at 0644", info.Mode().Perm())
	}
}

func TestCreateSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "new.link")
	if err := CreateSymlink(target, link); err != nil {
		t.Fatalf("CreateSymlink: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("mode = %v, want a symlink", info.Mode())
	}
	got, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != target {
		t.Errorf("link target = %q, want %q", got, target)
	}
}

func TestCreateSymlinkRefusesExistingDestination(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	existing := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := CreateSymlink(target, existing)
	if err == nil {
		t.Fatal("CreateSymlink should refuse an existing destination")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %q, want an already-exists refusal", err)
	}
	data, err := os.ReadFile(existing)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep me" {
		t.Errorf("existing file content = %q, want it untouched", data)
	}
}

func TestCreateSymlinkRefusesExistingDanglingLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "old.link")
	missing := filepath.Join(dir, "missing")
	if err := os.Symlink(missing, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if err := CreateSymlink(target, link); err == nil {
		t.Fatal("an existing dangling symlink should be refused")
	}
	got, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != missing {
		t.Errorf("existing link was replaced with %q, want it untouched", got)
	}
}
