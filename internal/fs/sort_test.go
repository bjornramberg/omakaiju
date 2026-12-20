package fs

import "testing"

// Date sorts newest first within the directory and file groups, keeping the
// directories-first convention of every other mode.
func TestSortByDateDescOrdersNewestFirst(t *testing.T) {
	entries := []Entry{
		{Name: "dold", IsDir: true, ModTime: 100},
		{Name: "dnew", IsDir: true, ModTime: 300},
		{Name: "a.txt", ModTime: 100},
		{Name: "b.txt", ModTime: 300},
		{Name: "c.txt", ModTime: 200},
	}
	SortEntriesBy(entries, SortByDateDesc)

	want := []string{"dnew", "dold", "b.txt", "c.txt", "a.txt"}
	for i, name := range want {
		if entries[i].Name != name {
			got := make([]string, len(entries))
			for j, e := range entries {
				got[j] = e.Name
			}
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// Equal modification times fall back to case-insensitive name so the order is
// deterministic.
func TestSortByDateDescTiesBreakByName(t *testing.T) {
	entries := []Entry{
		{Name: "Beta.txt", ModTime: 200},
		{Name: "alpha.txt", ModTime: 200},
		{Name: "gamma.txt", ModTime: 200},
	}
	SortEntriesBy(entries, SortByDateDesc)
	want := []string{"alpha.txt", "Beta.txt", "gamma.txt"}
	for i, name := range want {
		if entries[i].Name != name {
			t.Fatalf("entry %d = %q, want %q", i, entries[i].Name, name)
		}
	}
}

// Kind puts directories first, then groups files by extension
// case-insensitively, and orders within a group by name.
func TestSortByKindGroupsByExtensionCaseInsensitively(t *testing.T) {
	entries := []Entry{
		{Name: "zdir", IsDir: true},
		{Name: "adir", IsDir: true},
		{Name: "plain"},
		{Name: "b.MD"},
		{Name: "a.md"},
		{Name: "z.TXT"},
		{Name: "m.txt"},
	}
	SortEntriesBy(entries, SortByKind)

	want := []string{"adir", "zdir", "plain", "a.md", "b.MD", "m.txt", "z.TXT"}
	for i, name := range want {
		if entries[i].Name != name {
			got := make([]string, len(entries))
			for j, e := range entries {
				got[j] = e.Name
			}
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// The sort key cycles through every mode and back to name.
func TestSortModeNextCyclesThroughEveryMode(t *testing.T) {
	want := []SortMode{
		SortBySizeDesc,
		SortBySizeAsc,
		SortByDateDesc,
		SortByKind,
		SortByName,
	}
	mode := SortByName
	for i, next := range want {
		mode = mode.Next()
		if mode != next {
			t.Fatalf("step %d: Next() = %v, want %v", i, mode, next)
		}
	}
}
