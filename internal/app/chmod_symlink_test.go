package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

func clearPromptInput(t *testing.T, m Model, n int) Model {
	t.Helper()
	for i := 0; i < n; i++ {
		updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace}))
		m = updated.(Model)
	}
	return m
}

func TestChangePermissionsSingleFile(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 100, 30
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.Update(termKey("alt+m"))
	m = updated.(Model)
	if m.mode != inputChmod {
		t.Fatal("alt+m should open the permissions prompt")
	}
	if m.inputBuf != "644" {
		t.Errorf("inputBuf = %q, want the current mode 644", m.inputBuf)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "permissions") {
		t.Errorf("the prompt should say permissions, got:\n%s", view)
	}

	m = clearPromptInput(t, m, len("644"))
	m = typeString(t, m, "600")
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if m.mode != inputNone {
		t.Error("enter should close the permissions prompt")
	}
	if cmd == nil {
		t.Fatal("saving permissions should dispatch the chmod command")
	}

	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	info, err := os.Stat(filepath.Join(dir, "alpha.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
	if want := "changed permissions on alpha.txt to 0o600"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if m.opErr != nil {
		t.Errorf("opErr = %v, want nil", m.opErr)
	}
}

func TestChangePermissionsMarkedSet(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 100, 30
	m = markEntry(t, m, "alpha.txt")
	m = markEntry(t, m, "beta.txt")
	if len(m.marked) != 2 {
		t.Fatalf("setup: marked = %d, want 2", len(m.marked))
	}

	updated, _ := m.Update(termKey("alt+m"))
	m = updated.(Model)
	if len(m.chmodTargets) != 2 {
		t.Fatalf("chmod targets = %d, want the 2 marked entries", len(m.chmodTargets))
	}
	m = clearPromptInput(t, m, len(m.inputBuf))
	m = typeString(t, m, "640")
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("saving permissions should dispatch the chmod command")
	}

	msgs := runBatch(t, cmd)
	requireNoOpErrors(t, msgs)
	m = applyOps(t, m, msgs)

	for _, name := range []string{"alpha.txt", "beta.txt"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o640 {
			t.Errorf("%s mode = %o, want 640", name, info.Mode().Perm())
		}
	}
	info, err := os.Stat(filepath.Join(dir, "subdir"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("unmarked directory mode = %o, want it untouched at 755", info.Mode().Perm())
	}
	if want := "changed permissions on 2 file(s) to 0o640"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
}

func TestChangePermissionsRejectsInvalidDigits(t *testing.T) {
	m, dir := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.Update(termKey("alt+m"))
	m = updated.(Model)
	m = clearPromptInput(t, m, len(m.inputBuf))
	m = typeString(t, m, "999")
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)

	if cmd != nil {
		t.Error("invalid permissions must not dispatch a chmod command")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "octal") {
		t.Errorf("opErr = %v, want an octal validation error", m.opErr)
	}
	info, err := os.Stat(filepath.Join(dir, "alpha.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want it untouched at 644", info.Mode().Perm())
	}
}

func TestChangePermissionsRefusesSymlink(t *testing.T) {
	m, dir := fixture(t)
	target := filepath.Join(dir, "alpha.txt")
	link := filepath.Join(dir, "alink")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	files, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.leftFiles, m.rightFiles = files, files
	m = moveCursorTo(t, m, "alink")

	updated, _ := m.Update(termKey("alt+m"))
	m = updated.(Model)
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("the prompt should dispatch the chmod command")
	}
	msgs := runBatch(t, cmd)
	m = applyOps(t, m, msgs)

	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "is a symlink; chmod its target instead") {
		t.Errorf("opErr = %v, want the symlink refusal", m.opErr)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("target mode = %o, want it untouched at 644", info.Mode().Perm())
	}
}

func TestCreateSymlinkPromptCreatesLink(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 120, 40
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.runMenuAction(actionCreateSymlink)
	m = updated.(Model)
	if m.mode != inputSymlink {
		t.Fatal("Create symlink should open the symlink prompt")
	}
	if m.inputBuf != "alpha.txt.link" {
		t.Errorf("inputBuf = %q, want alpha.txt.link", m.inputBuf)
	}
	if want := filepath.Join(dir, "alpha.txt"); m.symlinkTarget != want {
		t.Errorf("symlinkTarget = %q, want %q", m.symlinkTarget, want)
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "symlink in "+dir) || !strings.Contains(view, "alpha.txt.link") {
		t.Errorf("prompt should show the entry's directory and proposed name, got:\n%s", view)
	}

	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if m.mode != inputNone {
		t.Error("enter should close the symlink prompt")
	}
	if cmd == nil {
		t.Fatal("creating a symlink should reload the pane")
	}
	if m.opErr != nil {
		t.Fatalf("creating the symlink failed: %v", m.opErr)
	}
	if want := "created symlink alpha.txt.link"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}

	link := filepath.Join(dir, "alpha.txt.link")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("symlink not created: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("created entry is not a symlink")
	}
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "alpha.txt"); target != want {
		t.Errorf("link target = %q, want absolute %q", target, want)
	}

	m = loadDir(t, m, 0)
	wantCursorOn(t, m, 0, "alpha.txt.link")
}

func TestCreateSymlinkOnDirectory(t *testing.T) {
	m, dir := fixture(t)
	m = moveCursorTo(t, m, "subdir")

	updated, _ := m.runMenuAction(actionCreateSymlink)
	m = updated.(Model)
	if m.inputBuf != "subdir.link" {
		t.Errorf("inputBuf = %q, want subdir.link", m.inputBuf)
	}
	updated, _ = m.Update(termKey("enter"))
	m = updated.(Model)
	if m.opErr != nil {
		t.Fatalf("creating the symlink failed: %v", m.opErr)
	}
	got, err := os.Readlink(filepath.Join(dir, "subdir.link"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "subdir"); got != want {
		t.Errorf("link target = %q, want absolute directory %q", got, want)
	}
}

func TestCreateSymlinkRefusesExistingName(t *testing.T) {
	m, dir := fixture(t)
	existing := filepath.Join(dir, "alpha.txt.link")
	if err := os.WriteFile(existing, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.runMenuAction(actionCreateSymlink)
	m = updated.(Model)
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("a refused symlink creation should not reload the pane")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "already exists") {
		t.Errorf("opErr = %v, want an already-exists refusal", m.opErr)
	}
	data, err := os.ReadFile(existing)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep" {
		t.Errorf("existing file changed to %q, want it untouched", data)
	}
}

func TestCreateSymlinkEscapeCancels(t *testing.T) {
	m, dir := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")

	updated, _ := m.runMenuAction(actionCreateSymlink)
	m = updated.(Model)
	updated, _ = m.Update(termKey("esc"))
	m = updated.(Model)
	if m.mode != inputNone {
		t.Error("esc should close the symlink prompt")
	}
	if m.symlinkTarget != "" || m.inputBuf != "" {
		t.Errorf("esc should clear the prompt: target=%q input=%q", m.symlinkTarget, m.inputBuf)
	}
	if _, err := os.Lstat(filepath.Join(dir, "alpha.txt.link")); !os.IsNotExist(err) {
		t.Error("esc must not create a symlink")
	}
}

func TestCreateSymlinkRefusedWhileLoadPending(t *testing.T) {
	m, target := pendingLoadFixture(t)
	m = cursorAtEntry(t, m, "alpha.txt")

	updated, cmd := m.runMenuAction(actionCreateSymlink)
	m = updated.(Model)
	if cmd != nil {
		t.Error("a refused menu action must not dispatch a command")
	}
	assertStillLoading(t, m, target)
	if m.mode != inputNone || m.symlinkTarget != "" {
		t.Error("the refused action opened the symlink prompt")
	}
}
