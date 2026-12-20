package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/config"
)

// testModelWithOpts is testModel with constructor options applied.
func testModelWithOpts(tb interface {
	Helper()
	Cleanup(func())
}, cfg config.Config, opts ...Option) Model {
	tb.Helper()
	m := NewModel(cfg, opts...)
	tb.Cleanup(func() {
		if m.themeWatcher != nil {
			_ = m.themeWatcher.Close()
		}
		if m.dirWatcher != nil {
			_ = m.dirWatcher.Close()
		}
	})
	return m
}

// WithStartDir starts the active pane in the given directory while the other
// pane keeps the working directory.
func TestWithStartDirStartsActivePaneThere(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := config.Config{ThemePath: filepath.Join(dir, "nonexistent.toml")}

	m := testModelWithOpts(t, cfg, WithStartDir(dir))
	if m.leftPath != dir {
		t.Errorf("leftPath = %q, want the start dir %q", m.leftPath, dir)
	}
	if m.rightPath != cwd {
		t.Errorf("rightPath = %q, want the working directory %q", m.rightPath, cwd)
	}
	if got := m.ActiveDir(); got != dir {
		t.Errorf("ActiveDir = %q, want the start dir %q", got, dir)
	}
	if want := filepath.Join(dir, "nonexistent.toml"); m.cfg.ThemePath != want {
		t.Errorf("cfg.ThemePath = %q, want %q", m.cfg.ThemePath, want)
	}
}

// An empty start dir leaves the working directory as the starting point.
func TestWithStartDirEmptyKeepsCwd(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := config.Config{ThemePath: filepath.Join(dir, "nonexistent.toml")}

	m := testModelWithOpts(t, cfg, WithStartDir(""))
	if m.leftPath != cwd || m.rightPath != cwd {
		t.Errorf("paths = %q/%q, want both %q", m.leftPath, m.rightPath, cwd)
	}
}

// ActiveDir names the active pane's directory, so a focus change moves it.
func TestActiveDirFollowsActivePane(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{ThemePath: filepath.Join(dir, "nonexistent.toml")}
	m := testModelWithOpts(t, cfg)

	m.leftPath = "/left"
	m.rightPath = "/right"
	m.activePane = 0
	if got := m.ActiveDir(); got != "/left" {
		t.Errorf("ActiveDir on pane 0 = %q, want /left", got)
	}
	m.activePane = 1
	if got := m.ActiveDir(); got != "/right" {
		t.Errorf("ActiveDir on pane 1 = %q, want /right", got)
	}
}
