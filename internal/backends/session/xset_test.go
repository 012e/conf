package session_test

import (
	"testing"

	"conf/internal/backends/session"
)

func TestParseDPMS(t *testing.T) {
	sample := `Screen Saver:
  prefer blanking:  yes    allow exposures:  yes
  timeout:  600    cycle:  600
DPMS (Display Power Management Signaling):
  Standby: 0    Suspend: 0    Off: 300
  DPMS is Enabled
  Monitor is On
`
	st := session.ParseDPMS(sample)
	if !st.Enabled || !st.ScreenSaver || st.OffSec != 300 || st.Monitor != "On" {
		t.Fatalf("unexpected session state: %+v", st)
	}
}

type fakeXsetRunner struct {
	dpmsEnabled bool
	ssEnabled   bool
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
			timeout := "0"
			if f.ssEnabled {
				timeout = "600"
			}
			dpms := "DPMS is Disabled"
			if f.dpmsEnabled {
				dpms = "DPMS is Enabled"
			}
			return "Screen Saver:\n  timeout:  " + timeout + "    cycle:  600\nDPMS (Display Power Management Signaling):\n  Standby: 0    Suspend: 0    Off: 300\n  " + dpms + "\n  Monitor is On\n", nil
		case "+dpms":
			f.dpmsEnabled = true
		case "-dpms":
			f.dpmsEnabled = false
		}
	}
	if name == "xset" && len(args) == 2 && args[0] == "s" {
		switch args[1] {
		case "on":
			f.ssEnabled = true
		case "off":
			f.ssEnabled = false
		}
	}
	return "", nil
}

func TestXsetFactoryWithEnv(t *testing.T) {
	r := &fakeXsetRunner{dpmsEnabled: true, ssEnabled: true}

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
