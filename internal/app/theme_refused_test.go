package app

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bjornramberg/omakaiju/internal/config"
)

// A refused palette at startup must be reported, not fallen back from in
// silence: the default palette is on screen, but the user is told theirs was
// not read and why.
func TestNewModelReportsARefusedTheme(t *testing.T) {
	m := testModel(t, config.Config{ThemePath: "/dev/zero"})

	if !errors.Is(m.themeErr, config.ErrThemeRefused) {
		t.Fatalf("themeErr = %v, want a refusal", m.themeErr)
	}
	if m.theme != config.DefaultTheme() {
		t.Error("a refused theme should leave the default palette in place")
	}

	m.width, m.height = 100, 30
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "not a regular file") {
		t.Errorf("the view should report the refused theme, got:\n%s", view)
	}
}

// A palette that becomes a refusal while the app runs — the theme path
// replaced by a FIFO — is reported through the watcher instead of being
// waited on forever beside the old theme.
func TestThemeWatcherReportsARefusedPalette(t *testing.T) {
	m, colors := themeFixture(t)

	if err := os.Remove(colors); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(colors, 0o600); err != nil {
		t.Fatal(err)
	}

	// The watcher goroutine starts only after the filesystem is in its
	// final state: its events queue in the watcher meanwhile, so the
	// settle timer cannot fire (and read the pre-change file) before
	// the change exists, however the goroutines happen to be scheduled.
	ch := make(chan themeReloadedMsg, 1)
	go func() {
		msg := m.waitThemeCmd()()
		if tr, ok := msg.(themeReloadedMsg); ok {
			ch <- tr
		}
	}()

	select {
	case msg := <-ch:
		if !errors.Is(msg.err, config.ErrThemeRefused) {
			t.Fatalf("reload err = %v, want a refusal", msg.err)
		}
		// Applying it stands as the theme error and keeps listening.
		updated, next := m.Update(msg)
		m = updated.(Model)
		if !errors.Is(m.themeErr, config.ErrThemeRefused) {
			t.Errorf("themeErr after a refused reload = %v, want a refusal", m.themeErr)
		}
		if next == nil {
			t.Error("a refused reload must re-arm the theme watcher")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the refusal to be reported")
	}
}

// A burst of writes to the palette is one reload, not one per write: the
// wait settles before reading, so the intermediate states never load.
func TestThemeWatcherDebouncesABurst(t *testing.T) {
	m, colors := themeFixture(t)

	for _, bg := range []string{"#101010", "#202020", "#303030"} {
		body := "background = \"" + bg + "\"\naccent = \"#222222\"\n"
		if err := os.WriteFile(colors, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// As above: queue the whole burst before the watcher starts, so the
	// settled read can only ever see the last write.
	ch := make(chan themeReloadedMsg, 1)
	go func() {
		msg := m.waitThemeCmd()()
		if tr, ok := msg.(themeReloadedMsg); ok {
			ch <- tr
		}
	}()

	select {
	case msg := <-ch:
		if msg.err != nil {
			t.Fatalf("reload err = %v", msg.err)
		}
		if msg.theme.BGDark != "#303030" {
			t.Errorf("the settled reload should carry the last write, got %q", msg.theme.BGDark)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the debounced reload")
	}

	// No second reload follows from the same burst.
	select {
	case msg := <-ch:
		t.Errorf("the burst produced a second reload: %+v", msg)
	case <-time.After(500 * time.Millisecond):
	}
}
