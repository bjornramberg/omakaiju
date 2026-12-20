package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

func loadDirCmd(pane int, path string) tea.Cmd {
	return loadDirModeCmd(pane, path, false)
}

// loadDirPreservingCmd refreshes a pane without resetting its cursor or its
// filter. It is the load a watcher event and a file operation ask for;
// loadDirCmd remains the navigation and explicit-refresh load, which starts at
// the top as before.
func loadDirPreservingCmd(pane int, path string) tea.Cmd {
	return loadDirModeCmd(pane, path, true)
}

func loadDirModeCmd(pane int, path string, preserve bool) tea.Cmd {
	return safeCmd("load-dir", func() tea.Msg {
		files, truncated, err := fs.ReadDirCapped(path)
		return dirLoadedMsg{pane: pane, path: path, files: files, truncated: truncated, err: err, preserve: preserve}
	})
}

// batchOpCmd applies one operation to every item in a single command and
// reports one aggregate result. Running the whole batch here rather than
// dispatching one command per entry is what keeps the outcome independent of
// completion order: there is exactly one message to apply.
//
// marks and clipboard are the selection the batch consumes. They ride along on
// the result so a failure can restore what the user would otherwise have to
// select again.
func batchOpCmd(verb, source string, items []opItem, skipped int, marks map[string]fs.Entry, clipboard *Clipboard, op func(src, dst string) error) tea.Cmd {
	return safeCmd(verb, func() tea.Msg {
		msg := fileOpMsg{verb: verb, source: source, skipped: skipped, marks: marks, clipboard: clipboard}
		for _, item := range items {
			if err := op(item.src, item.dst); err != nil {
				msg.failures = append(msg.failures, opFailure{name: item.name, path: item.src, err: err})
				continue
			}
			msg.succeeded++
		}
		return msg
	})
}

// copyProgressThreshold is the size below which a copy runs synchronously.
// Showing a bar for a handful of bytes only produces a one-frame flash, so
// small copies keep the simple path and just report a result.
const copyProgressThreshold = 1 << 20

// startCopyCmd builds the copier and performs the first step. clipboard is the
// paste selection the copy consumed, restored if the job cannot start.
func startCopyCmd(srcs []string, dstDir string, gen int, clipboard *Clipboard, skipped, replaced int, source string) tea.Cmd {
	return safeCmd("copy-start", func() tea.Msg {
		copier, err := fs.NewCopier(srcs, dstDir)
		if err != nil {
			// Nothing was copied. Name each source so the failure reads
			// like any other aggregate result.
			msg := fileOpMsg{verb: "copied", source: source, clipboard: clipboard, skipped: skipped, replaced: replaced}
			for _, src := range srcs {
				msg.failures = append(msg.failures, opFailure{name: filepath.Base(src), path: src, err: err})
			}
			return msg
		}
		return copyProgressMsg{copier: copier, gen: gen}
	})
}

// startMoveCmd builds the mover and performs the first step.
//
// A move within one filesystem is a rename, and it costs nothing. A move
// onto another filesystem — a share, say — cannot be a rename, so the entry
// is copied across, and that copy has to travel. It therefore runs through
// the same steppable machinery as a copy, and gets a progress bar and a
// cancel of its own.
//
// The marks ride along on the result so a move that fails can put the
// selection back the way it was.
func startMoveCmd(srcs []string, dstDir string, gen int, marks map[string]fs.Entry, skipped int, source string) tea.Cmd {
	return safeCmd("move-start", func() tea.Msg {
		copier, err := fs.NewMover(srcs, dstDir)
		if err != nil {
			msg := fileOpMsg{verb: "moved", source: source, skipped: skipped, marks: marks}
			for _, src := range srcs {
				msg.failures = append(msg.failures, opFailure{name: filepath.Base(src), path: src, err: err})
			}
			return msg
		}
		// A move that had nothing to copy is already finished, so it reports
		// straight away rather than flashing a progress bar for a frame.
		//
		// A rename-only move is that case even though Pending() is not zero:
		// its renames are outstanding work, but no bytes have to travel, so
		// the move is driven to completion here instead of handing a job with
		// nothing to draw to the progress loop. Every step runs until the
		// mover says it is done, and a step that fails is reported the same
		// way the progress path reports one.
		if copier.CopyPending() == 0 && copier.Pending() > 0 {
			for {
				// Capture the entry before Step runs: a failed Step drops the
				// copier's pointer to the current job.
				name := copier.CurrentName()
				path := copier.CurrentSource()
				done, stepErr := copier.Step()
				if stepErr != nil {
					return copyProgressMsg{
						copier: copier,
						gen:    gen,
						move:   true,
						err:    stepErr,
						name:   name,
						path:   path,
					}
				}
				if done {
					return copyProgressMsg{copier: copier, gen: gen, move: true, done: true}
				}
			}
		}
		return copyProgressMsg{copier: copier, gen: gen, move: true, done: copier.Pending() == 0}
	})
}

// stepCopyCmd advances the copier by one chunk.
func stepCopyCmd(copier *fs.Copier, gen int) tea.Cmd {
	return safeCmd("copy-step", func() tea.Msg {
		// A nil copier would dereference into a panic. It cannot happen
		// today, but the guard costs nothing and turns a future mistake
		// into a reported error instead of a dead session.
		if copier == nil {
			return singularResult("copied", "copy", errors.New("no copier in flight"))
		}
		// Capture the file before Step runs: a failed Step discards the
		// copier's pointer to the current job, which is exactly the file
		// the user needs named in the error.
		name := copier.CurrentName()
		path := copier.CurrentSource()
		done, err := copier.Step()
		return copyProgressMsg{copier: copier, done: done, err: err, name: name, path: path, gen: gen, move: copier.IsMove()}
	})
}

// deleteCmd permanently deletes every target as one batch and reports one
// aggregate result, so a marked set's outcome cannot race between per-entry
// messages. marks is the marked snapshot the dispatch consumed: a failed
// entry is put back into the marked set so it can be retried.
func deleteCmd(targets []fs.Entry, marks map[string]fs.Entry) tea.Cmd {
	return safeCmd("deleted", func() tea.Msg {
		msg := fileOpMsg{verb: "deleted", marks: marks}
		if len(targets) == 1 {
			msg.name = targets[0].Name
		}
		for _, e := range targets {
			if err := fs.Delete(e.Path); err != nil {
				msg.failures = append(msg.failures, opFailure{name: e.Name, path: e.Path, err: err})
				continue
			}
			msg.succeeded++
		}
		return msg
	})
}

func openCmd(path, name string) tea.Cmd {
	return safeCmd("open", func() tea.Msg {
		return openMsg{name: name, err: fs.OpenFile(path)}
	})
}

// execProcess runs an interactive command in the terminal. It is a variable so
// tests can replace the Bubble Tea call with a stub rather than launching a
// real editor or pager.
var execProcess = func(cmd *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
	return tea.ExecProcess(cmd, fn)
}

// interactiveCmd runs a terminal editor or pager over path. Stdin, Stdout and
// Stderr stay nil: tea.ExecProcess attaches them to the terminal while the TUI
// is paused, and the callback arrives once the program has exited.
func interactiveCmd(tool, verb, name string, args []string, path, displayName string) tea.Cmd {
	argv := append(append([]string{}, args...), path)
	command := exec.Command(name, argv...)
	label := strings.Join(append([]string{filepath.Base(name)}, args...), " ")
	return execProcess(command, func(err error) tea.Msg {
		return editorFinishedMsg{
			name:    displayName,
			command: label,
			verb:    verb,
			tool:    tool,
			err:     err,
		}
	})
}

// chmodCmd changes the permissions of every target as one batch and reports
// one aggregate result, so a marked set's outcome cannot race between
// per-entry messages.
func chmodCmd(targets []fs.Entry, mode os.FileMode, octal string) tea.Cmd {
	return safeCmd("chmod", func() tea.Msg {
		msg := fileOpMsg{verb: "changed permissions on", toMode: "0o" + octal}
		if len(targets) == 1 {
			msg.name = targets[0].Name
		}
		for _, e := range targets {
			if err := fs.Chmod(e.Path, mode); err != nil {
				msg.failures = append(msg.failures, opFailure{name: e.Name, path: e.Path, err: err})
				continue
			}
			msg.succeeded++
		}
		return msg
	})
}

// trashCmd moves every target into the trash as one batch. Trash reports
// the payload's new location alongside an error: once the rename has
// happened, a failure to write the .trashinfo record leaves the file in the
// trash with nothing pointing back to where it came from. That destination
// must be shown, or the user is told the delete failed while the file is no
// longer where it was. marks is the marked snapshot the dispatch consumed: a
// failed entry is put back into the marked set so it can be retried.
func trashCmd(targets []fs.Entry, marks map[string]fs.Entry) tea.Cmd {
	return safeCmd("trash", func() tea.Msg {
		msg := fileOpMsg{verb: "trashed", marks: marks}
		if len(targets) == 1 {
			msg.name = targets[0].Name
		}
		var notes []string
		moved := make(map[string]bool)
		for _, e := range targets {
			newPath, err := fs.Trash(e.Path)
			if err == nil {
				msg.succeeded++
				continue
			}
			msg.failures = append(msg.failures, opFailure{name: e.Name, path: e.Path, err: err})
			if newPath != "" {
				moved[e.Path] = true
				notes = append(notes, fmt.Sprintf("trashed %s to %s (write failed: %s)", e.Name, newPath, readableOpError(err)))
			}
		}
		if len(notes) > 0 {
			// A moved-but-unrecorded entry is named with its destination;
			// entries that never moved are named as such beside it, and the
			// count that did land is not left to arithmetic. For one entry
			// this is the single-entry wording it has always had.
			for _, f := range msg.failures {
				if !moved[f.path] {
					notes = append(notes, fmt.Sprintf("%s did not move (%s)", f.name, readableOpError(f.err)))
				}
			}
			if msg.succeeded > 0 {
				notes = append(notes, fmt.Sprintf("%d trashed", msg.succeeded))
			}
			msg.text = strings.Join(notes, "; ")
		} else if len(targets) == 1 && len(msg.failures) == 1 {
			f := msg.failures[0]
			msg.text = fmt.Sprintf("trash failed: %s did not move (%s)", f.name, readableOpError(f.err))
		}
		return msg
	})
}
