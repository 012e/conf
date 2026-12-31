package integration

import (
	"strings"
	"testing"

	"conf/internal/dbusmock"
	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestTUIShellSmoke(t *testing.T) {
	t.Parallel()

	_, baseOpts := testkit.IsolatedConfigOpts(t)
	tuiEnv := testkit.ExtendEnv(baseOpts,
		testkit.WithEnv("DISPLAY", ""),
		testkit.WithEnv("WAYLAND_DISPLAY", ""),
		testkit.WithEnv("XDG_DATA_HOME", t.TempDir()),
	)

	// Non-TTY exits 1 with "interactive terminal".
	nonTTY := testkit.RunConf(t, []string{"tui"}, tuiEnv...)
	if nonTTY.Code != 1 || !strings.Contains(nonTTY.Stderr, "interactive terminal") {
		t.Errorf("non-TTY tui = (code %d, stderr %q), want code 1 with 'interactive terminal'", nonTTY.Code, nonTTY.Stderr)
	}

	// --json exits 2 with "--json".
	jsonRes := testkit.RunConf(t, []string{"tui", "--json"}, tuiEnv...)
	if jsonRes.Code != 2 || !strings.Contains(jsonRes.Stderr, "--json") {
		t.Errorf("tui --json = (code %d, stderr %q), want code 2 with '--json'", jsonRes.Code, jsonRes.Stderr)
	}

	// Unknown tab exits 2 mentioning valid tabs.
	badTab := testkit.RunConf(t, []string{"tui", "nonexistent"}, tuiEnv...)
	if badTab.Code != 2 {
		t.Errorf("tui nonexistent exit code = %d, want 2", badTab.Code)
	}
	for _, want := range []string{"display", "bluetooth", "wifi"} {
		if !strings.Contains(badTab.Stderr, want) {
			t.Errorf("tui nonexistent stderr missing %q: %q", want, badTab.Stderr)
		}
	}

	// Shell completion lists tabs.
	comp := testkit.MustRunConf(t, []string{"__complete", "tui", ""}, tuiEnv...)
	for _, want := range []string{"display", "bluetooth", "wifi"} {
		if !strings.Contains(comp.Stdout, want) {
			t.Errorf("__complete tui missing %q: %q", want, comp.Stdout)
		}
	}

	// Real PTY interactive shell smoke.
	s := testkit.StartTUI(t, []string{"tui"}, testkit.WithTUIEnv(tuiEnv...))
	s.WaitForAll(testkit.DefaultTUITimeout, "Display", "Bluetooth", "Wi-Fi", "j/k move")

	s.SendText("3")
	s.WaitForCursorLine("Wi-Fi", testkit.DefaultTUITimeout)
	s.SendText("2")
	s.WaitForCursorLine("Bluetooth", testkit.DefaultTUITimeout)
	s.SendText("1")
	s.WaitForCursorLine("Display", testkit.DefaultTUITimeout)

	// Focus content and return to sidebar.
	s.PressEnter()
	s.WaitFor("esc sidebar", testkit.DefaultTUITimeout)
	s.PressEsc()
	s.WaitFor("j/k move", testkit.DefaultTUITimeout)

	// Resize small then back to default.
	s.Resize(50, 24)
	s.WaitFor("Display", testkit.DefaultTUITimeout)
	s.Resize(120, 36)
	s.WaitFor("Display", testkit.DefaultTUITimeout)

	// Mouse click switches tab.
	s.ClickText("Bluetooth")
	s.WaitForCursorLine("Bluetooth", testkit.DefaultTUITimeout)

	s.SendText("q")
	s.MustExitZero(testkit.DefaultTUITimeout)

	// Direct launch exits cleanly with Ctrl+C.
	s2 := testkit.StartTUI(t, []string{"tui", "display"}, testkit.WithTUIEnv(tuiEnv...))
	s2.WaitFor("Display", testkit.DefaultTUITimeout)
	s2.PressCtrlC()
	s2.MustExitZero(testkit.DefaultTUITimeout)
}

func TestTUIBluetoothSmoke(t *testing.T) {
	t.Parallel()

	fakeBluez := dbusmock.StartBluez(t, &dbusmock.BluezAdapter{
		Name:    "hci0",
		Address: "00:11:22:33:44:55",
		Alias:   "MockAdapter",
		Powered: true,
		Devices: []*dbusmock.BluezDevice{
			{
				Address:   "AA:BB:CC:DD:EE:02",
				Name:      "MX Master 3",
				Alias:     "MX Master 3",
				Icon:      "input-mouse",
				Paired:    true,
				Trusted:   true,
				Connected: false,
			},
		},
	})

	_, baseOpts := testkit.IsolatedConfigOpts(t)
	opts := testkit.ExtendEnv(baseOpts,
		testkit.DBusEnv(fakeBluez.Addr()),
		testkit.WithEnv("DISPLAY", ""),
		testkit.WithEnv("WAYLAND_DISPLAY", ""),
		testkit.WithEnv("XDG_DATA_HOME", t.TempDir()),
	)

	s := testkit.StartTUI(t, []string{"tui", "bluetooth"}, testkit.WithTUIEnv(opts...))
	s.WaitForAll(testkit.DefaultTUITimeout, "Paired Devices", "MX Master 3")
	s.WaitForCursorLine("MX Master 3", testkit.DefaultTUITimeout)

	s.PressEnter()
	testkit.WaitForCondition(t, "MX Master 3 connected", testkit.DefaultTUITimeout, func() bool {
		dev, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:02")
		return ok && dev.Connected
	})

	s.SendText("q")
	s.MustExitZero(testkit.DefaultTUITimeout)

	if fakeBluez.AgentRegistered() {
		t.Error("expected bluez agent to be unregistered on TUI exit")
	}
}

func TestTUIWifiSmoke(t *testing.T) {
	t.Parallel()

	t.Run("nm_lifecycle", func(t *testing.T) {
		t.Parallel()

		fakeNM := dbusmock.StartNM(t)
		_, baseOpts := testkit.IsolatedConfigOpts(t)
		opts := testkit.ExtendEnv(baseOpts,
			testkit.DBusEnv(fakeNM.Addr()),
			testkit.WithEnv("DISPLAY", ""),
			testkit.WithEnv("WAYLAND_DISPLAY", ""),
			testkit.WithEnv("XDG_DATA_HOME", t.TempDir()),
		)

		s := testkit.StartTUI(t, []string{"tui", "wifi"}, testkit.WithTUIEnv(opts...))
		s.WaitForAll(testkit.DefaultTUITimeout, "Known Networks", "HomeNet", "New Networks", "GuestPSK")

		// Disconnect HomeNet.
		s.WaitForCursorLine("HomeNet", testkit.DefaultTUITimeout)
		s.PressEnter()
		testkit.WaitForCondition(t, "HomeNet disconnected", testkit.DefaultTUITimeout, func() bool {
			return fakeNM.ConnectedName() == ""
		})

		// Move to New Networks section and connect to GuestPSK.
		s.PressTab()
		s.WaitFor("▸ New Networks", testkit.DefaultTUITimeout)
		s.WaitForCursorLine("GuestPSK", testkit.DefaultTUITimeout)
		s.PressEnter()
		s.WaitForAll(testkit.DefaultTUITimeout, "Enter Passphrase", "GuestPSK")
		s.SendText("guestpass")
		s.PressEnter()

		testkit.WaitForCondition(t, "GuestPSK connected", testkit.DefaultTUITimeout, func() bool {
			return fakeNM.ConnectedName() == "GuestPSK"
		})

		s.SendText("q")
		s.MustExitZero(testkit.DefaultTUITimeout)

		if fakeNM.AgentRegistered() {
			t.Error("expected NM secret agent to be unregistered on TUI exit")
		}
	})

	t.Run("nm_and_iwd_coexistence", func(t *testing.T) {
		t.Parallel()

		busAddr := dbusmock.StartPrivateBus(t)
		dbusmock.StartNMOnAddr(t, busAddr)
		dbusmock.StartIWDOnAddr(t, busAddr)

		_, baseOpts := testkit.IsolatedConfigOpts(t)
		opts := testkit.ExtendEnv(baseOpts, testkit.DBusEnv(busAddr))

		if got := testkit.SelectedBackend(t, domain.DomainWifi, opts...); got != "networkmanager" {
			t.Fatalf("auto-detect wifi = %q, want networkmanager", got)
		}

		domains := testkit.DoctorDomains(t, []string{"--backend", "wifi=iwd"}, opts...)
		var got string
		for _, dr := range domains {
			if dr.Domain == domain.DomainWifi {
				got = dr.Selected
				break
			}
		}
		if got != "iwd" {
			t.Fatalf("--backend wifi=iwd got %q, want iwd", got)
		}
	})
}
