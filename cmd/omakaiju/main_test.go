package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/app"
	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/version"
)

func TestPrintVersionSaysTheRelease(t *testing.T) {
	var buf bytes.Buffer
	printVersion(&buf)

	got := buf.String()
	want := "omakaiju " + version.Display() + "\n"
	if got != want {
		t.Errorf("printVersion wrote %q, want %q", got, want)
	}
}

func TestRestoreTerminalResetsTheTerminal(t *testing.T) {
	var buf bytes.Buffer
	restoreTerminalTo(&buf)

	// The cursor is shown, the alternate screen is left, and the attributes
	// are reset: a terminal left in raw mode with the alt screen up reads as
	// a dead shell to the user.
	got := buf.String()
	for _, want := range []string{"\x1b[?25h", "\x1b[?1049l", "\x1b[0m"} {
		if !strings.Contains(got, want) {
			t.Errorf("the reset does not contain %q: %q", want, got)
		}
	}
}

// A non-terminal descriptor has no termios settings to capture: saving it
// fails cleanly rather than storing garbage for restoreTerminal to write back.
func TestSaveTerminalStateRejectsANonTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "not-a-terminal")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	terminalMu.Lock()
	prevTerm, prevFile := savedTermios, savedTerminal
	savedTermios, savedTerminal = nil, nil
	terminalMu.Unlock()
	t.Cleanup(func() {
		terminalMu.Lock()
		savedTermios, savedTerminal = prevTerm, prevFile
		terminalMu.Unlock()
	})

	if saveTerminalState(f) {
		t.Fatal("saveTerminalState accepted a regular file as a terminal")
	}
	terminalMu.Lock()
	defer terminalMu.Unlock()
	if savedTermios != nil || savedTerminal != nil {
		t.Fatal("a failed capture stored terminal state")
	}
}

// A piped run never captures a terminal, so restoring must be a harmless
// no-op for the termios state. The escape reset itself is covered by
// TestRestoreTerminalResetsTheTerminal through restoreTerminalTo.
func TestRestoreTermiosWithoutCaptureIsANoOp(t *testing.T) {
	terminalMu.Lock()
	prevTerm, prevFile := savedTermios, savedTerminal
	savedTermios, savedTerminal = nil, nil
	terminalMu.Unlock()
	t.Cleanup(func() {
		terminalMu.Lock()
		savedTermios, savedTerminal = prevTerm, prevFile
		terminalMu.Unlock()
	})

	restoreTermios()
	restoreTermios()
}

// The version flag is how a bug report says which release it is about, so
// the real binary is run: the argument parsing, the output and the exit
// code all have to be right, not just the function behind them.
func TestVersionFlagRunsAndExitsCleanly(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "omakaiju")

	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the binary failed: %v\n%s", err, out)
	}

	for _, flag := range []string{"-v", "--version"} {
		cmd := exec.Command(bin, flag)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()

		if err != nil {
			t.Errorf("%s exited with %v (stderr: %q)", flag, err, stderr.String())
			continue
		}
		got := strings.TrimSpace(stdout.String())
		if !strings.HasPrefix(got, "omakaiju ") {
			t.Errorf("%s printed %q, want the version", flag, got)
		}
		if stderr.Len() != 0 {
			t.Errorf("%s wrote to stderr: %q", flag, stderr.String())
		}
	}
}

// --default is a setup command: it must not load the theme or start the TUI,
// and it has to write the binding and exit cleanly.
func TestDefaultFlagRunsAndExitsCleanly(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "omakaiju")

	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the binary failed: %v\n%s", err, out)
	}

	env := append(os.Environ(), "XDG_CONFIG_HOME="+dir)
	cmd := exec.Command(bin, "--default", "--yes")
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("--default --yes exited with %v (stderr: %q)", err, stderr.String())
	}

	data, err := os.ReadFile(filepath.Join(dir, "hypr", "bindings.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"omarchy launch tui omakaiju"`) {
		t.Errorf("--default did not write the binding:\n%s", data)
	}

	cmd = exec.Command(bin, "--default")
	cmd.Env = env
	cmd.Stdin = strings.NewReader("n\n")
	stdout.Reset()
	stderr.Reset()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("--default exited with %v (stderr: %q)", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "run omakaiju --default or edit the ~/.config/hypr/bindings.lua") {
		t.Errorf("a no answer did not give the way to change it later: %q", stdout.String())
	}
}

// The start directory is the first positional argument; flags are skipped so
// the setup flags cannot be mistaken for a directory.
func TestStartDirArgPicksTheFirstPositionalArgument(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--default", "--yes"}, ""},
		{[]string{"--unknown", "/tmp/place"}, "/tmp/place"},
		{[]string{"/first", "/second"}, "/first"},
		{[]string{"", "-v", "/later"}, "/later"},
	}
	for _, tc := range cases {
		if got := startDirArg(tc.args); got != tc.want {
			t.Errorf("startDirArg(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

// A start directory must exist and be a directory; an empty argument keeps
// the default. The error is a plain line with no trailing punctuation.
func TestValidateStartDir(t *testing.T) {
	dir := t.TempDir()
	if err := validateStartDir(dir); err != nil {
		t.Errorf("existing directory refused: %v", err)
	}
	if err := validateStartDir(""); err != nil {
		t.Errorf("empty start dir refused: %v", err)
	}

	file := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateStartDir(file); err == nil {
		t.Error("a regular file was accepted as a start directory")
	} else if strings.HasSuffix(err.Error(), ".") {
		t.Errorf("error string ends with punctuation: %q", err.Error())
	}
	if err := validateStartDir(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing path was accepted as a start directory")
	}
}

// The session restores the active pane, and the positional start-dir argument
// still wins for the active pane when one is given.
func TestSessionOptionsStartDirOverridesActivePane(t *testing.T) {
	base := t.TempDir()
	left := t.TempDir()
	right := t.TempDir()
	start := t.TempDir()
	sessionFile := filepath.Join(base, "session.json")
	session := `{"active_pane":1,"pane_dirs":["` + left + `","` + right + `"],"left_sort":"name","right_sort":"name","hide_dotfiles":false}` + "\n"
	if err := os.WriteFile(sessionFile, []byte(session), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		ThemePath:   filepath.Join(base, "none.toml"),
		SessionPath: sessionFile,
	}

	m := app.NewModel(cfg, sessionModelOptions(cfg, nil, "")...)
	if got := m.ActiveDir(); got != right {
		t.Errorf("ActiveDir without start dir = %q, want saved active pane %q", got, right)
	}

	m = app.NewModel(cfg, sessionModelOptions(cfg, nil, start)...)
	if got := m.ActiveDir(); got != start {
		t.Errorf("ActiveDir with start dir = %q, want start dir %q", got, start)
	}

	// With the session disabled the saved pane directory is not loaded.
	cfg.SessionPath = ""
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m = app.NewModel(cfg, sessionModelOptions(cfg, nil, "")...)
	if got := m.ActiveDir(); got != cwd {
		t.Errorf("ActiveDir with session disabled = %q, want cwd %q", got, cwd)
	}
}

// OMAKAIJU_PRINT_DIR_ON_EXIT gates the final-directory output on stdout and
// follows the same bool-ish parsing convention as the other OMAKAIJU_ switches.
func TestPrintDirOnExitFromEnv(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"", false},
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{"0", false},
		{"false", false},
		{"yes", true},
		{"off", true},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(printDirEnv, tc.value)
			if got := printDirOnExit(); got != tc.want {
				t.Errorf("printDirOnExit() with %s=%q = %v, want %v", printDirEnv, tc.value, got, tc.want)
			}
		})
	}
}
