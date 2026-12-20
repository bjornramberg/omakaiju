package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
)

func TestSessionRoundTrip(t *testing.T) {
	base := t.TempDir()
	left := t.TempDir()
	right := t.TempDir()
	path := filepath.Join(base, "nested", "state", "session.json")

	want := sessionState{
		ActivePane:   1,
		PaneDirs:     [2]string{left, right},
		LeftSort:     "date-desc",
		RightSort:    "kind",
		HideDotfiles: true,
	}
	if err := SaveSession(path, want); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Errorf("session file mode = %o, want 644", perm)
	}
	// No temporary file should be left behind in the destination directory.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "session.json" {
			t.Errorf("unexpected leftover file %q", e.Name())
		}
	}

	got, ok := LoadSession(path)
	if !ok {
		t.Fatal("LoadSession reported the saved session unusable")
	}
	if got != want {
		t.Errorf("LoadSession = %+v, want %+v", got, want)
	}
}

func TestLoadSessionToleratesMissingAndCorruptFiles(t *testing.T) {
	if _, ok := LoadSession(filepath.Join(t.TempDir(), "missing.json")); ok {
		t.Error("missing file should not report a loaded session")
	}
	if _, ok := LoadSession(""); ok {
		t.Error("empty path should not report a loaded session")
	}

	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadSession(path); ok {
		t.Error("corrupt JSON should not report a loaded session")
	}
}

func TestLoadSessionFallsBackPerField(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone")
	valid := t.TempDir()

	raw, err := json.Marshal(sessionState{
		ActivePane:   9,
		PaneDirs:     [2]string{valid, missing},
		LeftSort:     "bogus",
		RightSort:    "size-asc",
		HideDotfiles: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	got, ok := LoadSession(path)
	if !ok {
		t.Fatal("well-formed JSON should load")
	}
	if got.PaneDirs[0] != valid {
		t.Errorf("valid pane dir = %q, want %q", got.PaneDirs[0], valid)
	}
	if got.PaneDirs[1] != "" {
		t.Errorf("missing pane dir = %q, want it dropped", got.PaneDirs[1])
	}
	if got.ActivePane != 0 {
		t.Errorf("out-of-range active pane = %d, want 0", got.ActivePane)
	}
	if got.LeftSort != "name" {
		t.Errorf("unknown sort = %q, want name", got.LeftSort)
	}
	if got.RightSort != "size-asc" {
		t.Errorf("known sort = %q, want size-asc", got.RightSort)
	}
	if !got.HideDotfiles {
		t.Error("HideDotfiles should be carried")
	}
}

func TestWithSessionStartsPanesAndRestoresView(t *testing.T) {
	left := t.TempDir()
	right := t.TempDir()
	cfg := config.Config{ThemePath: filepath.Join(t.TempDir(), "none.toml")}
	st := sessionState{
		ActivePane:   1,
		PaneDirs:     [2]string{left, right},
		LeftSort:     "size-desc",
		RightSort:    "date-desc",
		HideDotfiles: true,
	}
	m := testModelWithOpts(t, cfg, WithSession(st))
	if m.leftPath != left || m.rightPath != right {
		t.Errorf("paths = %q/%q, want %q/%q", m.leftPath, m.rightPath, left, right)
	}
	if m.activePane != 1 {
		t.Errorf("activePane = %d, want 1", m.activePane)
	}
	if m.leftSort != fs.SortBySizeDesc || m.rightSort != fs.SortByDateDesc {
		t.Errorf("sorts = %v/%v, want size-desc/date-desc", m.leftSort, m.rightSort)
	}
	if !m.hideDotfiles {
		t.Error("hideDotfiles should be restored from the session")
	}
	if got := m.SessionState(); got != st {
		t.Errorf("SessionState() = %+v, want %+v", got, st)
	}
}

func TestWithSessionDirsStartsActiveAndOtherPanes(t *testing.T) {
	active := t.TempDir()
	other := t.TempDir()
	cfg := config.Config{ThemePath: filepath.Join(t.TempDir(), "none.toml")}
	m := testModelWithOpts(t, cfg, WithSessionDirs(active, other, 1))
	if m.activePane != 1 {
		t.Errorf("activePane = %d, want 1", m.activePane)
	}
	if m.rightPath != active {
		t.Errorf("rightPath = %q, want active dir %q", m.rightPath, active)
	}
	if m.leftPath != other {
		t.Errorf("leftPath = %q, want other dir %q", m.leftPath, other)
	}
}

func TestStartDirOverridesSessionActivePane(t *testing.T) {
	sessionLeft := t.TempDir()
	sessionRight := t.TempDir()
	start := t.TempDir()
	cfg := config.Config{ThemePath: filepath.Join(t.TempDir(), "none.toml")}
	st := sessionState{ActivePane: 1, PaneDirs: [2]string{sessionLeft, sessionRight}}

	m := testModelWithOpts(t, cfg, WithSession(st), WithStartDir(start))
	if m.activePane != 1 {
		t.Errorf("activePane = %d, want 1 from the session", m.activePane)
	}
	if m.rightPath != start {
		t.Errorf("active pane path = %q, want start dir %q", m.rightPath, start)
	}
	if m.leftPath != sessionLeft {
		t.Errorf("other pane path = %q, want session dir %q", m.leftPath, sessionLeft)
	}
}

// SessionState reports the committed directories, not a navigation still in
// flight.
func TestSessionStateUsesCommittedDirs(t *testing.T) {
	m, dir := fixture(t)
	m.leftPending = filepath.Join(dir, "pending")
	m.leftCursor = 2

	st := m.SessionState()
	if st.PaneDirs[0] != dir {
		t.Errorf("saved left dir = %q, want committed %q", st.PaneDirs[0], dir)
	}
	if st.PaneDirs[1] != dir {
		t.Errorf("saved right dir = %q, want %q", st.PaneDirs[1], dir)
	}
}
