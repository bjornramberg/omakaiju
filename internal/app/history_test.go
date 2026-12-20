package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
)

// historyFixture builds a model whose left pane is in directory a, with four
// sibling directories a, b, c and d to navigate between. Siblings keep
// removing one directory from affecting the others in the failure tests.
func historyFixture(t *testing.T) (Model, string, string, string, string) {
	t.Helper()
	root := t.TempDir()
	dirs := make([]string, 4)
	for i, name := range []string{"a", "b", "c", "d"} {
		dirs[i] = filepath.Join(root, name)
		if err := os.MkdirAll(dirs[i], 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files, err := fs.ReadDir(dirs[0])
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, config.Config{ThemePath: filepath.Join(root, "none.toml")})
	m.leftPath, m.leftFiles = dirs[0], files
	m.rightPath, m.rightFiles = dirs[0], files
	m.width, m.height = 120, 40
	return m, dirs[0], dirs[1], dirs[2], dirs[3]
}

// navigateHistory performs a fresh navigation on the left pane and feeds the
// listing receipt back, so the path commits and the history commit point runs.
func navigateHistory(t *testing.T, m Model, path string) Model {
	t.Helper()
	cmd := m.beginLoad(0, path)
	if cmd == nil {
		t.Fatalf("beginLoad(%q) returned no command", path)
	}
	m, _ = feedCmd(t, m, cmd)
	return m
}

// historyKeyLoaded presses a history key and feeds its directory receipt back.
func historyKeyLoaded(t *testing.T, m Model, id string) Model {
	t.Helper()
	updated, cmd := m.Update(termKey(id))
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("%s returned no load command", id)
	}
	m, _ = feedCmd(t, m, cmd)
	return m
}

// A->B->C records A and B on the back stack; back walks to B then A while
// filling the forward stack, and forward walks back to B then C.
func TestHistoryBackAndForward(t *testing.T) {
	m, a, b, c, _ := historyFixture(t)

	m = navigateHistory(t, m, b)
	m = navigateHistory(t, m, c)
	if m.leftPath != c {
		t.Fatalf("leftPath = %q, want %q", m.leftPath, c)
	}
	if want := []string{a, b}; !slices.Equal(m.leftBack, want) {
		t.Fatalf("back = %v, want %v", m.leftBack, want)
	}
	if len(m.leftForward) != 0 {
		t.Fatalf("forward = %v, want empty", m.leftForward)
	}

	m = historyKeyLoaded(t, m, "alt+left")
	if m.leftPath != b {
		t.Errorf("after back: leftPath = %q, want %q", m.leftPath, b)
	}
	if want := []string{a}; !slices.Equal(m.leftBack, want) {
		t.Errorf("after back: back = %v, want %v", m.leftBack, want)
	}
	if want := []string{c}; !slices.Equal(m.leftForward, want) {
		t.Errorf("after back: forward = %v, want %v", m.leftForward, want)
	}

	m = historyKeyLoaded(t, m, "alt+left")
	if m.leftPath != a {
		t.Errorf("after second back: leftPath = %q, want %q", m.leftPath, a)
	}
	if len(m.leftBack) != 0 {
		t.Errorf("after second back: back = %v, want empty", m.leftBack)
	}
	if want := []string{c, b}; !slices.Equal(m.leftForward, want) {
		t.Errorf("after second back: forward = %v, want %v", m.leftForward, want)
	}

	m = historyKeyLoaded(t, m, "alt+right")
	if m.leftPath != b {
		t.Errorf("after forward: leftPath = %q, want %q", m.leftPath, b)
	}
	if want := []string{a}; !slices.Equal(m.leftBack, want) {
		t.Errorf("after forward: back = %v, want %v", m.leftBack, want)
	}
	if want := []string{c}; !slices.Equal(m.leftForward, want) {
		t.Errorf("after forward: forward = %v, want %v", m.leftForward, want)
	}

	m = historyKeyLoaded(t, m, "alt+right")
	if m.leftPath != c {
		t.Errorf("after second forward: leftPath = %q, want %q", m.leftPath, c)
	}
	if want := []string{a, b}; !slices.Equal(m.leftBack, want) {
		t.Errorf("after second forward: back = %v, want %v", m.leftBack, want)
	}
	if len(m.leftForward) != 0 {
		t.Errorf("after second forward: forward = %v, want empty", m.leftForward)
	}
}

// A fresh navigation after going back clears the forward stack.
func TestHistoryNewNavigationClearsForward(t *testing.T) {
	m, _, b, c, d := historyFixture(t)

	m = navigateHistory(t, m, b)
	m = navigateHistory(t, m, c)
	m = historyKeyLoaded(t, m, "alt+left")
	if want := []string{c}; !slices.Equal(m.leftForward, want) {
		t.Fatalf("setup: forward = %v, want %v", m.leftForward, want)
	}

	m = navigateHistory(t, m, d)
	if m.leftPath != d {
		t.Fatalf("leftPath = %q, want %q", m.leftPath, d)
	}
	if len(m.leftForward) != 0 {
		t.Errorf("new navigation should clear forward, got %v", m.leftForward)
	}
	// Going back from d returns to b, the directory actually left.
	if want := []string{b}; !slices.Equal(m.leftBack[len(m.leftBack)-1:], want) {
		t.Errorf("back top = %v, want %v", m.leftBack, want)
	}
}

// Refreshing the same directory does not add a history entry.
func TestHistoryReloadSameDirectoryDoesNotPush(t *testing.T) {
	m, a, b, _, _ := historyFixture(t)
	m = navigateHistory(t, m, b)
	backBefore := slices.Clone(m.leftBack)

	updated, cmd := m.Update(shiftKey('e'))
	m = updated.(Model)
	m = applyTrashCommands(t, m, cmd)

	if m.leftPath != b {
		t.Errorf("leftPath = %q after refresh, want %q", m.leftPath, b)
	}
	if want := []string{a}; !slices.Equal(m.leftBack, backBefore) || !slices.Equal(m.leftBack, want) {
		t.Errorf("back = %v after refresh, want %v unchanged", m.leftBack, want)
	}
	if len(m.leftForward) != 0 {
		t.Errorf("forward = %v after refresh, want empty", m.leftForward)
	}
}

// A failed navigation leaves the pane where it was and does not record the
// directory it tried to leave.
func TestHistoryFailedLoadDoesNotPush(t *testing.T) {
	m, a, b, _, _ := historyFixture(t)
	m = navigateHistory(t, m, b)
	backBefore := slices.Clone(m.leftBack)
	pathBefore := m.leftPath

	missing := filepath.Join(filepath.Dir(b), "missing")
	cmd := m.beginLoad(0, missing)
	if cmd == nil {
		t.Fatal("beginLoad to a missing directory returned no command")
	}
	updated, _ := m.Update(cmd())
	m = updated.(Model)

	if m.leftPath != pathBefore {
		t.Errorf("failed load moved the pane to %q, want %q", m.leftPath, pathBefore)
	}
	if !slices.Equal(m.leftBack, backBefore) {
		t.Errorf("failed load changed back: %v, want %v", m.leftBack, backBefore)
	}
	if want := []string{a}; !slices.Equal(m.leftBack, want) {
		t.Errorf("back = %v, want %v", m.leftBack, want)
	}
	if m.loadErr == nil {
		t.Error("failed load should set loadErr")
	}
}

// A failed history step leaves both stacks untouched so the entry is not lost
// and can be retried once the directory is back.
func TestHistoryFailedStepKeepsStacks(t *testing.T) {
	m, a, b, c, _ := historyFixture(t)
	m = navigateHistory(t, m, b)
	m = navigateHistory(t, m, c)

	if err := os.RemoveAll(b); err != nil {
		t.Fatal(err)
	}
	updated, cmd := m.Update(termKey("alt+left"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("alt+left should dispatch a load")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	if m.leftPath != c {
		t.Errorf("failed back moved the pane to %q, want %q", m.leftPath, c)
	}
	if want := []string{a, b}; !slices.Equal(m.leftBack, want) {
		t.Errorf("back = %v, want %v", m.leftBack, want)
	}
	if len(m.leftForward) != 0 {
		t.Errorf("forward = %v, want empty", m.leftForward)
	}
	if m.loadErr == nil {
		t.Error("failed history step should set loadErr")
	}
}

// Empty stacks answer with a plain result line rather than an error.
func TestHistoryEmptyStacksReportPlainResult(t *testing.T) {
	m, _, _, _, _ := historyFixture(t)

	updated, cmd := m.Update(termKey("alt+left"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("alt+left with empty history should not dispatch anything")
	}
	if m.opResult != "no previous directory" {
		t.Errorf("opResult = %q, want %q", m.opResult, "no previous directory")
	}
	if m.opErr != nil {
		t.Errorf("empty back stack should not set opErr, got %v", m.opErr)
	}

	updated, cmd = m.Update(termKey("alt+right"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("alt+right with empty history should not dispatch anything")
	}
	if m.opResult != "no next directory" {
		t.Errorf("opResult = %q, want %q", m.opResult, "no next directory")
	}
	if m.opErr != nil {
		t.Errorf("empty forward stack should not set opErr, got %v", m.opErr)
	}
}

// Each pane has its own history stacks.
func TestHistoryIsPerPane(t *testing.T) {
	m, a, b, _, _ := historyFixture(t)

	cmd := m.beginLoad(1, b)
	if cmd == nil {
		t.Fatal("beginLoad on the right pane returned no command")
	}
	m, _ = feedCmd(t, m, cmd)

	if m.rightPath != b {
		t.Fatalf("rightPath = %q, want %q", m.rightPath, b)
	}
	if want := []string{a}; !slices.Equal(m.rightBack, want) {
		t.Errorf("rightBack = %v, want %v", m.rightBack, want)
	}
	if len(m.leftBack) != 0 || len(m.leftForward) != 0 {
		t.Errorf("left history changed: back=%v forward=%v", m.leftBack, m.leftForward)
	}
}

// pushHistory drops the oldest entries once the stack is at its limit.
func TestPushHistoryBounds(t *testing.T) {
	var stack []string
	total := historyLimit + 25
	for i := 0; i < total; i++ {
		stack = pushHistory(stack, fmt.Sprintf("/dir/%03d", i))
	}
	if len(stack) != historyLimit {
		t.Fatalf("len = %d, want %d", len(stack), historyLimit)
	}
	if stack[0] != fmt.Sprintf("/dir/%03d", total-historyLimit) {
		t.Errorf("oldest = %q, want %q", stack[0], fmt.Sprintf("/dir/%03d", total-historyLimit))
	}
	if last := stack[len(stack)-1]; last != fmt.Sprintf("/dir/%03d", total-1) {
		t.Errorf("newest = %q, want %q", last, fmt.Sprintf("/dir/%03d", total-1))
	}
}
