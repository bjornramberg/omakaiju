package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

func TestPropertiesOverlayOpensAndCloses(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 100, 30
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.Update(termKey("alt+enter"))
	m = updated.(Model)
	if !m.propertiesActive {
		t.Fatal("alt+enter should open the properties overlay")
	}
	if m.opErr != nil {
		t.Fatalf("opening properties failed: %v", m.opErr)
	}
	if m.properties.Name != "alpha.txt" || m.properties.Path != filepath.Join(dir, "alpha.txt") {
		t.Errorf("properties = %+v, want alpha.txt", m.properties)
	}

	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"properties", "Name: alpha.txt", "Mode:", "Owner:", "Inode:"} {
		if !strings.Contains(view, want) {
			t.Errorf("properties overlay does not show %q:\n%s", want, view)
		}
	}

	closers := []struct {
		name string
		key  tea.KeyMsg
	}{
		{"esc", tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape})},
		{"enter", tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})},
		{"q", key('q')},
	}
	for _, tc := range closers {
		closed := updateModel(t, m, tc.key)
		if closed.propertiesActive {
			t.Errorf("%s should close the properties overlay", tc.name)
		}
	}
}

func TestPropertiesOverlayOnDirectoryShowsEntries(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 100, 30
	m = moveCursorTo(t, m, "subdir")

	updated, _ := m.Update(termKey("alt+enter"))
	m = updated.(Model)
	if !m.propertiesActive || !m.properties.IsDir {
		t.Fatal("alt+enter on a directory should show its properties")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "directory") {
		t.Errorf("overlay should name the entry a directory:\n%s", view)
	}
	if !strings.Contains(view, "Entries: 0 entries") {
		t.Errorf("overlay should show the directory entry count:\n%s", view)
	}
}

func TestPropertiesOverlayOnSymlinkShowsTarget(t *testing.T) {
	m, dir := fixture(t)
	target := filepath.Join(dir, "beta.txt")
	link := filepath.Join(dir, "alink")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	files, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.leftFiles, m.rightFiles = files, files
	m.width, m.height = 100, 30
	m = moveCursorTo(t, m, "alink")

	updated, _ := m.Update(termKey("alt+enter"))
	m = updated.(Model)
	if !m.propertiesActive || !m.properties.IsLink {
		t.Fatal("alt+enter on a symlink should show link properties")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "symlink") || !strings.Contains(view, "Target: "+target) {
		t.Errorf("overlay should name the link and its target:\n%s", view)
	}
}

func TestPropertiesMenuActionOpensOverlay(t *testing.T) {
	m, _ := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")

	updated, cmd := m.runMenuAction(actionProperties)
	m = updated.(Model)
	if cmd != nil {
		t.Error("opening properties should not dispatch a command")
	}
	if !m.propertiesActive {
		t.Fatal("the menu Properties item did not open the overlay")
	}
}

func TestPropertiesOverlayFitsMinimumTerminal(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 44, 14
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.Update(termKey("alt+enter"))
	m = updated.(Model)
	if !m.propertiesActive {
		t.Fatal("alt+enter should open the properties overlay")
	}
	out := stripTestANSI(m.View().Content)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 14 {
		t.Fatalf("rendered %d lines, want exactly 14", len(lines))
	}
	for i, line := range lines {
		if w := visibleWidth(line); w > 44 {
			t.Errorf("line %d is %d cells wide: %q", i, w, line)
		}
	}
}
