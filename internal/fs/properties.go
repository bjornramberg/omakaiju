package fs

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Properties is the raw metadata of one filesystem entry, gathered with
// Lstat so a symlink describes the link itself rather than its target.
//
// The struct carries the values without presentation: the app decides how to
// label and format them, and the filesystem layer stays free of terminal
// concerns.
type PropertyInfo struct {
	Name string
	Path string

	IsDir     bool
	IsLink    bool
	IsRegular bool
	IsOther   bool

	Size int64

	// Mode is the raw mode. ModeString is os.FileMode.String() (the ls-style
	// type and permission string), and ModeOctal is the permissions with the
	// setuid/setgid/sticky digit when one is set ("644", "4755").
	Mode       os.FileMode
	ModeString string
	ModeOctal  string

	// Owner and Group are the account names when the id resolves, and the
	// numeric id as text otherwise. UID and GID are always the raw ids.
	Owner string
	Group string
	UID   uint32
	GID   uint32

	Inode  uint64
	Device uint64
	Nlink  uint64

	ModTime    time.Time
	ChangeTime time.Time
	AccessTime time.Time

	// LinkTarget is the stored target of a symlink, and empty otherwise.
	LinkTarget string

	// DirEntries is the entry count of a directory. DirEntriesKnown is false
	// when the path is not a directory or the listing could not be read; the
	// caller omits the line in that case. DirEntriesTruncated reports that the
	// count stopped at the listing cap.
	DirEntries          int
	DirEntriesKnown     bool
	DirEntriesTruncated bool
}

// OctalMode renders a mode as octal permission digits, including the
// setuid/setgid/sticky digit only when one of those bits is set. That matches
// how `stat -c %a` and chmod prompts spell modes: "644" for an ordinary file,
// "4755" for a setuid program.
func OctalMode(mode os.FileMode) string {
	perm := mode.Perm()
	special := 0
	if mode&os.ModeSetuid != 0 {
		special |= 4
	}
	if mode&os.ModeSetgid != 0 {
		special |= 2
	}
	if mode&os.ModeSticky != 0 {
		special |= 1
	}
	if special != 0 {
		return fmt.Sprintf("%d%03o", special, uint32(perm))
	}
	return fmt.Sprintf("%03o", uint32(perm))
}

// Properties gathers the metadata of path without following a final symlink.
func Properties(path string) (PropertyInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return PropertyInfo{}, err
	}

	mode := info.Mode()
	isLink := mode&os.ModeSymlink != 0
	isDir := info.IsDir()
	isRegular := mode.IsRegular()
	p := PropertyInfo{
		Name:       filepath.Base(path),
		Path:       path,
		IsDir:      isDir,
		IsLink:     isLink,
		IsRegular:  isRegular,
		IsOther:    !isDir && !isLink && !isRegular,
		Size:       info.Size(),
		Mode:       mode,
		ModeString: mode.String(),
		ModeOctal:  OctalMode(mode),
		ModTime:    info.ModTime(),
	}

	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		p.UID = st.Uid
		p.GID = st.Gid
		p.Inode = st.Ino
		p.Device = uint64(st.Dev)
		p.Nlink = uint64(st.Nlink)
		p.Owner = lookupUserName(st.Uid)
		p.Group = lookupGroupName(st.Gid)
		p.ModTime = timeFromTimespec(st.Mtim)
		p.ChangeTime = timeFromTimespec(st.Ctim)
		p.AccessTime = timeFromTimespec(st.Atim)
	} else {
		p.Owner = "?"
		p.Group = "?"
	}

	if isLink {
		if target, err := os.Readlink(path); err == nil {
			p.LinkTarget = target
		}
	}
	if isDir {
		if count, truncated, err := CountDirEntries(path); err == nil {
			p.DirEntries = count
			p.DirEntriesKnown = true
			p.DirEntriesTruncated = truncated
		}
	}

	return p, nil
}

func timeFromTimespec(ts syscall.Timespec) time.Time {
	sec, nsec := ts.Unix()
	return time.Unix(sec, nsec)
}

func lookupUserName(uid uint32) string {
	id := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(id); err == nil && u.Username != "" {
		return u.Username
	}
	return id
}

func lookupGroupName(gid uint32) string {
	id := strconv.FormatUint(uint64(gid), 10)
	if g, err := user.LookupGroupId(id); err == nil && g.Name != "" {
		return g.Name
	}
	return id
}

// Chmod changes the permission bits of path.
//
// A symlink is refused rather than followed: chmod through a link changes the
// target's mode, which is surprising for a command aimed at the link's name,
// and the caller can tell the user to change the target instead. The refusal
// names the link.
func Chmod(path string, mode os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("chmod: %s is a symlink; chmod its target instead", path)
	}
	return os.Chmod(path, mode)
}

// CreateSymlink creates a symbolic link at newname pointing at oldname.
//
// An existing destination is refused rather than replaced: the link is a new
// entry, and silently replacing a file or another link with it would destroy
// what was there. The check is made with Lstat so a dangling symlink counts as
// an existing destination too; os.Symlink's own exclusive create closes the
// race between the check and the creation.
func CreateSymlink(oldname, newname string) error {
	if _, err := os.Lstat(newname); err == nil {
		return fmt.Errorf("symlink: %s already exists", newname)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Symlink(oldname, newname); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("symlink: %s already exists", newname)
		}
		return err
	}
	return nil
}
