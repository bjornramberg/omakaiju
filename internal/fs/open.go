package fs

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// openers are tried in order.
//
// gio resolves the file's content type from its name as well as its contents, so
// a .md file is handed to its markdown handler. xdg-open sniffs the contents
// alone and can settle on the generic text/plain handler, which here is nvim: a
// terminal application that has no terminal to attach to once detached, so it
// exits immediately and nothing visible happens. That is why opening markdown
// worked through a desktop file manager but not from here.
var openers = [][]string{
	{"gio", "open"},
	{"xdg-open"},
}

// openRunner launches a command. It is a variable so tests can replace the real
// launcher rather than spawning programs.
var openRunner = func(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	// The handler outlives the TUI, so it must not inherit the terminal or hold
	// the process open waiting for it.
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	// Wait in the background. A handler may stay up for as long as the user
	// keeps its window open, so waiting inline would freeze the TUI. Releasing
	// the child instead, as this used to, leaves it behind as a zombie for the
	// rest of the session. A goroutine blocks neither the caller nor exit: Go
	// does not wait for goroutines when main returns. The exit status is of no
	// interest—Start succeeding is all that launching the opener promises.
	go func() { _ = cmd.Wait() }()
	return nil
}

// lookPath locates an executable on PATH. It is a variable so tests can decide
// which commands are available without installing wrappers on the test
// machine's PATH.
var lookPath = exec.LookPath

// handlerArgument turns path into an argument the desktop handler cannot read
// as an option. Such a name is only reachable as a relative path, since
// absolute paths begin with "/"; prefixing it with "./" makes it unambiguously
// a path.
//
// Neither opener can be relied on to accept a "--" separator instead:
//
//   - gio parses its arguments with GOption. A "--" is normally stripped, but
//     GOption keeps it in the argument list when the following argument still
//     begins with a dash, so "gio open -- --help" tries to open a file named
//     "--" as well as the file "--help".
//   - xdg-open rejects any argument beginning with a dash, including "--"
//     ("unexpected option"), unless XDG_UTILS_ENABLE_DOUBLE_HYPEN is set. Its
//     manual recommends an absolute path or a "./" prefix for relative ones.
//
// The "./" prefix is accepted by both and leaves ordinary names untouched.
func handlerArgument(path string) string {
	if strings.HasPrefix(path, "-") {
		return "./" + path
	}
	return path
}

// OpenFile asks the desktop to open path with its default handler.
//
// A successful return means the handler was launched, not that it stayed up:
// desktop launchers background their child and exit immediately, so anything
// that fails afterwards is invisible here.
func OpenFile(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}

	var lastErr error
	for _, opener := range openers {
		if _, err := lookPath(opener[0]); err != nil {
			lastErr = fmt.Errorf("%s: %w", opener[0], err)
			continue
		}

		args := append(append([]string{}, opener[1:]...), handlerArgument(path))
		if err := openRunner(opener[0], args...); err != nil {
			lastErr = fmt.Errorf("%s: %w", opener[0], err)
			continue
		}
		return nil
	}

	return fmt.Errorf("no desktop handler available: %w", lastErr)
}

// EditorCommand resolves the terminal editor to run for a file.
//
// $VISUAL wins over $EDITOR, the convention every terminal program follows;
// when neither names a command the common defaults are tried in order: vi,
// then nano. The returned name and args exclude the file, which the caller
// appends as the last argument. The boolean is false when no editor can be
// resolved, so the caller can say so instead of handing a missing name to the
// terminal launcher.
//
// The value is split with strings.Fields. That is deliberately simple and has
// no quoting: an editor path with spaces or shell quoting cannot be expressed,
// and each whitespace-separated word becomes one argument.
func EditorCommand() (string, []string, bool) {
	return resolveCommand([]string{"VISUAL", "EDITOR"}, []string{"vi", "nano"})
}

// PagerCommand resolves the terminal pager to run for a file.
//
// $PAGER wins when set; otherwise less and then more are tried on PATH. As
// with EditorCommand the returned name and args exclude the file and the
// boolean is false when nothing can be resolved. The value is split with
// strings.Fields, so there is no shell-style quoting.
func PagerCommand() (string, []string, bool) {
	return resolveCommand([]string{"PAGER"}, []string{"less", "more"})
}

// resolveCommand finds an interactive command in the given environment
// variables and then the fallback programs on PATH. Environment values are
// trusted when set, even if the program is not on PATH at resolution time: the
// user named it, and exec will report a missing program in its own words.
func resolveCommand(envNames, fallbacks []string) (string, []string, bool) {
	for _, envName := range envNames {
		if fields := strings.Fields(os.Getenv(envName)); len(fields) > 0 {
			return fields[0], fields[1:], true
		}
	}
	for _, name := range fallbacks {
		if _, err := lookPath(name); err == nil {
			return name, nil, true
		}
	}
	return "", nil, false
}
