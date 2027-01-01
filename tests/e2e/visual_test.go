//go:build e2e

// The tests here check what the user sees, on every desktop. They lock the screen and
// fake a suspend, so this file sorts after the desktop_*_test.go files: Go runs sequential
// tests in file name order.
package e2e

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/tests/testkit"
)

func writePNG(t *testing.T, name string, img image.Image) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// A color is used instead of OCR: it does not depend on fonts, scaling or themes.
func TestVisualNotification(t *testing.T) {
	spec := requireLiveDesktop(t)
	paused := spec.reader(t, setNotifications)
	restorePauseOnCleanup(t)
	wakeDesktop(t)

	square := image.NewRGBA(image.Rect(0, 0, 128, 128))
	draw.Draw(square, square.Bounds(), image.NewUniform(magenta), image.Point{}, draw.Src)
	icon := writePNG(t, "magenta.png", square)

	// Even the 16px icon that some popups use has 256 pixels.
	shown := func() bool {
		t.Helper()
		for head := range screenHeads {
			if countColor(screenshot(t, head), magenta) >= 100 {
				return true
			}
		}
		return false
	}
	sent := 0
	send := func() (id string) {
		t.Helper()
		sent++ // Plasma refuses to show the same text again within a short time
		// Critical notifications may ignore do-not-disturb. Desktops differ in whether they
		// show the app icon or the image.
		id = strings.TrimSpace(testkit.MustRunTool(t, "notify-send", "-p", "-u", "normal", "-i", icon,
			"-h", "string:image-path:"+icon, "CONFTEST", "conf e2e "+strconv.Itoa(sent)))
		// Some desktops ignore the expire time, so popups are closed by ID.
		t.Cleanup(func() { closeNotification(t, id) })
		return id
	}
	setPaused := func(mode, want string) {
		t.Helper()
		testkit.MustRunConf(t, []string{"notify", mode})
		waitDesktop(t, "do not disturb", paused, equals(want))
		// LXQt's daemon only reads a changed setting a second later.
		time.Sleep(2 * time.Second)
	}
	showAndClose := func() {
		t.Helper()
		id := send()
		testkit.WaitForCondition(t, "the popup to appear", 20*time.Second, shown)
		closeNotification(t, id)
		testkit.WaitForCondition(t, "the popup to go away", 20*time.Second, func() bool { return !shown() })
	}

	setPaused("resume", spec.resumed)
	if shown() {
		t.Fatal("the screen has magenta pixels before any notification")
	}
	showAndClose()

	setPaused("pause", spec.paused)
	id := send()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if shown() {
			t.Fatal("a popup appeared while notifications were paused")
		}
	}
	closeNotification(t, id)

	setPaused("resume", spec.resumed)
	showAndClose()
}

// closeNotification ignores errors, because closing a notification twice may be one.
func closeNotification(t *testing.T, id string) {
	t.Helper()
	_ = exec.CommandContext(context.WithoutCancel(t.Context()), "busctl", "--user", "call", "org.freedesktop.Notifications",
		"/org/freedesktop/Notifications", "org.freedesktop.Notifications", "CloseNotification", "u", id).Run()
}

func TestVisualWallpaper(t *testing.T) {
	requireLiveDesktop(t)
	restoreWallpaperOnCleanup(t)
	wakeDesktop(t)

	// Four vertical bands in a square image: on a wide screen, fit and stretch put them in
	// different places.
	bands := []color.RGBA{
		{R: 255, A: 255},
		{G: 255, A: 255},
		{B: 255, A: 255},
		{R: 255, G: 255, A: 255},
	}
	img := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for i, c := range bands {
		draw.Draw(img, image.Rect(i*100, 0, (i+1)*100, 400), image.NewUniform(c), image.Point{}, draw.Src)
	}
	wall := writePNG(t, "bands.png", img)

	for _, mode := range []string{"fit", "stretch"} {
		testkit.MustRunConf(t, []string{"personalization", "background", "set", wall, "--mode", mode})
		// The middle of the screen is free of panels and popups.
		testkit.WaitForCondition(t, "the "+mode+" wallpaper", 20*time.Second, func() bool {
			screen := screenshot(t, 0)
			width, height := screen.Bounds().Dx(), screen.Bounds().Dy()
			left, shownWidth := 0, width
			if mode == "fit" {
				left, shownWidth = (width-height)/2, height
			}
			for i, want := range bands {
				x := left + shownWidth*(2*i+1)/(2*len(bands))
				if !isColor(screen.At(x, height/2), want) {
					return false
				}
			}
			return true
		})
	}
}

func TestVisualScreenOff(t *testing.T) {
	spec := requireLiveDesktop(t)
	wakeDesktop(t)
	// Some desktops lock when the screen turns off.
	t.Cleanup(func() { wakeDesktop(t) })
	restoreIdleOnCleanup(t, setScreenOff)

	sec := spec.shortest(seeScreenOff)
	testkit.MustRunConf(t, []string{"session", "idle", setScreenOff, "set", strconv.Itoa(sec)})
	// The idle time counts from the last key press.
	pressKey(t, "shift")
	testkit.WaitForCondition(t, "the screen to turn off", idleWait(sec), func() bool { return displayPower(t) == "Off" })
	pressKey(t, "shift")
	testkit.WaitForCondition(t, "the screen to turn on", 20*time.Second, func() bool { return displayPower(t) == "On" })
}

func TestVisualAutoLock(t *testing.T) {
	spec := requireLiveDesktop(t)
	wakeDesktop(t)
	t.Cleanup(func() { wakeDesktop(t) })

	sec := spec.shortest(seeAutoLock)
	if spec.locksWithScreen {
		restoreIdleOnCleanup(t, setScreenOff)
		sec = spec.shortest(seeScreenOff)
		testkit.MustRunConf(t, []string{"session", "idle", setScreenOff, "set", strconv.Itoa(sec)})
	} else {
		restoreAutoLockOnCleanup(t)
		screensaver := append([]string{"session", "screensaver"}, spec.lockArgs...)
		// Runs before the restore above, which uses the auto-detected tool only.
		t.Cleanup(func() { _ = testkit.RunConf(t, slices.Concat(screensaver, []string{"off"})) })
		// "on" may change the timeout, so it comes first.
		testkit.MustRunConf(t, slices.Concat(screensaver, []string{"on"}))
		testkit.MustRunConf(t, slices.Concat(screensaver, []string{"set", strconv.Itoa(sec)}))
	}
	pressKey(t, "shift")
	testkit.WaitForCondition(t, "the screen to lock", idleWait(sec), func() bool { return spec.isLocked(t) })
	// Lockers look locked a moment before they listen for an unlock. swaylock, for one,
	// first moves to a background process.
	time.Sleep(2 * time.Second)
	spec.unlockScreen(t)
	testkit.WaitForCondition(t, "the screen to unlock", 20*time.Second, func() bool { return !spec.isLocked(t) })
}

const suspendMarker = "/run/conf-e2e-suspended"

// fakeSuspend makes systemd write a marker file instead of suspending. It stays in place
// until the VM is destroyed, so that no later timer can suspend it either.
func fakeSuspend(t *testing.T) {
	t.Helper()
	const dir = "/run/systemd/system/systemd-suspend.service.d"
	testkit.MustRunTool(t, "sudo", "sh", "-c", "mkdir -p "+dir+
		` && printf '[Service]\nExecStart=\nExecStart=/usr/bin/touch `+suspendMarker+`\n' > `+dir+`/conf-e2e.conf`+
		" && rm -f "+suspendMarker+" && systemctl daemon-reload")
	start := testkit.MustRunTool(t, "systemctl", "show", "-p", "ExecStart", "--value", "systemd-suspend.service")
	if !strings.Contains(start, suspendMarker) || strings.Contains(start, "systemd-sleep") {
		t.Fatalf("systemd-suspend.service would really suspend: ExecStart = %s", start)
	}
	// Without this the idle action never asks for a suspend. As root, polkit has no say.
	can := testkit.MustRunTool(t, "sudo", "busctl", "call", "org.freedesktop.login1", "/org/freedesktop/login1",
		"org.freedesktop.login1.Manager", "CanSuspend")
	if strings.TrimSpace(can) != `s "yes"` {
		t.Fatalf("logind CanSuspend = %s, want yes", can)
	}
}

func TestVisualSleep(t *testing.T) {
	spec := requireLiveDesktop(t)
	fakeSuspend(t)
	wakeDesktop(t)
	// Desktops may lock before they sleep.
	t.Cleanup(func() { wakeDesktop(t) })
	restoreIdleOnCleanup(t, setSleep)

	wait := idleWait(spec.shortest(seeSleep))
	if spec.sessionIdle != nil {
		wait += spec.sessionIdle(t)
	}
	sec := spec.shortest(seeSleep)
	testkit.MustRunConf(t, []string{"session", "idle", setSleep, "set", strconv.Itoa(sec)})
	pressKey(t, "shift")
	testkit.WaitForCondition(t, "a suspend", wait, func() bool {
		_, err := os.Stat(suspendMarker)
		return err == nil
	})
}
