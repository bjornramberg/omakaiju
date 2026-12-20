package fs

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type member struct {
	name string
	body string
	dir  bool
}

func writeZip(t *testing.T, dir string, name string, members []member) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for _, m := range members {
		w, err := zw.Create(m.name)
		if err != nil {
			t.Fatal(err)
		}
		if !m.dir {
			if _, err := w.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeTarMembers(t *testing.T, out io.Writer, members []member) {
	t.Helper()
	tw := tar.NewWriter(out)
	for _, m := range members {
		hdr := &tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.body))}
		if m.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Mode = 0o755
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if !m.dir {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeTar(t *testing.T, dir, name string, members []member, compress bool) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if compress {
		gz := gzip.NewWriter(f)
		writeTarMembers(t, gz, members)
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	writeTarMembers(t, f, members)
	return path
}

func names(entries []ArchiveEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
	}
	return out
}

// zeroMember describes a .tgz member worth of zeros. Writing a gigabyte of
// zeros through gzip keeps the archive on disk small without buffering the
// payload in memory.
type zeroMember struct {
	name string
	size int64
}

func writeZeroTar(t *testing.T, dir, name string, members []zeroMember, compress func(io.Writer) io.WriteCloser) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	out := compress(f)
	tw := tar.NewWriter(out)
	zeros := make([]byte, 1<<20)
	for _, m := range members {
		hdr := &tar.Header{Name: m.name, Mode: 0o644, Size: m.size, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		remaining := m.size
		for remaining > 0 {
			chunk := int64(len(zeros))
			if chunk > remaining {
				chunk = remaining
			}
			if _, err := tw.Write(zeros[:chunk]); err != nil {
				t.Fatal(err)
			}
			remaining -= chunk
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeZeroTarGz(t *testing.T, dir, name string, members []zeroMember) string {
	t.Helper()
	return writeZeroTar(t, dir, name, members, func(w io.Writer) io.WriteCloser {
		return gzip.NewWriter(w)
	})
}

func TestListZip(t *testing.T) {
	dir := t.TempDir()
	path := writeZip(t, dir, "test.zip", []member{
		{name: "b.txt", body: "hello"},
		{name: "a.txt", body: "worldly"},
	})

	entries, truncated, err := ListArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Error("zip listing should not report truncation")
	}
	// Sorted case-insensitively, so a.txt precedes b.txt.
	if got := names(entries); len(got) != 2 || got[0] != "a.txt" || got[1] != "b.txt" {
		t.Errorf("names = %v, want [a.txt b.txt]", got)
	}
	for _, e := range entries {
		if e.Name == "a.txt" && e.Size != 7 {
			t.Errorf("a.txt size = %d, want 7", e.Size)
		}
	}
}

func TestListZipDirectoryEntry(t *testing.T) {
	dir := t.TempDir()
	path := writeZip(t, dir, "withdir.zip", []member{
		{name: "sub/", dir: true},
		{name: "file.txt", body: "x"},
	})

	entries, _, err := ListArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name == "sub/" && !e.IsDir {
			t.Error("sub/ should be reported as a directory")
		}
	}
}

func TestListTar(t *testing.T) {
	dir := t.TempDir()
	path := writeTar(t, dir, "test.tar", []member{
		{name: "z.txt", body: "zzz"},
		{name: "a.txt", body: "a"},
	}, false)

	entries, truncated, err := ListArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Error("small tar should not be truncated")
	}
	if got := names(entries); len(got) != 2 || got[0] != "a.txt" || got[1] != "z.txt" {
		t.Errorf("names = %v, want [a.txt z.txt]", got)
	}
}

func TestListTarGz(t *testing.T) {
	dir := t.TempDir()
	path := writeTar(t, dir, "test.tar.gz", []member{
		{name: "inner.txt", body: "data"},
	}, true)

	entries, truncated, err := ListArchive(path)
	if err != nil {
		t.Fatalf("tar.gz listing failed: %v", err)
	}
	if truncated {
		t.Error("small tar.gz should not be truncated")
	}
	if len(entries) != 1 || entries[0].Name != "inner.txt" {
		t.Errorf("entries = %v, want [inner.txt]", names(entries))
	}
	if entries[0].Size != 4 {
		t.Errorf("size = %d, want 4", entries[0].Size)
	}
}

// The .tbz2 fixture in testdata holds the same small tar as list.txz, made
// with bzip2 1.0.8 over a ustar archive (the standard library has no bzip2
// writer, so it cannot be generated in-test): hello.txt (6 bytes), sub/
// (dir), sub/data.txt (5), sub/other.txt (4), 165 bytes.
func TestListTarBz2(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "list.tbz2"))
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"hello.txt", "sub/", "sub/data.txt", "sub/other.txt"}
	wantSizes := []int64{6, 0, 5, 4}
	wantDirs := []bool{false, true, false, false}

	for _, name := range []string{"list.tbz2", "list.tar.bz2"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}

			entries, truncated, err := ListArchive(path)
			if err != nil {
				t.Fatalf("tar.bz2 listing failed: %v", err)
			}
			if truncated {
				t.Error("small tar.bz2 should not be truncated")
			}
			if len(entries) != len(wantNames) {
				t.Fatalf("entries = %v, want %v", names(entries), wantNames)
			}
			for i, e := range entries {
				if e.Name != wantNames[i] {
					t.Errorf("names[%d] = %q, want %q", i, e.Name, wantNames[i])
				}
				if e.Size != wantSizes[i] {
					t.Errorf("%s: size = %d, want %d", e.Name, e.Size, wantSizes[i])
				}
				if e.IsDir != wantDirs[i] {
					t.Errorf("%s: IsDir = %v, want %v", e.Name, e.IsDir, wantDirs[i])
				}
			}
		})
	}
}

// The .txz fixture in testdata holds a small tar of four entries, made with
// the system xz CLI because the Go xz package is decode-only: entries
// hello.txt (6 bytes), sub/ (dir), sub/data.txt (5), sub/other.txt (4).
func TestListTarXz(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "list.txz"))
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"hello.txt", "sub/", "sub/data.txt", "sub/other.txt"}
	wantSizes := []int64{6, 0, 5, 4}
	wantDirs := []bool{false, true, false, false}

	for _, name := range []string{"list.txz", "list.tar.xz"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}

			entries, truncated, err := ListArchive(path)
			if err != nil {
				t.Fatalf("tar.xz listing failed: %v", err)
			}
			if truncated {
				t.Error("small tar.xz should not be truncated")
			}
			if len(entries) != len(wantNames) {
				t.Fatalf("entries = %v, want %v", names(entries), wantNames)
			}
			for i, e := range entries {
				if e.Name != wantNames[i] {
					t.Errorf("names[%d] = %q, want %q", i, e.Name, wantNames[i])
				}
				if e.Size != wantSizes[i] {
					t.Errorf("%s: size = %d, want %d", e.Name, e.Size, wantSizes[i])
				}
				if e.IsDir != wantDirs[i] {
					t.Errorf("%s: IsDir = %v, want %v", e.Name, e.IsDir, wantDirs[i])
				}
			}
		})
	}
}

func TestBareGzIsUnsupported(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write([]byte("just some text, not a tar\n")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if _, _, err := ListArchive(path); !errors.Is(err, ErrUnsupportedArchive) {
		t.Errorf("err = %v, want ErrUnsupportedArchive", err)
	}
}

func TestUnsupportedFormats(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.7z", "b.bz2", "c.xz", "d.tbz2", "e.txz"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ListArchive(path); !errors.Is(err, ErrUnsupportedArchive) {
			t.Errorf("%s: err = %v, want ErrUnsupportedArchive", name, err)
		}
	}
}

func TestCorruptArchiveErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.zip")
	if err := os.WriteFile(path, []byte("this is not a zip file at all"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := ListArchive(path); err == nil {
		t.Error("corrupt zip should return an error")
	} else if errors.Is(err, ErrUnsupportedArchive) {
		t.Error("corrupt zip should not report as unsupported")
	}
}

func TestCorruptRarErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.rar")
	if err := os.WriteFile(path, []byte("this is not a rar file at all"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := ListArchive(path); err == nil {
		t.Error("corrupt rar should return an error")
	} else if errors.Is(err, ErrUnsupportedArchive) {
		t.Error("corrupt rar should not report as unsupported")
	}
}

func TestMissingArchiveErrors(t *testing.T) {
	if _, _, err := ListArchive(filepath.Join(t.TempDir(), "nope.zip")); err == nil {
		t.Error("missing file should return an error")
	}
}

// The list.rar fixture was made with rar 7.23 using the store method:
//
//	rar a -m0 list.rar hello.txt sub
//
// It holds hello.txt (6 bytes), sub/data.txt (5 bytes) and the directory sub,
// and is 165 bytes; unrar l confirms the same three entries.
func TestListRar(t *testing.T) {
	entries, truncated, err := ListArchive(filepath.Join("testdata", "list.rar"))
	if err != nil {
		t.Fatalf("rar listing failed: %v", err)
	}
	if truncated {
		t.Error("small rar should not be truncated")
	}
	wantNames := []string{"hello.txt", "sub", "sub/data.txt"}
	wantSizes := []int64{6, 0, 5}
	wantDirs := []bool{false, true, false}
	if len(entries) != len(wantNames) {
		t.Fatalf("entries = %v, want %v", names(entries), wantNames)
	}
	for i, e := range entries {
		if e.Name != wantNames[i] {
			t.Errorf("names[%d] = %q, want %q", i, e.Name, wantNames[i])
		}
		if e.Size != wantSizes[i] {
			t.Errorf("%s: size = %d, want %d", e.Name, e.Size, wantSizes[i])
		}
		if e.IsDir != wantDirs[i] {
			t.Errorf("%s: IsDir = %v, want %v", e.Name, e.IsDir, wantDirs[i])
		}
		if e.UnsafePath {
			t.Errorf("%s: UnsafePath = true, want false", e.Name)
		}
	}
}

// The big.rar fixture was made with rar 7.23:
//
//	rar a -m0 big.rar .
//
// over 501 empty files (f000.txt through f500.txt), 21.6 KiB.
func TestListRarTruncatesAtScanCap(t *testing.T) {
	entries, truncated, err := ListArchive(filepath.Join("testdata", "big.rar"))
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Error("large rar should report truncation")
	}
	if len(entries) != maxArchiveScan {
		t.Errorf("entries = %d, want %d", len(entries), maxArchiveScan)
	}
}

// encrypted.rar was made with rar 7.23 using header encryption:
//
//	rar a -hpsecret -m0 encrypted.rar hello.txt
//
// The listing has no password to try, so it reports a plain error instead of
// prompting or claiming the format is unsupported.
func TestListRarEncryptedHeaderErrors(t *testing.T) {
	_, _, err := ListArchive(filepath.Join("testdata", "encrypted.rar"))
	if err == nil {
		t.Fatal("encrypted-header rar should return an error")
	}
	if errors.Is(err, ErrUnsupportedArchive) {
		t.Errorf("encrypted rar reported as unsupported: %v", err)
	}
}

// encrypted_files.rar was made with rar 7.23 encrypting file contents:
//
//	rar a -psecret -m0 encrypted_files.rar hello.txt
//
// Its headers are readable but the member contents are encrypted, and the
// listing must return a plain error rather than a listing it cannot honour.
func TestListRarEncryptedFileErrors(t *testing.T) {
	_, _, err := ListArchive(filepath.Join("testdata", "encrypted_files.rar"))
	if err == nil {
		t.Fatal("encrypted-file rar should return an error")
	}
	if errors.Is(err, ErrUnsupportedArchive) {
		t.Errorf("encrypted rar reported as unsupported: %v", err)
	}
}

func TestListTarTruncatesAtScanCap(t *testing.T) {
	dir := t.TempDir()
	members := make([]member, 0, maxArchiveScan+10)
	for i := 0; i < maxArchiveScan+10; i++ {
		members = append(members, member{name: "f" + string(rune('a'+i%26)) + itoa(i) + ".txt", body: "x"})
	}
	path := writeTar(t, dir, "big.tar", members, false)

	entries, truncated, err := ListArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Error("large tar should report truncation")
	}
	if len(entries) != maxArchiveScan {
		t.Errorf("entries = %d, want %d", len(entries), maxArchiveScan)
	}
}

func TestListZipTruncatesAtScanCap(t *testing.T) {
	dir := t.TempDir()
	members := make([]member, 0, maxArchiveScan+10)
	for i := 0; i < maxArchiveScan+10; i++ {
		members = append(members, member{name: "f" + itoa(i) + ".txt", body: "x"})
	}
	path := writeZip(t, dir, "big.zip", members)

	entries, truncated, err := ListArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Error("large zip should report truncation")
	}
	if len(entries) != maxArchiveScan {
		t.Errorf("entries = %d, want %d", len(entries), maxArchiveScan)
	}
	dropped := "f" + itoa(maxArchiveScan+9) + ".txt"
	for _, e := range entries {
		if e.Name == dropped {
			t.Errorf("entry %q past the cap should not be listed", dropped)
		}
	}
}

// A single member larger than the decompression budget must be reported as a
// truncated listing (the member is still named) without decompressing it.
func TestListTgzHugeMemberIsBoundedAndTruncated(t *testing.T) {
	// The budget is lowered so the test exercises the same path with an
	// archive that is cheap to write; the size of the budget is not what is
	// under test.
	restore := maxArchiveDecompress
	maxArchiveDecompress = 1 << 20
	t.Cleanup(func() { maxArchiveDecompress = restore })

	dir := t.TempDir()
	const memberSize = 4 << 20
	path := writeZeroTarGz(t, dir, "huge.tgz", []zeroMember{{name: "big.bin", size: memberSize}})

	start := time.Now()
	entries, truncated, err := ListArchive(path)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("listing a member larger than the budget failed: %v", err)
	}
	if !truncated {
		t.Error("a member larger than the budget should report truncation")
	}
	if len(entries) != 1 || entries[0].Name != "big.bin" {
		t.Fatalf("entries = %v, want [big.bin]", names(entries))
	}
	if entries[0].Size != memberSize {
		t.Errorf("size = %d, want %d", entries[0].Size, int64(memberSize))
	}
	if elapsed > 5*time.Second {
		t.Errorf("listing took %v; the budget should stop it early", elapsed)
	}
	t.Logf("listed a member larger than the budget in %v", elapsed)
}

// When the budget runs out while walking a valid, complete archive, the
// listing is cut short rather than reported as an error.
// big.tbz2 in testdata is a 4 MiB member of zeros compressed to 109 bytes. As
// with gzip and xz, the header stops the listing before the payload is
// decompressed.
func TestListTbz2HugeMemberIsBoundedAndTruncated(t *testing.T) {
	restore := maxArchiveDecompress
	maxArchiveDecompress = 1 << 20
	t.Cleanup(func() { maxArchiveDecompress = restore })

	const memberSize = 4 << 20
	start := time.Now()
	entries, truncated, err := ListArchive(filepath.Join("testdata", "big.tbz2"))
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("listing a member larger than the budget failed: %v", err)
	}
	if !truncated {
		t.Error("a member larger than the budget should report truncation")
	}
	if len(entries) != 1 || entries[0].Name != "big.bin" {
		t.Fatalf("entries = %v, want [big.bin]", names(entries))
	}
	if entries[0].Size != memberSize {
		t.Errorf("size = %d, want %d", entries[0].Size, int64(memberSize))
	}
	if elapsed > 5*time.Second {
		t.Errorf("listing took %v; the budget should stop it early", elapsed)
	}
}

// big.txz in testdata is an xz-compressed tar declaring one 4 MiB member of
// zeros (1.2 KiB on disk since zeros compress away). The budget stops the
// listing at the header without decompressing it.
func TestListTxzHugeMemberIsBoundedAndTruncated(t *testing.T) {
	restore := maxArchiveDecompress
	maxArchiveDecompress = 1 << 20
	t.Cleanup(func() { maxArchiveDecompress = restore })

	const memberSize = 4 << 20
	start := time.Now()
	entries, truncated, err := ListArchive(filepath.Join("testdata", "big.txz"))
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("listing a member larger than the budget failed: %v", err)
	}
	if !truncated {
		t.Error("a member larger than the budget should report truncation")
	}
	if len(entries) != 1 || entries[0].Name != "big.bin" {
		t.Fatalf("entries = %v, want [big.bin]", names(entries))
	}
	if entries[0].Size != memberSize {
		t.Errorf("size = %d, want %d", entries[0].Size, int64(memberSize))
	}
	if elapsed > 5*time.Second {
		t.Errorf("listing took %v; the budget should stop it early", elapsed)
	}
}

func TestListTgzBudgetCutIsTruncationNotError(t *testing.T) {
	// As above: a small budget and a small archive exercise the same path.
	restore := maxArchiveDecompress
	maxArchiveDecompress = 1 << 20
	t.Cleanup(func() { maxArchiveDecompress = restore })

	dir := t.TempDir()
	// The first member consumes the budget exactly, so reaching the second
	// header finds no bytes left. The archive itself is not corrupt; there is
	// simply no budget left to walk it.
	path := writeZeroTarGz(t, dir, "cut.tgz", []zeroMember{
		{name: "fill.bin", size: maxArchiveDecompress - 512},
		{name: "tail.txt", size: 4},
	})

	entries, truncated, err := ListArchive(path)
	if err != nil {
		t.Fatalf("budget cut should not be an error: %v", err)
	}
	if !truncated {
		t.Error("budget cut should report truncation")
	}
	if got := names(entries); len(got) != 1 || got[0] != "fill.bin" {
		t.Errorf("entries = %v, want [fill.bin]", got)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestFormatSize(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0"},
		{512, "512"},
		{1023, "1023"},
		{1024, "1KB"},
		{1536, "2KB"},
		{1024 * 1024, "1MB"},
		{1024*1024 - 1, "1MB"},
		{1024 * 1024 * 1024, "1GB"},
		{5 * 1024 * 1024 * 1024 * 1024, "5TB"},
	}
	for _, c := range cases {
		if got := FormatSize(c.in); got != c.want {
			t.Errorf("FormatSize(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}
