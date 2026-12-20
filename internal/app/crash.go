package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// crashBudget is how many *distinct* crash sites the app tolerates in one
// session before it gives up and exits.
//
// Repeats of the same site are free. A panic that recurs on the next frame
// is exactly what the recovery exists for: the app redraws and carries on.
// Only a spread of unrelated failures — a sign the state is genuinely
// inconsistent — is worth ending the session over.
const crashBudget = 3

// crashHistory is how many recent reports are kept for the exit report.
const crashHistory = 8

// crashReport describes one recovered panic.
type crashReport struct {
	// Where names the code path that panicked, e.g. "update" or "load-dir".
	Where string
	// Err is the recovered value rendered as an error.
	Err error
	// Stack is the goroutine stack at the point of the panic.
	Stack []byte
	// When is the time the panic was recovered.
	When time.Time
}

// fingerprint identifies a crash site so the same failure is not counted
// against the budget twice.
func (r crashReport) fingerprint() string {
	return r.Where + "|" + fmt.Sprint(r.Err)
}

// crashState holds the session's crash history.
//
// Model is copied by value on every update, so this is reached through a
// pointer: a crash recorded during a render has to be visible to the render
// that follows it, and a crash recorded in a command goroutine has to be
// visible to the next Update.
type crashState struct {
	mu       sync.Mutex
	reports  []crashReport
	distinct map[string]bool
}

// ensureCrash gives the model a crash state if it does not have one yet.
//
// The constructor always sets one, but a model built by hand would otherwise
// silently lose every crash it recovered from — and with it the budget that
// decides when the session should end.
func (m *Model) ensureCrash() {
	if m.crash == nil {
		m.crash = &crashState{}
	}
}

// crashStateFor returns the model's crash state, creating one if needed.
//
// The assignment lands on the caller's copy, so a caller that returns the
// model (Update) keeps the state; a caller that does not (View) loses it.
// That is the price of Model being a value type, and it only bites for a
// model that was not built by the constructor.
func (m *Model) crashStateFor() *crashState {
	m.ensureCrash()
	return m.crash
}

// record files a crash and keeps the history bounded.
func (c *crashState) record(r crashReport) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.distinct == nil {
		c.distinct = make(map[string]bool)
	}
	c.distinct[r.fingerprint()] = true
	c.reports = append(c.reports, r)
	if len(c.reports) > crashHistory {
		c.reports = c.reports[len(c.reports)-crashHistory:]
	}
}

// count is the total number of crashes recorded this session.
func (c *crashState) count() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.reports)
}

// exhausted reports whether the crash budget has been spent.
func (c *crashState) exhausted() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.distinct) > crashBudget
}

// history returns a copy of the recorded reports, oldest first.
func (c *crashState) history() []crashReport {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]crashReport, len(c.reports))
	copy(out, c.reports)
	return out
}

// panicMsg carries a panic out of a command goroutine.
//
// Bubble Tea recovers panics in commands, but recovering there ends the
// program. Turning the panic into a message instead lets the session
// continue: the command's work is abandoned, the error is reported, and the
// user keeps their panes.
type panicMsg struct {
	report crashReport
}

// newCrashReport captures a recovered panic together with its stack.
func newCrashReport(where string, r any) crashReport {
	return crashReport{
		Where: where,
		Err:   fmt.Errorf("%v", r),
		Stack: debug.Stack(),
		When:  time.Now(),
	}
}

// safeCmd wraps a command so a panic inside it becomes a message rather than
// the end of the program.
//
// The command's own work is lost, which is the correct trade: a half-finished
// filesystem operation is abandoned rather than allowed to corrupt state, and
// the user is told what happened.
func safeCmd(where string, fn tea.Cmd) tea.Cmd {
	if fn == nil {
		return nil
	}
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = panicMsg{report: newCrashReport(where, r)}
			}
			debugLogResult(where, msg)
		}()
		return fn()
	}
}

// debugLogMu serialises the debug log: every command runs in its own
// goroutine, and two failures landing at once must not interleave mid-line.
var debugLogMu sync.Mutex

// debugLogMaxBytes caps the debug log. A command that keeps failing would
// otherwise fill the disk, so once an entry would take the file past this
// size it is dropped. Rotation is deliberately not used: the log is a
// diagnostic aid, and keeping the first evidence is more useful than keeping
// the most recent entry of an unbounded stream.
const debugLogMaxBytes = 1 << 20

// debugLogResult appends a command's failure to the debug log, if one is
// configured.
//
// OMAKAIJU_DEBUG_LOG names the file. It is empty in normal use, and then
// this costs one environment lookup per command and nothing else. With it
// set, every failing background command — copy, move, trash, delete, load —
// leaves a timestamped line with the full error chain, so a failure the
// bottom bar had to shorten can still be diagnosed after the fact. Nothing
// here can fail the command it is logging: all errors are swallowed.
func debugLogResult(where string, msg tea.Msg) {
	defer func() { _ = recover() }()
	path := os.Getenv("OMAKAIJU_DEBUG_LOG")
	if path == "" || msg == nil {
		return
	}
	errs := resultErrors(msg)
	if len(errs) == 0 {
		return
	}
	debugLogErrors(path, where+" "+fmt.Sprintf("%T", msg), errs)
}

// debugLogErrors appends errs to the named log file with a timestamp. All
// writes are serialised and all errors swallowed: logging must never fail
// the command it is logging.
//
// The file is created private to the user and is never opened through a
// symlink, so a shared directory cannot redirect the appends or expose the
// paths in them to other users. It also has a hard size cap.
func debugLogErrors(path, kind string, errs []error) {
	defer func() { _ = recover() }()
	if path == "" || len(errs) == 0 {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", time.Now().Format(time.RFC3339), kind)
	for _, err := range errs {
		fmt.Fprintf(&b, "  error: %v\n", err)
	}
	entry := b.String()
	debugLogMu.Lock()
	defer debugLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	// A log created by an older version may still be world-readable. Tighten
	// it rather than trusting the creation mode of a file that already exists.
	_ = f.Chmod(0o600)
	info, err := f.Stat()
	if err != nil || info.Size()+int64(len(entry)) > debugLogMaxBytes {
		return
	}
	_, _ = io.WriteString(f, entry)
}

// debugLogWarnings appends metadata warnings to the debug log, if one is
// configured. Warnings are not failures, so resultErrors never sees them;
// callers that degrade gracefully report them here explicitly.
func debugLogWarnings(where string, errs []error) {
	if len(errs) == 0 {
		return
	}
	path := os.Getenv("OMAKAIJU_DEBUG_LOG")
	if path == "" {
		return
	}
	debugLogErrors(path, where, errs)
}

// resultErrors pulls the failures out of a command's message, if it carries// any. Successes log nothing: the log is for diagnosing what went wrong, not
// a trace of everything that went right.
func resultErrors(msg tea.Msg) []error {
	switch m := msg.(type) {
	case fileOpMsg:
		var out []error
		for _, f := range m.failures {
			if f.err != nil {
				out = append(out, fmt.Errorf("%s (%s): %w", f.name, f.path, f.err))
			}
		}
		return out
	case copyProgressMsg:
		if m.err != nil {
			return []error{fmt.Errorf("%s (%s): %w", m.name, m.path, m.err)}
		}
	case dirLoadedMsg:
		if m.err != nil {
			return []error{fmt.Errorf("load %s: %w", m.path, m.err)}
		}
	case dirChangedMsg:
		if m.err != nil {
			return []error{m.err}
		}
	case openMsg:
		if m.err != nil {
			return []error{fmt.Errorf("open %s: %w", m.name, m.err)}
		}
	case themeReloadedMsg:
		if m.err != nil {
			return []error{m.err}
		}
	case panicMsg:
		return []error{fmt.Errorf("panic: %v", m.report.Err)}
	}
	return nil
}

// crashError is the one-line summary shown in the bottom bar.
//
// The crash text is untrusted: a panic value can carry a path or a byte
// sequence the terminal would act on, so it is sanitised before it is shown.
func crashError(r crashReport, count int) error {
	msg := fmt.Sprintf("internal error in %s: %s", ui.SanitizeName(r.Where), ui.SanitizeName(fmt.Sprint(r.Err)))
	if count > 1 {
		msg += fmt.Sprintf(" (%d crashes this session)", count)
	}
	return errors.New(msg)
}

// sanitizeCrashStack removes terminal control sequences from a stack trace
// while keeping its line breaks and tabs, so the trace stays readable.
func sanitizeCrashStack(stack string) string {
	if stack == "" {
		return ""
	}
	lines := strings.Split(stack, "\n")
	return strings.Join(ui.SanitizeContentLines(lines), "\n")
}

// crashView is the fallback frame drawn when the normal render path panics.
//
// It builds nothing but plain strings, so it cannot fail the same way the
// real view did. The session stays alive and the user can quit at their
// leisure rather than being dropped back into a broken shell.
func (m Model) crashView(r crashReport) (v tea.View) {
	// A panic while reporting a panic must not take the process down. This
	// defer is the outermost guard: it catches anything the body below throws.
	defer func() {
		if rec := recover(); rec != nil {
			v = tea.NewView("omakaiju: internal error (recovered)")
		}
	}()
	return tea.NewView(m.crashViewText(r))
}

// crashViewText is the body of the fallback frame. It is deliberately
// unstyled: the fallback has to stay readable and safe even when the normal
// render path has failed, so it emits no escape sequences of its own beyond
// the sanitised crash text.
func (m Model) crashViewText(r crashReport) string {
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("omakaiju hit an internal error and recovered")
	b.WriteString("\n\n")
	b.WriteString("Your files were not touched. Press q to quit.\n\n")
	b.WriteString("crash: " + ui.SanitizeName(r.Where) + ": " + ui.SanitizeName(fmt.Sprint(r.Err)))
	b.WriteString("\n")
	if n := m.crash.count(); n > 1 {
		b.WriteString(fmt.Sprintf("%d crashes so far this session", n))
		b.WriteString("\n")
	}
	return b.String()
}

// CrashReport is the exported view of one recovered panic, used by the exit
// report and by tests.
type CrashReport struct {
	// Where names the code path that panicked.
	Where string
	// Err is the recovered value rendered as a string.
	Err string
	// Stack is the goroutine stack at the point of the panic.
	Stack string
	// When is the time the panic was recovered.
	When time.Time
}

// CrashReports returns the crashes recovered this session, oldest first.
func (m Model) CrashReports() []CrashReport {
	history := m.crash.history()
	out := make([]CrashReport, 0, len(history))
	for _, r := range history {
		out = append(out, CrashReport{
			Where: ui.SanitizeName(r.Where),
			Err:   ui.SanitizeName(fmt.Sprint(r.Err)),
			Stack: sanitizeCrashStack(string(r.Stack)),
			When:  r.When,
		})
	}
	return out
}

// Crashed reports whether the app recovered from a panic this session.
func (m Model) Crashed() bool {
	return m.crash.count() > 0
}

// FormatCrashReports renders the crash history for the terminal, so a user
// who hits a bug can report exactly what went wrong.
func FormatCrashReports(reports []CrashReport) string {
	if len(reports) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("omakaiju recovered from %d internal error(s):\n", len(reports)))
	for i, r := range reports {
		fmt.Fprintf(&b, "\n%d) %s: %s\n", i+1, ui.SanitizeName(r.Where), ui.SanitizeName(r.Err))
		if r.Stack != "" {
			b.WriteString(sanitizeCrashStack(r.Stack))
			b.WriteString("\n")
		}
	}
	return b.String()
}
