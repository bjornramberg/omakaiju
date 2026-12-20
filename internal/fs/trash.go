package fs

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// ErrCrossDeviceTrash is returned when an entry cannot be moved into the trash
// because even the trash for the filesystem the entry is on refused the
// rename. Trash picks the trash on the entry's own filesystem first, so this
// now means no trash could be used at all. Copying gigabytes behind a one-key
// prompt would be worse than refusing, so the caller should offer permanent
// deletion instead.
var ErrCrossDeviceTrash = errors.New("cannot trash across filesystems")

// ErrUnsafeTrash is returned when a trash directory exists but cannot be
// trusted: it is a symlink, it is not a directory, or it is not owned by the
// user who would write into it. The entry is left where it was rather than
// deleted, because a trash that cannot be written safely is not a trash.
var ErrUnsafeTrash = errors.New("trash directory is not safe to use")

// TrashRoot returns the XDG trash directory, honouring XDG_DATA_HOME and falling
// back to ~/.local/share as the spec requires. A relative XDG_DATA_HOME is
// ignored, again as the spec requires: a relative value would put the trash
// under whatever directory the app happened to start in.
func TrashRoot() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "Trash"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "Trash"), nil
}

// TrashEntry is one restorable entry in a trash: the payload, the info file
// that records where it came from, and when it was deleted.
type TrashEntry struct {
	// Name is the payload's name inside the trash. It is usually the
	// original name, with .2, .3 and so on added when that name was taken.
	Name string
	// Path is the original path, as an absolute path. It is empty for an
	// orphan payload with no info record, whose origin is unknown.
	Path string
	// DeletedAt is the time recorded in the info file. It is the zero time
	// for an info file that does not record one and for an orphan payload
	// with no info record.
	DeletedAt time.Time
	// PayloadPath and InfoPath are the two halves of the entry. InfoPath is
	// empty for an orphan payload that has no info record.
	PayloadPath string
	InfoPath    string
}

// trashLocation is one trash directory and, for a top-directory trash, the
// mount point it belongs to. A topdir trash stores its original paths relative
// to the topdir; the home trash stores them absolute.
type trashLocation struct {
	root   string
	topdir string
}

// Trash moves path into the trash and returns its new location. Following the
// freedesktop.org spec, the payload goes to <trash>/files and a matching
// <trash>/info/<name>.trashinfo records the original path and deletion time.
//
// An entry on the same filesystem as the home trash goes there. Anything else
// goes to the top-directory trash for the filesystem it is on,
// <topdir>/.Trash-<uid>, so deleting from an external drive, a tmpfs or a
// share still keeps the file recoverable instead of refusing.
//
// A failure after the payload has moved — the record could not be written — is
// returned with the payload's new location, because the file is in the trash
// and the caller has to tell the user where it went.
func Trash(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(abs); err != nil {
		return "", err
	}

	loc, err := trashFor(abs)
	if err != nil {
		return "", err
	}

	dst, err := trashInto(loc, abs)
	if err == nil || !errors.Is(err, ErrCrossDeviceTrash) {
		return dst, err
	}

	// The device check is only a hint: it is unknown on platforms without
	// st_dev, and a home trash symlinked onto another filesystem moves the
	// real destination. The trash for the filesystem the entry is on is
	// still worth one attempt before giving up.
	top, terr := topDirFor(filepath.Dir(abs))
	if terr != nil {
		return "", err
	}
	alt := trashLocation{root: topdirTrashPath(top), topdir: top}
	if alt.root == loc.root {
		return "", err
	}
	if dst, aerr := trashInto(alt, abs); aerr == nil {
		return dst, nil
	} else if !errors.Is(aerr, ErrCrossDeviceTrash) {
		// The topdir trash was reached but refused for its own reason (an
		// unsafe directory, an unwritable mount): that is the useful error.
		return "", aerr
	}
	return "", err
}

// TrashDirFor reports which trash directory Trash would use for path. It
// creates nothing and moves nothing; it is what a caller uses to show, list or
// empty the trash an entry belongs to.
func TrashDirFor(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	loc, err := trashFor(abs)
	if err != nil {
		return "", err
	}
	return loc.root, nil
}

// trashFor chooses the trash for abs: the home trash when abs is on the same
// filesystem, the top-directory trash for the mount point otherwise.
func trashFor(abs string) (trashLocation, error) {
	home, err := TrashRoot()
	if err != nil {
		return trashLocation{}, err
	}
	fileDev, fileOK := deviceOfNearest(abs)
	homeDev, homeOK := deviceOfNearest(home)
	// When either device is unknown, the home trash is tried first and the
	// caller's cross-device retry takes over if the rename refuses.
	if !fileOK || !homeOK || fileDev == homeDev {
		return trashLocation{root: home}, nil
	}

	top, err := topDirFor(filepath.Dir(abs))
	if err != nil {
		return trashLocation{}, err
	}
	return trashLocation{root: topdirTrashPath(top), topdir: top}, nil
}

// topdirTrashPath is the spec's per-filesystem trash for this user.
func topdirTrashPath(topdir string) string {
	return filepath.Join(topdir, fmt.Sprintf(".Trash-%d", os.Getuid()))
}

// topDirFor returns the mount point of the filesystem path is on: the highest
// directory that still reports the same device as path. Walking the device
// number up the tree is what the spec calls finding the top directory, and it
// needs no mount table to be parsed. A bind mount or a loop device is
// therefore a top directory in its own right, which is what the rename needs.
func topDirFor(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	dev, ok := deviceID(info)
	if !ok {
		return "", fmt.Errorf("cannot determine the filesystem of %s", path)
	}

	dir := path
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, nil
		}
		parentInfo, err := os.Stat(parent)
		if err != nil {
			return "", err
		}
		parentDev, ok := deviceID(parentInfo)
		if !ok {
			return "", fmt.Errorf("cannot determine the filesystem of %s", parent)
		}
		if parentDev != dev {
			return dir, nil
		}
		dir = parent
	}
}

// deviceOfNearest returns the device path lives on, or the device of its
// nearest existing ancestor when path itself does not exist yet. Lstat is used
// rather than Stat so a symlink reports the filesystem holding the link, which
// is where a rename of the link happens.
func deviceOfNearest(path string) (uint64, bool) {
	for {
		info, err := os.Lstat(path)
		if err == nil {
			return deviceID(info)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, false
		}
		path = parent
	}
}

// trashInto creates the trash, reserves a name in it, and moves abs there. The
// info file exists before the payload moves, so a name that is taken is always
// detected rather than replaced.
//
// The trash directories are pinned as descriptors opened without following
// symlinks (see openSubdirNoFollow) once prepare has created and checked
// them, and the reservation, the payload check and the payload rename all
// work relative to those descriptors — so a swap of the trash root, files/
// or info/ after prepare cannot redirect a deletion into the link target.
//
// The record is written into the reserved file after the rename. A rename that
// has already happened must be reported with the payload's new location even
// when the record cannot be written: the file is in the trash and the user has
// to be told where. The reservation does not depend on the write, so a failed
// write cannot reopen the name to a second trasher while the payload moves.
func trashInto(loc trashLocation, abs string) (string, error) {
	if err := loc.prepare(); err != nil {
		return "", err
	}
	rootFile, err := openDirNoFollow(loc.root)
	if err != nil {
		return "", err
	}
	defer rootFile.Close()
	filesFile, err := openTrashSubdir(rootFile, "files")
	if err != nil {
		return "", err
	}
	defer filesFile.Close()
	infoFile, err := openTrashSubdir(rootFile, "info")
	if err != nil {
		return "", err
	}
	defer infoFile.Close()

	when := time.Now()
	stored := loc.storedPath(abs)
	name := filepath.Base(abs)

	for attempt := 0; attempt < 10000; attempt++ {
		candidate := trashName(name, attempt)
		infoName := trashInfoName(candidate)
		infoPath := loc.infoPath(infoName)
		// A record name shortened to fit NAME_MAX no longer names the
		// payload. Record the payload candidate in the record itself so
		// ListTrash and Restore can still find it (see trashInfoName).
		recordPayload := ""
		if infoName != candidate+trashInfoSuffix {
			recordPayload = candidate
		}

		// Creating the info file takes the name. O_EXCL means exactly one
		// writer can hold it, whether the other writer is another window of
		// this app, a desktop file manager, or gio.
		reservedFd, err := unix.Openat(int(infoFile.Fd()), infoName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
		var reserved *os.File
		if err == nil {
			reserved = os.NewFile(uintptr(reservedFd), infoPath)
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		release := func() {
			if reserved != nil {
				reserved.Close()
				reserved = nil
			}
			_ = unix.Unlinkat(int(infoFile.Fd()), infoName, 0)
		}

		// A name taken by another trasher is a regular file, and the next
		// name is tried. A directory or a symlink there can never hold a
		// record: that is a damaged slot, and the payload is still stored
		// under the name (the payload check below protects it) so the caller
		// is told where the file went instead of it silently gaining a
		// suffix.
		damaged := err != nil
		if damaged {
			var st unix.Stat_t
			statErr := unix.Fstatat(int(infoFile.Fd()), infoName, &st, unix.AT_SYMLINK_NOFOLLOW)
			if errors.Is(statErr, os.ErrNotExist) {
				// The other writer gave the name back between the create
				// and this check; the next attempt may take it.
				continue
			}
			if statErr != nil {
				return "", statErr
			}
			if st.Mode&unix.S_IFMT == unix.S_IFREG {
				continue
			}
		}

		payload := loc.payloadPath(candidate)
		var payloadStat unix.Stat_t
		if ferr := unix.Fstatat(int(filesFile.Fd()), candidate, &payloadStat, unix.AT_SYMLINK_NOFOLLOW); ferr == nil {
			// A payload with no info file, left by an interrupted trash or
			// by a foreign tool, owns this name. Leave it alone and let the
			// reservation go, then try the next name.
			release()
			continue
		} else if !errors.Is(ferr, os.ErrNotExist) {
			release()
			return "", ferr
		}

		// A rename is atomic and never follows symlinks, so directory trees
		// move whole and links are stored rather than followed. It is a
		// no-replace rename into the pinned files directory: a payload name
		// created between the check above and here is refused (and the next
		// name tried) instead of replaced.
		if err := renameNoReplaceAt(unix.AT_FDCWD, abs, int(filesFile.Fd()), candidate); err != nil {
			release()
			if errors.Is(err, os.ErrExist) {
				continue
			}
			if isCrossDevice(err) {
				return "", fmt.Errorf("%w: %s", ErrCrossDeviceTrash, abs)
			}
			return "", err
		}

		if damaged {
			return payload, fmt.Errorf("cannot write %s: it is not a regular file", infoPath)
		}
		if err := writeTrashInfo(reserved, stored, recordPayload, when); err != nil {
			_ = unix.Unlinkat(int(infoFile.Fd()), infoName, 0)
			return payload, err
		}
		return payload, nil
	}
	return "", fmt.Errorf("could not reserve a name in %s for %s", loc.root, abs)
}

// trashName is the name to try at attempt i: the entry's own name first, then
// name.2.ext, name.3.ext and so on. The extension is kept so the payload stays
// recognisable in the trash.
func trashName(name string, attempt int) string {
	if attempt == 0 {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	return fmt.Sprintf("%s.%d%s", stem, attempt+1, ext)
}

// maxTrashNameBytes is the per-component name limit (POSIX NAME_MAX). A
// payload name may use all of it, but the info file name is the payload name
// plus ".trashinfo": a 246- to 255-byte name would need a record name longer
// than the filesystem allows, so Trash used to fail with ENAMETOOLONG and
// leave such files impossible to trash.
const maxTrashNameBytes = 255

// trashInfoSuffix is the spec's extension for the record file.
const trashInfoSuffix = ".trashinfo"

// trashInfoName is the name of the info record for a payload candidate.
//
// Short names keep the spec's <candidate>.trashinfo spelling exactly. A name
// that would overflow maxTrashNameBytes is shortened only for the record: a
// readable prefix of the candidate, a short hash of the full candidate, and
// ".trashinfo". The hash keeps two long names with the same prefix on
// distinct records and changes with the collision attempt's candidate, so the
// existing reservation and suffix logic still works. The payload itself keeps
// its name untouched — the user must get their file back under the name they
// deleted — and the record carries the payload name (see trashInfoTextFor).
func trashInfoName(candidate string) string {
	full := candidate + trashInfoSuffix
	if len(full) <= maxTrashNameBytes {
		return full
	}
	sum := sha256.Sum256([]byte(candidate))
	// '-' + 16 hex digits + ".trashinfo" is 27 bytes; the prefix gets at
	// most the remaining 228. The hash is of the full candidate, not of the
	// truncated prefix.
	suffix := fmt.Sprintf("-%x%s", sum[:8], trashInfoSuffix)
	prefix := candidate[:maxTrashNameBytes-len(suffix)]
	// Avoid splitting a multi-byte rune; a shortened name still appears in
	// listings and error messages.
	for len(prefix) > 0 && !utf8.ValidString(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	return prefix + suffix
}

// prepare creates the trash's directories and checks them, whichever trash
// it is. A trash directory that is a symlink, belongs to somebody else, or
// is group- or world-writable must not receive the file: the home trash
// gets exactly the checks the top-directory trash gets, because a
// symlinked $XDG_DATA_HOME/Trash otherwise sends deleted files — and their
// records — into the link's target while reporting success.
// openTrashSubdir opens a trash subdirectory of an opened trash root,
// naming a refusal the way checkTrashDir does: a symlink or a non-directory
// in a subdirectory's place is an unsafe trash, not a bare errno.
func openTrashSubdir(rootFile *os.File, sub string) (*os.File, error) {
	f, err := openSubdirNoFollow(rootFile, sub)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
		return nil, fmt.Errorf("%w: %s is not a trusted directory", ErrUnsafeTrash, sub)
	}
	return f, err
}

func (t trashLocation) prepare() error {
	if t.topdir == "" {
		if err := os.MkdirAll(t.root, 0o700); err != nil {
			return err
		}
		info, err := os.Lstat(t.root)
		if err != nil {
			return err
		}
		if err := checkTrashDir(t.root, info); err != nil {
			return err
		}
	} else if err := ensureTopdirTrash(t.root); err != nil {
		return err
	}
	for _, sub := range []string{"files", "info"} {
		if err := ensureTrashSubdir(filepath.Join(t.root, sub)); err != nil {
			return err
		}
	}
	return nil
}

func (t trashLocation) payloadPath(name string) string {
	return filepath.Join(t.root, "files", name)
}

func (t trashLocation) infoPath(infoName string) string {
	return filepath.Join(t.root, "info", infoName)
}

// storedPath is what the info file records. The home trash stores an absolute
// path; a topdir trash stores a path relative to its topdir, as the spec
// requires. A path that cannot be made relative falls back to absolute, which
// Restore accepts.
func (t trashLocation) storedPath(abs string) string {
	if t.topdir == "" {
		return abs
	}
	if rel, ok := relativeWithin(t.topdir, abs); ok {
		return rel
	}
	return abs
}

// writeTrashInfo writes the record into the info file reserved for it and
// closes the file.
func writeTrashInfo(f *os.File, original, payload string, when time.Time) error {
	if _, err := f.WriteString(trashInfoTextFor(original, payload, when)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// trashInfoText renders the [Trash Info] record. The path is percent-encoded
// and '/' stays literal.
func trashInfoText(original string, when time.Time) string {
	return trashInfoTextFor(original, "", when)
}

// trashInfoTextFor renders the [Trash Info] record, with an extra Payload
// line when payload is non-empty.
//
// The freedesktop record specifies only Path and DeletionDate. Payload is
// written only when the record file name had to be shortened and therefore no
// longer equals the payload name inside files/; short names keep the exact
// file spelling and record contents they had before, and a reader falling
// back to the record file name still finds their payload. A foreign reader
// ignores the unknown key.
func trashInfoTextFor(original, payload string, when time.Time) string {
	var b strings.Builder
	b.WriteString("[Trash Info]\n")
	b.WriteString("Path=" + escapeTrashPath(original) + "\n")
	if payload != "" {
		b.WriteString("Payload=" + escapeTrashPath(payload) + "\n")
	}
	b.WriteString("DeletionDate=" + when.Format("2006-01-02T15:04:05") + "\n")
	return b.String()
}

// ensureTopdirTrash makes sure root exists and is a directory this user may
// write into, creating it 0700 when it is missing.
func ensureTopdirTrash(root string) error {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		// Mkdir rather than MkdirAll: the last component is the trash, and
		// its parent is a mount point that must already be there. A racing
		// creator is not an error; the result is checked like any other
		// existing directory.
		if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = os.Lstat(root)
	}
	if err != nil {
		return err
	}
	return checkTrashDir(root, info)
}

// checkTrashDir refuses a trash directory that is not a directory owned by
// this user, and never accepts a symlink: a link on a shared mount can point
// anywhere, and the file would be moved through it. A group- or
// world-writable trash directory is refused too: anybody who can write
// there can swap its records and payloads, and the trash's records are
// exactly as writable as the trash itself.
func checkTrashDir(path string, info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink", ErrUnsafeTrash, path)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrUnsafeTrash, path)
	}
	owner, ok := fileOwner(info)
	if !ok {
		return fmt.Errorf("%w: cannot determine the owner of %s", ErrUnsafeTrash, path)
	}
	if owner != os.Getuid() {
		return fmt.Errorf("%w: %s is owned by uid %d, not %d", ErrUnsafeTrash, path, owner, os.Getuid())
	}
	if perm := info.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("%w: %s is group- or world-writable (%04o)", ErrUnsafeTrash, path, perm)
	}
	return nil
}

// ensureTrashSubdir creates files/ or info/ inside a checked trash root, and
// checks the result exactly as the root is checked: a subdirectory that is
// a symlink, foreign-owned, or group/world-writable is a hole in the trash
// the same way a bad root is.
func ensureTrashSubdir(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	return checkTrashDir(path, info)
}

func fileOwner(info os.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// Restore moves a trashed entry back to the path recorded in its info file and
// removes the info file. It returns the restored path.
//
// The payload is found next to the info file — by the name its record
// carries when the record file name had to be shortened, otherwise by the
// record file name itself — and the original path is read from the record:
// absolute for the home trash, relative to the topdir for a topdir trash.
// The info file and both trash directories are taken through descriptors
// opened without following symlinks, the info file must be a regular file
// this user owns, and the entry name must be a single plain component: the
// trash's records are as writable as the trash itself, and a crafted record
// (an info file named "...trashinfo", whose payload name is "..") must never
// move the trash root or land a payload outside files/. A payload name
// carried in the record gets the same plain-component check.
// A missing parent directory is created. Nothing that already exists is
// replaced: the rename refuses a taken destination atomically, so a path
// taken again since the entry was trashed is an error and the entry stays
// in the trash.
func Restore(trashinfoPath string) (string, error) {
	infoDir := filepath.Dir(trashinfoPath)
	if filepath.Base(infoDir) != "info" {
		return "", fmt.Errorf("restore: %s is not in a trash info directory", trashinfoPath)
	}
	base := filepath.Base(trashinfoPath)
	if !strings.HasSuffix(base, trashInfoSuffix) || base == trashInfoSuffix {
		return "", fmt.Errorf("restore: %s is not a trash info file", trashinfoPath)
	}
	root := filepath.Dir(infoDir)
	entryName := strings.TrimSuffix(base, trashInfoSuffix)
	if !safeTrashEntryName(entryName) {
		return "", fmt.Errorf("restore: unsafe trash entry name %q", entryName)
	}

	// Pin both directories before trusting anything inside them: a swapped
	// files/ or info/ symlink would otherwise redirect the payload source,
	// the record, or the record's removal somewhere else entirely.
	// The trash root itself is checked and pinned first, then info/ and
	// files/ are opened relative to it: opening the two subdirectories by
	// path separately would let the root be swapped between the opens, so
	// the record came from one trash and the payload from another.
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if err := checkTrashDir(root, rootInfo); err != nil {
		return "", err
	}
	rootFile, err := openDirNoFollow(root)
	if err != nil {
		return "", err
	}
	defer rootFile.Close()
	infoDirFile, err := openTrashSubdir(rootFile, "info")
	if err != nil {
		return "", err
	}
	defer infoDirFile.Close()
	filesDirFile, err := openTrashSubdir(rootFile, "files")
	if err != nil {
		return "", err
	}
	defer filesDirFile.Close()

	original, recordPayload, _, err := readTrashInfoAt(infoDirFile, base)
	if err != nil {
		return "", err
	}
	target, err := originalPath(root, original)
	if err != nil {
		return "", err
	}

	// Short record names are the payload name; a record whose name was
	// shortened carries the payload's real name in its Payload line. Both
	// come from user-writable files, so the chosen name gets the same
	// single-component check as the record file name above.
	payloadName := entryName
	if recordPayload != "" {
		payloadName = recordPayload
		if !safeTrashEntryName(payloadName) {
			return "", fmt.Errorf("restore: unsafe trash entry name %q", payloadName)
		}
	}

	var payloadStat unix.Stat_t
	if err := unix.Fstatat(int(filesDirFile.Fd()), payloadName, &payloadStat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", fmt.Errorf("restore %s: payload missing: %w", payloadName, err)
	}
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("restore %s: %s already exists", payloadName, target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	// From the opened files directory, refusing a taken destination: the
	// payload taken is the direct child named above, wherever the files
	// path points by name now.
	if err := renameNoReplaceAt(int(filesDirFile.Fd()), payloadName, unix.AT_FDCWD, target); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("restore %s: %s already exists", payloadName, target)
		}
		if isCrossDevice(err) {
			return "", fmt.Errorf("%w: %s", ErrCrossDeviceTrash, target)
		}
		return "", err
	}
	// The payload is back where it belongs; only now is the record no longer
	// needed. If removing it fails the entry was restored all the same, so
	// the path is returned alongside the error.
	if err := unix.Unlinkat(int(infoDirFile.Fd()), base, 0); err != nil {
		return target, err
	}
	return target, nil
}

// trashInfoLimit caps how much of an info file a restore reads. A record is
// a path and a date; a megabyte is generous, and an uncapped read would let
// a planted multi-gigabyte info file spend the machine's memory.
const trashInfoLimit = 1 << 20

// readTrashInfoAt reads the named info file inside an opened info directory,
// refusing anything that is not a regular file this user owns. It opens
// without following a final symlink, so a link planted at the info file —
// pointing the record at some other file the Path would then be read from —
// is refused rather than read through.
func readTrashInfoAt(dir *os.File, name string) (original, payload string, deleted time.Time, err error) {
	// O_NONBLOCK keeps a FIFO planted at the info path from blocking the
	// open forever; the regular-file check on the opened file refuses it
	// (see openSourceNonBlocking for the pattern). A regular file's reads
	// are unaffected by the flag.
	fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return "", "", time.Time{}, fmt.Errorf("%w: %s is a symlink", ErrUnsafeTrash, name)
		}
		return "", "", time.Time{}, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", "", time.Time{}, err
	}
	if !info.Mode().IsRegular() {
		return "", "", time.Time{}, fmt.Errorf("%w: %s is not a regular file", ErrUnsafeTrash, name)
	}
	owner, ok := fileOwner(info)
	if !ok || owner != os.Getuid() {
		return "", "", time.Time{}, fmt.Errorf("%w: %s is not owned by uid %d", ErrUnsafeTrash, name, os.Getuid())
	}
	data, err := io.ReadAll(io.LimitReader(f, trashInfoLimit+1))
	if err != nil {
		return "", "", time.Time{}, err
	}
	if len(data) > trashInfoLimit {
		return "", "", time.Time{}, fmt.Errorf("%w: %s exceeds the %d-byte limit", ErrUnsafeTrash, name, trashInfoLimit)
	}
	return parseTrashInfo(data, name)
}

// EmptyTrash removes everything from the home trash. The trash directory
// itself is left in place, so the next trash does not have to recreate it.
func EmptyTrash() error {
	root, err := TrashRoot()
	if err != nil {
		return err
	}
	return EmptyTrashAt(root)
}

// EmptyTrashAt removes every payload and every info file from the trash rooted
// at root: the home trash, or the .Trash-<uid> of a topdir. The directory
// itself is left in place.
//
// The root is checked and pinned first (see checkTrashDir and
// openSubdirNoFollow): emptying a symlinked or foreign-owned trash would
// delete through the link. Entries are removed relative to the opened
// directories, never by joined path, and a symlink entry is removed as a
// link — the walk never follows one.
func EmptyTrashAt(root string) error {
	rootInfo, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := checkTrashDir(root, rootInfo); err != nil {
		return err
	}
	rootFile, err := openDirNoFollow(root)
	if err != nil {
		return err
	}
	defer rootFile.Close()
	for _, sub := range []string{"files", "info"} {
		dirFile, err := openTrashSubdir(rootFile, sub)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		err = removeDirEntries(dirFile)
		dirFile.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// removeDirEntries removes every entry inside an opened directory, relative
// to its descriptor, in batches so the listing itself stays bounded.
func removeDirEntries(dir *os.File) error {
	return forEachDirEntry(dir, func(entry os.DirEntry) error {
		return removeEntryAt(int(dir.Fd()), entry.Name())
	})
}

// removeEntryAt removes one entry inside dirFd: a directory is emptied
// through its own descriptor and then removed as a directory, anything else
// (a regular file or a symlink, removed as a link) is unlinked.
func removeEntryAt(dirFd int, name string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dirFd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		fd, err := unix.Openat(dirFd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		sub := os.NewFile(uintptr(fd), name)
		err = removeDirEntries(sub)
		sub.Close()
		if err != nil {
			return err
		}
		return unix.Unlinkat(dirFd, name, unix.AT_REMOVEDIR)
	}
	return unix.Unlinkat(dirFd, name, 0)
}

// forEachDirEntry calls fn for each entry in dir, reading the directory in
// batches so a huge directory is not materialised whole to be walked.
func forEachDirEntry(dir *os.File, fn func(os.DirEntry) error) error {
	for {
		batch, err := dir.ReadDir(1024)
		for _, entry := range batch {
			if ferr := fn(entry); ferr != nil {
				return ferr
			}
		}
		if errors.Is(err, io.EOF) || len(batch) == 0 {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// ListTrash lists what is in the home trash, newest first.
func ListTrash() ([]TrashEntry, error) {
	root, err := TrashRoot()
	if err != nil {
		return nil, err
	}
	return ListTrashAt(root)
}

// ListTrashAt lists the entries in the trash rooted at root, newest first.
// A recorded entry is listed when its info file parses and its payload is
// still there (when files/ can be opened safely enough to tell); damaged or
// foreign info files are skipped rather than reported as something Restore
// would fail on. A payload with no info record — left by a crash between
// moving it and writing its record — is surfaced with empty Path and zero
// DeletedAt (origin unknown) so it is visible and EmptyTrash can remove it;
// listing never attempts to restore one. A trash that does not exist lists as
// empty.
//
// The root is checked and pinned first, as in EmptyTrashAt: a symlinked or
// foreign-owned trash root is refused outright rather than listed through.
func ListTrashAt(root string) ([]TrashEntry, error) {
	rootInfo, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := checkTrashDir(root, rootInfo); err != nil {
		return nil, err
	}
	rootFile, err := openDirNoFollow(root)
	if err != nil {
		return nil, err
	}
	defer rootFile.Close()
	infoFile, infoErr := openTrashSubdir(rootFile, "info")
	if infoErr != nil && !errors.Is(infoErr, os.ErrNotExist) {
		return nil, infoErr
	}
	if infoFile != nil {
		defer infoFile.Close()
	}
	// A files/ that cannot be opened safely (missing, symlinked, not a
	// directory) makes payload existence unverifiable, not the listing
	// itself an error: entries are still listed from their records, and
	// Restore/EmptyTrash refuse the trash outright when they reach it. The
	// quit flow relies on this — it asks about emptying, then reports the
	// refusal — so listing must not hard-fail on the subdir.
	filesFile, err := openTrashSubdir(rootFile, "files")
	if err != nil {
		filesFile = nil
	}
	if filesFile != nil {
		defer filesFile.Close()
	}
	if infoFile == nil && filesFile == nil {
		return nil, nil
	}

	var entries []os.DirEntry
	if infoFile != nil {
		err = forEachDirEntry(infoFile, func(entry os.DirEntry) error {
			entries = append(entries, entry)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	list := make([]TrashEntry, 0, len(entries))
	claimed := make(map[string]bool, len(entries))
	for _, entry := range entries {
		// Trash writes regular info files, so anything else is either not an
		// entry or not ours to read through.
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), trashInfoSuffix) {
			continue
		}
		original, recordPayload, deleted, err := readTrashInfoAt(infoFile, entry.Name())
		if err != nil {
			continue
		}
		path, err := originalPath(root, original)
		if err != nil {
			continue
		}
		// Short records name the payload by the record file name; shortened
		// records carry the payload name in the record. The payload path is
		// therefore taken from the record contents when present, not from
		// the record file name.
		name := strings.TrimSuffix(entry.Name(), trashInfoSuffix)
		if recordPayload != "" {
			name = recordPayload
		}
		if !safeTrashEntryName(name) {
			continue
		}
		claimed[name] = true
		if filesFile != nil {
			var st unix.Stat_t
			if err := unix.Fstatat(int(filesFile.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				continue
			}
		}
		list = append(list, TrashEntry{
			Name:        name,
			Path:        path,
			DeletedAt:   deleted,
			PayloadPath: filepath.Join(root, "files", name),
			InfoPath:    filepath.Join(root, "info", entry.Name()),
		})
	}

	// A payload with no record at all is an orphan: a crash between moving
	// the payload into files/ and writing its info file leaves it invisible
	// to a records-only listing. Report it with its payload name and an
	// empty Path so the trash count includes it and EmptyTrash removes it;
	// there is no record for Restore to use, so no restore is attempted from
	// listing.
	if filesFile != nil {
		var payloads []os.DirEntry
		if err := forEachDirEntry(filesFile, func(entry os.DirEntry) error {
			payloads = append(payloads, entry)
			return nil
		}); err != nil {
			return nil, err
		}
		for _, entry := range payloads {
			name := entry.Name()
			if !safeTrashEntryName(name) || claimed[name] {
				continue
			}
			list = append(list, TrashEntry{
				Name:        name,
				PayloadPath: filepath.Join(root, "files", name),
			})
		}
	}

	// Newest first, and stable so entries deleted in the same second keep the
	// directory order instead of shuffling between calls.
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].DeletedAt.IsZero() != list[j].DeletedAt.IsZero() {
			return !list[i].DeletedAt.IsZero()
		}
		return list[i].DeletedAt.After(list[j].DeletedAt)
	})
	return list, nil
}

// parseTrashInfo parses the Path, optional Payload and DeletionDate out of
// info file bytes. infoPath names the file in errors. Payload is empty for
// records that do not carry one, whose payload name is the record file name.
func parseTrashInfo(data []byte, infoPath string) (original, payload string, deleted time.Time, err error) {
	var (
		raw        string
		rawPayload string
		foundPath  bool
	)
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !ok {
			continue
		}
		switch key {
		case "Path":
			raw = value
			foundPath = true
		case "Payload":
			rawPayload = value
		case "DeletionDate":
			// The format carries no zone: it is the local time of the
			// deletion, which is how Trash writes it, so it is read back in
			// the local zone rather than as UTC.
			if when, perr := time.ParseInLocation("2006-01-02T15:04:05", value, time.Local); perr == nil {
				deleted = when
			}
		}
	}
	if !foundPath {
		return "", "", time.Time{}, fmt.Errorf("%s: no Path in trash info", infoPath)
	}

	path, err := unescapeTrashPath(raw)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("%s: %w", infoPath, err)
	}
	if rawPayload != "" {
		payload, err = unescapeTrashPath(rawPayload)
		if err != nil {
			return "", "", time.Time{}, fmt.Errorf("%s: %w", infoPath, err)
		}
	}
	return path, payload, deleted, nil
}

// safeTrashEntryName reports whether name is a single plain component inside
// files/: not empty, not "." or "..", and without a separator. The trash's
// records are as writable as the trash itself, so a name taken from one must
// not be able to move a payload outside files/ or move the trash root.
func safeTrashEntryName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsRune(name, filepath.Separator) &&
		!strings.ContainsRune(name, '/')
}

// originalPath turns the Path from an info file into the absolute path the
// entry came from. The trash root's name says which kind of trash it is: a
// .Trash-<uid> belongs to a topdir and stores paths relative to the directory
// above it; the home trash stores absolute paths.
//
// gio falls back to an absolute path when a path cannot be made relative even
// in a topdir trash, so an absolute path there is accepted as long as it stays
// inside the topdir the trash belongs to.
func originalPath(root, stored string) (string, error) {
	if stored == "" {
		return "", fmt.Errorf("trash info has an empty Path")
	}
	topdir, isTopdir := topdirOf(root)
	if !isTopdir {
		if !filepath.IsAbs(stored) {
			return "", fmt.Errorf("trash info path %q is not absolute", stored)
		}
		target := filepath.Clean(stored)
		if target == "/" {
			return "", fmt.Errorf("trash info path %q is the filesystem root", stored)
		}
		return target, nil
	}

	if filepath.IsAbs(stored) {
		if !within(topdir, stored) {
			return "", fmt.Errorf("trash info path %q is outside %s", stored, topdir)
		}
		target := filepath.Clean(stored)
		if target == "/" {
			return "", fmt.Errorf("trash info path %q is the filesystem root", stored)
		}
		return target, nil
	}

	target := filepath.Join(topdir, stored)
	if !within(topdir, target) {
		return "", fmt.Errorf("trash info path %q escapes %s", stored, topdir)
	}
	if target == "/" {
		return "", fmt.Errorf("trash info path %q is the filesystem root", stored)
	}
	return target, nil
}

// topdirOf reports the mount point a trash root belongs to, when it is named
// the way the spec names a topdir trash.
func topdirOf(root string) (string, bool) {
	base := filepath.Base(root)
	if !strings.HasPrefix(base, ".Trash-") {
		return "", false
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(base, ".Trash-")); err != nil {
		return "", false
	}
	return filepath.Dir(root), true
}

// within reports whether path is base or below it.
func within(base, path string) bool {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// relativeWithin returns path relative to base when it is below base.
func relativeWithin(base, path string) (string, bool) {
	if !within(base, path) {
		return "", false
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == "." {
		return "", false
	}
	return rel, true
}

// uniqueTrashPath picks a free name in dir, appending .2, .3 and so on.
//
// Looking is not reserving, so Trash no longer uses this: the info file is
// created exclusively instead. It remains because the naming rule it encodes
// is the one the reservation follows.
func uniqueTrashPath(dir, name string) (string, error) {
	candidate := filepath.Join(dir, name)
	if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate, nil
	}

	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; i < 10000; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s.%d%s", stem, i, ext))
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("could not find a free trash name for %s", name)
}

// escapeTrashPath percent-encodes the characters the spec reserves. The
// trashinfo spec explicitly requires '/' to stay literal, so segments are
// escaped individually and rejoined; url.PathEscape on the whole path would
// produce %2F and desktop tools then fail to read the entry.
func escapeTrashPath(p string) string {
	segments := strings.Split(p, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

// unescapeTrashPath is the inverse of escapeTrashPath. PathUnescape is used
// rather than QueryUnescape so a '+' stays a plus and not a space.
func unescapeTrashPath(p string) (string, error) {
	segments := strings.Split(p, "/")
	for i, seg := range segments {
		decoded, err := url.PathUnescape(seg)
		if err != nil {
			return "", err
		}
		segments[i] = decoded
	}
	return strings.Join(segments, "/"), nil
}
