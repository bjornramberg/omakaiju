package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"
)

func withTrashSeams(t *testing.T, list func() ([]fs.TrashCollection, error), empty func() ([]fs.TrashEmptyResult, error)) {
	t.Helper()
	origList, origEmpty := listAllTrashes, emptyAllTrashes
	if list != nil {
		listAllTrashes = list
	}
	if empty != nil {
		emptyAllTrashes = empty
	}
	t.Cleanup(func() {
		listAllTrashes, emptyAllTrashes = origList, origEmpty
	})
}

func TestMergeTrashCollectionsGroupsByRootAndErrors(t *testing.T) {
	deleted := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	homeEntry := fs.TrashEntry{Name: "home.txt", Path: "/home/me/home.txt", DeletedAt: deleted, InfoPath: "/trash/info/home.txt.trashinfo"}
	usbEntry := fs.TrashEntry{Name: "usb.txt", Path: "/mnt/usb/usb.txt", DeletedAt: deleted, InfoPath: "/mnt/usb/.Trash-1000/info/usb.txt.trashinfo"}
	collections := []fs.TrashCollection{
		{Root: "/mnt/usb/.Trash-1000", Entries: []fs.TrashEntry{usbEntry}},
		{Root: "/mnt/bad/.Trash-1000", Err: errors.New("permission denied")},
		{Root: "/mnt/empty/.Trash-1000"},
	}
	rows := mergeTrashCollections("/home/me/.local/share/Trash", []fs.TrashEntry{homeEntry}, collections)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 (home, usb, error)", len(rows))
	}
	if !rows[0].Home || rows[0].Root != "/home/me/.local/share/Trash" || rows[0].Entry.Name != "home.txt" {
		t.Errorf("home row = %+v", rows[0])
	}
	if rows[1].Home || rows[1].Root != "/mnt/usb/.Trash-1000" || rows[1].Entry.Name != "usb.txt" {
		t.Errorf("usb row = %+v", rows[1])
	}
	if rows[2].CollectionErr == nil || rows[2].Root != "/mnt/bad/.Trash-1000" {
		t.Errorf("error row = %+v", rows[2])
	}
	// A collection that happens to name the home root is not duplicated.
	rows = mergeTrashCollections("/home/me/.local/share/Trash", []fs.TrashEntry{homeEntry},
		[]fs.TrashCollection{{Root: "/home/me/.local/share/Trash", Entries: []fs.TrashEntry{homeEntry}}})
	if len(rows) != 1 {
		t.Errorf("home root duplicated: %d rows", len(rows))
	}
}

func TestTrashOverlayListsAllTrashesAndSkipsErrorRowOnRestore(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	deleted := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	withTrashSeams(t, func() ([]fs.TrashCollection, error) {
		return []fs.TrashCollection{
			{Root: "/mnt/usb/.Trash-1000", Entries: []fs.TrashEntry{{
				Name:        "usb.txt",
				Path:        "/mnt/usb/usb.txt",
				DeletedAt:   deleted,
				PayloadPath: "/mnt/usb/.Trash-1000/files/usb.txt",
				InfoPath:    "/mnt/usb/.Trash-1000/info/usb.txt.trashinfo",
			}}},
			{Root: "/mnt/locked/.Trash-1000", Err: errors.New("permission denied")},
		}, nil
	}, nil)

	m, _ := fixture(t)
	m.width, m.height = 140, 40
	seedTrashInfo(t, "home.txt", "/home/me/home.txt", "2026-01-02T03:04:05")
	m = openTrashOverlay(t, m)

	if m.trashOtherRoots != 2 {
		t.Errorf("trashOtherRoots = %d, want 2", m.trashOtherRoots)
	}
	if len(m.trashEntries) != 3 {
		t.Fatalf("trash rows = %d, want home + usb + error", len(m.trashEntries))
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{
		"home.txt", "usb.txt", "/mnt/usb/usb.txt",
		"/mnt/usb/.Trash-1000", "/mnt/locked/.Trash-1000", "permission denied",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("overlay view missing %q:\n%s", want, view)
		}
	}

	// The error row is the last row. Moving onto it and pressing r must not
	// dispatch a restore.
	updated, _ := m.Update(termKey("end"))
	m = updated.(Model)
	if m.trashCursor != len(m.trashEntries)-1 {
		t.Fatalf("cursor = %d, want the error row %d", m.trashCursor, len(m.trashEntries)-1)
	}
	if m.trashEntries[m.trashCursor].CollectionErr == nil {
		// Guard against the fixture order changing under the test.
		t.Fatal("last row is not the collection error row")
	}
	updated, cmd := m.Update(key('r'))
	m = updated.(Model)
	if cmd != nil {
		t.Error("restore on an error row must be skipped")
	}
}

func TestTrashEmptyScopeQuestionAtMinimumWidth(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	withTrashSeams(t, func() ([]fs.TrashCollection, error) {
		return []fs.TrashCollection{
			{Root: "/mnt/usb/.Trash-1000"},
			{Root: "/mnt/data/.Trash-1000"},
		}, nil
	}, nil)

	m, _ := fixture(t)
	m.width, m.height = ui.MinWidth, ui.MinHeight
	m = openTrashOverlay(t, m)

	updated, cmd := m.Update(shiftKey('e'))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("arming the confirm must not empty anything")
	}
	if !m.trashConfirmEmpty {
		t.Fatal("shift+e should arm the question")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"empty home trash and 2", "per-filesystem", "permanently", "press shift+e again to empty permanently"} {
		if !strings.Contains(view, want) {
			t.Errorf("%dx%d: question missing %q, got:\n%s", ui.MinWidth, ui.MinHeight, want, view)
		}
	}
}

func TestTrashEmptyAllReportsCountsAndReloads(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	withTrashSeams(t, func() ([]fs.TrashCollection, error) {
		return []fs.TrashCollection{
			{Root: "/mnt/usb/.Trash-1000"},
			{Root: "/mnt/locked/.Trash-1000"},
		}, nil
	}, func() ([]fs.TrashEmptyResult, error) {
		return []fs.TrashEmptyResult{
			{Root: "/mnt/usb/.Trash-1000"},
			{Root: "/mnt/locked/.Trash-1000", Err: errors.New("permission denied")},
		}, nil
	})

	m, _ := fixture(t)
	m = openTrashOverlay(t, m)
	updated, _ := m.Update(shiftKey('e'))
	m = updated.(Model)
	updated, cmd := m.Update(shiftKey('e'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("confirming should empty the trashes in a command")
	}
	msg := cmd()
	if _, ok := msg.(trashEmptyResultMsg); !ok {
		t.Fatalf("confirming dispatched %T, want trashEmptyResultMsg", msg)
	}
	updated, next := m.Update(msg)
	m = updated.(Model)
	if next == nil {
		t.Fatal("emptying should reload the overlay list")
	}
	if m.opErr == nil {
		t.Fatal("a failed per-filesystem trash should be reported")
	}
	for _, want := range []string{"emptied 2", "failed 1", "/mnt/locked/.Trash-1000", "permission denied"} {
		if !strings.Contains(m.opErr.Error(), want) {
			t.Errorf("opErr = %q, want it to mention %q", m.opErr, want)
		}
	}
	if m.opResult != "" {
		t.Errorf("opResult = %q, want empty on failure", m.opResult)
	}
	if strings.HasSuffix(m.opErr.Error(), ".") {
		t.Errorf("error string ends with punctuation: %q", m.opErr)
	}
	// Feeding the reload command clears the loading state.
	m = applyTrashCommands(t, m, next)
	if m.trashLoading {
		t.Error("reload should have landed")
	}
}

func TestTrashEmptyOutcomeCountsSuccesses(t *testing.T) {
	result, err := trashEmptyOutcome(trashEmptyResultMsg{
		others: []fs.TrashEmptyResult{
			{Root: "/mnt/usb/.Trash-1000"},
			{Root: "/mnt/data/.Trash-1000"},
		},
	})
	if err != nil {
		t.Fatalf("all-success outcome returned error: %v", err)
	}
	if result != "emptied 3 trashes" {
		t.Errorf("result = %q, want emptied 3 trashes", result)
	}

	result, err = trashEmptyOutcome(trashEmptyResultMsg{})
	if err != nil || result != "trash emptied" {
		t.Errorf("home-only outcome = %q, %v; want trash emptied", result, err)
	}

	result, err = trashEmptyOutcome(trashEmptyResultMsg{homeErr: os.ErrPermission})
	if err == nil || result != "" || !strings.Contains(err.Error(), "empty trash") {
		t.Errorf("home failure outcome = %q, %v; want an empty-trash error", result, err)
	}
}

// A reload with fewer rows clamps the cursor instead of leaving it past the
// end of the new list.
func TestTrashReloadClampsCursor(t *testing.T) {
	m, _ := trashModel(t)
	seedTrashInfo(t, "one.txt", "/tmp/one.txt", "2026-01-02T03:04:05")
	seedTrashInfo(t, "two.txt", "/tmp/two.txt", "2026-01-02T03:04:05")
	m = openTrashOverlay(t, m)
	updated, _ := m.Update(key('q'))
	m = updated.(Model)
	// Reopen and put the cursor on the second row.
	updated, cmd := m.Update(shiftKey('t'))
	m = updated.(Model)
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	m.trashCursor = 1

	updated, _ = m.Update(trashListMsg{gen: m.trashGen, root: m.trashRoot, entries: []fs.TrashEntry{{Name: "one.txt", Path: "/tmp/one.txt", InfoPath: "/tmp/one.txt.trashinfo"}}})
	m = updated.(Model)
	if m.trashCursor != 0 {
		t.Errorf("cursor after reload = %d, want it clamped to 0", m.trashCursor)
	}

	// An empty reload resets the cursor to the top.
	updated, _ = m.Update(trashListMsg{gen: m.trashGen, root: m.trashRoot})
	m = updated.(Model)
	if m.trashCursor != 0 || len(m.trashEntries) != 0 {
		t.Errorf("after empty reload cursor=%d rows=%d, want 0/0", m.trashCursor, len(m.trashEntries))
	}
}

// The quit prompt stays home-only even when per-filesystem trashes exist:
// answering yes empties only the home trash, and no mount table walk happens
// on the quit path.
func TestQuitEmptyStaysHomeOnly(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	withTrashSeams(t, func() ([]fs.TrashCollection, error) {
		t.Error("quit path must not ask for per-filesystem trashes")
		return nil, nil
	}, func() ([]fs.TrashEmptyResult, error) {
		t.Error("quit path must not empty per-filesystem trashes")
		return nil, nil
	})
	m, dir := trashModel(t)
	trashOne(t, dir, "alpha.txt")
	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	m, _ = feedCmd(t, m, cmd)
	if !m.confirmEmptyTrash {
		t.Fatal("setup: expected the quit trash question")
	}
	updated, cmd = m.Update(key('y'))
	m = updated.(Model)
	updated, quitCmd := feedCmd(t, m, cmd)
	m = updated.(Model)
	assertQuits(t, quitCmd)
	if m.opResult != "trash emptied" {
		t.Errorf("opResult = %q, want trash emptied", m.opResult)
	}
}

// Sanity: the fixture's home trash folder is under XDG_DATA_HOME, never the
// real user's trash.
func TestTrashSeamFixtureIsIsolated(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)
	root, err := fs.TrashRoot()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(root, base) {
		t.Fatalf("TrashRoot = %q, want under %q", root, base)
	}
	if err := os.MkdirAll(filepath.Join(root, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Remove the directory again so this test leaves nothing behind.
	t.Cleanup(func() { _ = os.RemoveAll(base) })
}
