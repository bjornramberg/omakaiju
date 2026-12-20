package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bjornramberg/omakaiju/internal/app"
	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/ui"
	"github.com/bjornramberg/omakaiju/internal/version"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

func main() {
	// The moment the program was entered, which is the fallback for when the
	// process started. The kernel's own record is better and is asked for
	// below, but this is always available.
	entered := time.Now()

	// A panic that escapes the program would leave the terminal in raw mode
	// with no echo, which reads as a dead shell to the user. Restoring it
	// here is the last line of defence; the app's own recovery handles the
	// panics it can see.
	defer func() {
		if r := recover(); r != nil {
			restoreTerminal()
			panicText := ui.SanitizeName(fmt.Sprint(r))
			stack := strings.Join(ui.SanitizeContentLines(strings.Split(string(debug.Stack()), "\n")), "\n")
			fmt.Fprintf(os.Stderr, "omakaiju: internal error: %s\n\n%s\n", panicText, stack)
			os.Exit(1)
		}
	}()

	// The version is stamped at build time. Printing it is how a user
	// tells a bug report which release they are running.
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-v", "--version":
			printVersion(os.Stdout)
			return
		}
	}

	// --default is a setup command, not a session: handle it before the
	// theme and the terminal are touched, and leave without starting the TUI.
	if handled, err := maybeMakeDefault(os.Args[1:], os.Stdin, os.Stdout); handled {
		if err != nil {
			fmt.Fprintf(os.Stderr, "omakaiju: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// The first positional argument names the directory the active pane
	// starts in. Validate it before touching the theme or the terminal so a
	// typo fails as a plain error instead of starting a session in the wrong
	// place or half-drawing and then exiting.
	startDir := startDirArg(os.Args[1:])
	if err := validateStartDir(startDir); err != nil {
		fmt.Fprintf(os.Stderr, "omakaiju: %v\n", err)
		os.Exit(1)
	}

	// Both panes start in the working directory, so any scratch file,
	// temporary directory or hard-link backup left by a crashed copy is
	// right where the user is about to look. Past destination directories
	// are arbitrary and not recorded, so a full sweep of them is not
	// possible; the startup sweep covers the cwd. Best-effort: a cleanup
	// failure must not keep the session from starting.
	_ = fs.SweepScratch(".")

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "omakaiju: %v\n", err)
		os.Exit(1)
	}

	// The tracker is the program's output as well as its stopwatch: the
	// moment the first frame reaches the terminal is the moment the startup
	// is over.
	tracker := app.NewStartupTracker(os.Stdout, app.ProcessStart(entered))

	m := app.NewModel(cfg, sessionModelOptions(cfg, tracker, startDir)...)
	p := tea.NewProgram(m, tea.WithOutput(tracker))

	// Capture the terminal settings before Bubble Tea enters raw mode, so
	// every path out can put the original line discipline back.
	captureTerminal()

	// SIGHUP is what a terminal sends when the window closes. Bubble Tea
	// handles SIGINT and SIGTERM but not SIGHUP, so without this the shell
	// would be left without its line discipline.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		// A goroutine the app owns sits outside Bubble Tea's panic net, so
		// it carries its own recover: a panic here would kill the process
		// with the terminal still in raw mode.
		defer func() {
			_ = recover()
		}()
		<-hup
		restoreTerminal()
		os.Exit(1)
	}()

	final, err := p.Run()
	fm, ok := final.(app.Model)
	if ok && cfg.SessionPath != "" {
		// Save the session whenever the final model came back, including
		// after a recovered crash or a run that returned an error: the pane
		// directories are valid state and the user expects to return to them.
		// A session that cannot be written is not a reason to fail the exit.
		_ = app.SaveSession(cfg.SessionPath, fm.SessionState())
	}
	if err != nil {
		// Bubble Tea restores the terminal on the paths it owns, but an
		// error that escaped the program may not have gone through one.
		restoreTerminal()
		fmt.Fprintf(os.Stderr, "omakaiju: %v\n", err)
		os.Exit(1)
	}

	if ok {
		// A caller that wants to change directory after leaving
		// (cd "$(omakaiju)") asks for the active pane's final path on
		// stdout. It is written alone on its line and only on a normal
		// exit, so the substitution receives the path and nothing else.
		if printDirOnExit() {
			fmt.Fprintln(os.Stdout, fm.ActiveDir())
		}
		// A session that recovered from crashes still worked, but the user
		// deserves the details: the stack is what a bug report needs.
		if reports := fm.CrashReports(); len(reports) > 0 {
			restoreTerminal()
			fmt.Fprint(os.Stderr, app.FormatCrashReports(reports))
		}
	}
}

// sessionModelOptions builds the constructor options for a run: the startup
// tracker, the saved session when enabled and readable, and the positional
// start-dir argument last so it overrides the session's active pane while the
// other pane keeps its saved directory.
func sessionModelOptions(cfg config.Config, tracker *app.StartupTracker, startDir string) []app.Option {
	opts := []app.Option{app.WithStartup(tracker)}
	if cfg.SessionPath != "" {
		if st, ok := app.LoadSession(cfg.SessionPath); ok {
			opts = append(opts, app.WithSession(st))
		}
	}
	opts = append(opts, app.WithStartDir(startDir))
	return opts
}

// startDirArg returns the first positional argument, skipping flag-like
// arguments. Unknown flags were always ignored rather than treated as errors,
// so a flag-like argument is skipped instead of being mistaken for a
// directory; the flags that matter (-v/--version, --default) are handled
// before this runs.
func startDirArg(args []string) string {
	for _, arg := range args {
		if arg == "" || strings.HasPrefix(arg, "-") {
			continue
		}
		return arg
	}
	return ""
}

// validateStartDir checks that the starting directory the user named exists
// and is a directory. An empty path keeps the default (the working directory)
// and is always valid.
func validateStartDir(dir string) error {
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return nil
}

// printDirEnv is the environment variable that makes a normal quit write the
// active pane's final directory to stdout for a shell to cd into.
const printDirEnv = "OMAKAIJU_PRINT_DIR_ON_EXIT"

// printDirOnExit reads OMAKAIJU_PRINT_DIR_ON_EXIT. An unset or empty value
// leaves the output off. A value that parses as a boolean follows the bool;
// anything else is treated as a request to print, matching the other bool-ish
// OMAKAIJU_ switches, so OMAKAIJU_PRINT_DIR_ON_EXIT=yes works as a reader
// would expect.
func printDirOnExit() bool {
	v := strings.TrimSpace(os.Getenv(printDirEnv))
	if v == "" {
		return false
	}
	on, err := strconv.ParseBool(v)
	if err != nil {
		return true
	}
	return on
}

// terminalMu guards the terminal state captured before Bubble Tea takes over.
// restoreTerminal runs from the main path, the SIGHUP goroutine and the panic
// defer, so the saved state is read under the same lock that sets it.
var (
	terminalMu    sync.Mutex
	savedTermios  *unix.Termios
	savedTerminal *os.File
)

// captureTerminal saves the terminal settings before Bubble Tea puts the
// terminal into raw mode, trying the descriptors it uses: stdin, then stdout,
// then /dev/tty. A run whose streams are piped has no terminal to save and
// leaves the state unset.
func captureTerminal() bool {
	if saveTerminalState(os.Stdin) {
		return true
	}
	if saveTerminalState(os.Stdout) {
		return true
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return false
	}
	if !saveTerminalState(tty) {
		tty.Close()
		return false
	}
	return true
}

// saveTerminalState reads f's termios settings and remembers them for
// restoreTerminal. A descriptor that is not a terminal is left alone and
// reports false.
func saveTerminalState(f *os.File) bool {
	if f == nil {
		return false
	}
	term, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	if err != nil {
		return false
	}
	terminalMu.Lock()
	savedTermios = term
	savedTerminal = f
	terminalMu.Unlock()
	return true
}

// restoreTermios puts the captured terminal settings back, if a terminal was
// captured. It is safe to call repeatedly and does nothing for a piped run.
func restoreTermios() {
	terminalMu.Lock()
	term, f := savedTermios, savedTerminal
	terminalMu.Unlock()
	if term == nil || f == nil {
		return
	}
	_ = unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, term)
}

// restoreTerminal puts the terminal back into a usable state: the captured
// termios settings are restored, then the cursor is shown, the alt screen is
// left and attributes are reset.
//
// The reset escapes are written to /dev/tty when it opens, and to stderr
// otherwise, because stdout may have been redirected and the reset has to
// reach the terminal itself. It is safe to call more than once and safe to
// call when the terminal was never put into raw mode; a piped run has no
// saved termios and only writes the reset.
func restoreTerminal() {
	restoreTermios()
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY|syscall.O_NOCTTY, 0); err == nil {
		restoreTerminalTo(tty)
		tty.Close()
		return
	}
	restoreTerminalTo(os.Stderr)
}

// restoreTerminalTo writes the reset to w. It is the same reset, with the
// writer chosen by the caller, so the behaviour can be tested without
// touching the real terminal.
func restoreTerminalTo(w io.Writer) {
	fmt.Fprint(w, "\x1b[?25h\x1b[?1049l\x1b[0m\r\n")
}

// printVersion writes the release the binary was built from. It is what a
// bug report quotes, so it says the version and nothing else.
func printVersion(w io.Writer) {
	fmt.Fprintln(w, "omakaiju "+version.Display())
}
