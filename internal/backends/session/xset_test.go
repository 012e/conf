package session_test

import (
	"fmt"
	"strings"
	"testing"

	"conf/internal/backends/session"
	"conf/internal/domain"
)

func TestParseDPMS(t *testing.T) {
	t.Parallel()
	sample := `Screen Saver:
  prefer blanking:  yes    allow exposures:  yes
  timeout:  600    cycle:  600
DPMS (Display Power Management Signaling):
  Standby: 0    Suspend: 0    Off: 300
  DPMS is Enabled
  Monitor is On
`
	st := session.ParseDPMS(sample)
	if !st.Enabled || !st.ScreenSaver || st.ScreenSaverSec != 600 || st.OffSec != 300 || st.Monitor != "On" {
		t.Fatalf("unexpected session state: %+v", st)
	}

	disabled := `Screen Saver:
  timeout:  0    cycle:  600
DPMS (Display Power Management Signaling):
  Standby: 0    Suspend: 0    Off: 0
  DPMS is Disabled
`
	st = session.ParseDPMS(disabled)
	if st.Enabled || st.ScreenSaver || st.ScreenSaverSec != 0 {
		t.Fatalf("unexpected disabled session state: %+v", st)
	}
}

type fakeXsetRunner struct {
	dpmsEnabled bool
	ssEnabled   bool
	ssTimeout   int
	standbySec  int
	suspendSec  int
	offSec      int
	calls       [][]string
}

func (f *fakeXsetRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func (f *fakeXsetRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "xset" && len(args) == 1 {
		switch args[0] {
		case "q":
			timeout := 0
			if f.ssEnabled {
				timeout = f.ssTimeout
				if timeout == 0 {
					timeout = 600
				}
			}
			dpms := "DPMS is Disabled"
			if f.dpmsEnabled {
				dpms = "DPMS is Enabled"
			}
			return fmt.Sprintf("Screen Saver:\n  timeout:  %d    cycle:  600\nDPMS (Display Power Management Signaling):\n  Standby: %d    Suspend: %d    Off: %d\n  %s\n  Monitor is On\n", timeout, f.standbySec, f.suspendSec, f.offSec, dpms), nil
		case "+dpms":
			f.dpmsEnabled = true
		case "-dpms":
			f.dpmsEnabled = false
		}
	}
	if name == "xset" && len(args) == 4 && args[0] == "dpms" {
		_, _ = fmt.Sscanf(args[1], "%d", &f.standbySec)
		_, _ = fmt.Sscanf(args[2], "%d", &f.suspendSec)
		_, _ = fmt.Sscanf(args[3], "%d", &f.offSec)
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
	r := &fakeXsetRunner{dpmsEnabled: true, ssEnabled: true, offSec: 300}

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

	// Toggle requires pre- and post-Status (2 xset q calls).
	r.calls = nil
	st, err := b.SetSleep("toggle")
	if err != nil {
		t.Fatalf("SetSleep toggle: %v", err)
	}
	if st.Backend != "xset" || st.Enabled {
		t.Fatalf("expected backend xset and sleep/DPMS disabled after toggle, got %+v", st)
	}
	if q := countQueries(); q != 2 {
		t.Fatalf("SetSleep(toggle): expected 2 xset q calls, got %d (%v)", q, r.calls)
	}

	// Explicit on/off only needs post-Status (1 xset q call).
	r.calls = nil
	st, err = b.SetSleep("on")
	if err != nil {
		t.Fatalf("SetSleep on: %v", err)
	}
	if st.Backend != "xset" || !st.Enabled {
		t.Fatalf("expected backend xset and sleep/DPMS enabled after on, got %+v", st)
	}
	if q := countQueries(); q != 1 {
		t.Fatalf("SetSleep(on): expected 1 xset q call, got %d (%v)", q, r.calls)
	}

	// Invalid mode fails fast without running xset.
	r.calls = nil
	if _, err := b.SetSleep("invalid"); err == nil {
		t.Fatalf("expected error for invalid SetSleep mode")
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected 0 calls for invalid SetSleep mode, got %v", r.calls)
	}

	r.calls = nil
	st, err = b.SetScreenSaver("off")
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

func TestXsetSetSleepTimeouts(t *testing.T) {
	t.Parallel()
	r := &fakeXsetRunner{dpmsEnabled: false, standbySec: 300, suspendSec: 600, offSec: 900}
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

	intPtr := func(v int) *int { return &v }
	countQueries := func() int {
		n := 0
		for _, c := range r.calls {
			if len(c) == 2 && c[0] == "xset" && c[1] == "q" {
				n++
			}
		}
		return n
	}

	// Negative value fails fast with zero xset calls.
	r.calls = nil
	_, err = b.SetSleepTimeouts(domain.SleepTimeouts{OffSec: intPtr(-1)})
	if err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") {
		t.Fatalf("expected invalid argument error for negative timeout, got %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected 0 calls for negative timeout, got %v", r.calls)
	}

	// Full update violating monotonic order fails fast with zero xset calls.
	r.calls = nil
	_, err = b.SetSleepTimeouts(domain.SleepTimeouts{StandbySec: intPtr(600), SuspendSec: intPtr(300), OffSec: intPtr(900)})
	if err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") {
		t.Fatalf("expected invalid argument error for full invalid order, got %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected 0 calls for full invalid order, got %v", r.calls)
	}

	// Partial update violating monotonic order queries status once and does NOT run xset dpms.
	r.calls = nil
	_, err = b.SetSleepTimeouts(domain.SleepTimeouts{StandbySec: intPtr(900)})
	if err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") {
		t.Fatalf("expected invalid argument error for partial invalid order, got %v", err)
	}
	if len(r.calls) != 1 || len(r.calls[0]) != 2 || r.calls[0][0] != "xset" || r.calls[0][1] != "q" {
		t.Fatalf("expected only 1 xset q call for partial invalid order, got %v", r.calls)
	}

	// Partial update violating standby <= off (with suspend disabled).
	r.standbySec, r.suspendSec, r.offSec = 300, 0, 900
	r.calls = nil
	_, err = b.SetSleepTimeouts(domain.SleepTimeouts{OffSec: intPtr(200)})
	if err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") {
		t.Fatalf("expected invalid argument error for partial standby>off order, got %v", err)
	}
	if len(r.calls) != 1 || len(r.calls[0]) != 2 || r.calls[0][0] != "xset" || r.calls[0][1] != "q" {
		t.Fatalf("expected only 1 xset q call for partial standby>off order, got %v", r.calls)
	}
	r.standbySec, r.suspendSec, r.offSec = 300, 600, 900

	// Partial update preserves current standby/suspend and enables DPMS.
	r.calls = nil
	st, err := b.SetSleepTimeouts(domain.SleepTimeouts{OffSec: intPtr(1200)})
	if err != nil {
		t.Fatalf("SetSleepTimeouts partial: %v", err)
	}
	if !st.Enabled || st.StandbySec != 300 || st.SuspendSec != 600 || st.OffSec != 1200 {
		t.Fatalf("unexpected state after partial update: %+v", st)
	}
	if q := countQueries(); q != 2 {
		t.Fatalf("expected 2 xset q calls for partial update, got %d (%v)", q, r.calls)
	}

	// Full update skips pre-Status query.
	r.calls = nil
	st, err = b.SetSleepTimeouts(domain.SleepTimeouts{StandbySec: intPtr(0), SuspendSec: intPtr(0), OffSec: intPtr(600)})
	if err != nil {
		t.Fatalf("SetSleepTimeouts full: %v", err)
	}
	if !st.Enabled || st.StandbySec != 0 || st.SuspendSec != 0 || st.OffSec != 600 {
		t.Fatalf("unexpected state after full update: %+v", st)
	}
	if q := countQueries(); q != 1 {
		t.Fatalf("expected 1 xset q call for full update, got %d (%v)", q, r.calls)
	}

	// Setting all stages to 0 disables DPMS.
	r.calls = nil
	st, err = b.SetSleepTimeouts(domain.SleepTimeouts{StandbySec: intPtr(0), SuspendSec: intPtr(0), OffSec: intPtr(0)})
	if err != nil {
		t.Fatalf("SetSleepTimeouts zero: %v", err)
	}
	if st.Enabled || st.StandbySec != 0 || st.SuspendSec != 0 || st.OffSec != 0 {
		t.Fatalf("unexpected state after zero update: %+v", st)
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
