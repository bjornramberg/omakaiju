package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"

	tea "charm.land/bubbletea/v2"
)

// A panic in the update path must not end the session. The terminal is
// restored by the runtime, but the user still loses their panes, their
// cursor and any pending work — the worst possible response to a bug.
func TestUpdateSurvivesPanic(t *testing.T) {
	m, _ := fixture(t)
	m.updateHook = func() { panic("boom") }

	updated, cmd := m.Update(key('a'))
	if cmd != nil {
		t.Error("a recovered panic must not dispatch a command")
	}

	m2, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", updated)
	}
	if !m2.Crashed() {
		t.Error("the crash was not recorded")
	}

	reports := m2.CrashReports()
	if len(reports) != 1 {
		t.Fatalf("got %d crash reports, want 1", len(reports))
	}
	if reports[0].Where != "update" {
		t.Errorf("crash site = %q, want %q", reports[0].Where, "update")
	}
	if !strings.Contains(reports[0].Err, "boom") {
		t.Errorf("crash error = %q, want it to mention the panic value", reports[0].Err)
	}
	if reports[0].Stack == "" {
		t.Error("the crash report carries no stack")
	}
}

// The failed update is discarded and the pre-update state is handed back, so
// a keypress that trips a bug does not half-apply.
func TestUpdatePanicKeepsPreUpdateState(t *testing.T) {
	m, _ := fixture(t)
	m.leftCursor = 2
	m.updateHook = func() { panic("boom") }

	updated, _ := m.Update(arrow(tea.KeyDown))
	m2 := updated.(Model)

	if m2.leftCursor != 2 {
		t.Errorf("leftCursor = %d, want 2 (the pre-update state)", m2.leftCursor)
	}
}

// A marked set changed by the failed update must be discarded with the rest
// of it. Model is copied by value, but the map is a reference, so an in-place
// mark would survive the recovery and leave the user with a selection they
// never confirmed.
func TestUpdatePanicDiscardsMarkedMutation(t *testing.T) {
	m, dir := fixture(t)
	keep := filepath.Join(dir, "alpha.txt")
	m.marked = map[string]fs.Entry{
		keep: {Name: "alpha.txt", Path: keep},
	}
	m.leftCursor = indexOf(m.visibleFiles(0), "beta.txt")
	if m.leftCursor < 0 {
		t.Fatal("beta.txt missing from the listing")
	}
	m.updateAfterHook = func() { panic("boom") }

	// Shift+M marks beta.txt, which would add it to the shared map.
	updated, _ := m.Update(shiftKey('m'))
	m2 := updated.(Model)

	if !m2.Crashed() {
		t.Fatal("the crash was not recorded")
	}
	if len(m2.marked) != 1 {
		t.Fatalf("marked = %v, want only the pre-update entry", m2.marked)
	}
	if _, ok := m2.marked[keep]; !ok {
		t.Errorf("marked = %v, want %s still marked", m2.marked, keep)
	}
}

// Closing the finder replaces its result slice rather than clearing it. Model
// is copied by value, but a slice is a reference: an in-place clear would wipe
// the results the pre-update model still holds, so the state crash recovery
// hands back would no longer be what the user had.
func TestUpdatePanicKeepsFuzzyResults(t *testing.T) {
	m := fuzzyKeysModel(t)
	want := append([]string(nil), m.fuzzyResults...)
	if len(want) == 0 {
		t.Fatal("the fixture has no fuzzy results")
	}
	m.updateAfterHook = func() { panic("boom") }

	// Esc closes the finder, which drops its results before the fault.
	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m2 := updated.(Model)

	if !m2.Crashed() {
		t.Fatal("the crash was not recorded")
	}
	if !slices.Equal(m2.fuzzyResults, want) {
		t.Errorf("fuzzyResults = %q, want the pre-update results %q", m2.fuzzyResults, want)
	}
}

// The walked file list has the same aliasing: closing the finder must not
// empty the tree the pre-update model still references.
func TestUpdatePanicKeepsFuzzyFiles(t *testing.T) {
	m := fuzzyKeysModel(t)
	want := append([]string(nil), m.fuzzyAllFiles...)
	if len(want) == 0 {
		t.Fatal("the fixture has no walked files")
	}
	m.updateAfterHook = func() { panic("boom") }

	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m2 := updated.(Model)

	if !m2.Crashed() {
		t.Fatal("the crash was not recorded")
	}
	if !slices.Equal(m2.fuzzyAllFiles, want) {
		t.Errorf("fuzzyAllFiles = %q, want the pre-update walk %q", m2.fuzzyAllFiles, want)
	}
}

// Sorting must not reorder the caller's backing array: an in-place sort in a
// handler would leak out of a failed update, just like an in-place mark.
func TestApplySortLeavesTheCallersSliceAlone(t *testing.T) {
	m, _ := fixture(t)

	original := []fs.Entry{
		{Name: "b.txt", Path: "/b", Size: 1},
		{Name: "a.txt", Path: "/a", Size: 2},
	}
	m.leftFiles = append([]fs.Entry(nil), original...)
	m.leftSort = fs.SortByName
	m.applySort(0)

	if m.leftFiles[0].Name != "a.txt" {
		t.Errorf("the model's listing was not sorted: %v", m.leftFiles)
	}
	if original[0].Name != "b.txt" {
		t.Errorf("the caller's slice was reordered in place: %v", original)
	}
}

// A filtered listing is the filter's own slice, so a caller that changed it
// cannot change the model's raw backing array. The unfiltered listing is
// handed out directly as a read-only view (see visibleFiles).
func TestFilteredVisibleFilesDoesNotExposeTheModelsArray(t *testing.T) {
	m, _ := fixture(t)
	m.leftFilter = "a"

	files := m.visibleFiles(0)
	if len(files) == 0 {
		t.Fatal("the filtered fixture listing is empty")
	}
	files[0] = fs.Entry{Name: "hijacked"}
	for _, entry := range m.leftFiles {
		if entry.Name == "hijacked" {
			t.Error("filtered visibleFiles handed out the model's backing array")
		}
	}
}

// The crash is reported to the user in the bottom bar, not swallowed.
func TestCrashErrorIsShownInTheBottomBar(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m.updateHook = func() { panic("boom") }

	updated, _ := m.Update(key('a'))
	m2 := updated.(Model)

	view := m2.View().Content
	if !strings.Contains(view, "internal error") {
		t.Errorf("the crash should be reported in the view, got:\n%s", view)
	}
}

// A panic in the render path must not end the session either.
func TestViewSurvivesPanic(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m.viewHook = func() { panic("boom") }

	view := m.View()
	if view.Content == "" {
		t.Fatal("View returned nothing after a panic")
	}
	if !strings.Contains(view.Content, "internal error") {
		t.Errorf("the fallback frame should say what happened, got:\n%s", view.Content)
	}
	if !strings.Contains(view.Content, "boom") {
		t.Errorf("the fallback frame should carry the panic value, got:\n%s", view.Content)
	}
}

// The next frame tries again, so a transient fault costs one frame rather
// than the session.
func TestViewRecoversAfterAPanic(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40

	boom := true
	m.viewHook = func() {
		if boom {
			panic("boom")
		}
	}

	if !strings.Contains(m.View().Content, "internal error") {
		t.Fatal("the first frame should have shown the fallback")
	}

	boom = false
	if strings.Contains(m.View().Content, "internal error") {
		t.Error("the frame after the fault should render normally again")
	}
}

// A panic in a command goroutine becomes a message instead of the end of
// the program.
func TestCmdPanicBecomesAMessage(t *testing.T) {
	cmd := safeCmd("test-cmd", func() tea.Msg { panic("boom") })

	msg := cmd()
	pm, ok := msg.(panicMsg)
	if !ok {
		t.Fatalf("the command returned %T, want panicMsg", msg)
	}
	if pm.report.Where != "test-cmd" {
		t.Errorf("crash site = %q, want %q", pm.report.Where, "test-cmd")
	}
	if !strings.Contains(fmt.Sprint(pm.report.Err), "boom") {
		t.Errorf("crash error = %q, want it to mention the panic value", pm.report.Err)
	}
}

// A command panic is delivered to Update and reported, not fatal.
func TestCmdPanicIsReportedToTheUser(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 120, 40

	cmd := safeCmd("test-cmd", func() tea.Msg { panic("boom") })
	updated, next := m.Update(cmd())
	m2 := updated.(Model)

	if next != nil {
		t.Error("a recovered command panic must not dispatch a command")
	}
	if !m2.Crashed() {
		t.Error("the command crash was not recorded")
	}
	if !strings.Contains(m2.View().Content, "internal error") {
		t.Error("the crash should be reported in the view")
	}
}

// Repeats of the same crash site are free: a transient failure that recurs
// on the next frame is exactly what the recovery is for.
func TestRepeatedCrashAtOneSiteDoesNotEndTheSession(t *testing.T) {
	m, _ := fixture(t)
	m.updateHook = func() { panic("boom") }

	for i := 0; i < 10; i++ {
		updated, cmd := m.Update(key('a'))
		if cmd != nil {
			t.Fatalf("crash %d ended the session", i+1)
		}
		if !updated.(Model).Crashed() {
			t.Fatalf("crash %d was not recorded", i+1)
		}
	}
}

// A spread of unrelated failures means the state is no longer trustworthy,
// so the app quits cleanly instead of limping on.
func TestCrashBudgetEndsTheSession(t *testing.T) {
	m, _ := fixture(t)

	// Each site is distinct, so each one spends budget.
	for i := 0; i < crashBudget; i++ {
		cmd := safeCmd(siteName(i), func() tea.Msg { panic("boom") })
		updated, next := m.Update(cmd())
		if next != nil {
			t.Fatalf("crash %d ended the session early", i+1)
		}
		m = updated.(Model)
	}

	// The next distinct site is one too many.
	cmd := safeCmd(siteName(crashBudget), func() tea.Msg { panic("boom") })
	_, next := m.Update(cmd())
	if next == nil {
		t.Fatal("the crash budget did not end the session")
	}
}

// The same site crashing over and over does not spend the budget.
func TestCrashBudgetCountsDistinctSites(t *testing.T) {
	m, _ := fixture(t)

	for i := 0; i < crashBudget*3; i++ {
		cmd := safeCmd("one-site", func() tea.Msg { panic("boom") })
		updated, next := m.Update(cmd())
		if next != nil {
			t.Fatalf("the session ended after %d repeats of one site", i+1)
		}
		m = updated.(Model)
	}
}

// The exit report carries what a bug report needs.
func TestCrashReportsAreFormatted(t *testing.T) {
	m, _ := fixture(t)
	m.updateHook = func() { panic("boom") }
	updated, _ := m.Update(key('a'))

	reports := updated.(Model).CrashReports()
	out := FormatCrashReports(reports)
	if out == "" {
		t.Fatal("the crash report is empty")
	}
	for _, want := range []string{"omakaiju", "update", "boom", "goroutine"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report is missing %q:\n%s", want, out)
		}
	}
}

// Crash text is untrusted: a panic value, a path it mentions or a stack can
// carry escape sequences from filesystem data. The formatted report, the
// crash view and the bottom-bar error must not hand those to the terminal.
func TestCrashTextSanitizesControlSequences(t *testing.T) {
	const inject = "\x1b[2J\x1b]0;pwned\x07"
	out := FormatCrashReports([]CrashReport{{
		Where: "update" + inject,
		Err:   "boom " + inject + "\x00",
		Stack: "goroutine 1 [running]:\n\tfile.go:10 +0x1 " + inject + "\n",
	}})
	for _, bad := range []string{"\x1b", "\x07", "\x00"} {
		if strings.Contains(out, bad) {
			t.Errorf("formatted crash report leaked %q:\n%q", bad, out)
		}
	}
	// The stack stays readable: line breaks and tabs survive sanitisation.
	if !strings.Contains(out, "\tfile.go:10") {
		t.Errorf("formatted crash report lost the stack's tab indentation:\n%q", out)
	}

	m, _ := fixture(t)
	m.width, m.height = 120, 40
	view := m.crashViewText(crashReport{
		Where: "update" + inject,
		Err:   fmt.Errorf("boom %s", inject),
		Stack: []byte("goroutine 1 [running]:\n" + inject),
	})
	for _, bad := range []string{"\x1b", "\x07"} {
		if strings.Contains(view, bad) {
			t.Errorf("crash view leaked %q:\n%q", bad, view)
		}
	}

	bar := crashError(crashReport{Where: "update" + inject, Err: fmt.Errorf("boom %s", inject)}, 1)
	for _, bad := range []string{"\x1b", "\x07"} {
		if strings.Contains(bar.Error(), bad) {
			t.Errorf("crash error leaked %q:\n%q", bad, bar.Error())
		}
	}
}

// A model built without the constructor still recovers, because the crash
// state is reached through nil-safe accessors.
func TestCrashRecoveryWorksOnAZeroModel(t *testing.T) {
	var m Model
	m.updateHook = func() { panic("boom") }

	updated, cmd := m.Update(key('a'))
	if cmd != nil {
		t.Error("a recovered panic must not dispatch a command")
	}
	if !updated.(Model).Crashed() {
		t.Error("the crash was not recorded on a zero model")
	}
}

func siteName(i int) string {
	return "site-" + string(rune('a'+i))
}

// With OMAKAIJU_DEBUG_LOG set, a failing command leaves a timestamped line
// with the full error chain, so a failure the bottom bar had to shorten can
// still be diagnosed. Without it, logging costs nothing and writes nothing.
func TestDebugLogCapturesCommandFailures(t *testing.T) {
	log := filepath.Join(t.TempDir(), "debug.log")
	t.Setenv("OMAKAIJU_DEBUG_LOG", log)

	cmd := safeCmd("copy-step", func() tea.Msg {
		return fileOpMsg{verb: "copied", failures: []opFailure{{
			name: "big.bin",
			path: "/mnt/movies/big.bin",
			err:  fmt.Errorf("copy: cannot set mode -rwxr-xr-x on /mnt/movies/big.bin: operation not permitted"),
		}}}
	})
	if _, ok := cmd().(fileOpMsg); !ok {
		t.Fatal("expected the command's own message back")
	}

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("reading the debug log: %v", err)
	}
	for _, want := range []string{"copy-step", "big.bin", "/mnt/movies/big.bin", "cannot set mode", "operation not permitted"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("debug log = %q, want it to contain %q", data, want)
		}
	}
}

// Without the variable, a failing command writes nothing anywhere.
func TestDebugLogWritesNothingByDefault(t *testing.T) {
	t.Setenv("OMAKAIJU_DEBUG_LOG", "")
	cmd := safeCmd("copy-step", func() tea.Msg {
		return fileOpMsg{verb: "copied", failures: []opFailure{{name: "a", err: fmt.Errorf("boom")}}}
	})
	cmd()
}

// The debug log is created private to the user, and a file left world-readable
// by an older version is tightened the next time it is written.
func TestDebugLogIsPrivate(t *testing.T) {
	log := filepath.Join(t.TempDir(), "debug.log")
	debugLogErrors(log, "copy-step", []error{fmt.Errorf("boom")})

	info, err := os.Stat(log)
	if err != nil {
		t.Fatalf("stat the debug log: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("debug log mode = %o, want 0600", got)
	}

	if err := os.Chmod(log, 0o644); err != nil {
		t.Fatalf("loosening the debug log mode: %v", err)
	}
	debugLogErrors(log, "copy-step", []error{fmt.Errorf("boom")})
	info, err = os.Stat(log)
	if err != nil {
		t.Fatalf("stat the debug log: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("debug log mode after an existing file was tightened = %o, want 0600", got)
	}
}

// A symlink at the log path must not redirect an append, even if its target
// already exists and is writable.
func TestDebugLogRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.log")
	log := filepath.Join(dir, "debug.log")
	const original = "do not append\n"
	if err := os.WriteFile(target, []byte(original), 0o600); err != nil {
		t.Fatalf("writing the symlink target: %v", err)
	}
	if err := os.Symlink(target, log); err != nil {
		t.Fatalf("creating the symlink: %v", err)
	}

	debugLogErrors(log, "copy-step", []error{fmt.Errorf("boom")})

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("reading the symlink target: %v", err)
	}
	if string(data) != original {
		t.Errorf("the symlink target changed to %q, want %q", data, original)
	}
}

// A failing command must not be able to grow the log without bound.
func TestDebugLogStopsAtSizeCap(t *testing.T) {
	log := filepath.Join(t.TempDir(), "debug.log")
	if err := os.WriteFile(log, []byte(strings.Repeat("x", debugLogMaxBytes-1)), 0o600); err != nil {
		t.Fatalf("filling the debug log: %v", err)
	}

	debugLogErrors(log, "copy-step", []error{fmt.Errorf("boom")})

	info, err := os.Stat(log)
	if err != nil {
		t.Fatalf("stat the debug log: %v", err)
	}
	if info.Size() > debugLogMaxBytes {
		t.Errorf("debug log size = %d, want at most %d", info.Size(), debugLogMaxBytes)
	}
	if info.Size() != debugLogMaxBytes-1 {
		t.Errorf("debug log size = %d, want the oversized entry dropped at %d", info.Size(), debugLogMaxBytes-1)
	}
}
