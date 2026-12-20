package ui

import (
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
)

// renderedLines counts the rows a rendered string occupies. The bottom bar
// reserves Layout.BottomBarHeight rows, so every state has to render exactly
// that many.
func renderedLines(s string) int {
	return strings.Count(s, "\n") + 1
}

// A copy in flight must not shrink the bar: the panes above it would move at
// the moment the user starts watching the copy.
func TestBottomBarProgressKeepsBarHeight(t *testing.T) {
	theme := config.DefaultTheme()
	want := NewLayout(80, 24, theme).BottomBarHeight()

	idle := NewBottomBar(80, theme)
	if got := renderedLines(idle.Render()); got != want {
		t.Fatalf("idle bar is %d rows, want %d", got, want)
	}

	p := testProgress(2359296, 4718592, 50, 3, 28)
	busy := NewBottomBar(80, theme)
	busy.Progress = &p
	if got := renderedLines(busy.Render()); got != want {
		t.Errorf("progress bar is %d rows, want %d (same as idle)", got, want)
	}
}

// Every state the bar can be in has to occupy the same number of rows, or the
// layout jumps whenever the state changes.
func TestBottomBarHeightSameInEveryState(t *testing.T) {
	theme := config.DefaultTheme()
	want := NewLayout(80, 24, theme).BottomBarHeight()
	p := testProgress(2359296, 4718592, 50, 3, 28)

	states := []struct {
		name  string
		setup func(*BottomBar)
	}{
		{"error", func(b *BottomBar) { b.Error = "permission denied" }},
		{"result", func(b *BottomBar) { b.OpResult = "moved 3 file(s)" }},
		{"prompt", func(b *BottomBar) { b.Prompt = "rename"; b.PromptInput = "new-name" }},
		{"input", func(b *BottomBar) { b.Input = "delete?" }},
		{"confirm", func(b *BottomBar) {
			b.ConfirmQuestion = "Empty the trash before quitting?"
			b.ConfirmOptions = "(y)es / (n)o"
		}},
		{"fuzzy", func(b *BottomBar) { b.FuzzyActive = true; b.FuzzyInput = "arch" }},
		{"progress", func(b *BottomBar) { b.Progress = &p }},
		{"hints", func(b *BottomBar) {}},
	}

	for _, tc := range states {
		b := NewBottomBar(80, theme)
		tc.setup(&b)
		if got := renderedLines(b.Render()); got != want {
			t.Errorf("%s bar is %d rows, want %d", tc.name, got, want)
		}
	}
}

// A long error or operation result is cut with an ellipsis at the end, like a
// confirmation question, rather than hard-clipped by the style. The prefix
// stays intact so the user still knows which kind of message was cut.
func TestBottomBarLongMessagesEndWithEllipsis(t *testing.T) {
	theme := config.DefaultTheme()
	const width = 30
	content := width - 4

	errMsg := "permission denied for /home/user/secret/file.txt"
	bar := NewBottomBar(width, theme)
	bar.Error = errMsg
	out := stripANSI(bar.Render())
	wantErr := "Error: " + TruncateEnd(errMsg, content-DisplayWidth(" Error: "))
	if !strings.Contains(out, wantErr) || !strings.Contains(wantErr, ellipsis) {
		t.Errorf("error row = %q, want it to contain truncated %q", out, wantErr)
	}
	if !noLineExceeds(bar.Render(), width) {
		t.Errorf("error row overflows %d columns", width)
	}
	if got := renderedLines(bar.Render()); got != NewLayout(80, 24, theme).BottomBarHeight() {
		t.Errorf("error row is %d rows, want %d", got, NewLayout(80, 24, theme).BottomBarHeight())
	}

	resultMsg := "moved 12 files into /some/very/long/destination/path"
	bar = NewBottomBar(width, theme)
	bar.OpResult = resultMsg
	out = stripANSI(bar.Render())
	wantResult := " " + TruncateEnd(resultMsg, content-1)
	if !strings.Contains(out, wantResult) || !strings.Contains(wantResult, ellipsis) {
		t.Errorf("result row = %q, want it to contain truncated %q", out, wantResult)
	}
	if !noLineExceeds(bar.Render(), width) {
		t.Errorf("result row overflows %d columns", width)
	}
}

// Making the bar the right height must not cost any of the progress detail.
func TestBottomBarProgressStillShowsCountersAndBar(t *testing.T) {
	theme := config.DefaultTheme()
	bar := NewBottomBar(80, theme)
	p := testProgress(2359296, 4718592, 50, 3, 28)
	bar.Progress = &p

	out := stripANSI(bar.Render())
	for _, want := range []string{
		"copying",
		"50%",
		"2MB/5MB",
		"file 3/28",
		"█",
		"░",
		"(esc: cancel)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("progress bar lost %q: %q", want, out)
		}
	}
}
