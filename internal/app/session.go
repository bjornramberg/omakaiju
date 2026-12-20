package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"
)

// sessionState is what survives between runs: the directories the two panes
// show, which pane has focus, each pane's sort mode, and whether dotfiles are
// hidden. The displayed (committed) paths are saved, never a navigation still
// in flight.
type sessionState struct {
	ActivePane   int       `json:"active_pane"`
	PaneDirs     [2]string `json:"pane_dirs"`
	LeftSort     string    `json:"left_sort,omitempty"`
	RightSort    string    `json:"right_sort,omitempty"`
	HideDotfiles bool      `json:"hide_dotfiles"`
}

// LoadSession reads a saved session. It never fails the caller: a missing file,
// invalid JSON, or an out-of-range pane or sort falls back to the zero state
// field by field, and a pane directory that is not an existing absolute
// directory is dropped so the model keeps its default for that pane. The
// boolean reports whether a well-formed session was read at all.
func LoadSession(path string) (sessionState, bool) {
	if path == "" {
		return sessionState{}, false
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return sessionState{}, false
	}
	var st sessionState
	if err := json.Unmarshal(data, &st); err != nil {
		return sessionState{}, false
	}
	if st.ActivePane != 0 && st.ActivePane != 1 {
		st.ActivePane = 0
	}
	for i, dir := range st.PaneDirs {
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			st.PaneDirs[i] = ""
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			st.PaneDirs[i] = ""
			continue
		}
		st.PaneDirs[i] = filepath.Clean(dir)
	}
	st.LeftSort = sortModeKey(parseSortMode(st.LeftSort))
	st.RightSort = sortModeKey(parseSortMode(st.RightSort))
	return st, true
}

// SaveSession writes the session state atomically: a temporary file in the
// same directory is written, given 0644 permissions and renamed over the
// destination, so an interrupted save cannot leave a truncated session behind.
func SaveSession(path string, st sessionState) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("session dir: %w", err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("session encode: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return fmt.Errorf("session temp: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("session mode: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("session write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("session close: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("session rename: %w", err)
	}
	cleanup = false
	return nil
}

// SessionState collects what SaveSession persists from the model. Only the
// committed paths are reported: a navigation still in flight has not been
// displayed and is not part of the session the user saw.
func (m Model) SessionState() sessionState {
	active := m.activePane
	if active != 0 && active != 1 {
		active = 0
	}
	return sessionState{
		ActivePane:   active,
		PaneDirs:     [2]string{m.rawPath(0), m.rawPath(1)},
		LeftSort:     sortModeKey(m.leftSort),
		RightSort:    sortModeKey(m.rightSort),
		HideDotfiles: m.hideDotfiles,
	}
}

// WithSession restores a saved session: focus, both pane directories, both
// sort modes and dotfile visibility. Empty or invalid directories were dropped
// by LoadSession, so they leave the model's defaults in place. A later
// WithStartDir overrides the active pane's directory.
func WithSession(st sessionState) Option {
	return func(m *Model) {
		if st.ActivePane == 0 || st.ActivePane == 1 {
			m.activePane = st.ActivePane
		}
		for pane, dir := range st.PaneDirs {
			if dir == "" {
				continue
			}
			if abs, err := filepath.Abs(dir); err == nil {
				dir = abs
			}
			m.setPath(pane, dir)
		}
		m.leftSort = parseSortMode(st.LeftSort)
		m.rightSort = parseSortMode(st.RightSort)
		m.hideDotfiles = st.HideDotfiles
	}
}

// WithSessionDirs starts the active pane in activeDir, the other pane in
// otherDir and focuses activePane. An empty directory leaves that pane's
// default in place, and an invalid pane index falls back to pane 0.
func WithSessionDirs(activeDir, otherDir string, activePane int) Option {
	return func(m *Model) {
		if activePane != 0 && activePane != 1 {
			activePane = 0
		}
		m.activePane = activePane
		other := 1 - activePane
		set := func(pane int, dir string) {
			if dir == "" {
				return
			}
			if abs, err := filepath.Abs(dir); err == nil {
				dir = abs
			}
			m.setPath(pane, dir)
		}
		set(activePane, activeDir)
		set(other, otherDir)
	}
}

// sortModeKey is the stable string a session stores for a sort mode.
func sortModeKey(mode fs.SortMode) string {
	switch mode {
	case fs.SortBySizeDesc:
		return "size-desc"
	case fs.SortBySizeAsc:
		return "size-asc"
	case fs.SortByDateDesc:
		return "date-desc"
	case fs.SortByKind:
		return "kind"
	default:
		return "name"
	}
}

// parseSortMode reverses sortModeKey. An unknown or empty value is the default
// name sort.
func parseSortMode(s string) fs.SortMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "size-desc":
		return fs.SortBySizeDesc
	case "size-asc":
		return fs.SortBySizeAsc
	case "date-desc":
		return fs.SortByDateDesc
	case "kind":
		return fs.SortByKind
	default:
		return fs.SortByName
	}
}
