package fs

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mikelolasagasti/xz"
	"github.com/nwaples/rardecode/v2"
)

// maxArchiveScan caps how many members a listing returns. Both formats are
// capped: a tar must be walked in order and a zip's central directory can be
// arbitrarily large, but in either case the preview only needs enough rows to
// fill the screen.
const maxArchiveScan = 500

// maxArchiveDecompress caps how many decompressed bytes the tar path may read.
// tar.Next has to skip over each member's payload to reach the next header,
// and a gzip stream cannot seek, so a small archive declaring a huge member
// would otherwise decompress the whole payload before the listing finishes.
// 64 MiB is far more than the 500 headers a preview needs, while a hostile
// archive costs well under a second of decompression instead of minutes.
//
// It is a variable so that a test can lower it and exercise the same path
// with a small archive: the behaviour under test is the budget, not its size.
const archiveDecompressMax = 64 << 20

var maxArchiveDecompress int64 = archiveDecompressMax

// archiveDictMax caps the LZMA2 dictionary the xz reader may allocate. It is
// the same 64 MiB as the decompression budget: the xz library treats this as
// a hard ceiling, so a hostile header cannot make the listing allocate a
// dictionary of up to 4 GiB.
const archiveDictMax uint32 = archiveDecompressMax

// ErrUnsupportedArchive is returned for formats that need third-party readers.
var ErrUnsupportedArchive = errors.New("unsupported archive format")

// errArchiveBudget is returned by decodeBudget once the decompression budget
// is spent. It is deliberately not io.EOF: tar treats a plain EOF while
// skipping a payload as a clean end of the archive, which would turn a budget
// cut into a complete-looking listing.
var errArchiveBudget = errors.New("archive decompression budget exhausted")

type ArchiveEntry struct {
	// Name is the member's stored name made safe to show in a terminal: a tab
	// becomes one space, and control characters, DEL, the C1 controls and
	// invalid UTF-8 become U+FFFD. It is still only a label; UnsafePath says
	// whether the stored name may be used as an extraction destination.
	Name string
	Size int64
	// IsDir reports whether the member is a directory entry.
	IsDir bool
	// UnsafePath reports that the member's stored name is an absolute path or
	// contains a ".." component, so extracting it verbatim could write outside
	// the archive's root. Such an entry is still listed; the flag lets an
	// extractor refuse it from the listing rather than re-deriving intent from
	// the spelling. It is computed from the raw name and is not affected by
	// sanitisation.
	UnsafePath bool
}

// newArchiveEntry builds one listing row. The raw name is sanitised for the
// terminal, while the raw spelling decides whether the member points outside
// the archive: sanitisation never changes a separator or a "..", but the two
// questions are kept separate so neither can mask the other.
func newArchiveEntry(rawName string, size int64, isDir bool) ArchiveEntry {
	return ArchiveEntry{
		Name:       sanitizeArchiveName(rawName),
		Size:       size,
		IsDir:      isDir,
		UnsafePath: unsafeArchivePath(rawName),
	}
}

// archiveReplacement stands in for a byte the terminal would act on.
const archiveReplacement = "\uFFFD"

// sanitizeArchiveName makes an archive member's stored name safe to hand to a
// terminal. It mirrors the name contract internal/ui applies when drawing:
// escape sequences are the hazard, since a hostile archive can clear panes or
// move the cursor with them. A tab is a cursor instruction rather than a
// glyph, so it becomes one space; every other control character, DEL, the C1
// controls and invalid UTF-8 become U+FFFD.
//
// The fs package owns this copy because it is the boundary an extractor will
// consume and must not depend on internal/ui.
func sanitizeArchiveName(s string) string {
	// Printable ASCII cannot be misinterpreted and is the common case, so it
	// is returned untouched without allocating.
	plain := true
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			plain = false
			break
		}
	}
	if plain {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteByte(' ')
		case r == utf8.RuneError, r < 0x20, r >= 0x7f && r <= 0x9f:
			// utf8.RuneError also covers invalid encoding; a genuine U+FFFD is
			// replaced with itself and changes nothing.
			b.WriteString(archiveReplacement)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unsafeArchivePath reports whether a stored member name is absolute or
// contains a ".." component. The name is judged as stored, before
// sanitisation, so an escape sequence elsewhere in the name cannot disguise
// the shape of the path.
//
// A backslash is treated as a separator and a leading drive letter as
// absolute: members are often written on Windows, and an extractor running on
// Unix may still translate those spellings. A ".." anywhere is refused even
// when the surrounding components would cancel it out (a/../b): that is a
// climb attempt, and the cost of refusing it is one member that is still
// listed but not extracted.
func unsafeArchivePath(name string) bool {
	if name == "" {
		return false
	}

	p := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(p, "/") {
		return true
	}
	if len(p) >= 2 && p[1] == ':' && isASCIILetter(p[0]) {
		return true
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// Truncated reports whether listing stopped early at an entry or byte cap.
func ListArchive(path string) (entries []ArchiveEntry, truncated bool, err error) {
	// Every path below opens with O_NONBLOCK and confirms the opened
	// descriptor is a regular file (see openRegularNonBlocking). A FIFO or a
	// device cannot be listed as an archive: opening one can block or never
	// end, and the post-open check refuses it even when it was swapped in
	// after any earlier stat.
	switch strings.ToLower(filepath.Ext(path)) {
	case ".zip":
		entries, truncated, err = listZip(path)
	case ".rar":
		entries, truncated, err = listRar(path)
	default:
		// .tar and the compressed-tar spellings share their format and probe
		// dispatch with extraction through openTarStream; an unrelated
		// extension comes back as ErrUnsupportedArchive.
		var stream *tarStream
		stream, err = openTarStream(path, strings.ToLower(filepath.Ext(path)))
		if err != nil {
			return nil, false, err
		}
		defer stream.close()
		entries, truncated, err = listTarStream(stream)
	}

	if err != nil {
		return nil, false, err
	}

	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, truncated, nil
}

func listZip(path string) ([]ArchiveEntry, bool, error) {
	// zip.OpenReader opens by path and would block on a FIFO; opening through
	// the non-blocking helper and using zip.NewReader keeps the same check as
	// the other archive readers.
	f, err := openRegularNonBlocking(path, "archive")
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	r, err := zip.NewReader(f, info.Size())
	if err != nil {
		return nil, false, err
	}

	files := r.File
	truncated := len(files) > maxArchiveScan
	if truncated {
		files = files[:maxArchiveScan]
	}

	entries := make([]ArchiveEntry, 0, len(files))
	for _, f := range files {
		entries = append(entries, newArchiveEntry(f.Name, int64(f.UncompressedSize64), f.FileInfo().IsDir()))
	}
	return entries, truncated, nil
}

// listRar lists a RAR archive by streaming its headers. rardecode.List reads
// every header before returning, and reading member payloads or asking for a
// password is not part of a preview listing, so the headers are walked one at
// a time and the walk stops at the scan cap.
func listRar(path string) ([]ArchiveEntry, bool, error) {
	f, err := openRegularNonBlocking(path, "archive")
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	// Next allocates the decompression window from the header even though the
	// listing never reads member payloads, so cap it at the same 64 MiB as
	// the other formats instead of rardecode's 4 GiB default.
	r, err := rardecode.NewReader(f, rardecode.MaxDictionarySize(archiveDecompressMax))
	if err != nil {
		return nil, false, err
	}

	var entries []ArchiveEntry
	for {
		hdr, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, false, err
		}
		if hdr.HeaderEncrypted || hdr.Encrypted {
			// A listing never prompts for a password: an encrypted archive
			// or member is reported as a plain error for the preview.
			if hdr.HeaderEncrypted {
				return nil, false, rardecode.ErrArchiveEncrypted
			}
			return nil, false, rardecode.ErrArchivedFileEncrypted
		}
		entries = append(entries, newArchiveEntry(hdr.Name, hdr.UnPackedSize, hdr.IsDir))
		// Like listTar, a stream cannot know whether more headers follow
		// without reading past the cap, so reaching it reports truncation.
		if len(entries) >= maxArchiveScan {
			return entries, true, nil
		}
	}
	return entries, false, nil
}

// decodeBudget caps how many bytes a reader may consume before it reports
// errArchiveBudget. It is used on the compressed streams, whose decompressed
// size is not bounded by the file on disk.
type decodeBudget struct {
	r         io.Reader
	remaining int64
}

func (b *decodeBudget) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, errArchiveBudget
	}
	if int64(len(p)) > b.remaining {
		p = p[:int(b.remaining)]
	}
	n, err := b.r.Read(p)
	b.remaining -= int64(n)
	return n, err
}

func (b *decodeBudget) exhausted() bool { return b.remaining <= 0 }

// tarStream is an opened tar source: either the plain file or a decompressed
// stream over one of the supported compressions. close releases whichever
// readers were opened to produce r.
type tarStream struct {
	r          io.Reader
	compressed bool
	close      func() error
}

// openTarStream opens a .tar file or one of its compressed spellings and
// probes compressed input so a bare .gz/.bz2/.xz that is not a tar is reported
// as ErrUnsupportedArchive. Listing and extraction both dispatch through here
// so the two paths cannot disagree about which formats are recognised.
func openTarStream(path, ext string) (*tarStream, error) {
	switch ext {
	case ".tar":
		f, err := openRegularNonBlocking(path, "archive")
		if err != nil {
			return nil, err
		}
		return &tarStream{r: f, close: f.Close}, nil
	case ".gz", ".tgz":
		// A bare .gz is usually a single compressed file, not a tar.
		gzTar, probeErr := isGzippedTar(path)
		if probeErr != nil {
			return nil, probeErr
		}
		if !gzTar {
			return nil, ErrUnsupportedArchive
		}
		f, err := openRegularNonBlocking(path, "archive")
		if err != nil {
			return nil, err
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		return &tarStream{
			r:          gz,
			compressed: true,
			close: func() error {
				gz.Close()
				return f.Close()
			},
		}, nil
	case ".bz2", ".tbz2":
		// As with gzip, a bare .bz2 is usually a single compressed file.
		bz2Tar, probeErr := isBzippedTar(path)
		if probeErr != nil {
			return nil, probeErr
		}
		if !bz2Tar {
			return nil, ErrUnsupportedArchive
		}
		f, err := openRegularNonBlocking(path, "archive")
		if err != nil {
			return nil, err
		}
		return &tarStream{r: bzip2.NewReader(f), compressed: true, close: f.Close}, nil
	case ".xz", ".txz":
		// As with gzip, a bare .xz is usually a single compressed file.
		xzTar, probeErr := isXzTar(path)
		if probeErr != nil {
			return nil, probeErr
		}
		if !xzTar {
			return nil, ErrUnsupportedArchive
		}
		f, err := openRegularNonBlocking(path, "archive")
		if err != nil {
			return nil, err
		}
		xzr, err := xz.NewReader(f, archiveDictMax)
		if err != nil {
			f.Close()
			return nil, err
		}
		return &tarStream{r: xzr, compressed: true, close: f.Close}, nil
	default:
		return nil, ErrUnsupportedArchive
	}
}

func listTarStream(stream *tarStream) ([]ArchiveEntry, bool, error) {
	var src io.Reader
	var budget *decodeBudget
	if stream.compressed {
		// Streamed (compressed) tars get a byte budget. A plain tar is read
		// straight from the file, which tar can seek over, so it needs none.
		budget = &decodeBudget{r: stream.r, remaining: maxArchiveDecompress}
		src = budget
	} else {
		src = stream.r
	}

	tr := tar.NewReader(src)
	var entries []ArchiveEntry

	for {
		hdr, err := tr.Next()
		if err != nil {
			if errors.Is(err, errArchiveBudget) {
				// The walk stopped because the decompression budget ran out.
				return entries, true, nil
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if budget != nil && budget.exhausted() {
				// A cut mid-block can surface as an unexpected EOF. With no
				// budget left to explain it, that is truncation, not damage.
				return entries, true, nil
			}
			// A truncated tar still yields the headers read so far.
			if len(entries) > 0 {
				return entries, true, nil
			}
			return nil, false, err
		}

		entries = append(entries, newArchiveEntry(hdr.Name, hdr.Size, hdr.Typeflag == tar.TypeDir))

		if budget != nil && hdr.Size > budget.remaining {
			// Reaching the next header means decompressing this payload, and
			// gzip cannot seek over it. Stop before reading any of it; the
			// member just read is still listed.
			return entries, true, nil
		}

		if len(entries) >= maxArchiveScan {
			return entries, true, nil
		}
	}

	return entries, false, nil
}

// tarProbe reports whether the first bytes read from r are a tar header with
// the ustar magic, the same check the compressed-tar probes use.
func tarProbe(r io.Reader) bool {
	magic := make([]byte, 262)
	n, _ := io.ReadFull(r, magic)
	return n >= 262 && string(magic[257:262]) == "ustar"
}

// isGzippedTar reports whether the gzip stream contains a tar header. An
// error means the path could not be opened as a regular file at all; a
// readable stream that is not gzip or has no tar header is (false, nil).
func isGzippedTar(path string) (bool, error) {
	// Non-blocking open with the post-open regular check, like the listing
	// readers: a FIFO swapped in here must not hang the probe.
	f, err := openRegularNonBlocking(path, "archive")
	if err != nil {
		return false, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return false, nil
	}
	defer gz.Close()

	return tarProbe(gz), nil
}

// isBzippedTar reports whether the bzip2 stream contains a tar header. An
// error means the path could not be opened as a regular file at all; a
// readable stream that is not bzip2 or has no tar header is (false, nil).
func isBzippedTar(path string) (bool, error) {
	f, err := openRegularNonBlocking(path, "archive")
	if err != nil {
		return false, err
	}
	defer f.Close()

	magic := make([]byte, 4)
	n, _ := io.ReadFull(f, magic)
	if n < len(magic) || magic[0] != 'B' || magic[1] != 'Z' || magic[2] != 'h' || magic[3] < '1' || magic[3] > '9' {
		return false, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, nil
	}
	return tarProbe(bzip2.NewReader(f)), nil
}

// isXzTar reports whether the xz stream contains a tar header. An error means
// the path could not be opened as a regular file at all; a readable stream
// that is not xz or has no tar header is (false, nil).
func isXzTar(path string) (bool, error) {
	f, err := openRegularNonBlocking(path, "archive")
	if err != nil {
		return false, err
	}
	defer f.Close()

	magic := make([]byte, 6)
	n, _ := io.ReadFull(f, magic)
	if n < len(magic) || string(magic) != "\xfd7zXZ\x00" {
		return false, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, nil
	}
	xzr, err := xz.NewReader(f, archiveDictMax)
	if err != nil {
		return false, nil
	}
	return tarProbe(xzr), nil
}

// FormatSize renders a byte count in compact human units: whole numbers,
// single-letter suffixes, no space. Byte counts carry no suffix at all.
// Rounding that reaches the next unit promotes it, so 1048575 reads as 1MB
// rather than 1024KB.
func FormatSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	v := int(math.Round(float64(n) / float64(div)))
	if v >= unit && exp < 4 {
		v /= unit
		exp++
	}
	return fmt.Sprintf("%d%cB", v, "KMGTP"[exp])
}
