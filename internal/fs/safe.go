package fs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// tempPrefix names the scratch files a copy writes before renaming them into
// place. The leading dot keeps them out of most listings, and the prefix
// makes it obvious what left one behind.
const tempPrefix = ".omakaiju-tmp-"

// IsScratchName reports whether name is a scratch file the copy machinery is
// still writing: a partial copy beside its destination, waiting for the
// rename that puts it in place. The check is on the base name, so it accepts
// a full path as well as a bare file name.
func IsScratchName(name string) bool {
	return strings.HasPrefix(filepath.Base(name), tempPrefix)
}

// SweepScratch removes scratch entries left in dirs by an earlier process
// that crashed or was killed before its cleanup could run: partial copies
// (.omakaiju-tmp-* files), temporary directories made with the same prefix,
// and the hard-link backups a strict replacement creates.
//
// Only entries whose base name starts with tempPrefix are touched; every
// other name in the directory is left alone. Each entry is lstat'ed so a
// symlink is removed as a link rather than followed, and a directory is only
// removed with RemoveAll when its own name matched the prefix (it was made
// with that prefix by the copy machinery).
//
// The sweep is best-effort: an unreadable directory or an entry that cannot
// be removed is skipped and the first error is returned at the end, so one
// bad entry never stops the rest from being cleaned. A missing directory is
// not an error.
func SweepScratch(dirs ...string) error {
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				record(err)
			}
			continue
		}
		for _, entry := range entries {
			if !IsScratchName(entry.Name()) {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Lstat(path)
			if err != nil {
				if !os.IsNotExist(err) {
					record(err)
				}
				continue
			}
			if info.IsDir() {
				record(os.RemoveAll(path))
				continue
			}
			// A symlink (including one pointing at a directory) is
			// unlinked as itself; its target is never followed or removed.
			record(os.Remove(path))
		}
	}
	return firstErr
}

// SameFile reports whether two paths name the same file on disk.
//
// Comparing path strings is not enough. One file can be reached by many
// paths: through a symlinked directory, a bind mount, or an SMB share that
// is mounted in two places at once. A copy that believes two names for one
// file are two files opens the destination with O_TRUNC, truncates the
// source it was about to read, and writes nothing back. The user is left
// with an empty source, an empty destination and no error at all.
//
// The comparison is by identity — device and inode — so it holds for every
// path that reaches the same bytes.
func SameFile(a, b string) (bool, error) {
	aInfo, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bInfo, err := os.Stat(b)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// The destination does not exist yet, so it cannot be the source.
			return false, nil
		}
		return false, err
	}
	return os.SameFile(aInfo, bInfo), nil
}

// copyFileAtomic copies src to dst without ever exposing a partial file at
// dst.
//
// warn collects the metadata warnings when the filesystem refuses modes or
// times without refusing the copy; a nil collector keeps the strict contract
// and fails instead.
//
// The bytes go to a scratch file in the destination's own directory, which is
// what makes the final rename atomic: a rename within a directory never
// crosses a filesystem, and the kernel swaps the name over in one step. A
// reader of dst sees either the previous content or the whole new content —
// never a half-written file, and never an empty one.
//
// The copy is checked against the source's size before the rename, so a
// truncated write — a share that dropped the connection, a full disk — is
// caught while the previous file is still intact.
//
// The source's mode and times are set on the scratch file before the rename,
// for the same reason: a copy that cannot carry them fails with dst exactly as
// it was. Ownership and ACLs are not carried, because they cannot be set
// without privileges; extended attributes and sparseness are not carried
// either, and a sparse source arrives with all its blocks.
//
// The source is never modified. A copy that cannot finish leaves dst exactly
// as it was.
func copyFileAtomic(src, dst string, info os.FileInfo, warn *[]MetaWarning, noReplace bool) error {
	same, err := SameFile(src, dst)
	if err != nil {
		return err
	}
	if same {
		return fmt.Errorf("copy: %s would overwrite itself", src)
	}

	// A destination that is itself a symlink is refused rather than
	// replaced or written through: what the copy would land on is the
	// link's target, which the user never chose as the destination. The
	// intermediate components are checked by the callers that know the
	// chosen destination root (see refuseSymlinkComponents).
	if err := refuseSymlinkFinal(dst); err != nil {
		return err
	}

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	// The source is opened without blocking and confirmed to be a regular
	// file after the open. A FIFO swapped in between the caller's check and
	// this open then fails at once, rather than waiting for a writer that
	// may never come.
	in, err := openSourceNonBlocking(src)
	if err != nil {
		return err
	}
	defer in.Close()
	srcInfo, err := in.Stat()
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, tempPrefix+"*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	// The scratch file belongs to the copy, so every failure takes it away
	// again. The destination is left exactly as it was, whatever went wrong.
	placed := false
	defer func() {
		if !placed {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	written, err := io.Copy(tmp, in)
	in.Close()
	if err != nil {
		return err
	}

	// The scratch file was created with the default mode, so the exact bits
	// are set here — the permission bits and the setuid, setgid and sticky
	// bits. A copied script that loses its executable bit, or a copied
	// helper that loses its setuid bit, is a surprise the user would not
	// expect from a file manager. They go on through the open descriptor, as
	// do the times: a path-based chmod/chtimes after close would land on
	// whatever the scratch name points at then, and a racing local writer
	// who swaps in a symlink gets mode and times applied to its target.
	// Through the descriptor they land on the inode the copy wrote, or
	// nowhere the swap can redirect them.
	if err := setCopyMode(tmp, info.Mode()); err != nil {
		if !dropMeta(warn, dst, "mode", err) {
			return fmt.Errorf("copy: cannot set mode %v on %s: %w", info.Mode(), dst, err)
		}
	}
	// The times go on the scratch file before the rename, so a failure here
	// leaves the destination untouched and the copy carries the source's
	// modification and access times rather than the moment it was made.
	if err := setCopyTimes(tmp, timesOf(info)); err != nil {
		if !dropMeta(warn, dst, "times", err) {
			return fmt.Errorf("copy: cannot set times on %s: %w", dst, err)
		}
	}

	// The bytes have to be on the disk before the name points at them.
	// Without this, a crash — or a server that drops the connection on a
	// share — can leave the destination naming a file with no content.
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	// The copy has to be whole before it is allowed to replace anything. A
	// source that grew while it was being read is fine; one that came out
	// short is not, and that is exactly the case that empties a file.
	if written < srcInfo.Size() {
		return fmt.Errorf("copy: %s is incomplete (%d of %d bytes)", src, written, srcInfo.Size())
	}

	// A fresh destination is committed without replacing anything: the
	// rename itself refuses a name that appeared while the scratch file
	// was written. An ordinary copy replaces deliberately, through
	// replaceDestination's hold-aside.
	var backup string
	if noReplace {
		if err := renameNoReplace(tmpName, dst); err != nil {
			os.Remove(tmpName)
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("copy: %s already exists", dst)
			}
			return err
		}
	} else {
		b, err := replaceDestination(tmpName, dst)
		if err != nil {
			os.Remove(tmpName)
			return err
		}
		backup = b
	}
	placed = true

	// The name is on the file, but the file is only really there if it can
	// be seen at its new name with its content. A share may take a moment
	// to catch up, and a rename that did not land has to be reported
	// rather than assumed.
	landed, err := os.Stat(dst)
	if err != nil {
		return restoreFailure(fmt.Errorf("copy: %s did not land: %w", dst, err), backup, dst)
	}
	if landed.Size() != written {
		// The old file goes back: what is at the destination is not the
		// file that was asked for.
		return restoreFailure(fmt.Errorf("copy: %s landed short (%d of %d bytes)", dst, landed.Size(), written), backup, dst)
	}
	// The replacement is good, so the old file can go.
	discardBackup(backup)

	// The rename itself has to survive a crash too, which means the
	// directory entry has to reach the disk.
	syncDir(dir)
	return nil
}

// openRegularNonBlocking opens path for reading and confirms the file that
// was opened is a regular file.
//
// O_NONBLOCK is what makes the open safe: opening a FIFO read-only normally
// waits for a writer that may never come, which would hang the reader forever.
// With the flag the open returns at once, and the post-open check on the
// descriptor refuses a FIFO, a socket or a device by name. A regular file is
// unaffected by the flag: its reads behave exactly as before. Checking the
// opened file rather than the path beforehand also closes the window in which
// a FIFO is swapped in between a stat and the open. verb names the operation
// in the refusal so each reader's error reads like the reader that raised it.
func openRegularNonBlocking(path, verb string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, &refusedEntry{verb: verb, path: path}
	}
	return f, nil
}

// OpenRegularNonBlocking opens path for reading and confirms the file that
// was opened is a regular file.
//
// It is the exported form of openRegularNonBlocking for callers outside this
// package — the preview's text and hex readers — that need the same guarantee:
// O_NONBLOCK makes opening a FIFO return at once instead of waiting for a
// writer that may never come, and checking the opened descriptor refuses a
// special file even when it was swapped in after an earlier stat. The caller
// owns the returned file and must close it.
func OpenRegularNonBlocking(path string) (*os.File, error) {
	return openRegularNonBlocking(path, "read")
}

// openSourceNonBlocking opens a copy source and confirms the file that was
// opened is a regular file, using openRegularNonBlocking's pattern.
func openSourceNonBlocking(path string) (*os.File, error) {
	return openRegularNonBlocking(path, "copy")
}

// openDirNonBlocking opens path for listing and confirms the file that was
// opened is a directory.
//
// Listing has the same FIFO hazard as reading: opening a FIFO read-only waits
// for a writer that may never come, and a name swapped between a stat and the
// open would hang the pane. O_NONBLOCK returns at once, and the post-open
// check refuses a FIFO, a regular file or a device with an error instead of
// handing it to ReadDir, which would report a different failure much later.
func openDirNonBlocking(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.IsDir() {
		f.Close()
		return nil, fmt.Errorf("read: %s is not a directory", path)
	}
	return f, nil
}

// renameIntoPlaceFn is the rename replaceDestination uses to put a staged
// entry in place.
//
// It is a variable so a test can make the replacement fail after the previous
// destination has been held aside. A local filesystem will not produce that
// failure on demand, and it is exactly the path that has to put the old file
// back. It is nil-safe in production: the initial value is the real rename.
var renameIntoPlaceFn = renameIntoPlace

// RefusedReplacement reports that a destination was not replaced because the
// file already at that name could not be held aside.
//
// Replacing a destination without losing the old file means keeping the old
// file recoverable until the new one has landed and been checked. A filesystem
// that cannot make that backup — one without hard links, a full disk, a
// destination that cannot be read — is refused rather than replaced with no
// way back. Path is the destination, so the caller can tell the user which
// file was kept, and Err is why the backup failed.
//
// It is exported so the UI can recognise the refusal and show it whole.
// Unwrapping the cause directly would reduce the message to a bare reason such
// as "operation not supported", which does not say that nothing was replaced
// or why.
type RefusedReplacement struct {
	Path string
	Err  error
}

// Error names the destination and the reason the backup failed, so it reads as
// a one-line result: "cannot keep the previous <path>: <reason>".
//
// The reason is the bare cause rather than the os.LinkError wrapping it. The
// link's own "link old new: " prefix repeats the path already named here, and
// the operation is the copy's internals, not something the user chose.
func (e *RefusedReplacement) Error() string {
	if e.Err == nil {
		return "cannot keep the previous " + e.Path
	}
	return fmt.Sprintf("cannot keep the previous %s: %s", e.Path, errorReason(e.Err))
}

// Unwrap returns the backup failure, so errors.Is and errors.As still reach
// the cause behind the refusal.
func (e *RefusedReplacement) Unwrap() error { return e.Err }

// errorReason is the bare cause of a filesystem error: the reason without the
// os.LinkError and os.PathError prefixes that repeat the paths involved.
func errorReason(err error) string {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) && linkErr.Err != nil {
		err = linkErr.Err
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) && pathErr.Err != nil {
		err = pathErr.Err
	}
	return err.Error()
}

// replaceDestination puts the scratch file at dst, keeping the old
// destination recoverable until the replacement has been checked.
//
// The old destination is held by a hard link while the replacement is made,
// so a replacement that turns out not to have landed can be undone: the old
// file goes back to its name. The link is dropped once the new file has been
// confirmed.
//
// The backup is required. A filesystem that cannot make the link refuses the
// replacement instead of replacing the destination with no way back, and the
// refusal is a *RefusedReplacement so the caller can show it without losing
// the reason. A destination that is not there needs no backup, and the
// replacement is still atomic.
//
// The returned backup must be disposed of: remove it when the replacement
// is good, or restore it when it is not.
func replaceDestination(tmp, dst string) (string, error) {
	backup, err := backupDestinationStrict(dst)
	if err != nil {
		return "", &RefusedReplacement{Path: dst, Err: err}
	}
	if err := renameIntoPlaceFn(tmp, dst); err != nil {
		return "", restoreFailure(err, backup, dst)
	}
	return backup, nil
}

// backupDestinationStrict takes a hard link to the destination so the old
// file can be put back if the replacement does not land.
//
// A link rather than a copy: it costs nothing, and the old file keeps its
// content until the link is dropped. A destination that is not there needs no
// backup and returns an empty name with no error. Any other failure — a
// filesystem without links, a full disk, a destination that cannot be read —
// is returned, so the caller can refuse to replace a destination it cannot
// preserve.
func backupDestinationStrict(dst string) (string, error) {
	if _, err := os.Lstat(dst); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	res, err := os.CreateTemp(filepath.Dir(dst), tempPrefix+"*")
	if err != nil {
		return "", err
	}
	backup := res.Name()
	if err := res.Close(); err != nil {
		os.Remove(backup)
		return "", err
	}
	if err := os.Remove(backup); err != nil {
		return "", err
	}
	if err := os.Link(dst, backup); err != nil {
		return "", err
	}
	return backup, nil
}

// restoreBackup puts the old destination back after a replacement that did
// not land.
//
// The backup is a link to the old file, so renaming it back puts the old
// content at the destination's name. A failed restore does NOT delete the
// backup: it is the last recoverable link to the old content, so it stays on
// disk and the failure is returned to the caller, naming where the old file
// is kept.
func restoreBackup(backup, dst string) error {
	if backup == "" {
		return nil
	}
	if err := os.Rename(backup, dst); err != nil {
		return fmt.Errorf("the previous %s is kept at %s: %w", dst, backup, err)
	}
	// When the backup and the destination are two links to the same file,
	// POSIX says the rename is a no-op: it reports success and leaves both
	// names in place. The destination already holds the old file, so the
	// backup name is the copy's own leftover and can go.
	if backupInfo, err := os.Lstat(backup); err == nil {
		if dstInfo, dstErr := os.Lstat(dst); dstErr == nil && os.SameFile(backupInfo, dstInfo) {
			os.Remove(backup)
		}
	}
	return nil
}

// restoreFailure restores the held-aside destination and returns err. If the
// restore also fails, both failures are reported, and the backup is left on
// disk by restoreBackup.
func restoreFailure(err error, backup, dst string) error {
	if rbErr := restoreBackup(backup, dst); rbErr != nil {
		return fmt.Errorf("%w; %v", err, rbErr)
	}
	return err
}

// discardBackup drops the held-aside old destination, now that the
// replacement has been confirmed.
func discardBackup(backup string) {
	if backup == "" {
		return
	}
	os.Remove(backup)
}

// renameIntoPlace puts the scratch file at dst.
//
// A rename over an existing file is atomic on a local filesystem, but the
// SMB client does not promise that. When the server refuses the first
// attempt, the client unlinks the destination and tries again — so a
// rename that fails can leave the destination gone rather than untouched.
//
// The destination is therefore checked afterwards, and the rename is retried
// while the scratch file is still there to put in place. The alternative —
// treating a failed rename as "nothing happened" — is how a file ends up
// disappearing from a share.
func renameIntoPlace(tmp, dst string) error {
	err := os.Rename(tmp, dst)
	if err == nil {
		return nil
	}
	if _, statErr := os.Lstat(dst); statErr == nil {
		// The destination is still there, so the rename left it alone.
		return err
	}
	// The destination is gone, so there is nothing left to replace. Put
	// the scratch file there while it still exists.
	if retryErr := os.Rename(tmp, dst); retryErr == nil {
		return nil
	}
	return err
}

// renameat2Fn is renameat2(RENAME_NOREPLACE) relative to the given directory
// descriptors (AT_FDCWD for a plain path). Relative to an opened directory it
// also pins which directory the entry is taken from, so a swap of that
// directory's name afterwards cannot redirect the rename. It is a variable
// so a test can inject the unsupported-filesystem errors the fallback below
// answers.
var renameat2Fn = func(oldDirfd int, oldPath string, newDirfd int, newPath string) error {
	return unix.Renameat2(oldDirfd, oldPath, newDirfd, newPath, unix.RENAME_NOREPLACE)
}

// renameNoReplace renames src to dst only if dst is not there already: the
// rename itself refuses (EEXIST) rather than a check beforehand deciding
// and a racing writer taking the name in between. A check followed by
// os.Rename is the classic check-then-act race — on Linux the rename
// replaces whatever appeared in the window, silently and without the
// overwrite prompt the check existed to trigger. renameat2(RENAME_NOREPLACE)
// makes the kernel enforce it, for files and directories alike.
func renameNoReplace(src, dst string) error {
	return renameNoReplaceAt(unix.AT_FDCWD, src, unix.AT_FDCWD, dst)
}

// renameNoReplaceAt is renameNoReplace relative to directory descriptors:
// the source name is taken from oldDirfd and the destination name created
// in newDirfd (AT_FDCWD for plain paths).
//
// A filesystem without rename2 (some FAT/exFAT mounts, FUSE, old kernels)
// answers ENOSYS/EINVAL/EOPNOTSUPP. Files fall back to link+unlink: creating
// the destination link refuses a taken name atomically, and the source name
// is then dropped — if that drop fails the new name is rolled back so a
// failed rename leaves no duplicate behind. Directories cannot be linked,
// so they fall back to the pre-rename2 behaviour this helper replaced (check
// the destination, then rename): on such a filesystem there is no atomic
// primitive to do better with, and refusing every directory move outright
// would break moves that worked for years. The check is documented here so
// nobody mistakes the fallback for the guarantee.
func renameNoReplaceAt(oldDirfd int, oldPath string, newDirfd int, newPath string) error {
	err := renameat2Fn(oldDirfd, oldPath, newDirfd, newPath)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return err
	}
	if lerr := unix.Linkat(oldDirfd, oldPath, newDirfd, newPath, 0); lerr == nil {
		if uerr := unlinkAt(oldDirfd, oldPath); uerr != nil {
			_ = unlinkAt(newDirfd, newPath)
			return uerr
		}
		return nil
	} else if errors.Is(lerr, os.ErrExist) || isCrossDevice(lerr) {
		return lerr
	}
	if isDirAt(oldDirfd, oldPath) {
		// Directories cannot be linked, so on a filesystem without rename2
		// this check-then-rename is the only primitive left. Residual window:
		// a destination that appears between existsAt and Renameat is
		// replaced instead of refused. Files never take this path (they use
		// the atomic link+unlink fallback above), and filesystems with
		// rename2 use the kernel's RENAME_NOREPLACE.
		if existsAt(newDirfd, newPath) {
			return syscall.EEXIST
		}
		return unix.Renameat(oldDirfd, oldPath, newDirfd, newPath)
	}
	return err
}

// unlinkAt removes the name inside dirfd (or by plain path for AT_FDCWD).
func unlinkAt(dirfd int, path string) error {
	if dirfd == unix.AT_FDCWD {
		return os.Remove(path)
	}
	return unix.Unlinkat(dirfd, path, 0)
}

// isDirAt reports whether the name inside dirfd is a directory, without
// following a final symlink.
func isDirAt(dirfd int, path string) bool {
	var st unix.Stat_t
	if err := unix.Fstatat(dirfd, path, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return false
	}
	return st.Mode&unix.S_IFMT == unix.S_IFDIR
}

// existsAt reports whether the name inside dirfd is taken by anything.
func existsAt(dirfd int, path string) bool {
	var st unix.Stat_t
	return unix.Fstatat(dirfd, path, &st, unix.AT_SYMLINK_NOFOLLOW) == nil
}

// refuseSymlinkComponents refuses a copy destination at or below root whose
// path passes through a symlink.
//
// A copy that writes by joined path follows whatever a path component names:
// a destination tree holding a planted symlink — dst/report -> ~/.ssh, or a
// link an extracted archive left inside an existing destination directory —
// sends the copied files through it while reporting success. Checking each
// existing component below the destination the user chose (root), the final
// one included, refuses those before anything is written through them. The
// components at and above root are the pane path the user navigated to, and
// are not second-guessed: a pane inside a symlinked home is the user's own
// layout, not a planted redirect.
//
// The check is repeated at commit time by callers whose writes span time
// (the steppable copier), which narrows the swap-after-check window to
// between the last check and the rename. Closing it entirely needs
// fd-relative creation throughout; refusing what is there when checked is
// what stops the planted-link case, which needs no race at all.
func refuseSymlinkComponents(root, dst string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absRoot, absDst)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		// Not below the chosen root: there is no below-root path to check,
		// and the caller compares destination against source separately.
		return nil
	}
	// The root itself is checked too, not only what is below it: a nested
	// destination's root is the tree the copy chose, and swapping that
	// directory's name for a symlink after planning must refuse just as a
	// swapped component below it does.
	if err := refuseSymlinkFinal(absRoot); err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	current := absRoot
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			// Nothing below a name that does not exist can be a symlink
			// yet; the copy creates what is missing as real entries.
			return nil
		}
		if err != nil {
			return fmt.Errorf("copy: cannot check destination %s: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("copy: destination %s is a symlink", current)
		}
	}
	return nil
}

// refuseSymlinkFinal refuses dst itself when it exists as a symlink.
func refuseSymlinkFinal(dst string) error {
	info, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("copy: cannot check destination %s: %w", dst, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("copy: destination %s is a symlink", dst)
	}
	return nil
}

// copyTree copies the directory src into dst.
//
// Every file is written through a scratch file and renamed into place, so a
// failure part way through leaves the files that did land complete, and the
// rest of the tree untouched.
//
// warn collects the metadata warnings when the filesystem refuses modes or
// times without refusing the copy; a nil collector keeps the strict contract
// and fails instead.
//
// A directory is made writable while it is filled and only then given the
// source's exact mode and times. Its time cannot be set at creation: each
// entry written into it moves that time forward again.
func copyTree(src, dst string, warn *[]MetaWarning, noReplace bool) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	// A destination directory that is a symlink would receive the whole
	// tree through the link. Each level of the recursion checks its own
	// destination this way, so a link planted at any depth of an existing
	// destination tree is refused before anything is written through it.
	if err := refuseSymlinkFinal(dst); err != nil {
		return err
	}
	_, statErr := os.Lstat(dst)
	if noReplace && statErr == nil {
		// A move's tree copy starts from a destination that did not exist
		// when checked. One that exists now appeared in between — refuse
		// rather than merge into (and overwrite within) it.
		return fmt.Errorf("move: %s already exists", dst)
	}
	created := os.IsNotExist(statErr)
	// The owner's write and search bits stay on while the copy fills the
	// directory. The exact mode is applied after the contents are in place.
	if err := os.MkdirAll(dst, info.Mode()|0o700); err != nil {
		return err
	}
	if created {
		// MkdirAll's mode is masked by the umask, so the writable mode has
		// to be set explicitly before anything is written into it.
		if err := setDirMode(dst, info.Mode()|0o700); err != nil {
			if !dropMeta(warn, dst, "mode", err) {
				return fmt.Errorf("copy: cannot set mode %v on %s: %w", info.Mode()|0o700, dst, err)
			}
		}
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		entryInfo, err := os.Lstat(srcPath)
		if err != nil {
			return err
		}
		switch {
		case entryInfo.Mode()&os.ModeSymlink != 0:
			if err := copySymlink(srcPath, dstPath, noReplace); err != nil {
				return err
			}
		case entryInfo.IsDir():
			if err := copyTree(srcPath, dstPath, warn, noReplace); err != nil {
				return err
			}
		case !entryInfo.Mode().IsRegular():
			// A FIFO or device cannot be streamed; opening it can block
			// forever. Refuse it by name instead.
			return &refusedEntry{verb: "move", path: srcPath}
		default:
			if err := copyFileAtomic(srcPath, dstPath, entryInfo, warn, noReplace); err != nil {
				return err
			}
		}
	}
	if !created {
		// The directory was already there: it is not the copy's to give a
		// mode or a time to.
		return nil
	}
	if err := setDirMode(dst, info.Mode()); err != nil {
		if !dropMeta(warn, dst, "mode", err) {
			return fmt.Errorf("copy: cannot set mode %v on %s: %w", info.Mode(), dst, err)
		}
	}
	if err := setDirTimes(dst, timesOf(info)); err != nil {
		if !dropMeta(warn, dst, "times", err) {
			return fmt.Errorf("copy: cannot set times on %s: %w", dst, err)
		}
	}
	return nil
}

// verifyTree checks that every file in src arrived in dst with the same
// size.
//
// The source of a move is only removed once this passes, so a copy that
// silently lost a file — a share that dropped the connection, a file that
// vanished mid-copy — cannot turn into a deletion.
func verifyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		targetInfo, err := os.Lstat(target)
		if err != nil {
			return fmt.Errorf("move: %s did not arrive: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			// A link either arrived or it did not. Its size is the length
			// of the path it stores, which says nothing about the copy.
			return nil
		}
		if targetInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("move: %s arrived as a link", rel)
		}
		if info.IsDir() {
			return nil
		}
		if targetInfo.Size() != info.Size() {
			return fmt.Errorf("move: %s arrived short (%d of %d bytes)", rel, targetInfo.Size(), info.Size())
		}
		return nil
	})
}

// moveAcrossDevices moves src to dst by copying it across and then removing
// the original.
//
// warn collects the metadata warnings when the filesystem refuses modes or
// times without refusing the copy; a nil collector keeps the strict contract
// and fails instead.
//
// The order matters, and it is the whole point of this function. The copy is
// written to a scratch file, flushed, checked against the source and only
// then renamed into place. The source is removed after that, and never
// before. If anything goes wrong the source is still sitting where it was,
// with its contents intact.
func moveAcrossDevices(src, dst string, warn *[]MetaWarning) error {
	// The destination was checked before the rename was tried, but it can
	// appear between that check and this copy. A move never replaces what is
	// already there, whatever filesystem it is on.
	if err := refuseExistingDestination(dst); err != nil {
		return err
	}

	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSymlink != 0 {
		// A link carries no data: the target it names is recreated as a
		// link at the destination, and only then is the original removed.
		//
		// The source has to still be that link before it is deleted. A
		// link repointed while the copy was in flight names something
		// else now, and removing it would throw away a name the user did
		// not move.
		original, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := copySymlink(src, dst, true); err != nil {
			return err
		}
		after, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if after.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("move: %s changed while it was being copied", src)
		}
		now, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if now != original {
			return fmt.Errorf("move: %s changed while it was being copied", src)
		}
		return os.Remove(src)
	}

	if info.IsDir() {
		if err := copyTree(src, dst, warn, true); err != nil {
			return err
		}
		if err := verifyTree(src, dst); err != nil {
			return err
		}
		return os.RemoveAll(src)
	}

	if !info.Mode().IsRegular() {
		return &refusedEntry{verb: "move", path: src}
	}

	if err := copyFileAtomic(src, dst, info, warn, true); err != nil {
		return err
	}

	// The source has to be the file that was copied. A source that changed
	// while it was on its way is not what arrived at the destination, so
	// removing it would throw away something else.
	after, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if after.Size() != info.Size() || after.ModTime().UnixNano() != info.ModTime().UnixNano() {
		return fmt.Errorf("move: %s changed while it was being copied", src)
	}
	return os.Remove(src)
}

// syncDir flushes a directory entry so a rename survives a crash.
//
// Not every filesystem supports it — some answer a directory fsync with
// EINVAL — so a failure here is not worth reporting. The rename has already
// happened; this only decides whether it survives a power cut.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()
	_ = d.Sync()
}

// linkTarget resolves the file a symlink points at.
//
// A relative link target is read against the directory holding the link, so
// this is what turns "photo.jpg" next to "link.jpg" into the file the link
// actually names.
func linkTarget(link, target string) string {
	if filepath.IsAbs(target) {
		return target
	}
	return filepath.Join(filepath.Dir(link), target)
}

// isLinkToItsOwnDestination reports whether dst is the file that the symlink
// at src points at.
//
// Putting the link in the destination's place would mean removing that
// file, and the link would then point at itself. The file the link names is
// the user's, so the copy is refused instead.
func isLinkToItsOwnDestination(src, dst, target string) bool {
	resolved, err := os.Stat(linkTarget(src, target))
	if err != nil {
		return false
	}
	dstInfo, err := os.Stat(dst)
	if err != nil {
		return false
	}
	return os.SameFile(resolved, dstInfo)
}

// isCrossDevice reports whether err is a rename across filesystems.
//
// Go reports this as a link error rather than a typed one. The syscall
// number is checked first because it is exact; the wording is checked as
// well, since the phrase differs between kernels ("invalid cross-device
// link" on Linux, "Invalid cross-device link" on macOS) and an error built
// by hand in a test carries no syscall number at all.
func isCrossDevice(err error) bool {
	if errors.Is(err, syscall.EXDEV) {
		return true
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		msg := strings.ToLower(le.Err.Error())
		return strings.Contains(msg, "cross-device") ||
			strings.Contains(msg, "cross device")
	}
	return false
}
