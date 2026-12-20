package fs

import (
	"archive/tar"
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nwaples/rardecode/v2"
)

// ExtractOptions controls how an archive is extracted.
type ExtractOptions struct {
	// Overwrite replaces a destination that already exists. When false, an
	// existing destination is refused rather than replaced, so a caller that
	// did not ask for replacement cannot lose a file.
	Overwrite bool
}

// ExtractResult reports what an extraction did. On an error the counts cover
// the entries that had already landed; files written before a failure stay in
// place.
type ExtractResult struct {
	// Files is the number of regular files written.
	Files int
	// Dirs is the number of directories created.
	Dirs int
	// Bytes is the number of file bytes written.
	Bytes int64
	// Skipped counts entries that were not written. Unsafe paths, symlinks,
	// hardlinks and other special files, and entries whose parent path met a
	// symlink or a non-directory are all skipped this way.
	Skipped int
	// SkippedNames lists the skipped entries' sanitised names, capped at
	// maxExtractSkippedNames so a hostile archive cannot grow the result
	// without bound.
	SkippedNames []string
}

// maxExtractBytes caps the total file bytes one extraction may write. A 1 GiB
// ceiling leaves ordinary archives untouched while keeping a decompression
// bomb from filling the disk or stalling the session. It is a variable so a
// test can lower it and exercise the same path with a small archive.
var maxExtractBytes int64 = 1 << 30

// maxExtractEntries caps how many archive entries one extraction may visit, so
// an archive made of hundreds of thousands of tiny members cannot turn into
// unbounded filesystem work. Variable so a test can lower it.
var maxExtractEntries = 100000

// maxExtractSkippedNames caps how many skipped names ride back in the result.
const maxExtractSkippedNames = 20

// extractedEntry is the format-independent view of one archive member used by
// extraction and conflict checks. Listing keeps its own lighter entry because
// it only ever collects a screenful and never opens payloads.
type archiveMember struct {
	Name    string
	Size    int64
	Mode    os.FileMode
	ModTime time.Time
	IsDir   bool
	// Special marks a member that is not a regular file or directory (a
	// symlink, hardlink, device, FIFO, ...). Such members are never written.
	Special bool
	// Open streams the member's payload. It is only called for members that
	// are actually written, and only during the visit callback.
	Open func() (io.ReadCloser, error)
}

// walkArchive dispatches by extension and visits every member in order. The
// callback must finish reading a member before returning for the streaming
// formats (tar, rar); extraction does, and conflict checks never open payloads.
func walkArchive(archivePath string, visit func(archiveMember) error) error {
	switch strings.ToLower(filepath.Ext(archivePath)) {
	case ".zip":
		return walkZip(archivePath, visit)
	case ".rar":
		return walkRar(archivePath, visit)
	case ".tar", ".gz", ".tgz", ".bz2", ".tbz2", ".xz", ".txz":
		return walkTar(archivePath, visit)
	default:
		return ErrUnsupportedArchive
	}
}

func walkZip(archivePath string, visit func(archiveMember) error) error {
	f, err := openRegularNonBlocking(archivePath, "archive")
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	r, err := zip.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	for _, file := range r.File {
		entry := file
		isDir := entry.FileInfo().IsDir()
		mode := entry.Mode()
		special := !isDir && !mode.IsRegular()
		member := archiveMember{
			Name:    entry.Name,
			Size:    int64(entry.UncompressedSize64),
			Mode:    mode,
			ModTime: entry.Modified,
			IsDir:   isDir,
			Special: special,
			Open:    func() (io.ReadCloser, error) { return entry.Open() },
		}
		if err := visit(member); err != nil {
			return err
		}
	}
	return nil
}

func walkTar(archivePath string, visit func(archiveMember) error) error {
	stream, err := openTarStream(archivePath, strings.ToLower(filepath.Ext(archivePath)))
	if err != nil {
		return err
	}
	defer stream.close()

	var src io.Reader = stream.r
	if stream.compressed {
		// Bound decompressed bytes for the whole walk. The total extracted
		// budget is the real ceiling; the slack covers headers and members
		// that are skipped without being written (tar has to skip their
		// payload to reach the next header).
		budget := &decodeBudget{r: src, remaining: maxExtractBytes + archiveDecompressMax}
		src = budget
	}

	tr := tar.NewReader(src)
	for {
		hdr, err := tr.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		isDir := hdr.Typeflag == tar.TypeDir
		regular := hdr.Typeflag == tar.TypeReg || hdr.Typeflag == 0
		member := archiveMember{
			Name:    hdr.Name,
			Size:    hdr.Size,
			Mode:    os.FileMode(hdr.Mode),
			ModTime: hdr.ModTime,
			IsDir:   isDir,
			Special: !isDir && !regular,
			Open:    func() (io.ReadCloser, error) { return io.NopCloser(tr), nil },
		}
		if err := visit(member); err != nil {
			return err
		}
	}
}

func walkRar(archivePath string, visit func(archiveMember) error) error {
	f, err := openRegularNonBlocking(archivePath, "archive")
	if err != nil {
		return err
	}
	defer f.Close()

	// The dictionary cap matches the listing path: a hostile header cannot
	// make extraction allocate a multi-gigabyte window.
	r, err := rardecode.NewReader(f, rardecode.MaxDictionarySize(archiveDecompressMax))
	if err != nil {
		return err
	}
	for {
		hdr, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if hdr.HeaderEncrypted {
			return rardecode.ErrArchiveEncrypted
		}
		if hdr.Encrypted {
			// Any encrypted member aborts the extraction: without a password
			// there is no way to tell whether the rest of the archive is
			// usable, and prompting belongs to no part of this path.
			return rardecode.ErrArchivedFileEncrypted
		}
		isDir := hdr.IsDir
		mode := hdr.Mode()
		special := !isDir && (!mode.IsRegular() || hdr.LinkType != rardecode.LinkTypeNone)
		member := archiveMember{
			Name:    hdr.Name,
			Size:    hdr.UnPackedSize,
			Mode:    mode,
			ModTime: hdr.ModificationTime,
			IsDir:   isDir,
			Special: special,
			Open:    func() (io.ReadCloser, error) { return io.NopCloser(r), nil },
		}
		if err := visit(member); err != nil {
			return err
		}
	}
}

// extractRelPath turns a stored member name into a cleaned path relative to
// the destination. It refuses anything unsafeArchivePath rejects, plus empty
// names, NUL bytes and names whose cleaned form is the archive root itself.
// Backslashes are treated as separators to match how unsafeArchivePath judges
// Windows-written archives.
func extractRelPath(raw string) (string, bool) {
	if raw == "" || unsafeArchivePath(raw) || strings.ContainsRune(raw, '\x00') {
		return "", false
	}
	cleaned := path.Clean(strings.ReplaceAll(raw, `\`, "/"))
	if cleaned == "." || cleaned == "" || cleaned == ".." ||
		strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return filepath.FromSlash(cleaned), true
}

// pathWithin reports whether target is root or lies beneath it.
func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return !filepath.IsAbs(rel) && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// maskedExtractMode keeps only the 0777 permission bits. Setuid, setgid and
// sticky bits are never carried from an untrusted archive into the filesystem.
func maskedExtractMode(mode os.FileMode) os.FileMode {
	return mode.Perm() & 0o777
}

type pendingDir struct {
	path    string
	mode    os.FileMode
	modTime time.Time
}

type extractor struct {
	dest        string
	opts        ExtractOptions
	result      ExtractResult
	seen        int
	createdDirs map[string]bool
	pendingDirs []pendingDir
}

func (e *extractor) skip(rawName string) {
	e.result.Skipped++
	if len(e.result.SkippedNames) < maxExtractSkippedNames {
		e.result.SkippedNames = append(e.result.SkippedNames, sanitizeArchiveName(rawName))
	}
}

// ensureDirs walks rel from the destination root and makes sure every
// component is a real directory. A symlink or a non-directory in the path is
// not followed and is reported as skipped; the caller counts the entry and
// leaves the target untouched.
func (e *extractor) ensureDirs(rel string) (skipped bool, err error) {
	current := e.dest
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(current, part)
		info, lerr := os.Lstat(next)
		switch {
		case errors.Is(lerr, os.ErrNotExist):
			if merr := os.Mkdir(next, 0o755); merr != nil {
				if !errors.Is(merr, os.ErrExist) {
					return false, merr
				}
				// Something appeared between the Lstat and Mkdir; check it
				// without following a symlink.
				info, lerr = os.Lstat(next)
				if lerr != nil {
					return false, lerr
				}
				if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
					return true, nil
				}
			} else {
				e.createdDirs[next] = true
				e.result.Dirs++
			}
		case lerr != nil:
			return false, lerr
		default:
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return true, nil
			}
		}
		current = next
	}
	return false, nil
}

func (e *extractor) processMember(m archiveMember) error {
	e.seen++
	if e.seen > maxExtractEntries {
		return fmt.Errorf("extract: archive exceeds the limit of %d entries", maxExtractEntries)
	}

	rel, ok := extractRelPath(m.Name)
	if !ok {
		e.skip(m.Name)
		return nil
	}
	target := filepath.Join(e.dest, rel)
	if !pathWithin(e.dest, target) {
		e.skip(m.Name)
		return nil
	}
	if m.Special {
		e.skip(m.Name)
		return nil
	}
	if m.IsDir {
		return e.processDir(m, rel, target)
	}
	if !m.Mode.IsRegular() {
		e.skip(m.Name)
		return nil
	}
	return e.processFile(m, rel, target)
}

func (e *extractor) processDir(m archiveMember, rel, target string) error {
	skipped, err := e.ensureDirs(rel)
	if err != nil {
		return err
	}
	if skipped {
		e.skip(m.Name)
		return nil
	}
	if e.createdDirs[target] {
		mode := maskedExtractMode(m.Mode)
		if mode == 0 {
			mode = 0o755
		}
		e.pendingDirs = append(e.pendingDirs, pendingDir{path: target, mode: mode, modTime: m.ModTime})
	}
	return nil
}

func (e *extractor) processFile(m archiveMember, rel, target string) error {
	if parent := filepath.Dir(rel); parent != "." {
		skipped, err := e.ensureDirs(parent)
		if err != nil {
			return err
		}
		if skipped {
			e.skip(m.Name)
			return nil
		}
	}
	// Re-check the final path after the parent walk: the check is cheap and
	// every write goes through it.
	if !pathWithin(e.dest, target) {
		e.skip(m.Name)
		return nil
	}

	info, statErr := os.Lstat(target)
	if statErr == nil {
		if !e.opts.Overwrite {
			return fmt.Errorf("extract: %s already exists", rel)
		}
		if info.IsDir() {
			return fmt.Errorf("extract: %s is a directory", rel)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}

	rc, err := m.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, tempPrefix+"*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	placed := false
	defer func() {
		if !placed {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	remaining := maxExtractBytes - e.result.Bytes
	if remaining < 0 {
		remaining = 0
	}
	written, err := io.Copy(tmp, io.LimitReader(rc, remaining+1))
	if err != nil {
		return err
	}
	if written > remaining {
		return fmt.Errorf("extract: archive exceeds the limit of %d bytes", maxExtractBytes)
	}
	if err := tmp.Chmod(maskedExtractMode(m.Mode)); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if !e.opts.Overwrite {
		if err := renameNoReplace(tmpName, target); err != nil {
			os.Remove(tmpName)
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("extract: %s already exists", rel)
			}
			return err
		}
	} else {
		backup, err := replaceDestination(tmpName, target)
		if err != nil {
			os.Remove(tmpName)
			return err
		}
		discardBackup(backup)
	}
	placed = true
	syncDir(dir)

	if !m.ModTime.IsZero() {
		if err := os.Chtimes(target, m.ModTime, m.ModTime); err != nil {
			return err
		}
	}
	e.result.Files++
	e.result.Bytes += written
	return nil
}

// applyDirMetadata gives the directories created from explicit directory
// entries their archive mode and times once everything inside them is written.
// Applying them earlier would make a read-only directory block its own
// contents and let later writes move the directory's mtime again.
func (e *extractor) applyDirMetadata() error {
	sort.SliceStable(e.pendingDirs, func(i, j int) bool {
		return len(e.pendingDirs[i].path) > len(e.pendingDirs[j].path)
	})
	for _, d := range e.pendingDirs {
		if err := os.Chmod(d.path, d.mode); err != nil {
			return err
		}
		if !d.modTime.IsZero() {
			if err := os.Chtimes(d.path, d.modTime, d.modTime); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExtractArchive extracts archivePath into destDir.
//
// Only regular files and directories are written. Entries with absolute or
// ".." names, symlinks, hardlinks, devices and other special members are
// skipped and counted. Every path component under destDir is checked with
// Lstat before use, and every write is checked to stay beneath destDir.
//
// The destination is created if missing. Files are written through a scratch
// file in the target directory and renamed into place, with mode masked to
// 0777 and the entry's mtime applied afterwards. Without Overwrite an existing
// destination is refused rather than replaced; with Overwrite it is replaced
// atomically. If the total extracted bytes or entry count cap is exceeded, or
// an encrypted RAR member is met, extraction stops with an error and the files
// already written stay.
func ExtractArchive(archivePath, destDir string, opts ExtractOptions) (ExtractResult, error) {
	dest, err := filepath.Abs(destDir)
	if err != nil {
		return ExtractResult{}, err
	}
	dest = filepath.Clean(dest)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return ExtractResult{}, err
	}

	e := &extractor{
		dest:        dest,
		opts:        opts,
		createdDirs: make(map[string]bool),
	}
	if err := walkArchive(archivePath, e.processMember); err != nil {
		return e.result, err
	}
	if err := e.applyDirMetadata(); err != nil {
		return e.result, err
	}
	return e.result, nil
}

// ArchiveConflicts returns the destination-relative paths of safe archive
// entries whose target already exists under destDir: any existing name where
// a regular file wants to land, and a non-directory or symlink where a
// directory entry wants to land. Unsafe and special entries are ignored
// because extraction would skip them too.
func ArchiveConflicts(archivePath, destDir string) ([]string, error) {
	dest, err := filepath.Abs(destDir)
	if err != nil {
		return nil, err
	}
	dest = filepath.Clean(dest)

	seen := make(map[string]bool)
	var conflicts []string
	err = walkArchive(archivePath, func(m archiveMember) error {
		if m.Special || (!m.IsDir && !m.Mode.IsRegular()) {
			return nil
		}
		rel, ok := extractRelPath(m.Name)
		if !ok {
			return nil
		}
		target := filepath.Join(dest, rel)
		if !pathWithin(dest, target) {
			return nil
		}
		info, err := os.Lstat(target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		conflict := false
		if m.IsDir {
			conflict = info.Mode()&os.ModeSymlink != 0 || !info.IsDir()
		} else {
			conflict = true
		}
		if conflict && !seen[rel] {
			seen[rel] = true
			conflicts = append(conflicts, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(conflicts)
	return conflicts, nil
}
