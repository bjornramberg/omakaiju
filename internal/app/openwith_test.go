package app

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type execCall struct {
	cmd *exec.Cmd
	fn  tea.ExecCallback
}

// withStubExec swaps the interactive-process seam for a recorder and returns a
// command that invokes the callback with err without launching anything.
func withStubExec(t *testing.T, err error) *[]execCall {
	t.Helper()
	var calls []execCall
	orig := execProcess
	execProcess = func(cmd *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
		calls = append(calls, execCall{cmd: cmd, fn: fn})
		return func() tea.Msg { return fn(err) }
	}
	t.Cleanup(func() { execProcess = orig })
	return &calls
}

func TestOpenInEditorRunsConfiguredCommand(t *testing.T) {
	m, dir := fixture(t)
	m.width, m.height = 100, 30
	m = moveCursorTo(t, m, "alpha.txt")
	t.Setenv("VISUAL", "fake-editor -w")
	t.Setenv("EDITOR", "")
	calls := withStubExec(t, nil)

	updated, cmd := m.Update(termKey("alt+e"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("alt+e should dispatch the editor command")
	}
	if len(*calls) != 1 {
		t.Fatalf("executions = %d, want 1", len(*calls))
	}
	wantArgs := []string{"fake-editor", "-w", filepath.Join(dir, "alpha.txt")}
	if got := (*calls)[0].cmd.Args; !slices.Equal(got, wantArgs) {
		t.Errorf("editor args = %v, want %v", got, wantArgs)
	}

	msg := cmd()
	updated, afterCmd := m.Update(msg)
	m = updated.(Model)
	if m.opErr != nil {
		t.Errorf("opErr = %v, want nil", m.opErr)
	}
	if want := "edited alpha.txt with fake-editor -w"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
	if afterCmd == nil {
		t.Error("returning from the editor should refresh the pane and preview")
	}
}

func TestOpenInPagerRunsConfiguredCommand(t *testing.T) {
	m, dir := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")
	t.Setenv("PAGER", "my-pager -R")
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	calls := withStubExec(t, nil)

	updated, cmd := m.runMenuAction(actionOpenPager)
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Open in pager should dispatch the pager command")
	}
	if len(*calls) != 1 {
		t.Fatalf("executions = %d, want 1", len(*calls))
	}
	wantArgs := []string{"my-pager", "-R", filepath.Join(dir, "alpha.txt")}
	if got := (*calls)[0].cmd.Args; !slices.Equal(got, wantArgs) {
		t.Errorf("pager args = %v, want %v", got, wantArgs)
	}

	msg := cmd()
	updated, _ = m.Update(msg)
	m = updated.(Model)
	if m.opErr != nil {
		t.Errorf("opErr = %v, want nil", m.opErr)
	}
	if want := "viewed alpha.txt with my-pager -R"; m.opResult != want {
		t.Errorf("opResult = %q, want %q", m.opResult, want)
	}
}

func TestContextMenuOffersEditorAndPagerForFilesOnly(t *testing.T) {
	m, _ := fixture(t)
	labelsFor := func(name string) []string {
		t.Helper()
		idx := indexOf(m.visibleFiles(0), name)
		if idx < 0 {
			t.Fatalf("%s missing from listing", name)
		}
		return menuLabels(m.menuItems(&contextMenu{pane: 0, row: idx}))
	}

	fileLabels := labelsFor("alpha.txt")
	if !slices.Contains(fileLabels, "Open in editor") || !slices.Contains(fileLabels, "Open in pager") {
		t.Errorf("file menu = %v, want editor and pager items", fileLabels)
	}
	if !slices.Contains(fileLabels, "Properties") || !slices.Contains(fileLabels, "Change permissions…") || !slices.Contains(fileLabels, "Create symlink…") {
		t.Errorf("file menu = %v, want properties, permissions and symlink items", fileLabels)
	}

	dirLabels := labelsFor("subdir")
	if slices.Contains(dirLabels, "Open in editor") || slices.Contains(dirLabels, "Open in pager") {
		t.Errorf("directory menu = %v, want no editor or pager items", dirLabels)
	}
	if !slices.Contains(dirLabels, "Properties") {
		t.Errorf("directory menu = %v, want a Properties item", dirLabels)
	}
}

func TestOpenInEditorRefusesDirectory(t *testing.T) {
	m, _ := fixture(t)
	m = moveCursorTo(t, m, "subdir")
	calls := withStubExec(t, nil)

	updated, cmd := m.Update(termKey("alt+e"))
	m = updated.(Model)
	if cmd != nil || len(*calls) != 0 {
		t.Error("opening a directory in the editor ran a command")
	}
	if m.opErr != nil {
		t.Errorf("opErr = %v, want a plain refusal", m.opErr)
	}
	if !strings.Contains(m.opResult, "only regular files") {
		t.Errorf("opResult = %q, want a refusal naming regular files", m.opResult)
	}
}

func TestOpenInEditorWithoutEditorReportsMissingEnv(t *testing.T) {
	m, _ := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	t.Setenv("PATH", "")
	calls := withStubExec(t, nil)

	updated, cmd := m.Update(termKey("alt+e"))
	m = updated.(Model)
	if cmd != nil || len(*calls) != 0 {
		t.Error("a missing editor should not dispatch a terminal command")
	}
	if m.opErr == nil {
		t.Fatal("a missing editor should be reported")
	}
	msg := m.opErr.Error()
	if !strings.Contains(msg, "no editor") || !strings.Contains(msg, "VISUAL or EDITOR") {
		t.Errorf("opErr = %q, want it to name VISUAL and EDITOR", msg)
	}
	if m.opResult != "" {
		t.Errorf("opResult = %q, want no success result", m.opResult)
	}
}

func TestOpenInPagerWithoutPagerReportsMissingEnv(t *testing.T) {
	m, _ := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")
	t.Setenv("PAGER", "")
	t.Setenv("PATH", "")
	withStubExec(t, nil)

	updated, cmd := m.runMenuAction(actionOpenPager)
	m = updated.(Model)
	if cmd != nil {
		t.Error("a missing pager should not dispatch a terminal command")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "no pager") {
		t.Errorf("opErr = %v, want a missing-pager message", m.opErr)
	}
	if m.opErr != nil && !strings.Contains(m.opErr.Error(), "PAGER") {
		t.Errorf("opErr = %q, want it to name PAGER", m.opErr)
	}
}

func TestOpenInEditorReportsProcessError(t *testing.T) {
	m, _ := fixture(t)
	m = moveCursorTo(t, m, "alpha.txt")
	t.Setenv("VISUAL", "fake-editor")
	t.Setenv("EDITOR", "")
	withStubExec(t, errors.New("exit status 1"))

	updated, cmd := m.Update(termKey("alt+e"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("alt+e should dispatch the editor command")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "editor fake-editor") {
		t.Errorf("opErr = %v, want an editor failure naming the command", m.opErr)
	}
	if m.opResult != "" {
		t.Errorf("opResult = %q, want no success result", m.opResult)
	}
}

func TestOpenWithRefusedWhileLoadPending(t *testing.T) {
	keys := []struct {
		name string
		key  tea.KeyMsg
	}{
		{"editor", termKey("alt+e")},
		{"permissions", termKey("alt+m")},
		{"properties", termKey("alt+enter")},
	}
	for _, tc := range keys {
		t.Run(tc.name, func(t *testing.T) {
			m, target := pendingLoadFixture(t)
			m = cursorAtEntry(t, m, "alpha.txt")
			withStubExec(t, nil)

			updated, cmd := m.Update(tc.key)
			m = updated.(Model)

			if cmd != nil {
				t.Error("a refused action must not dispatch a command")
			}
			assertStillLoading(t, m, target)
			if m.propertiesActive || m.mode != inputNone || len(m.chmodTargets) != 0 || m.symlinkTarget != "" {
				t.Error("the refused action opened a prompt or overlay")
			}
		})
	}
}
