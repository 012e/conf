package session_test

import (
	"fmt"
	"strings"
	"testing"

	"conf/internal/backends/session"
	"conf/internal/registry"
)

func TestParseScreenSaver(t *testing.T) {
	t.Parallel()
	st := session.ParseScreenSaver("Screen Saver:\n  prefer blanking:  yes\n  timeout:  600    cycle:  600\nDPMS (Display Power Management Signaling):\n")
	if !st.ScreenSaver || st.ScreenSaverSec != 600 {
		t.Fatalf("unexpected session state: %+v", st)
	}
	for _, out := range []string{"", "Screen Saver:\n  timeout:  0    cycle:  600\n"} {
		if st := session.ParseScreenSaver(out); st.ScreenSaver || st.ScreenSaverSec != 0 {
			t.Fatalf("ParseScreenSaver(%q) = %+v, want off", out, st)
		}
	}
}

type fakeXsetRunner struct {
	ssEnabled bool
	ssTimeout int
	calls     [][]string
}

func (f *fakeXsetRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func (f *fakeXsetRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "xset" && len(args) == 1 && args[0] == "q" {
		timeout := 0
		if f.ssEnabled {
			timeout = f.ssTimeout
			if timeout == 0 {
				timeout = 600
			}
		}
		return fmt.Sprintf("Screen Saver:\n  timeout:  %d    cycle:  600\n", timeout), nil
	}
	if name == "xset" && len(args) == 2 && args[0] == "s" {
		switch args[1] {
		case "on":
			f.ssEnabled = true
			if f.ssTimeout == 0 {
				f.ssTimeout = 600
			}
		case "off":
			f.ssEnabled = false
			f.ssTimeout = 0
		default:
			var v int
			if _, err := fmt.Sscanf(args[1], "%d", &v); err == nil {
				f.ssTimeout = v
				f.ssEnabled = v > 0
			}
		}
	}
	return "", nil
}

func TestXsetFactoryWithEnv(t *testing.T) {
	t.Parallel()
	r := &fakeXsetRunner{ssEnabled: true}

	noDisplay := session.XsetFactoryWithEnv(r, func(string) string { return "" })
	if res := noDisplay.Probe(); res.OK {
		t.Fatalf("expected probe failure without DISPLAY, got %+v", res)
	}

	withDisplay := session.XsetFactoryWithEnv(r, func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	})
	if res := withDisplay.Probe(); !res.OK {
		t.Fatalf("expected probe OK with DISPLAY, got %+v", res)
	}

	// XWayland exports DISPLAY too, but xset cannot control the compositor.
	onWayland := session.XsetFactoryWithEnv(r, func(k string) string {
		return map[string]string{"DISPLAY": ":0", "WAYLAND_DISPLAY": "wayland-0"}[k]
	})
	if res := onWayland.Probe(); res.OK || !strings.Contains(res.Reason, "Wayland session") {
		t.Fatalf("expected Wayland probe failure, got %+v", res)
	}

	onPlasma := session.XsetFactoryWithEnv(r, func(k string) string {
		return map[string]string{"DISPLAY": ":0", "XDG_CURRENT_DESKTOP": "KDE"}[k]
	})
	if res := onPlasma.Probe(); res.OK || res.Kind != registry.KindNotApplicable {
		t.Fatalf("expected not applicable on Plasma, got %+v", res)
	}

	b, err := withDisplay.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	countQueries := func() int {
		n := 0
		for _, c := range r.calls {
			if len(c) == 2 && c[0] == "xset" && c[1] == "q" {
				n++
			}
		}
		return n
	}

	r.calls = nil
	st, err := b.SetScreenSaver("off")
	if err != nil {
		t.Fatalf("SetScreenSaver off: %v", err)
	}
	if st.Backend != "xset" || st.ScreenSaver {
		t.Fatalf("expected backend xset and screensaver disabled after off, got %+v", st)
	}
	if q := countQueries(); q != 1 {
		t.Fatalf("SetScreenSaver(off): expected 1 xset q call, got %d (%v)", q, r.calls)
	}

	r.calls = nil
	st, err = b.SetScreenSaver("toggle")
	if err != nil {
		t.Fatalf("SetScreenSaver toggle: %v", err)
	}
	if st.Backend != "xset" || !st.ScreenSaver {
		t.Fatalf("expected backend xset and screensaver enabled after toggle, got %+v", st)
	}
	if q := countQueries(); q != 2 {
		t.Fatalf("SetScreenSaver(toggle): expected 2 xset q calls, got %d (%v)", q, r.calls)
	}

	r.calls = nil
	if _, err := b.SetScreenSaver("invalid"); err == nil {
		t.Fatalf("expected error for invalid SetScreenSaver mode")
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected 0 calls for invalid SetScreenSaver mode, got %v", r.calls)
	}
}

func TestXsetSetScreenSaverTimeout(t *testing.T) {
	t.Parallel()
	r := &fakeXsetRunner{ssEnabled: true, ssTimeout: 600}
	fac := session.XsetFactoryWithEnv(r, func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	})
	b, err := fac.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Negative value fails fast with zero xset calls.
	r.calls = nil
	_, err = b.SetScreenSaverTimeout(-10)
	if err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") {
		t.Fatalf("expected invalid argument error for negative screensaver timeout, got %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected 0 calls for negative screensaver timeout, got %v", r.calls)
	}

	// Positive timeout runs `xset s <sec>`.
	r.calls = nil
	st, err := b.SetScreenSaverTimeout(300)
	if err != nil {
		t.Fatalf("SetScreenSaverTimeout(300): %v", err)
	}
	if !st.ScreenSaver || st.ScreenSaverSec != 300 {
		t.Fatalf("unexpected state after SetScreenSaverTimeout(300): %+v", st)
	}
	if len(r.calls) != 2 || len(r.calls[0]) != 3 || r.calls[0][0] != "xset" || r.calls[0][1] != "s" || r.calls[0][2] != "300" {
		t.Fatalf("expected [xset s 300] then [xset q], got %v", r.calls)
	}

	// Zero disables screensaver via `xset s off`.
	r.calls = nil
	st, err = b.SetScreenSaverTimeout(0)
	if err != nil {
		t.Fatalf("SetScreenSaverTimeout(0): %v", err)
	}
	if st.ScreenSaver || st.ScreenSaverSec != 0 {
		t.Fatalf("unexpected state after SetScreenSaverTimeout(0): %+v", st)
	}
	if len(r.calls) != 2 || len(r.calls[0]) != 3 || r.calls[0][0] != "xset" || r.calls[0][1] != "s" || r.calls[0][2] != "off" {
		t.Fatalf("expected [xset s off] then [xset q], got %v", r.calls)
	}
}
