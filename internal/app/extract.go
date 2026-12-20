package app

import (
	"fmt"
	"path/filepath"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// extractPlan is an extraction held at the overwrite question. It carries the
// archive, destination and conflicts the destination prompt resolved, so the
// answer acts on the plan that asked rather than on whatever is under the
// cursor later.
type extractPlan struct {
	archive   string
	dest      string
	pane      int
	conflicts []string
}

// extractConflictsMsg reports the destination names an extraction would
// replace. The receipt either opens the overwrite question or starts the
// extraction when the destination is free.
type extractConflictsMsg struct {
	archive   string
	dest      string
	pane      int
	conflicts []string
	err       error
}

// extractResultMsg reports a finished extraction. The counts travel alongside
// any error so a stopped extraction still says how much landed.
type extractResultMsg struct {
	archive string
	dest    string
	pane    int
	result  fs.ExtractResult
	err     error
}

// startExtract opens the destination prompt for the archive under the cursor.
// Only a file DetectFileType calls an archive gets the prompt; a .7z is still
// classified as an archive and fails with the reader's unsupported error when
// the check runs, because there is no extractor for it.
func (m Model) startExtract() (tea.Model, tea.Cmd) {
	if m.refuseWhileLoading(m.activePane) {
		return m, nil
	}
	if m.onParentRow(m.activePane) {
		m.opResult = "the parent directory cannot be extracted"
		return m, nil
	}
	files := m.visibleFiles(m.activePane)
	cursor := m.rawCursor(m.activePane)
	if cursor < 0 || cursor >= len(files) {
		return m, nil
	}
	entry := files[cursor]
	if entry.IsDir || fs.DetectFileType(entry.Path) != fs.FileTypeArchive {
		m.opResult = "not an archive"
		return m, nil
	}
	dir := filepath.Dir(entry.Path)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	m.extractTarget = entry.Path
	m.mode = inputExtract
	m.inputBuf = dir
	return m, nil
}

// extractConflictCheckCmd checks the destination for existing names off the
// event loop; ArchiveConflicts walks the archive and stats each target.
func extractConflictCheckCmd(archive, dest string, pane int) tea.Cmd {
	return safeCmd("extract-conflicts", func() tea.Msg {
		conflicts, err := fs.ArchiveConflicts(archive, dest)
		return extractConflictsMsg{archive: archive, dest: dest, pane: pane, conflicts: conflicts, err: err}
	})
}

func (m Model) applyExtractConflicts(msg extractConflictsMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.opErr = msg.err
		m.opResult = ""
		return m, nil
	}
	if len(msg.conflicts) > 0 {
		m.extractPlan = &extractPlan{
			archive:   msg.archive,
			dest:      msg.dest,
			pane:      msg.pane,
			conflicts: msg.conflicts,
		}
		m.confirmExtract = true
		m.opErr = nil
		m.opResult = ""
		return m, nil
	}
	return m.startExtraction(msg.archive, msg.dest, msg.pane, false)
}

// extractConflictQuestion names the count and the destination the replacement
// would affect. Enter and Esc are the safe answer; only an affirmative key
// starts the overwrite extraction.
func extractConflictQuestion(plan *extractPlan) string {
	if plan == nil || len(plan.conflicts) == 0 {
		return "Replace existing files?"
	}
	return fmt.Sprintf("Replace %d existing file(s) in %s?", len(plan.conflicts), plan.dest)
}

func (m Model) handleConfirmExtract(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	plan := m.extractPlan
	if plan == nil {
		m.confirmExtract = false
		return m, nil
	}
	switch keyID(msg) {
	case "y", "Y", "o", "O":
		m.closeExtractPrompt()
		return m.startExtraction(plan.archive, plan.dest, plan.pane, true)
	case "n", "N", "esc", "enter":
		// Enter and Esc are the safe answers and dismiss the question without
		// changing the destination.
		m.closeExtractPrompt()
		return m, nil
	}
	return m, nil
}

func (m *Model) closeExtractPrompt() {
	m.confirmExtract = false
	m.extractPlan = nil
}

// startExtraction dispatches the whole extraction as one blocking command.
// There is no progress bar or cancel in this version: the command runs to
// completion off the event loop and reports the counts when it lands.
func (m Model) startExtraction(archive, dest string, pane int, overwrite bool) (tea.Model, tea.Cmd) {
	m.opErr = nil
	m.opResult = "extracting " + filepath.Base(archive) + "..."
	return m, extractCmd(archive, dest, pane, fs.ExtractOptions{Overwrite: overwrite})
}

func extractCmd(archive, dest string, pane int, opts fs.ExtractOptions) tea.Cmd {
	return safeCmd("extract", func() tea.Msg {
		result, err := fs.ExtractArchive(archive, dest, opts)
		return extractResultMsg{archive: archive, dest: dest, pane: pane, result: result, err: err}
	})
}

func extractResultLine(res fs.ExtractResult, dest string) string {
	word := "files"
	if res.Files == 1 {
		word = "file"
	}
	line := fmt.Sprintf("extracted %d %s to %s", res.Files, word, dest)
	if res.Skipped > 0 {
		line += fmt.Sprintf(" (%d skipped)", res.Skipped)
	}
	return line
}

func (m Model) applyExtractResult(msg extractResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if msg.result.Files > 0 || msg.result.Dirs > 0 || msg.result.Skipped > 0 {
			m.opErr = fmt.Errorf("%s: %w", extractResultLine(msg.result, msg.dest), msg.err)
		} else {
			m.opErr = msg.err
		}
		m.opResult = ""
	} else {
		m.opErr = nil
		m.opResult = extractResultLine(msg.result, msg.dest)
	}
	return m, m.reloadPanesCmd()
}
