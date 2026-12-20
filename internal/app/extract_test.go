package app

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

func altKey(r rune) tea.KeyMsg {
	return tea.KeyPressMsg(tea.Key{Code: r, Mod: tea.ModAlt})
}

func writeExtractTestZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func extractFixture(t *testing.T) (Model, string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "bundle.zip")
	writeExtractTestZip(t, archive, map[string]string{"hello.txt": "new\n"})
	if err := os.WriteFile(filepath.Join(dir, "broken.7z"), []byte("7z"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, config.Config{ThemePath: filepath.Join(dir, "none.toml")})
	m.cfg.Mouse = true
	m.leftPath, m.leftFiles = dir, files
	m.rightPath, m.rightFiles = dir, files
	m.width, m.height = 100, 30
	m.updatePreview()
	return m, dir, archive
}

func TestContextMenuExtractItemOnlyForArchives(t *testing.T) {
	m, _, _ := extractFixture(t)
	m = moveCursorTo(t, m, "plain.txt")
	plainMenu := openFileMenu(t, m, m.rawCursor(0))
	for _, it := range plainMenu.menu.items {
		if it.action == actionExtract || it.label == "Extract…" {
			t.Fatalf("plain file menu offers extract: %v", menuLabels(plainMenu.menu.items))
		}
	}

	updated, _ := plainMenu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)
	m.setCursor(0, 0)
	m = moveCursorTo(t, m, "bundle.zip")
	archiveMenu := openFileMenu(t, m, m.rawCursor(0))
	found := false
	for _, it := range archiveMenu.menu.items {
		if it.action == actionExtract {
			found = true
			if it.label != "Extract…" {
				t.Errorf("extract item label = %q, want %q", it.label, "Extract…")
			}
		}
	}
	if !found {
		t.Fatalf("archive menu has no extract item: %v", menuLabels(archiveMenu.menu.items))
	}

	// Choosing the item from the menu opens the same prompt as the key.
	updated, _ = archiveMenu.runMenuAction(actionExtract)
	got := updated.(Model)
	if got.mode != inputExtract {
		t.Errorf("mode = %d, want inputExtract after menu extract", got.mode)
	}
}

func TestExtractAltXOpensPromptAndGuardsLoading(t *testing.T) {
	m, _, archive := extractFixture(t)
	m = moveCursorTo(t, m, "bundle.zip")

	updated, cmd := m.Update(altKey('x'))
	m = updated.(Model)
	if cmd != nil {
		t.Error("opening the destination prompt should not dispatch a command")
	}
	if m.mode != inputExtract {
		t.Fatalf("mode = %d, want inputExtract", m.mode)
	}
	if m.extractTarget != archive {
		t.Errorf("extractTarget = %q, want %q", m.extractTarget, archive)
	}
	if want := filepath.Dir(archive); m.inputBuf != want {
		t.Errorf("destination prefill = %q, want %q", m.inputBuf, want)
	}
	if !strings.Contains(stripTestANSI(m.View().Content), "extract to") {
		t.Error("the prompt label is not shown")
	}

	// Esc closes the prompt without extracting.
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m = updated.(Model)
	if m.mode != inputNone || m.extractTarget != "" {
		t.Error("esc did not clear the extract prompt")
	}

	// A pane whose load is pending refuses the action instead of acting on the
	// old rows.
	m, _, _ = extractFixture(t)
	m = moveCursorTo(t, m, "bundle.zip")
	m.leftPending = filepath.Join(m.leftPath, "somewhere")
	updated, cmd = m.Update(altKey('x'))
	m = updated.(Model)
	if cmd != nil || m.mode != inputNone {
		t.Error("extract opened while the pane was loading")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "still loading") {
		t.Errorf("opErr = %v, want a still-loading refusal", m.opErr)
	}
}

func TestExtractNonArchiveRefuses(t *testing.T) {
	m, _, _ := extractFixture(t)
	m = moveCursorTo(t, m, "plain.txt")
	updated, cmd := m.Update(altKey('x'))
	m = updated.(Model)
	if cmd != nil || m.mode != inputNone {
		t.Error("extract opened a prompt for a plain file")
	}
	if m.opResult != "not an archive" {
		t.Errorf("opResult = %q, want not an archive", m.opResult)
	}
}

func TestExtractNoConflictsExtractsAndReloads(t *testing.T) {
	m, dir, archive := extractFixture(t)
	m = moveCursorTo(t, m, "bundle.zip")
	updated, _ := m.Update(altKey('x'))
	m = updated.(Model)
	m.inputBuf = "out"

	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("confirming the destination should dispatch the conflict check")
	}
	checkMsg := cmd()
	check, ok := checkMsg.(extractConflictsMsg)
	if !ok {
		t.Fatalf("conflict check returned %T, want extractConflictsMsg", checkMsg)
	}
	wantDest := filepath.Join(dir, "out")
	if check.dest != wantDest {
		t.Errorf("dest = %q, want relative path resolved to %q", check.dest, wantDest)
	}
	if check.err != nil || len(check.conflicts) != 0 {
		t.Fatalf("check = %+v, want no conflicts and no error", check)
	}

	updated, extractCommand := m.Update(checkMsg)
	m = updated.(Model)
	if extractCommand == nil {
		t.Fatal("a free destination should dispatch the extraction")
	}
	if m.confirmExtract {
		t.Error("a free destination opened the overwrite question")
	}
	if !strings.Contains(m.opResult, "extracting") {
		t.Errorf("opResult = %q, want the in-flight notice", m.opResult)
	}

	resultMsg := extractCommand()
	res, ok := resultMsg.(extractResultMsg)
	if !ok {
		t.Fatalf("extraction returned %T, want extractResultMsg", resultMsg)
	}
	if res.err != nil {
		t.Fatalf("extraction failed: %v", res.err)
	}
	if res.archive != archive {
		t.Errorf("result archive = %q, want %q", res.archive, archive)
	}
	updated, reloadCmd := m.Update(resultMsg)
	m = updated.(Model)
	if m.opErr != nil {
		t.Errorf("opErr = %v, want nil", m.opErr)
	}
	wantLine := "extracted 1 file to " + wantDest
	if m.opResult != wantLine {
		t.Errorf("opResult = %q, want %q", m.opResult, wantLine)
	}
	if got, err := os.ReadFile(filepath.Join(wantDest, "hello.txt")); err != nil || string(got) != "new\n" {
		t.Errorf("extracted file = %q, %v; want new content", got, err)
	}
	loads := drainLoads(t, reloadCmd)
	if len(loads) != 2 {
		t.Errorf("reloads = %d, want both panes reloaded", len(loads))
	}
}

func TestExtractConflictPromptEnterIsNo(t *testing.T) {
	m, dir, _ := extractFixture(t)
	dest := filepath.Join(dir, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dest, "hello.txt")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	m = moveCursorTo(t, m, "bundle.zip")
	updated, _ := m.Update(altKey('x'))
	m = updated.(Model)
	m.inputBuf = dest
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	updated, cmd = m.Update(cmd())
	m = updated.(Model)

	if !m.confirmExtract {
		t.Fatal("a conflicting destination should open the overwrite question")
	}
	if m.opResult != "" {
		t.Errorf("opResult = %q, want empty while the question is open", m.opResult)
	}
	if cmd != nil {
		t.Error("the overwrite question must not start extraction before an answer")
	}

	// The question names the count and destination, and both lines stay
	// readable at the minimum terminal width.
	m.width, m.height = ui.MinWidth, ui.MinHeight
	screen := stripTestANSI(m.View().Content)
	if !strings.Contains(screen, "Replace 1 existing file(s) in") {
		t.Errorf("question is not readable at minimum width:\n%s", screen)
	}
	if !strings.Contains(screen, "(y)es / (n)o") {
		t.Errorf("answers are not readable at minimum width:\n%s", screen)
	}

	updated, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd != nil {
		t.Error("Enter on the overwrite question dispatched work")
	}
	if m.confirmExtract || m.extractPlan != nil {
		t.Error("Enter left the overwrite question open")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Errorf("destination changed on Enter: %q, %v", got, err)
	}
	if m.opResult != "" || m.opErr != nil {
		t.Errorf("Enter should dismiss silently, opResult = %q, opErr = %v", m.opResult, m.opErr)
	}
}

func TestExtractConflictConfirmOverwrites(t *testing.T) {
	m, dir, _ := extractFixture(t)
	dest := filepath.Join(dir, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dest, "hello.txt")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	m = moveCursorTo(t, m, "bundle.zip")
	updated, _ := m.Update(altKey('x'))
	m = updated.(Model)
	m.inputBuf = dest
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	updated, checkCmd := m.Update(cmd())
	m = updated.(Model)
	if checkCmd != nil {
		t.Fatal("the conflict receipt should wait for an answer, not start extraction")
	}
	if !m.confirmExtract {
		t.Fatal("setup: expected the overwrite question")
	}

	updated, cmd = m.Update(key('y'))
	m = updated.(Model)
	if m.confirmExtract {
		t.Error("the overwrite question stayed open after confirming")
	}
	if cmd == nil {
		t.Fatal("confirming should dispatch extraction")
	}
	resultMsg := cmd()
	res, ok := resultMsg.(extractResultMsg)
	if !ok {
		t.Fatalf("extraction returned %T, want extractResultMsg", resultMsg)
	}
	if res.err != nil {
		t.Fatalf("overwrite extraction failed: %v", res.err)
	}
	updated, reloadCmd := m.Update(resultMsg)
	m = updated.(Model)
	if got, err := os.ReadFile(target); err != nil || string(got) != "new\n" {
		t.Errorf("destination = %q, %v; want overwritten content", got, err)
	}
	wantLine := "extracted 1 file to " + dest
	if m.opResult != wantLine {
		t.Errorf("opResult = %q, want %q", m.opResult, wantLine)
	}
	if loads := drainLoads(t, reloadCmd); len(loads) != 2 {
		t.Errorf("reloads = %d, want 2", len(loads))
	}
}

func TestExtract7zReportsUnsupported(t *testing.T) {
	m, dir, _ := extractFixture(t)
	m = moveCursorTo(t, m, "broken.7z")
	updated, _ := m.Update(altKey('x'))
	m = updated.(Model)
	if m.mode != inputExtract {
		t.Fatalf("mode = %d, want the destination prompt for a .7z archive", m.mode)
	}
	m.inputBuf = filepath.Join(dir, "out")
	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("confirming should dispatch the conflict check")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "unsupported archive format") {
		t.Errorf("opErr = %v, want the unsupported archive error", m.opErr)
	}
	if m.confirmExtract {
		t.Error("an unsupported archive opened the overwrite question")
	}
}
