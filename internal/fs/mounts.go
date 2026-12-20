package fs

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// mountsFile is the kernel's mount table. It is a variable so tests can point
// Mounts at a fixture instead of the host's mounts.
var mountsFile = "/proc/mounts"

// Mount is one entry in the mount table.
type Mount struct {
	Mountpoint string
	Fstype     string
	ReadOnly   bool
}

// Mounts reads the mount table and returns its entries in first-seen order.
//
// A mount point listed more than once — a stacked mount, or a bind mount over
// an existing directory — keeps the last entry's data but the position it
// first appeared in: the later mount is the one visible at that path, while
// the order still reflects where the path was first encountered. Malformed
// lines are skipped rather than failing the whole table.
func Mounts() ([]Mount, error) {
	data, err := os.ReadFile(mountsFile)
	if err != nil {
		return nil, err
	}

	var mounts []Mount
	index := make(map[string]int)
	for _, line := range strings.Split(string(data), "\n") {
		// The format is: device mountpoint fstype options dump pass. A
		// mount point is an absolute path, which rejects stray prose lines
		// that happen to have enough words.
		fields := strings.Fields(line)
		if len(fields) < 6 || !strings.HasPrefix(fields[1], "/") {
			continue
		}
		mountpoint := unescapeMountPath(fields[1])
		m := Mount{
			Mountpoint: mountpoint,
			Fstype:     fields[2],
			ReadOnly:   hasMountOption(fields[3], "ro"),
		}
		if i, ok := index[mountpoint]; ok {
			mounts[i] = m
			continue
		}
		index[mountpoint] = len(mounts)
		mounts = append(mounts, m)
	}
	return mounts, nil
}

// hasMountOption reports whether the comma-separated mount options contain
// want as a whole option, so "errors=remount-ro" does not count as "ro".
func hasMountOption(opts, want string) bool {
	for _, opt := range strings.Split(opts, ",") {
		if opt == want {
			return true
		}
	}
	return false
}

// unescapeMountPath decodes the octal escapes the kernel uses for whitespace
// and backslash in a mount point, such as \040 for a space.
func unescapeMountPath(path string) string {
	if !strings.ContainsRune(path, '\\') {
		return path
	}
	var b strings.Builder
	b.Grow(len(path))
	for i := 0; i < len(path); i++ {
		if path[i] == '\\' && i+3 < len(path) {
			if v, ok := parseOctalByte(path[i+1 : i+4]); ok {
				b.WriteByte(v)
				i += 3
				continue
			}
		}
		b.WriteByte(path[i])
	}
	return b.String()
}

// parseOctalByte parses exactly three octal digits into a byte.
func parseOctalByte(s string) (byte, bool) {
	var v int
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '7' {
			return 0, false
		}
		v = v*8 + int(s[i]-'0')
	}
	if v > 0xff {
		return 0, false
	}
	return byte(v), true
}

// TrashRoots discovers the per-filesystem trashes this user may use: for each
// mount point, <mountpoint>/.Trash-<uid> (the spec's top-directory trash) and
// <mountpoint>/.Trash/<uid> (the per-user subdirectory of a shared trash).
//
// A candidate counts only when it passes the same checks Trash and
// EmptyTrashAt apply to a trash root (see checkTrashDir): a real directory
// owned by this user, not group- or world-writable, and never a symlink.
// Missing or unsafe candidates are skipped, and an error touching one
// candidate never fails the rest. Only a failure to read the mount table is
// returned. The home trash is not included: callers already know it from
// TrashRoot.
func TrashRoots() ([]string, error) {
	mounts, err := Mounts()
	if err != nil {
		return nil, err
	}

	uid := os.Getuid()
	uidText := strconv.Itoa(uid)
	seen := make(map[string]bool)
	var roots []string
	for _, m := range mounts {
		candidates := []string{
			filepath.Join(m.Mountpoint, fmt.Sprintf(".Trash-%d", uid)),
			filepath.Join(m.Mountpoint, ".Trash", uidText),
		}
		for _, candidate := range candidates {
			if seen[candidate] {
				continue
			}
			info, err := os.Lstat(candidate)
			if err != nil {
				continue
			}
			if err := checkTrashDir(candidate, info); err != nil {
				continue
			}
			seen[candidate] = true
			roots = append(roots, candidate)
		}
	}
	return roots, nil
}

// TrashCollection is the listing for one discovered trash root. Err is set
// when that root could not be listed; Entries is nil in that case.
type TrashCollection struct {
	Root    string
	Entries []TrashEntry
	Err     error
}

// ListAllTrashes lists every trash discovered by TrashRoots, in discovery
// order. A root that cannot be listed records its error in that root's Err
// instead of aborting the whole listing. The home trash is not included: the
// caller merges it in from TrashRoot and ListTrashAt.
//
// Only a failure to read the mount table is returned as an error.
func ListAllTrashes() ([]TrashCollection, error) {
	roots, err := TrashRoots()
	if err != nil {
		return nil, err
	}
	collections := make([]TrashCollection, 0, len(roots))
	for _, root := range roots {
		entries, err := ListTrashAt(root)
		if err != nil {
			collections = append(collections, TrashCollection{Root: root, Err: err})
			continue
		}
		collections = append(collections, TrashCollection{Root: root, Entries: entries})
	}
	return collections, nil
}

// TrashEmptyResult reports the outcome of emptying one discovered trash root.
type TrashEmptyResult struct {
	Root string
	Err  error
}

// EmptyAllTrashes empties every trash discovered by TrashRoots, in discovery
// order. A root that cannot be emptied records its error in that root's Err
// and the remaining roots are still emptied. The home trash is not included:
// the caller empties it with TrashRoot and EmptyTrashAt.
//
// Only a failure to read the mount table is returned as an error.
func EmptyAllTrashes() ([]TrashEmptyResult, error) {
	roots, err := TrashRoots()
	if err != nil {
		return nil, err
	}
	results := make([]TrashEmptyResult, 0, len(roots))
	for _, root := range roots {
		results = append(results, TrashEmptyResult{Root: root, Err: EmptyTrashAt(root)})
	}
	return results, nil
}
