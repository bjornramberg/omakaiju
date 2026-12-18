package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The palette path is one environment variable away from being anything at
// all: a FIFO there used to block startup forever waiting for a writer, and
// /dev/zero was read until the machine ran out of memory. Both must be
// refused promptly, and as refusals the caller can report.
func TestLoadThemeRefusesAFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "colors.toml")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadTheme(path); !errors.Is(err, ErrThemeRefused) {
		t.Errorf("LoadTheme(fifo) err = %v, want ErrThemeRefused", err)
	}
}

func TestLoadThemeRefusesADevice(t *testing.T) {
	if _, err := LoadTheme("/dev/zero"); !errors.Is(err, ErrThemeRefused) {
		t.Errorf("LoadTheme(/dev/zero) err = %v, want ErrThemeRefused", err)
	}
}

func TestLoadThemeRefusesADirectory(t *testing.T) {
	if _, err := LoadTheme(t.TempDir()); !errors.Is(err, ErrThemeRefused) {
		t.Errorf("LoadTheme(dir) err = %v, want ErrThemeRefused", err)
	}
}

// A theme larger than the cap is refused whole, not read short and parsed as
// though the truncated text were the palette.
func TestLoadThemeRefusesAnOverCapFile(t *testing.T) {
	old := maxThemeBytes
	maxThemeBytes = 16
	defer func() { maxThemeBytes = old }()

	p := writeFile(t, t.TempDir(), "colors.toml", flatPalette)
	if _, err := LoadTheme(p); !errors.Is(err, ErrThemeRefused) {
		t.Errorf("LoadTheme(oversize) err = %v, want ErrThemeRefused", err)
	}
}

// A missing palette is not a refusal: it is the ordinary no-theme case the
// default palette exists for, and it keeps falling back quietly.
func TestLoadThemeMissingFileIsNotARefusal(t *testing.T) {
	_, err := LoadTheme(filepath.Join(t.TempDir(), "nope.toml"))
	if err == nil {
		t.Fatal("a missing theme should error")
	}
	if errors.Is(err, ErrThemeRefused) {
		t.Errorf("a missing theme must not be a refusal, got %v", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing theme err = %v, want not-exist", err)
	}
}

// The refusal names the path and the reason, so the report a user sees says
// what was refused rather than a bare "theme file refused".
func TestLoadThemeRefusalNamesThePath(t *testing.T) {
	_, err := LoadTheme("/dev/zero")
	if err == nil || !strings.Contains(err.Error(), "/dev/zero") {
		t.Errorf("refusal should name the path, got %v", err)
	}
}
