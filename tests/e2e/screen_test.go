//go:build e2e

// The screen and keyboard of the desktop VM, served by run-desktop.py from outside it.
// The tests that use them are in visual_test.go.
package e2e

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/tests/testkit"
)

// screenHeads is the number of monitors of the VM. Desktops differ in which one gets popups.
const screenHeads = 2

var magenta = color.RGBA{R: 255, B: 255, A: 255}

func screenRequest(t *testing.T, method, path string) io.ReadCloser {
	t.Helper()
	url := requireEnv(t, "CONF_E2E_SCREEN_URL")
	// Not t.Context, which is already canceled when cleanups press keys.
	req, err := http.NewRequestWithContext(context.WithoutCancel(t.Context()), method, url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		t.Fatalf("%s %s: %s: %s", method, path, res.Status, body)
	}
	return res.Body
}

func screenshot(t *testing.T, head int) image.Image {
	t.Helper()
	body := screenRequest(t, http.MethodGet, "/screen.png?head="+strconv.Itoa(head))
	defer func() { _ = body.Close() }()
	img, err := png.Decode(body)
	if err != nil {
		t.Fatalf("decode screenshot: %v", err)
	}
	return img
}

// pressKey presses a key, named by its QEMU qcode, on the VM's keyboard.
func pressKey(t *testing.T, name string) {
	t.Helper()
	_ = screenRequest(t, http.MethodPost, "/key?name="+name).Close()
}

// isColor allows for the rounding of scaled images and for color management.
func isColor(got color.Color, want color.RGBA) bool {
	const tolerance = 60
	r, g, b, _ := got.RGBA()
	near := func(got uint32, want uint8) bool {
		diff := int(got>>8) - int(want)
		return -tolerance <= diff && diff <= tolerance
	}
	return near(r, want.R) && near(g, want.G) && near(b, want.B)
}

func countColor(img image.Image, want color.RGBA) int {
	n := 0
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if isColor(img.At(x, y), want) {
				n++
			}
		}
	}
	return n
}

// displayPower is the kernel's view of the first monitor, "On" or "Off", on X11 and Wayland.
func displayPower(t *testing.T) string {
	t.Helper()
	paths, err := filepath.Glob("/sys/class/drm/card*-Virtual-1/dpms")
	if err != nil || len(paths) != 1 {
		t.Fatalf("dpms files of Virtual-1 = %q (%v), want one", paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func lockedHint(t *testing.T) bool {
	t.Helper()
	out := testkit.MustRunTool(t, "loginctl", "show-session", seat0LogindSessionID(t), "-p", "LockedHint", "--value")
	return strings.TrimSpace(out) == "yes"
}

func unlockSession(t *testing.T) {
	t.Helper()
	testkit.MustRunTool(t, "loginctl", "unlock-session", seat0LogindSessionID(t))
}

// wakeDesktop brings back the plain desktop. The suite runs for minutes without input,
// so the screen may have turned off or locked by itself, and GNOME starts in its overview.
func wakeDesktop(t *testing.T) {
	t.Helper()
	pressKey(t, "shift")
	unlockSession(t)
	testkit.WaitForCondition(t, "the screen to turn on", 20*time.Second, func() bool { return displayPower(t) == "On" })
	time.Sleep(time.Second)
	pressKey(t, "esc")
	time.Sleep(time.Second)
}

// see skips the test if the desktop cannot show the effect.
func (s desktopSpec) see(t *testing.T, effect string) {
	t.Helper()
	if reason, ok := s.unsupported[effect]; ok {
		t.Skip(reason)
	}
}

// shortest returns the shortest timeout of a see* timer.
func (s desktopSpec) shortest(effect string) int {
	if sec, ok := s.shortestSec[effect]; ok {
		return sec
	}
	return 5
}

func (s desktopSpec) isLocked(t *testing.T) bool {
	t.Helper()
	if s.locked != nil {
		return s.locked(t)
	}
	return lockedHint(t)
}

func (s desktopSpec) unlockScreen(t *testing.T) {
	t.Helper()
	if s.unlock != nil {
		s.unlock(t)
		return
	}
	unlockSession(t)
}

// idleWait allows for fade animations after the timeout itself, which take 10s on GNOME.
func idleWait(sec int) time.Duration {
	return time.Duration(sec)*time.Second + 45*time.Second
}
