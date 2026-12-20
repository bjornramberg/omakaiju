package fs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type Entry struct {
	Name    string
	Path    string
	IsDir   bool
	IsLink  bool
	Size    int64
	ModTime int64
	// Mode carries the permission bits for display. ReadDir already holds the
	// FileInfo, so keeping it costs nothing extra. For a symlink it stays the
	// link's own mode, so the listing can show lrwxrwxrwx the way ls does.
	Mode os.FileMode
}

// readDirLimit bounds how many entries one directory listing collects.
//
// A directory holding millions of entries — an extracted archive gone wrong, a
// cache, a shared mount — was read whole on every pane load and every preview,
// allocating once per entry before anything could refuse it. The listing now
// stops at the limit and says so (see ReadDirCapped), instead of spending the
// machine's memory to show a directory nobody can browse in full anyway.
//
// It is a variable so a test can lower it; nothing else changes it.
var readDirLimit = 200000

// readDirBatch is how many entries one ReadDir call asks the OS for at a time,
// so the listing's working set stays at one batch plus the capped result
// rather than every entry in the directory at once.
const readDirBatch = 1024

// ReadDir lists path in display order. It is ReadDirCapped with the truncation
// report dropped, for callers that show a listing they gathered themselves.
func ReadDir(path string) ([]Entry, error) {
	entries, _, err := ReadDirCapped(path)
	return entries, err
}

// ReadDirCapped lists path in display order, stopping at readDirLimit entries.
//
// The second result reports that the directory holds more than was collected:
// the entries returned are a prefix of the directory by read order, sorted for
// display, and the caller that shows a listing must say the rest is missing
// rather than presenting a truncated directory as the whole of it.
func ReadDirCapped(path string) ([]Entry, bool, error) {
	// Opening with O_NONBLOCK and checking the descriptor after the open
	// refuses a FIFO swapped into the path instead of blocking on it forever
	// (see openDirNonBlocking).
	f, err := openDirNonBlocking(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	result := make([]Entry, 0, min(readDirLimit, readDirBatch))
	raw := 0
	for raw < readDirLimit {
		batch := readDirBatch
		if remaining := readDirLimit - raw; remaining < batch {
			batch = remaining
		}
		entries, err := f.ReadDir(batch)
		raw += len(entries)
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				continue
			}

			full := filepath.Join(path, e.Name())
			size := info.Size()
			modTime := info.ModTime()
			isDir := e.IsDir()

			// DirEntry.IsDir reports the raw directory entry, so a symlink to a
			// directory comes back false. Since every other part of the app treats
			// the target as the real entry, the link is resolved here so Enter
			// navigates instead of handing a directory to the desktop opener.
			// Mode stays the link's own so the permissions column keeps its l,
			// while size and mtime come from the target because the link's own
			// size is just the length of the path it stores.
			isLink := info.Mode()&os.ModeSymlink != 0
			if isLink {
				if target, err := os.Stat(full); err == nil {
					isDir = target.IsDir()
					size = target.Size()
					modTime = target.ModTime()
				}
				// A dangling link resolves to nothing and stays a file: Enter then
				// hands it to the desktop opener, which reports the broken target
				// instead of the pane silently refusing to open.
			}

			result = append(result, Entry{
				Name:    e.Name(),
				Path:    full,
				IsDir:   isDir,
				IsLink:  isLink,
				Size:    size,
				ModTime: modTime.Unix(),
				Mode:    info.Mode(),
			})
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, false, err
		}
		if len(entries) == 0 {
			break
		}
	}

	// Reaching the limit exactly at the directory's end is a whole listing, not
	// a truncated one: one peek entry past the limit tells the two apart.
	truncated := false
	if raw >= readDirLimit {
		extra, err := f.ReadDir(1)
		if len(extra) > 0 {
			truncated = true
		} else if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
	}

	SortEntries(result)
	return result, truncated, nil
}

// CountDirEntries counts the entries in path, stopping at readDirLimit, with the
// same cap and truncation rules as ReadDirCapped.
//
// It reads names in batches with Readdirnames rather than building an Entry and
// statting each one: the preview only needs the count, so the per-entry
// allocation and metadata calls ReadDirCapped makes would be wasted work. The
// second result reports that more entries exist past the cap, exactly as
// ReadDirCapped does.
func CountDirEntries(path string) (int, bool, error) {
	f, err := openDirNonBlocking(path)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()

	count := 0
	for count < readDirLimit {
		batch := readDirBatch
		if remaining := readDirLimit - count; remaining < batch {
			batch = remaining
		}
		names, err := f.Readdirnames(batch)
		count += len(names)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, false, err
		}
		if len(names) == 0 {
			break
		}
	}

	// Reaching the limit exactly at the directory's end is a whole directory,
	// not a truncated count: one peek entry past the limit tells the two apart,
	// the same check ReadDirCapped makes.
	truncated := false
	if count >= readDirLimit {
		extra, err := f.Readdirnames(1)
		if len(extra) > 0 {
			truncated = true
		} else if err != nil && !errors.Is(err, io.EOF) {
			return 0, false, err
		}
	}
	return count, truncated, nil
}

// SortMode selects the ordering applied to a pane listing. The cycle is
// Name -> SizeDesc -> SizeAsc -> DateDesc -> Kind -> Name, advanced by a
// single key so the user can flip through the states without a prompt.
type SortMode int

const (
	// SortByName is the default: directories first, then case-insensitive
	// by name, exactly as before.
	SortByName SortMode = iota
	// SortBySizeDesc puts the largest entries on top.
	SortBySizeDesc
	// SortBySizeAsc puts the smallest entries on top.
	SortBySizeAsc
	// SortByDateDesc puts the most recently modified entries on top.
	SortByDateDesc
	// SortByKind groups files by extension (case-insensitive) after the
	// directories and orders the groups by extension, then by name.
	SortByKind
)

// Next advances the cycle Name -> SizeDesc -> SizeAsc -> DateDesc -> Kind ->
// Name.
func (s SortMode) Next() SortMode {
	switch s {
	case SortByName:
		return SortBySizeDesc
	case SortBySizeDesc:
		return SortBySizeAsc
	case SortBySizeAsc:
		return SortByDateDesc
	case SortByDateDesc:
		return SortByKind
	default:
		return SortByName
	}
}

// Label is the short human-readable name shown in the status line.
func (s SortMode) Label() string {
	switch s {
	case SortBySizeDesc:
		return "size↓"
	case SortBySizeAsc:
		return "size↑"
	case SortByDateDesc:
		return "date↓"
	case SortByKind:
		return "kind"
	default:
		return "name"
	}
}

// SortEntries orders a listing the way a file manager should: directories
// first, then case-insensitive by name. ReadDir returns raw filesystem order,
// which is unstable across machines, so callers get a deterministic list.
func SortEntries(entries []Entry) {
	SortEntriesBy(entries, SortByName)
}

// SortEntriesBy orders a listing by mode. Directories always sort first, as
// in every mode including date and kind, so the other modes reorder within
// the directory and file groups rather than mixing the two. Within a group:
// size modes order by size, date mode orders newest first (pure ModTime
// descending, matching what "by date" means in other file managers while
// keeping the directories-first convention of the size modes), and kind mode
// orders files by their extension case-insensitively. Ties fall back to
// case-insensitive name so the order stays deterministic.
func SortEntriesBy(entries []Entry, mode SortMode) {
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		switch mode {
		case SortBySizeDesc:
			if a.Size != b.Size {
				return a.Size > b.Size
			}
		case SortBySizeAsc:
			if a.Size != b.Size {
				return a.Size < b.Size
			}
		case SortByDateDesc:
			if a.ModTime != b.ModTime {
				return a.ModTime > b.ModTime
			}
		case SortByKind:
			// Directories are already grouped first and ordered by name
			// below; only files have a meaningful extension group.
			if !a.IsDir {
				ea := strings.ToLower(filepath.Ext(a.Name))
				eb := strings.ToLower(filepath.Ext(b.Name))
				if ea != eb {
					return ea < eb
				}
			}
		}
		la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if la != lb {
			return la < lb
		}
		return a.Name < b.Name
	})
}

// Copy copies a single file, keeping its mode and times.
//
// The mode is the whole mode: the permission bits and the setuid, setgid and
// sticky bits. The modification and access times are carried too. Ownership
// and ACLs are not, because they cannot be set without privileges; extended
// attributes and sparseness are not either, and a sparse source arrives with
// all its blocks.
//
// A symlink is recreated as a symlink rather than followed: copying a link
// to a directory would otherwise fail with "is a directory", and copying a
// link to a file would silently duplicate the target's contents instead of
// the link the user pointed at.
// Copy copies a single file, keeping its mode and times.
//
// warn, when given, collects MetaWarnings for metadata the filesystem
// refused without refusing the copy; without it every refusal fails.
func Copy(src, dst string, warn ...*[]MetaWarning) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return copySymlink(src, dst, false)
	}
	// Only a regular file can be streamed. Opening a FIFO waits for a
	// writer that may never come, and a device has no end to copy, so a
	// special file is refused by name rather than opened.
	if !info.Mode().IsRegular() {
		return &refusedEntry{verb: "copy", path: src}
	}
	return copyFileAtomic(src, dst, info, firstCollector(warn), false)
}

// copyMaxDepth bounds the recursion. A tree nested deeper than this is
// pathological rather than useful, and the bound keeps a runaway from
// consuming the stack.
const copyMaxDepth = 256

// CopyRecursive copies src to dst, recursing into directories.
//
// Files keep their whole mode and their times. Directories are made writable
// while the copy fills them, then given the source's exact mode and times once
// their contents are in place; the time cannot be set earlier because writing
// into a directory moves its time forward again. Ownership, ACLs, extended
// attributes and sparseness are not carried over.
//
// Symlinks are copied as symlinks and never followed. Following them is
// what turns a copy into a runaway: a link to an ancestor makes the copy
// recurse into its own output, and a link to the root of the filesystem
// makes it duplicate the whole disk. Copying the link itself is also what
// "copy this" means to the user.
//
// A directory cannot be copied into its own subtree, because the copy would
// keep discovering the directories it is creating and nest without end.
//
// warn, when given, collects MetaWarnings for metadata the filesystem
// refused without refusing the copy; without it every refusal fails.
func CopyRecursive(src, dst string, warn ...*[]MetaWarning) error {
	return copyRecursive(src, dst, nil, 0, firstCollector(warn), dst, false)
}

// CopyRecursiveNoReplace is CopyRecursive for a destination the caller chose
// as fresh — a keep-both paste name, say. An existing destination is refused
// rather than replaced, and the refusal is enforced at each commit rename
// (renameNoReplace), not only by the check on entry: a name that appears
// while the copy runs fails this copy instead of being silently overwritten.
// The ordinary copy above keeps its replace semantics, which the overwrite
// answer to a paste prompt relies on.
func CopyRecursiveNoReplace(src, dst string, warn ...*[]MetaWarning) error {
	return copyRecursive(src, dst, nil, 0, firstCollector(warn), dst, true)
}

// copyRecursive does the work for CopyRecursive.
//
// visited holds the directories already copied on the current path, so a
// tree that reaches itself is reported rather than followed. It is the
// current path only: the same directory legitimately reachable by two
// different routes is copied twice, as the tree describes it.
//
// dstRoot is the destination the user chose, so each entry's destination can
// be checked for symlink components below it (see refuseSymlinkComponents).
// noReplace refuses an existing destination at entry and commits without
// replacing; a scratch tree built by copyDirAtomic recurses with its own
// root and noReplace off, because the freshness that matters there is the
// final rename back onto dst.
func copyRecursive(src, dst string, visited []os.FileInfo, depth int, warn *[]MetaWarning, dstRoot string, noReplace bool) error {
	if depth > copyMaxDepth {
		return fmt.Errorf("copy: %s is nested more than %d levels deep", src, copyMaxDepth)
	}

	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	// A destination at or below the chosen root that passes through a
	// symlink would write the copy through the link — into ~/.ssh for a
	// planted dst/report, say — while reporting success. Refuse it before
	// anything is written along this path.
	if err := refuseSymlinkComponents(dstRoot, dst); err != nil {
		return err
	}
	if noReplace {
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("copy: %s already exists", dst)
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	// A symlink is copied as a link. Following it is the whole bug.
	if info.Mode()&os.ModeSymlink != 0 {
		return copySymlink(src, dst, noReplace)
	}

	if !info.IsDir() {
		// A FIFO, socket or device is not a stream a copy can carry.
		// Refuse it by name; the rest of the tree is still copied.
		if !info.Mode().IsRegular() {
			return &refusedEntry{verb: "copy", path: src}
		}
		return copyFileAtomic(src, dst, info, warn, noReplace)
	}

	// Copying a directory into its own subtree would make the copy
	// discover the directories it is creating and nest forever. The
	// comparison is made on resolved paths, so a destination that is a
	// symlink into the source is caught too. A path that cannot be
	// resolved is refused rather than assumed safe.
	inside, err := isInside(src, dst)
	if err != nil {
		return fmt.Errorf("copy: cannot check whether %s is inside %s: %w", dst, src, err)
	}
	if inside {
		return fmt.Errorf("copy: cannot copy %s into itself", src)
	}

	// A directory that is already on the path is a cycle.
	for _, seen := range visited {
		if os.SameFile(seen, info) {
			return fmt.Errorf("copy: %s is a directory cycle", src)
		}
	}
	// A destination that is not there yet is built in a scratch directory
	// beside it and renamed into place. A copy that fails part way through
	// then leaves the destination as it was, instead of a half-filled
	// directory the user has to clear out by hand before trying again.
	if _, err := os.Lstat(dst); os.IsNotExist(err) {
		return copyDirAtomic(src, dst, visited, depth, info, warn, noReplace)
	}

	visited = append(visited, info)

	if err := os.MkdirAll(dst, info.Mode()); err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		err := copyRecursive(
			filepath.Join(src, entry.Name()),
			filepath.Join(dst, entry.Name()),
			visited,
			depth+1,
			warn,
			dstRoot,
			noReplace,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

// copyDirAtomic builds a directory tree in a scratch directory beside the
// destination and renames it into place.
//
// The rename is atomic, so the destination either holds the whole tree or
// is not there at all. A copy that fails leaves the scratch directory
// behind, and that is removed.
//
// The scratch directory is writable while the tree is built, then given the
// source's exact mode and times. Writing the contents moves the directory's
// time forward again, so setting it any earlier would not survive.
func copyDirAtomic(src, dst string, visited []os.FileInfo, depth int, info os.FileInfo, warn *[]MetaWarning, noReplace bool) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp(dir, tempPrefix+"*")
	if err != nil {
		return err
	}

	if err := copyRecursive(src, tmp, visited, depth, warn, tmp, false); err != nil {
		os.RemoveAll(tmp)
		return err
	}

	// The scratch directory holds everything now, so it can take the
	// source's exact mode — setuid, setgid and sticky bits included — and
	// the source's times. MkdirTemp was private and writable, which is what
	// let the contents be written into it.
	if err := setDirMode(tmp, info.Mode()); err != nil {
		if !dropMeta(warn, dst, "mode", err) {
			os.RemoveAll(tmp)
			return fmt.Errorf("copy: cannot set mode %v on %s: %w", info.Mode(), dst, err)
		}
	}
	if err := setDirTimes(tmp, timesOf(info)); err != nil {
		if !dropMeta(warn, dst, "times", err) {
			os.RemoveAll(tmp)
			return fmt.Errorf("copy: cannot set times on %s: %w", dst, err)
		}
	}

	if noReplace {
		// The freshness of dst is enforced by the rename itself: a name
		// that appeared while the tree was built is refused, not replaced
		// (and an existing empty directory is not silently swapped away).
		if err := renameNoReplace(tmp, dst); err != nil {
			os.RemoveAll(tmp)
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("copy: %s already exists", dst)
			}
			return err
		}
	} else if err := os.Rename(tmp, dst); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	syncDir(dir)
	return nil
}

// copySymlink recreates a symlink at dst with the same target.
//
// The link is staged beside the destination and then put in place with the
// same protection a file copy uses: an existing destination is held aside by
// a hard link, so a replacement that does not land can be undone and the old
// entry put back. Removing the destination first and then failing to put the
// link back would leave the user with nothing at all.
//
// The link is always copied as a link, never as the file it points at.
func copySymlink(src, dst string, noReplace bool) error {
	target, err := os.Readlink(src)
	if err != nil {
		return err
	}
	if filepath.Clean(src) == filepath.Clean(dst) {
		return fmt.Errorf("copy: %s onto itself", src)
	}
	// The destination may be the very file the link points at. Removing it
	// to put the link in its place would destroy the file the link names,
	// and the link would then point at itself.
	if isLinkToItsOwnDestination(src, dst, target) {
		return fmt.Errorf("copy: %s points at its own destination", src)
	}
	// A destination that is itself a symlink is refused, as on the file
	// path: putting the link in its place through it would replace the
	// link's target entry rather than the name the user pointed at.
	if err := refuseSymlinkFinal(dst); err != nil {
		return err
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := scratchName(dir)
	if err != nil {
		return err
	}
	if err := os.Symlink(target, tmp); err != nil {
		os.Remove(tmp)
		return err
	}

	// From here on the staged link belongs to this function, so every
	// failure takes it away again.
	fail := func(err error) error {
		os.Remove(tmp)
		return err
	}

	// The staged entry has to be the link that was asked for.
	staged, err := os.Readlink(tmp)
	if err != nil {
		return fail(err)
	}
	if staged != target {
		return fail(fmt.Errorf("copy: %s was staged with the wrong target", dst))
	}

	// A fresh destination is committed without replacing anything (see
	// copyFileAtomic); an ordinary copy replaces deliberately.
	var backup string
	if noReplace {
		if err := renameNoReplace(tmp, dst); err != nil {
			os.Remove(tmp)
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("copy: %s already exists", dst)
			}
			return err
		}
	} else {
		b, err := replaceDestination(tmp, dst)
		if err != nil {
			os.Remove(tmp)
			return err
		}
		backup = b
	}
	syncDir(dir)

	// The name is on the link, but it is only really there if it can be
	// seen at its new name, as a link, naming the target that was asked
	// for. A replacement that turns out not to have landed is undone.
	landed, err := os.Lstat(dst)
	if err != nil {
		return restoreFailure(fmt.Errorf("copy: %s did not land: %w", dst, err), backup, dst)
	}
	if landed.Mode()&os.ModeSymlink == 0 {
		return restoreFailure(fmt.Errorf("copy: %s did not land as a link", dst), backup, dst)
	}
	landedTarget, err := os.Readlink(dst)
	if err != nil {
		return restoreFailure(fmt.Errorf("copy: %s did not land: %w", dst, err), backup, dst)
	}
	if landedTarget != target {
		return restoreFailure(fmt.Errorf("copy: %s landed with the wrong target", dst), backup, dst)
	}
	// The replacement is good, so the old entry can go.
	discardBackup(backup)
	return nil
}

// scratchName reserves an unused name in dir.
//
// The name is free, but nothing is written to it: it is a place to build a
// file before it takes its final name.
func scratchName(dir string) (string, error) {
	res, err := os.CreateTemp(dir, tempPrefix+"*")
	if err != nil {
		return "", err
	}
	name := res.Name()
	res.Close()
	os.Remove(name)
	return name, nil
}

// isInside reports whether child is parent or lies beneath it.
//
// The comparison is made on the paths the filesystem reaches, not on the
// spellings the caller gave. A destination directory that is a symlink into
// the source tree is the same tree, and writing into it would recurse into
// the copy's own output; comparing the names as written misses that. Both
// sides are resolved, and a ".." is applied to the directory the path has
// actually reached rather than to the components as written, because a ".."
// after a symlink names the target's parent.
//
// A copy's destination usually does not exist yet, so only the deepest
// existing ancestor is resolved; the names below it are re-attached as they
// are. A component that does not exist cannot be a symlink, and it is about
// to be created as a directory.
//
// Resolution fails closed. A path that cannot be inspected, or a symlink
// chain that does not end, is an error: the caller refuses the copy rather
// than risk one that writes into its own source. The error is not a "no".
func isInside(parent, child string) (bool, error) {
	p, err := resolveForCompare(parent)
	if err != nil {
		return false, err
	}
	c, err := resolveForCompare(child)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false, err
	}
	if rel == "." {
		return true, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// resolveForCompare returns the path the filesystem reaches for path.
//
// It is a symlink resolution that tolerates a missing tail. The destination
// of a copy normally does not exist yet, so EvalSymlinks cannot resolve it as
// a whole. Here every component that exists is resolved — including the
// symlinks in the ancestors and a ".." that follows one — and the components
// that do not exist yet are appended unchanged. A name below a name that does
// not exist cannot be a symlink, so there is nothing left to resolve there.
//
// The first component that cannot be inspected is an error. So is a chain of
// more than maxSymlinkHops links; the kernel would refuse such a path too,
// and a resolution that gave up and guessed could allow a copy into itself.
func resolveForCompare(path string) (string, error) {
	const maxSymlinkHops = 255

	raw, err := absolutePath(path)
	if err != nil {
		return "", err
	}

	sep := string(filepath.Separator)
	// The components still to process. Splitting the raw path keeps a ".."
	// in place: cleaning the path first would resolve it before the symlink
	// it follows, which is the bug this function exists to avoid.
	pending := strings.Split(raw, sep)
	resolved := sep
	// missing records that a component did not exist. Everything below it
	// is a name the copy is about to create, not a link to follow.
	missing := false
	hops := 0

	for i := 0; i < len(pending); i++ {
		part := pending[i]
		switch part {
		case "", ".":
			continue
		case "..":
			// resolved is already free of symlinks, so its parent is the
			// directory a ".." really reaches.
			resolved = filepath.Dir(resolved)
			continue
		}

		if missing {
			resolved = filepath.Join(resolved, part)
			continue
		}

		next := filepath.Join(resolved, part)
		info, err := os.Lstat(next)
		if err != nil {
			if !os.IsNotExist(err) {
				return "", err
			}
			missing = true
			resolved = next
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}

		hops++
		if hops > maxSymlinkHops {
			return "", fmt.Errorf("%s: too many levels of symbolic links", path)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			resolved = sep
		}
		// Splicing the target in at this point resolves it the same way as
		// the rest of the path: its own ".." and its own links are handled
		// by the loop, not guessed at.
		targetParts := strings.Split(target, sep)
		pending = append(targetParts, pending[i+1:]...)
		i = -1
	}

	return resolved, nil
}

// absolutePath makes path absolute without cleaning it.
//
// filepath.Abs cleans the path, which would resolve a ".." before the
// symlink it follows. The caller's components have to stay in the order they
// were written so each one can be resolved as the filesystem sees it.
func absolutePath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return wd + string(filepath.Separator) + path, nil
}

// Move relocates src to dst.
//
// A rename is the move: it is atomic, it costs nothing, and the file is
// either in one place or the other. It keeps the same inode, so within one
// filesystem everything the entry carries — mode, times, ownership, ACLs and
// xattrs — goes with it untouched. It only works within one filesystem,
// though, so a move onto a share — or between two shares — comes back as a
// cross-device link error. That case is handled by copying the file across
// and removing the original, but only once the copy has been written,
// flushed and checked. The source is never removed on the strength of a copy
// that did not land.
//
// warn, when given, collects MetaWarnings for metadata the filesystem
// refused without refusing the copy; without it every refusal fails.
func Move(src, dst string, warn ...*[]MetaWarning) error {
	// A source and a destination that are two names for one file would
	// otherwise be a silent no-op that looks like a successful move.
	if same, err := SameFile(src, dst); err == nil && same {
		return fmt.Errorf("move: %s and %s are the same file", src, dst)
	}

	// A rename replaces an existing name atomically, which would destroy
	// whatever was there without a word. There is no check-then-rename
	// window to fall through: renameNoReplace makes the kernel refuse a
	// taken name (a symlink counts as taken, and is not followed) at the
	// moment of the rename itself. This is the same refusal the app's
	// rename prompt relies on.
	err := renameNoReplace(src, dst)
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("move: destination %s already exists", dst)
	}
	if !isCrossDevice(err) {
		return err
	}
	return moveAcrossDevices(src, dst, firstCollector(warn))
}

func Delete(path string) error {
	return os.RemoveAll(path)
}

// CreateFile creates an empty file at path.
//
// The creation is exclusive: a name that is already taken is refused rather
// than emptied. Creating a file over one that exists would destroy it, and
// the user asked for a new file, not an empty one.
func CreateFile(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

// CreateDir creates exactly one directory at path.
//
// It is deliberately not MkdirAll: the app creates a new entry in a pane, and
// a path that already exists is not that entry. Mkdir reports the existing
// name as an error, so the app cannot announce a directory it did not make;
// MkdirAll would silently succeed on a name that is already taken.
func CreateDir(path string) error {
	return os.Mkdir(path, 0o755)
}

type FileType int

const (
	FileTypeText FileType = iota
	FileTypeBinary
	FileTypeImage
	FileTypeArchive
	FileTypeDirectory
)

func DetectFileType(path string) FileType {
	info, err := os.Stat(path)
	if err != nil {
		return FileTypeBinary
	}
	if info.IsDir() {
		return FileTypeDirectory
	}
	// Only a regular file may be sampled. Opening a FIFO waits for a writer
	// that may never come, and a device has no end. Neither is a preview.
	if !info.Mode().IsRegular() {
		return FileTypeBinary
	}

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".txt", ".md", ".go", ".py", ".js", ".ts", ".rs", ".c", ".cpp", ".h", ".json", ".yaml", ".yml", ".toml", ".xml", ".html", ".css", ".sh", ".bash", ".zsh":
		return FileTypeText
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".svg", ".webp":
		return FileTypeImage
	case ".zip", ".tar", ".tgz", ".gz", ".bz2", ".tbz2", ".xz", ".txz", ".7z", ".rar":
		return FileTypeArchive
	}

	// The stat above avoids opening a FIFO at all in the common case; the
	// non-blocking open and post-open check refuse one swapped in between the
	// stat and the sniff, which would otherwise block on a writer that never
	// comes.
	f, err := openRegularNonBlocking(path, "read")
	if err != nil {
		return FileTypeBinary
	}
	defer f.Close()

	// Sample generously: a torrent begins with readable bencoded keys and only
	// hits binary once the piece hashes start, so a short window can read as
	// clean text when the file is not text at all.
	const sniffLen = 4096
	buf := make([]byte, sniffLen)
	n, _ := io.ReadFull(f, buf)
	if n == 0 {
		return FileTypeText
	}
	sample := buf[:n]

	// A null byte is conclusive on its own and is the cheapest test.
	control := 0
	for _, b := range sample {
		if b == 0 {
			return FileTypeBinary
		}
		if isControlByte(b) {
			control++
		}
	}

	// SHA1 blocks are effectively random, so invalid UTF-8 is the signal that
	// catches them. Valid multi-byte text such as CJK source passes unchanged.
	if !utf8.Valid(sample) {
		return FileTypeBinary
	}

	// Catches binaries whose bytes happen to be valid UTF-8, such as a Latin-1
	// encoded document. Line breaks are exempt so ordinary text is unaffected.
	if control*5 > len(sample) {
		return FileTypeBinary
	}

	return FileTypeText
}

// isControlByte reports whether b is a control character that carries no
// meaning in a text file. Whitespace controls are exempt.
func isControlByte(b byte) bool {
	switch b {
	case '\t', '\n', '\r':
		return false
	}
	return b < 0x20 || b == 0x7f
}

func ReadFileHead(path string, maxLines int) ([]string, error) {
	// The open is non-blocking and the descriptor is checked after it, so a
	// FIFO is refused promptly rather than waiting for a writer (see
	// openRegularNonBlocking).
	f, err := openRegularNonBlocking(path, "read")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var lines []string
	scanner := bufio.NewScanner(f)
	for i := 0; i < maxLines && scanner.Scan(); i++ {
		lines = append(lines, scanner.Text())
	}
	return lines, scanner.Err()
}

func CountLines(path string) (int, error) {
	// As in ReadFileHead, the non-blocking open and post-open check keep a
	// FIFO from blocking the count.
	f, err := openRegularNonBlocking(path, "read")
	if err != nil {
		return 0, err
	}
	defer f.Close()

	count := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		count++
	}
	return count, scanner.Err()
}

// walkLimit bounds how many entries a single walk visits.
//
// The finder's walk has no ignore list, so it sees everything under the
// root: vendored dependencies, caches, object stores. Each file path is kept
// in memory, and the matcher allocates several times that again, so an
// unbounded walk of a very large tree can exhaust the machine's memory.
// That is a fatal error rather than a panic, and nothing recovers from it:
// the process dies with the terminal still in raw mode.
//
// Directories counted toward the limit as well as files: counting only files
// let a tree of empty directories be walked in full, visitors and all, which
// is the same unbounded work with nothing kept. A budget on entries visited
// bounds the walk itself, whatever the tree is made of.
//
// The limit is high enough that no ordinary tree reaches it, and the finder
// says so when it does.
//
// It is a variable so a test can lower it; nothing else changes it.
var walkLimit = 200000

// WalkResult is what a walk found.
type WalkResult struct {
	// Files are the paths found, files and directories alike, sorted.
	Files []string
	// Truncated reports that the walk stopped at the limit and the tree
	// holds more than was collected.
	Truncated bool
}

// WalkDir collects the entries under root — files and directories alike,
// excluding root itself — sorted by path.
//
// Directories are included so the fuzzy finder can offer a folder to jump
// into, not only a file to jump beside. The walk stops after visiting
// walkLimit entries — directories included — and reports that it did, so the
// caller can tell the user the results are partial rather than pretending
// the tree ended there.
func WalkDir(root string) (WalkResult, error) {
	return WalkDirCtx(root, context.Background())
}

// WalkDirCtx is WalkDir with cancellation. The walk checks ctx between
// entries and stops when it is done, returning ctx.Err() instead of a partial
// result: work for a search the user has already moved on from should not keep
// walking a slow tree or present what it happened to collect as the answer.
func WalkDirCtx(root string, ctx context.Context) (WalkResult, error) {
	if err := ctx.Err(); err != nil {
		return WalkResult{}, err
	}

	var files []string
	truncated := false
	visited := 0

	// Deliberately recursive with no ignore list: the finder must see the
	// whole tree under root, including dot-dirs, vendored deps and caches.
	// It is allowed to be expensive while the finder runs.
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			return nil
		}
		if path != root {
			visited++
			if visited > walkLimit {
				truncated = true
				return filepath.SkipAll
			}
		}
		if path == root {
			// The root is the tree being searched, not a result in it:
			// including it would make every empty query match the directory
			// the finder was opened over.
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return WalkResult{}, cerr
		}
		return WalkResult{Files: files, Truncated: truncated}, err
	}
	sort.Strings(files)
	return WalkResult{Files: files, Truncated: truncated}, nil
}
