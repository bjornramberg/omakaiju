package fs

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwaples/rardecode/v2"
)

type zipSpec struct {
	name    string
	body    string
	mode    os.FileMode
	modTime time.Time
	dir     bool
	symlink bool
}

func buildExtractZip(t *testing.T, dir, name string, specs []zipSpec) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for _, s := range specs {
		hdr := &zip.FileHeader{Name: s.name, Method: zip.Store}
		if s.dir && !strings.HasSuffix(hdr.Name, "/") {
			hdr.Name += "/"
		}
		switch {
		case s.symlink:
			hdr.SetMode(os.ModeSymlink | 0o777)
		case s.dir:
			mode := s.mode
			if mode == 0 {
				mode = 0o755
			}
			hdr.SetMode(os.ModeDir | mode)
		default:
			mode := s.mode
			if mode == 0 {
				mode = 0o644
			}
			hdr.SetMode(mode)
		}
		if !s.modTime.IsZero() {
			hdr.Modified = s.modTime
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if !s.dir {
			if _, err := w.Write([]byte(s.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

type tarSpec struct {
	name     string
	body     string
	mode     int64
	modTime  time.Time
	typeflag byte
	linkname string
}

func buildExtractTar(t *testing.T, dir, name string, specs []tarSpec, compress bool) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var out io.Writer = f
	var gz *gzip.Writer
	if compress {
		gz = gzip.NewWriter(f)
		out = gz
	}
	tw := tar.NewWriter(out)
	for _, s := range specs {
		hdr := &tar.Header{
			Name:     s.name,
			Mode:     s.mode,
			Typeflag: s.typeflag,
			Linkname: s.linkname,
		}
		if !s.modTime.IsZero() {
			hdr.ModTime = s.modTime
		}
		if s.typeflag == tar.TypeReg || s.typeflag == 0 {
			hdr.Size = int64(len(s.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header %q: %v", s.name, err)
		}
		if hdr.Size > 0 {
			if _, err := tw.Write([]byte(s.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func readExtracted(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestExtractZipContentsAndDirs(t *testing.T) {
	base := t.TempDir()
	archive := buildExtractZip(t, base, "test.zip", []zipSpec{
		{name: "a.txt", body: "alpha"},
		{name: "sub", dir: true},
		{name: "sub/b.txt", body: "beta"},
	})
	dest := filepath.Join(base, "new", "dest")

	res, err := ExtractArchive(archive, dest, ExtractOptions{})
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if res.Files != 2 || res.Dirs != 1 || res.Skipped != 0 {
		t.Errorf("result = %+v, want 2 files, 1 dir, 0 skipped", res)
	}
	if res.Bytes != int64(len("alpha")+len("beta")) {
		t.Errorf("bytes = %d, want %d", res.Bytes, len("alpha")+len("beta"))
	}
	if got := readExtracted(t, filepath.Join(dest, "a.txt")); got != "alpha" {
		t.Errorf("a.txt = %q, want alpha", got)
	}
	if got := readExtracted(t, filepath.Join(dest, "sub", "b.txt")); got != "beta" {
		t.Errorf("sub/b.txt = %q, want beta", got)
	}
	info, err := os.Lstat(filepath.Join(dest, "sub"))
	if err != nil || !info.IsDir() {
		t.Errorf("sub is not a directory: %v", err)
	}
}

func TestExtractTarMasksModesAndAppliesMtime(t *testing.T) {
	base := t.TempDir()
	stamp := time.Unix(1577836800, 0).UTC()
	archive := buildExtractTar(t, base, "modes.tar", []tarSpec{
		{name: "setuid.sh", body: "#!/bin/sh\n", mode: 0o4755, modTime: stamp, typeflag: tar.TypeReg},
		{name: "setgid/", mode: 0o2775, modTime: stamp, typeflag: tar.TypeDir},
	}, false)
	dest := filepath.Join(base, "dest")

	res, err := ExtractArchive(archive, dest, ExtractOptions{})
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if res.Files != 1 || res.Dirs != 1 {
		t.Errorf("result = %+v, want 1 file, 1 dir", res)
	}

	filePath := filepath.Join(dest, "setuid.sh")
	info, err := os.Lstat(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("file mode = %o, want 755", info.Mode().Perm())
	}
	if info.Mode()&os.ModeSetuid != 0 || info.Mode()&os.ModeSetgid != 0 || info.Mode()&os.ModeSticky != 0 {
		t.Errorf("file mode %v kept a special bit", info.Mode())
	}
	if info.ModTime().Unix() != stamp.Unix() {
		t.Errorf("file mtime = %v, want %v", info.ModTime(), stamp)
	}
	if got := readExtracted(t, filePath); got != "#!/bin/sh\n" {
		t.Errorf("content = %q", got)
	}

	dirInfo, err := os.Lstat(filepath.Join(dest, "setgid"))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o775 {
		t.Errorf("dir mode = %o, want 775", dirInfo.Mode().Perm())
	}
	if dirInfo.Mode()&os.ModeSetgid != 0 {
		t.Errorf("dir mode %v kept setgid", dirInfo.Mode())
	}
}

func TestExtractTarGzContents(t *testing.T) {
	base := t.TempDir()
	archive := buildExtractTar(t, base, "test.tar.gz", []tarSpec{
		{name: "hello.txt", body: "from gz\n", mode: 0o644, typeflag: tar.TypeReg},
	}, true)
	dest := filepath.Join(base, "dest")

	res, err := ExtractArchive(archive, dest, ExtractOptions{})
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if res.Files != 1 || res.Bytes != int64(len("from gz\n")) {
		t.Errorf("result = %+v", res)
	}
	if got := readExtracted(t, filepath.Join(dest, "hello.txt")); got != "from gz\n" {
		t.Errorf("hello.txt = %q, want from gz", got)
	}
}

func TestExtractFixtureArchives(t *testing.T) {
	contents := map[string]string{
		"hello.txt":     "hello\n",
		"sub/data.txt":  "data\n",
		"sub/other.txt": "bbb\n",
	}
	cases := []struct {
		name    string
		fixture string
		files   int
		dirs    int
		bytes   int64
	}{
		{name: "txz", fixture: "list.txz", files: 3, dirs: 1, bytes: 15},
		{name: "tbz2", fixture: "list.tbz2", files: 3, dirs: 1, bytes: 15},
		{name: "rar", fixture: "list.rar", files: 2, dirs: 1, bytes: 11},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dest := t.TempDir()
			res, err := ExtractArchive(filepath.Join("testdata", tc.fixture), dest, ExtractOptions{})
			if err != nil {
				t.Fatalf("extract %s failed: %v", tc.fixture, err)
			}
			if res.Files != tc.files || res.Dirs != tc.dirs || res.Skipped != 0 {
				t.Errorf("result = %+v, want %d files, %d dirs, 0 skipped", res, tc.files, tc.dirs)
			}
			if res.Bytes != tc.bytes {
				t.Errorf("bytes = %d, want %d", res.Bytes, tc.bytes)
			}
			for name, want := range contents {
				path := filepath.Join(dest, filepath.FromSlash(name))
				if tc.fixture == "list.rar" && name == "sub/other.txt" {
					continue
				}
				if got := readExtracted(t, path); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

func TestExtractSkipsUnsafePathsAndSpecials(t *testing.T) {
	base := t.TempDir()
	parent := t.TempDir()
	escape := filepath.Join(parent, "abs-escape.txt")
	dest := filepath.Join(base, "dest")

	zipArchive := buildExtractZip(t, base, "unsafe.zip", []zipSpec{
		{name: "../escape.txt", body: "bad"},
		{name: escape, body: "bad"},
		{name: "link", body: "/etc/passwd", symlink: true},
		{name: "ok.txt", body: "good"},
	})
	res, err := ExtractArchive(zipArchive, dest, ExtractOptions{})
	if err != nil {
		t.Fatalf("zip extract failed: %v", err)
	}
	if res.Files != 1 || res.Skipped != 3 {
		t.Errorf("zip result = %+v, want 1 file, 3 skipped", res)
	}
	if got := readExtracted(t, filepath.Join(dest, "ok.txt")); got != "good" {
		t.Errorf("ok.txt = %q, want good", got)
	}
	if _, err := os.Lstat(filepath.Join(base, "escape.txt")); !os.IsNotExist(err) {
		t.Errorf("relative escape was written: %v", err)
	}
	if _, err := os.Lstat(escape); !os.IsNotExist(err) {
		t.Errorf("absolute escape was written: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "link")); !os.IsNotExist(err) {
		t.Errorf("symlink entry was written: %v", err)
	}

	tarDest := filepath.Join(base, "tar-dest")
	tarArchive := buildExtractTar(t, base, "unsafe.tar", []tarSpec{
		{name: "../tar-escape.txt", body: "bad", mode: 0o644, typeflag: tar.TypeReg},
		{name: "/tar-abs-escape.txt", body: "bad", mode: 0o644, typeflag: tar.TypeReg},
		{name: "sym", mode: 0o777, typeflag: tar.TypeSymlink, linkname: "ok.txt"},
		{name: "hard", mode: 0o644, typeflag: tar.TypeLink, linkname: "ok.txt"},
		{name: "fifo", mode: 0o644, typeflag: tar.TypeFifo},
		{name: "char", mode: 0o644, typeflag: tar.TypeChar},
		{name: "block", mode: 0o644, typeflag: tar.TypeBlock},
		{name: "ok.txt", body: "good", mode: 0o644, typeflag: tar.TypeReg},
	}, false)
	res, err = ExtractArchive(tarArchive, tarDest, ExtractOptions{})
	if err != nil {
		t.Fatalf("tar extract failed: %v", err)
	}
	if res.Files != 1 || res.Skipped != 7 {
		t.Errorf("tar result = %+v, want 1 file, 7 skipped", res)
	}
	for _, name := range []string{"../tar-escape.txt", "/tar-abs-escape.txt", "sym", "hard", "fifo", "char", "block"} {
		if _, err := os.Lstat(filepath.Join(tarDest, name)); !os.IsNotExist(err) {
			t.Errorf("unsafe entry %q was written: %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(base, "tar-escape.txt")); !os.IsNotExist(err) {
		t.Errorf("tar relative escape was written: %v", err)
	}
}

func TestExtractSkipsSymlinkedParentComponent(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := buildExtractZip(t, base, "linkdir.zip", []zipSpec{
		{name: "linkdir/evil.txt", body: "bad"},
		{name: "good.txt", body: "good"},
	})
	dest := filepath.Join(base, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dest, "linkdir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	res, err := ExtractArchive(archive, dest, ExtractOptions{})
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if res.Files != 1 || res.Skipped != 1 {
		t.Errorf("result = %+v, want 1 file, 1 skipped", res)
	}
	if _, err := os.Lstat(filepath.Join(outside, "evil.txt")); !os.IsNotExist(err) {
		t.Errorf("entry was written through the symlink: %v", err)
	}
	if got := readExtracted(t, filepath.Join(dest, "good.txt")); got != "good" {
		t.Errorf("good.txt = %q, want good", got)
	}
}

func TestExtractOverwriteRulesAndConflicts(t *testing.T) {
	base := t.TempDir()
	archive := buildExtractZip(t, base, "over.zip", []zipSpec{
		{name: "a.txt", body: "new"},
	})
	dest := filepath.Join(base, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dest, "a.txt")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	conflicts, err := ArchiveConflicts(archive, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0] != "a.txt" {
		t.Errorf("conflicts = %v, want [a.txt]", conflicts)
	}

	_, err = ExtractArchive(archive, dest, ExtractOptions{Overwrite: false})
	if err == nil {
		t.Fatal("extract without overwrite should refuse an existing file")
	}
	if got := readExtracted(t, target); got != "old" {
		t.Errorf("content = %q, want old untouched", got)
	}

	res, err := ExtractArchive(archive, dest, ExtractOptions{Overwrite: true})
	if err != nil {
		t.Fatalf("overwrite extract failed: %v", err)
	}
	if res.Files != 1 {
		t.Errorf("files = %d, want 1", res.Files)
	}
	if got := readExtracted(t, target); got != "new" {
		t.Errorf("content = %q, want new", got)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "a.txt" {
		t.Errorf("dest entries = %v, want only a.txt", entries)
	}
}

func TestArchiveConflictsIgnoresSafeDirsAndSpecialEntries(t *testing.T) {
	base := t.TempDir()
	archive := buildExtractZip(t, base, "conflicts.zip", []zipSpec{
		{name: "../evil.txt", body: "bad"},
		{name: "link", body: "a.txt", symlink: true},
		{name: "sub", dir: true},
		{name: "slot", body: "file"},
		{name: "a.txt", body: "new"},
	})
	dest := filepath.Join(base, "dest")
	if err := os.MkdirAll(filepath.Join(dest, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dest, "slot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	conflicts, err := ArchiveConflicts(archive, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 2 || conflicts[0] != "a.txt" || conflicts[1] != "slot" {
		t.Errorf("conflicts = %v, want [a.txt slot]", conflicts)
	}
}

func TestExtractByteCapRemovesPartial(t *testing.T) {
	restore := maxExtractBytes
	maxExtractBytes = 10
	t.Cleanup(func() { maxExtractBytes = restore })

	base := t.TempDir()
	archive := buildExtractZip(t, base, "big.zip", []zipSpec{
		{name: "a.txt", body: "abcdef"},
		{name: "b.txt", body: "uvwxyz"},
	})
	dest := filepath.Join(base, "dest")

	res, err := ExtractArchive(archive, dest, ExtractOptions{})
	if err == nil {
		t.Fatal("extraction over the byte cap should return an error")
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Errorf("err = %q, want the limit named", err)
	}
	if res.Files != 1 || res.Bytes != 6 {
		t.Errorf("result = %+v, want 1 file and 6 bytes kept", res)
	}
	if got := readExtracted(t, filepath.Join(dest, "a.txt")); got != "abcdef" {
		t.Errorf("a.txt = %q, want abcdef", got)
	}
	if _, err := os.Lstat(filepath.Join(dest, "b.txt")); !os.IsNotExist(err) {
		t.Errorf("capped file exists: %v", err)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if IsScratchName(e.Name()) {
			t.Errorf("scratch file left behind: %s", e.Name())
		}
	}
}

func TestExtractEntryCap(t *testing.T) {
	restore := maxExtractEntries
	maxExtractEntries = 2
	t.Cleanup(func() { maxExtractEntries = restore })

	base := t.TempDir()
	archive := buildExtractZip(t, base, "many.zip", []zipSpec{
		{name: "a.txt", body: "a"},
		{name: "b.txt", body: "b"},
		{name: "c.txt", body: "c"},
	})
	dest := filepath.Join(base, "dest")

	res, err := ExtractArchive(archive, dest, ExtractOptions{})
	if err == nil {
		t.Fatal("extraction over the entry cap should return an error")
	}
	if !strings.Contains(err.Error(), "entries") {
		t.Errorf("err = %q, want the entry limit named", err)
	}
	if res.Files != 2 {
		t.Errorf("files = %d, want 2 written before the cap", res.Files)
	}
	if _, err := os.Lstat(filepath.Join(dest, "c.txt")); !os.IsNotExist(err) {
		t.Errorf("entry past the cap was written: %v", err)
	}
}

func TestExtractEncryptedRarErrors(t *testing.T) {
	cases := []struct {
		fixture string
		want    error
	}{
		{"encrypted.rar", rardecode.ErrArchiveEncrypted},
		{"encrypted_files.rar", rardecode.ErrArchivedFileEncrypted},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			dest := t.TempDir()
			_, err := ExtractArchive(filepath.Join("testdata", tc.fixture), dest, ExtractOptions{})
			if err == nil {
				t.Fatal("encrypted rar should error")
			}
			if errors.Is(err, ErrUnsupportedArchive) {
				t.Errorf("encrypted rar reported as unsupported: %v", err)
			}
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestExtractUnsupportedFormat(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "thing.7z")
	if err := os.WriteFile(archive, []byte("not supported"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ExtractArchive(archive, filepath.Join(dir, "dest"), ExtractOptions{})
	if !errors.Is(err, ErrUnsupportedArchive) {
		t.Errorf("err = %v, want ErrUnsupportedArchive", err)
	}
}
