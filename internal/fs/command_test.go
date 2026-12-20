package fs

import (
	"errors"
	"slices"
	"testing"
)

// withAvailableCommands stubs lookPath so a test can decide which fallback
// programs exist without depending on the machine's PATH.
func withAvailableCommands(t *testing.T, available ...string) {
	t.Helper()
	orig := lookPath
	lookPath = func(name string) (string, error) {
		if slices.Contains(available, name) {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { lookPath = orig })
}

func clearCommandEnv(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "")
	}
}

func TestEditorCommandPrefersVisual(t *testing.T) {
	clearCommandEnv(t, "VISUAL", "EDITOR")
	t.Setenv("VISUAL", "nano -w")
	t.Setenv("EDITOR", "vim")
	withAvailableCommands(t, "vi", "nano")

	name, args, ok := EditorCommand()
	if !ok {
		t.Fatal("EditorCommand reported no editor")
	}
	if name != "nano" || !slices.Equal(args, []string{"-w"}) {
		t.Errorf("EditorCommand() = %q %v, want nano [-w]", name, args)
	}
}

func TestEditorCommandUsesEditorWhenVisualUnset(t *testing.T) {
	clearCommandEnv(t, "VISUAL", "EDITOR")
	t.Setenv("VISUAL", "   ")
	t.Setenv("EDITOR", "code --wait")
	withAvailableCommands(t, "vi")

	name, args, ok := EditorCommand()
	if !ok {
		t.Fatal("EditorCommand reported no editor")
	}
	if name != "code" || !slices.Equal(args, []string{"--wait"}) {
		t.Errorf("EditorCommand() = %q %v, want code [--wait]", name, args)
	}
}

// The environment value is split on whitespace with no quoting support; this
// pins the documented limitation so a later shell parser is a deliberate
// change rather than an accident.
func TestEditorCommandSplitsWithFieldsOnly(t *testing.T) {
	clearCommandEnv(t, "VISUAL", "EDITOR")
	t.Setenv("VISUAL", "my editor --flag")
	withAvailableCommands(t)

	name, args, ok := EditorCommand()
	if !ok {
		t.Fatal("EditorCommand reported no editor")
	}
	if name != "my" || !slices.Equal(args, []string{"editor", "--flag"}) {
		t.Errorf("EditorCommand() = %q %v, want my [editor --flag]", name, args)
	}
}

func TestEditorCommandFallbackOrder(t *testing.T) {
	clearCommandEnv(t, "VISUAL", "EDITOR")

	withAvailableCommands(t, "vi", "nano")
	if name, args, ok := EditorCommand(); !ok || name != "vi" || len(args) != 0 {
		t.Errorf("with vi and nano: got %q %v %v, want vi", name, args, ok)
	}

	withAvailableCommands(t, "nano")
	if name, args, ok := EditorCommand(); !ok || name != "nano" || len(args) != 0 {
		t.Errorf("with nano only: got %q %v %v, want nano", name, args, ok)
	}

	withAvailableCommands(t)
	if _, _, ok := EditorCommand(); ok {
		t.Error("EditorCommand reported an editor with none available")
	}
}

func TestPagerCommandPrefersPagerEnv(t *testing.T) {
	clearCommandEnv(t, "PAGER")
	t.Setenv("PAGER", "less -R")
	withAvailableCommands(t, "less", "more")

	name, args, ok := PagerCommand()
	if !ok {
		t.Fatal("PagerCommand reported no pager")
	}
	if name != "less" || !slices.Equal(args, []string{"-R"}) {
		t.Errorf("PagerCommand() = %q %v, want less [-R]", name, args)
	}
}

func TestPagerCommandFallbackOrder(t *testing.T) {
	clearCommandEnv(t, "PAGER")

	withAvailableCommands(t, "less", "more")
	if name, _, ok := PagerCommand(); !ok || name != "less" {
		t.Errorf("with less and more: got %q %v, want less", name, ok)
	}

	withAvailableCommands(t, "more")
	if name, _, ok := PagerCommand(); !ok || name != "more" {
		t.Errorf("with more only: got %q %v, want more", name, ok)
	}

	withAvailableCommands(t)
	if _, _, ok := PagerCommand(); ok {
		t.Error("PagerCommand reported a pager with none available")
	}
}
