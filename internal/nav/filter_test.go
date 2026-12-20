package nav

import (
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"
)

func filterFixture() []fs.Entry {
	const day = int64(86400)
	now := int64(1_700_000_000)
	return []fs.Entry{
		{Name: "alpha.txt", Size: 100, ModTime: now - 1*day},
		{Name: "beta.GO", Size: 2048, ModTime: now - 10*day},
		{Name: "gamma.tar.gz", Size: 4096, ModTime: now - 30*day},
		{Name: "subdir", IsDir: true, Size: 4096, ModTime: now - 2*day},
		{Name: "work notes.md", Size: 512, ModTime: now - 5*day},
		{Name: ".hidden", Size: 1, ModTime: now},
		{Name: "size:abc", Size: 3, ModTime: now - 20*day},
	}
}

func names(entries []fs.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
	}
	return out
}

func hasName(entries []fs.Entry, name string) bool {
	for _, e := range entries {
		if e.Name == name {
			return true
		}
	}
	return false
}

func assertNames(t *testing.T, got []fs.Entry, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("filter returned %v, want %v", names(got), want)
	}
	for i, w := range want {
		if got[i].Name != w {
			t.Fatalf("filter returned %v, want %v", names(got), want)
		}
	}
}

func TestFilterLegacySubstringWhenNoCriteria(t *testing.T) {
	files := []fs.Entry{
		{Name: "my file.txt"},
		{Name: "my other file.txt"},
		{Name: "plain.txt"},
	}
	// Multi-word queries still match as one whole substring, spaces included.
	assertNames(t, filterEntriesAt(files, "file.txt", 0), "my file.txt", "my other file.txt")
	assertNames(t, filterEntriesAt(files, "my file.txt", 0), "my file.txt")
	assertNames(t, filterEntriesAt(files, "MY", 0), "my file.txt", "my other file.txt")
	// A colon that does not name a criterion stays a plain substring.
	assertNames(t, filterEntriesAt(files, "note:1", 0))
	assertNames(t, filterEntriesAt([]fs.Entry{{Name: "size:abc"}}, "size:abc", 0), "size:abc")
}

func TestFilterExt(t *testing.T) {
	files := filterFixture()
	assertNames(t, filterEntriesAt(files, "ext:go", 1_700_000_000), "beta.GO")
	assertNames(t, filterEntriesAt(files, "EXT:.TXT", 1_700_000_000), "alpha.txt")
	assertNames(t, filterEntriesAt(files, "ext:gz", 1_700_000_000), "gamma.tar.gz")
	assertNames(t, filterEntriesAt(files, "ext:.Go", 1_700_000_000), "beta.GO")
	assertNames(t, filterEntriesAt(files, "ext:txt", 1_700_000_000), "alpha.txt")
}

func TestFilterKind(t *testing.T) {
	files := filterFixture()
	assertNames(t, filterEntriesAt(files, "kind:dir", 1_700_000_000), "subdir")
	assertNames(t, filterEntriesAt(files, "KIND:FILE", 1_700_000_000),
		"alpha.txt", "beta.GO", "gamma.tar.gz", "work notes.md", ".hidden", "size:abc")
}

func TestFilterSizeOperatorsAndUnits(t *testing.T) {
	const now = 1_700_000_000
	files := []fs.Entry{
		{Name: "empty", Size: 0},
		{Name: "one", Size: 1},
		{Name: "k", Size: 1024},
		{Name: "m", Size: 1024 * 1024},
		{Name: "g", Size: 1024 * 1024 * 1024},
	}
	assertNames(t, filterEntriesAt(files, "size:0", now), "empty")
	assertNames(t, filterEntriesAt(files, "size:=1", now), "one")
	assertNames(t, filterEntriesAt(files, "size:1k", now), "k")
	assertNames(t, filterEntriesAt(files, "size:1K", now), "k")
	assertNames(t, filterEntriesAt(files, "size:1m", now), "m")
	assertNames(t, filterEntriesAt(files, "size:1g", now), "g")
	assertNames(t, filterEntriesAt(files, "size:1b", now), "one")
	assertNames(t, filterEntriesAt(files, "size:>=1k", now), "k", "m", "g")
	assertNames(t, filterEntriesAt(files, "size:>1k", now), "m", "g")
	assertNames(t, filterEntriesAt(files, "size:<=1k", now), "empty", "one", "k")
	assertNames(t, filterEntriesAt(files, "size:<1k", now), "empty", "one")
	assertNames(t, filterEntriesAt(files, "size:>=0", now), "empty", "one", "k", "m", "g")
	// Boundary equality is included by >= and <=.
	assertNames(t, filterEntriesAt([]fs.Entry{{Name: "x", Size: 2048}}, "size:<=2k", now), "x")
	assertNames(t, filterEntriesAt([]fs.Entry{{Name: "x", Size: 2048}}, "size:>2k", now))
}

func TestFilterNewerOlder(t *testing.T) {
	const now = 1_700_000_000
	const day = int64(86400)
	files := []fs.Entry{
		{Name: "now", ModTime: now},
		{Name: "edge", ModTime: now - 3*day},
		{Name: "old", ModTime: now - 3*day - 1},
		{Name: "future", ModTime: now + day},
	}
	// Within the last n days includes the boundary.
	assertNames(t, filterEntriesAt(files, "newer:3d", now), "now", "edge", "future")
	assertNames(t, filterEntriesAt(files, "newer:3", now), "now", "edge", "future")
	assertNames(t, filterEntriesAt(files, "newer:0d", now), "now", "future")
	// Older than the cutoff excludes the boundary.
	assertNames(t, filterEntriesAt(files, "older:3d", now), "old")
	assertNames(t, filterEntriesAt(files, "older:3", now), "old")
	assertNames(t, filterEntriesAt(files, "older:0d", now), "edge", "old")
}

func TestFilterCombinationsAndPlainTokens(t *testing.T) {
	files := filterFixture()
	const now = 1_700_000_000
	// Criteria combine with AND and with plain name substrings.
	assertNames(t, filterEntriesAt(files, "ext:go kind:file beta", now), "beta.GO")
	assertNames(t, filterEntriesAt(files, "kind:file size:>3k newer:15d", now))
	assertNames(t, filterEntriesAt(files, "kind:file size:>=1k newer:15d", now), "beta.GO")
	assertNames(t, filterEntriesAt(files, "kind:file work notes", now), "work notes.md")
}

func TestFilterMalformedTokensFallBackToSubstring(t *testing.T) {
	const now = 1_700_000_000
	files := []fs.Entry{
		{Name: "size:abc", Size: 10},
		{Name: "kind:banana", Size: 20},
		{Name: "ordinary.txt", Size: 30},
	}
	// A malformed criterion token is matched as a plain substring and, with
	// no valid criterion in the query, the whole string stays one substring.
	assertNames(t, filterEntriesAt(files, "size:abc", now), "size:abc")
	assertNames(t, filterEntriesAt(files, "kind:banana", now), "kind:banana")
	assertNames(t, filterEntriesAt(files, "size:abc kind:banana", now))
	// A malformed token alongside a valid criterion is a plain ANDed token
	// that matches names containing it.
	assertNames(t, filterEntriesAt(files, "kind:file kind:banana", now), "kind:banana")
	assertNames(t, filterEntriesAt(files, "size:>0 size:abc", now), "size:abc")
	// Malformed size forms are not criteria.
	for _, q := range []string{"size:", "size:abc", "size:1x", "size:-1", "ext:", "newer:", "newer:xd", "older:", "kind:banana"} {
		if _, ok := parseCriterion(q, now); ok {
			t.Errorf("parseCriterion(%q) accepted a malformed token", q)
		}
	}
}

func TestFilterEmptyQueryReturnsAll(t *testing.T) {
	files := filterFixture()
	got := FilterEntries(files, "")
	if len(got) != len(files) {
		t.Fatalf("empty query returned %d entries, want %d", len(got), len(files))
	}
}

func TestFilterCaseInsensitivePlainTokensWithCriteria(t *testing.T) {
	files := filterFixture()
	got := filterEntriesAt(files, "kind:FILE ALPHA", 1_700_000_000)
	assertNames(t, got, "alpha.txt")
	if !hasName(got, "alpha.txt") {
		t.Fatal("alpha.txt missing")
	}
}
