package app

import "testing"

// Shift+O walks the full sort cycle, including date and kind, and reports each
// mode in the status line.
func TestSortKeyCyclesThroughDateAndKind(t *testing.T) {
	m, _ := fixture(t)
	m.width, m.height = 100, 30

	want := []string{"size↓", "size↑", "date↓", "kind", "name"}
	for i, label := range want {
		updated, _ := m.Update(shiftKey('o'))
		m = updated.(Model)
		if got := m.sortOf(m.activePane).Label(); got != label {
			t.Fatalf("step %d: label = %q, want %q", i, got, label)
		}
		if wantResult := "sort: " + label; m.opResult != wantResult {
			t.Fatalf("step %d: opResult = %q, want %q", i, m.opResult, wantResult)
		}
	}
	if m.sortOf(m.activePane) != 0 {
		t.Errorf("cycle did not return to SortByName: %v", m.sortOf(m.activePane))
	}
}
