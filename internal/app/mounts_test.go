package app

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/bjornramberg/omakaiju/internal/fs"
)

func withMountSeams(t *testing.T, mounts []fs.Mount, listErr error, unmount func(string) error) {
	t.Helper()
	origList, origUnmount := listMounts, unmountMount
	listMounts = func() ([]fs.Mount, error) {
		if listErr != nil {
			return nil, listErr
		}
		return mounts, nil
	}
	if unmount != nil {
		unmountMount = unmount
	} else {
		unmountMount = func(string) error {
			t.Error("test attempted a real unmount")
			return errors.New("unexpected unmount")
		}
	}
	t.Cleanup(func() {
		listMounts, unmountMount = origList, origUnmount
	})
}

func openMountsOverlay(t *testing.T, m Model) Model {
	t.Helper()
	updated, cmd := m.Update(termKey("alt+u"))
	m = updated.(Model)
	if !m.mountsActive {
		t.Fatal("alt+u should open the mounts overlay")
	}
	if !m.mountsLoading {
		t.Fatal("the overlay should show loading until the mount table lands")
	}
	if cmd == nil {
		t.Fatal("alt+u should read the mount table in a command")
	}
	msg := cmd()
	if _, ok := msg.(mountsListMsg); !ok {
		t.Fatalf("alt+u dispatched %T, want mountsListMsg", msg)
	}
	updated, next := m.Update(msg)
	m = updated.(Model)
	if next != nil {
		t.Fatalf("reading the mount table should not dispatch more work, got %T", next())
	}
	if m.mountsLoading {
		t.Fatal("loading should clear once the listing lands")
	}
	return m
}

func TestMountsOverlayRendersFixture(t *testing.T) {
	withMountSeams(t, []fs.Mount{
		{Mountpoint: "/", Fstype: "ext4", ReadOnly: false},
		{Mountpoint: "/mnt/usb", Fstype: "vfat", ReadOnly: true},
	}, nil, nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	before := m.rawPath(m.activePane)

	m = openMountsOverlay(t, m)
	if len(m.mounts) != 2 {
		t.Fatalf("mounts = %d, want 2", len(m.mounts))
	}
	if m.rawPath(m.activePane) != before {
		t.Error("opening the mounts overlay must not move the pane")
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"mounts", "/", "ext4", "rw", "/mnt/usb", "vfat", "ro"} {
		if !strings.Contains(view, want) {
			t.Errorf("overlay view missing %q:\n%s", want, view)
		}
	}
}

func TestMountsOverlayEnterJumpsToMountpoint(t *testing.T) {
	dir := t.TempDir()
	withMountSeams(t, []fs.Mount{{Mountpoint: dir, Fstype: "tmpfs"}}, nil, nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if m.mountsActive {
		t.Error("enter should close the mounts overlay")
	}
	if cmd == nil {
		t.Fatal("enter should start loading the mountpoint in the active pane")
	}
	m = loadDir(t, m, m.activePane)
	if got := m.rawPath(m.activePane); got != dir {
		t.Errorf("active pane path = %q, want mountpoint %q", got, dir)
	}
}

func TestMountsOverlayEnterMissingMountpointReportsError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	withMountSeams(t, []fs.Mount{{Mountpoint: missing, Fstype: "tmpfs"}}, nil, nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("a missing mountpoint must not dispatch a load")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "mount") {
		t.Errorf("opErr = %v, want a mount error", m.opErr)
	}
}

func TestMountsOverlayRefusesUnmountRoot(t *testing.T) {
	withMountSeams(t, []fs.Mount{{Mountpoint: "/", Fstype: "ext4"}}, nil, nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, cmd := m.Update(key('u'))
	m = updated.(Model)
	if cmd != nil {
		t.Error("unmounting / must not dispatch an unmount")
	}
	if m.mountsConfirm != "" {
		t.Error("unmounting / must not arm a confirmation")
	}
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "cannot unmount /") {
		t.Errorf("opErr = %v, want cannot unmount /", m.opErr)
	}
	if strings.HasSuffix(m.opErr.Error(), ".") {
		t.Errorf("error string ends with punctuation: %q", m.opErr)
	}
}

func TestMountsOverlayUnmountConfirmSuccess(t *testing.T) {
	var unmounted []string
	withMountSeams(t, []fs.Mount{{Mountpoint: "/mnt/usb", Fstype: "vfat"}}, nil, func(mp string) error {
		unmounted = append(unmounted, mp)
		return nil
	})
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	// First u arms the question and reports what will happen.
	updated, cmd := m.Update(key('u'))
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("the first u must only arm the confirmation")
	}
	if m.mountsConfirm != "/mnt/usb" {
		t.Fatalf("mountsConfirm = %q, want /mnt/usb", m.mountsConfirm)
	}
	view := plainView.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "press u again to unmount /mnt/usb") {
		t.Errorf("armed question missing, got:\n%s", view)
	}
	if !strings.Contains(view, "u: confirm") {
		t.Errorf("armed footer missing confirm hint, got:\n%s", view)
	}

	// Starting a different key while armed is swallowed, matching trash.
	updated, cmd = m.Update(termKey("down"))
	m = updated.(Model)
	if cmd != nil || m.mountsConfirm != "/mnt/usb" {
		t.Fatal("movement while armed should be swallowed")
	}

	// Second u dispatches the unmount command.
	updated, cmd = m.Update(key('u'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("the confirming u should dispatch the unmount")
	}
	msg := cmd()
	if _, ok := msg.(mountsUnmountMsg); !ok {
		t.Fatalf("confirming dispatched %T, want mountsUnmountMsg", msg)
	}
	updated, reload := m.Update(msg)
	m = updated.(Model)
	if len(unmounted) != 1 || unmounted[0] != "/mnt/usb" {
		t.Errorf("unmounted = %v, want [/mnt/usb]", unmounted)
	}
	if m.opResult != "unmounted /mnt/usb" {
		t.Errorf("opResult = %q, want unmounted /mnt/usb", m.opResult)
	}
	if m.opErr != nil {
		t.Errorf("opErr = %v, want nil", m.opErr)
	}
	if reload == nil {
		t.Fatal("unmounting should reload the mount list")
	}
	// The reload command lands and clears the loading state.
	msg = reload()
	if _, ok := msg.(mountsListMsg); !ok {
		t.Fatalf("reload dispatched %T, want mountsListMsg", msg)
	}
	updated, _ = m.Update(msg)
	m = updated.(Model)
	if m.mountsLoading {
		t.Error("reload should have landed")
	}
	if m.opErr != nil || m.opResult != "unmounted /mnt/usb" {
		t.Errorf("reload changed the result: opErr=%v opResult=%q", m.opErr, m.opResult)
	}
}

func TestMountsOverlayUnmountFailureReportsPlainly(t *testing.T) {
	withMountSeams(t, []fs.Mount{{Mountpoint: "/mnt/busy", Fstype: "vfat"}}, nil, func(string) error {
		return syscall.EBUSY
	})
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, _ := m.Update(key('u'))
	m = updated.(Model)
	updated, cmd := m.Update(key('u'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("the confirming u should dispatch the unmount")
	}
	updated, reload := m.Update(cmd())
	m = updated.(Model)
	if m.opErr == nil {
		t.Fatal("an EBUSY unmount must be reported")
	}
	for _, want := range []string{"unmount /mnt/busy", "device or resource busy"} {
		if !strings.Contains(m.opErr.Error(), want) {
			t.Errorf("opErr = %q, want it to mention %q", m.opErr, want)
		}
	}
	if strings.HasSuffix(m.opErr.Error(), ".") {
		t.Errorf("error string ends with punctuation: %q", m.opErr)
	}
	if m.opResult != "" {
		t.Errorf("opResult = %q, want empty on failure", m.opResult)
	}
	if reload == nil {
		t.Fatal("a failed unmount should still reload the mount list")
	}
}

func TestMountsOverlayEscCancelsArmThenCloses(t *testing.T) {
	var unmounted bool
	withMountSeams(t, []fs.Mount{{Mountpoint: "/mnt/usb", Fstype: "vfat"}}, nil, func(string) error {
		unmounted = true
		return nil
	})
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, _ := m.Update(key('u'))
	m = updated.(Model)
	if m.mountsConfirm == "" {
		t.Fatal("setup: u should arm the unmount")
	}
	updated, cmd := m.Update(termKey("esc"))
	m = updated.(Model)
	if cmd != nil || unmounted {
		t.Error("esc must cancel the armed unmount without dispatching one")
	}
	if m.mountsConfirm != "" {
		t.Error("esc should clear the armed mountpoint")
	}
	if !m.mountsActive {
		t.Error("the first esc should cancel the question, not close the overlay")
	}

	updated, cmd = m.Update(termKey("esc"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("closing should not dispatch anything")
	}
	if m.mountsActive {
		t.Error("esc on the list should close the mounts overlay")
	}
}

func TestMountsOverlayEnterCancelsArmSafely(t *testing.T) {
	withMountSeams(t, []fs.Mount{{Mountpoint: "/mnt/usb", Fstype: "vfat"}}, nil, nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, _ := m.Update(key('u'))
	m = updated.(Model)
	updated, cmd := m.Update(termKey("enter"))
	m = updated.(Model)
	if cmd != nil {
		t.Error("enter while armed must not dispatch a load or an unmount")
	}
	if m.mountsConfirm != "" {
		t.Error("enter should clear the armed mountpoint")
	}
	if !m.mountsActive {
		t.Error("enter while armed cancels the question and keeps the overlay open")
	}
}

func TestMountsOverlayListError(t *testing.T) {
	withMountSeams(t, nil, errors.New("cannot read mount table"), nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)
	if m.opErr == nil || !strings.Contains(m.opErr.Error(), "mounts") {
		t.Errorf("opErr = %v, want a mounts listing error", m.opErr)
	}
	if len(m.mounts) != 0 {
		t.Errorf("mounts = %v, want none on error", m.mounts)
	}
	if view := plainView.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "no mounts") {
		t.Errorf("the overlay should show an empty state, got:\n%s", view)
	}
}

// q closes the overlay, like the other list overlays.
func TestMountsOverlayClosesWithQ(t *testing.T) {
	withMountSeams(t, []fs.Mount{{Mountpoint: "/", Fstype: "ext4"}}, nil, nil)
	m, _ := fixture(t)
	m.width, m.height = 120, 40
	m = openMountsOverlay(t, m)

	updated, cmd := m.Update(key('q'))
	m = updated.(Model)
	if cmd != nil {
		t.Error("closing should not dispatch anything")
	}
	if m.mountsActive {
		t.Error("q should close the mounts overlay")
	}
}
