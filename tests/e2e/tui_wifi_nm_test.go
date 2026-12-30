//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"conf/internal/registry"
)

func TestTUIWifiNetworkManagerFullLifecycle(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	fakeNM := startFakeNM(t)
	envOpts := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		fakeNM.EnvOption(),
	)

	sess := startTUI(t, []string{"tui", "--tab", "wifi"}, withTUIEnv(envOpts...))
	sess.WaitForAll(defaultTUITimeout, "Known Networks", "HomeNet", "New Networks", "GuestPSK", "CorpEAP", "5.18 GHz", "WPA2-Personal")

	// Toggle autoconnect off on HomeNet.
	sess.SendText("t")
	waitForWifiCondition(t, "HomeNet autoconnect false", defaultTUITimeout, func() bool {
		ac, ok := fakeNM.Known("HomeNet")
		return ok && !ac
	})

	// Share HomeNet PSK QR modal.
	sess.SendText("p")
	sess.WaitForAll(defaultTUITimeout, "Share HomeNet", "homesecret")
	sess.PressEsc()
	sess.WaitForAbsent("Share HomeNet", defaultTUITimeout)

	// Toggle unavailable known networks and forget OldNet.
	sess.SendText("a")
	sess.WaitFor("OldNet", defaultTUITimeout)
	sess.SendText("j")
	waitForCursorLine(sess, "OldNet", defaultTUITimeout)
	sess.SendText("d")
	waitForWifiCondition(t, "OldNet forgotten", defaultTUITimeout, func() bool {
		_, ok := fakeNM.Known("OldNet")
		return !ok
	})
	sess.WaitFor("forgot OldNet", defaultTUITimeout)

	// Scan from Station mode.
	sess.SendText("s")
	waitForWifiCondition(t, "station scan count >= 1", defaultTUITimeout, func() bool {
		return fakeNM.ScanCount() >= 1
	})

	// Disconnect HomeNet.
	waitForCursorLine(sess, "HomeNet", defaultTUITimeout)
	sess.PressEnter()
	waitForWifiCondition(t, "HomeNet disconnected", defaultTUITimeout, func() bool {
		return fakeNM.ConnectedName() == ""
	})

	// Move to New Networks and connect to GuestPSK via real D-Bus SecretAgent.GetSecrets modal.
	sess.PressTab()
	sess.WaitFor("▸ New Networks", defaultTUITimeout)
	waitForCursorLine(sess, "GuestPSK", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Enter Passphrase", "GuestPSK")
	sess.SendText("guestpass")
	sess.PressEnter()
	sess.WaitForAbsent("Enter Passphrase", defaultTUITimeout)
	waitForWifiCondition(t, "GuestPSK connected", defaultTUITimeout, func() bool {
		return fakeNM.ConnectedName() == "GuestPSK"
	})

	// Connect hidden network modal.
	sess.SendText("n")
	sess.WaitFor("Connect Hidden Network", defaultTUITimeout)
	sess.SendText("HiddenLab")
	sess.PressEnter()
	sess.WaitForAbsent("Connect Hidden Network", defaultTUITimeout)
	waitForWifiCondition(t, "lastHidden == HiddenLab", defaultTUITimeout, func() bool {
		return fakeNM.LastHidden() == "HiddenLab"
	})

	// Configure WPA Enterprise CorpEAP with PWD method and verify saved profile + connected state.
	waitForCursorLine(sess, "CorpEAP", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitFor("Configure CorpEAP", defaultTUITimeout)
	// Cycle method one step at a time: TLS -> TTLS -> PEAP -> PWD.
	sess.SendText("l")
	sess.WaitFor("< TTLS >", defaultTUITimeout)
	sess.SendText("l")
	sess.WaitFor("< PEAP >", defaultTUITimeout)
	sess.SendText("l")
	sess.WaitFor("< PWD >", defaultTUITimeout)
	sess.PressTab() // Identity
	sess.SendText("alice")
	sess.PressTab() // Password
	sess.SendText("corppass")
	sess.PressTab() // [ Apply ]
	sess.PressEnter()
	sess.WaitForAbsent("Configure CorpEAP", defaultTUITimeout)

	waitForWifiCondition(t, "CorpEAP enterprise profile saved", defaultTUITimeout, func() bool {
		method, identity, ok := fakeNM.EnterpriseProfile("CorpEAP")
		return ok && strings.EqualFold(method, "pwd") && identity == "alice"
	})
	waitForWifiCondition(t, "CorpEAP connected", defaultTUITimeout, func() bool {
		return fakeNM.ConnectedName() == "CorpEAP"
	})

	// enterpriseSavedMsg focuses Known Networks; Shift+Tab moves to Device section.
	sess.WaitFor("▸ Known Networks", defaultTUITimeout)
	sess.PressShiftTab()
	sess.WaitFor("▸ Device", defaultTUITimeout)
	sess.SendText("i")
	sess.WaitForAll(defaultTUITimeout, "Adapter Info", "iwlwifi-e2e")
	sess.PressEsc()
	sess.WaitForAbsent("Adapter Info", defaultTUITimeout)

	// Switch mode to AP via Ctrl+R. In NetworkManager, SetDeviceMode disconnects any
	// active station connection and sets AP mode intent locally; the NM device Mode
	// property flips to AP (3) once StartAP activates a hotspot connection.
	sess.SendText("\x12") // Ctrl+R
	sess.WaitFor("Switch Mode", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAbsent("Switch Mode", defaultTUITimeout)
	waitForWifiCondition(t, "station disconnected for AP mode", defaultTUITimeout, func() bool {
		return fakeNM.ConnectedName() == ""
	})

	// Start AP, verify started, stop AP.
	sess.WaitFor("▸ Access Point", defaultTUITimeout)
	sess.SendText("n")
	sess.WaitFor("Start Access Point", defaultTUITimeout)
	sess.SendText("ConfAP")
	sess.PressTab()
	sess.SendText("appass1234")
	sess.PressEnter()
	sess.WaitForAbsent("Start Access Point", defaultTUITimeout)
	waitForWifiCondition(t, "AP started as ConfAP", defaultTUITimeout, func() bool {
		started, name := fakeNM.APStarted()
		return started && name == "ConfAP" && fakeNM.Mode() == "ap"
	})
	sess.WaitFor("ConfAP", defaultTUITimeout)
	sess.SendText("x")
	waitForWifiCondition(t, "AP stopped", defaultTUITimeout, func() bool {
		started, _ := fakeNM.APStarted()
		return !started
	})
	sess.WaitFor("AP stopped", defaultTUITimeout)

	// Switch back to Station mode.
	sess.SendText("\x12")
	sess.WaitFor("Switch Mode", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAbsent("Switch Mode", defaultTUITimeout)
	waitForWifiCondition(t, "mode switched back to station", defaultTUITimeout, func() bool {
		return fakeNM.Mode() == "station"
	})

	// Device power off/on.
	sess.WaitFor("▸ Known Networks", defaultTUITimeout)
	sess.PressShiftTab()
	sess.WaitFor("▸ Device", defaultTUITimeout)
	sess.SendText("o")
	waitForWifiCondition(t, "device powered off", defaultTUITimeout, func() bool {
		return !fakeNM.Powered()
	})
	sess.WaitFor("Wireless device is powered off", defaultTUITimeout)
	sess.SendText("o")
	waitForWifiCondition(t, "device powered back on", defaultTUITimeout, func() bool {
		return fakeNM.Powered()
	})

	// Clean exit unregisters SecretAgent.
	sess.SendText("q")
	sess.MustExitZero(defaultTUITimeout)
	if fakeNM.AgentRegistered() {
		t.Errorf("expected NetworkManager secret agent to be unregistered on exit")
	}
}

func TestWifiDoctorNetworkManagerAndCoexistence(t *testing.T) {
	_, base := isolatedConfigOpts(t)

	findWifi := func(t *testing.T, raw string) registry.DomainReport {
		t.Helper()
		report := mustJSON[struct {
			Domains []registry.DomainReport `json:"domains"`
		}](t, raw)
		for _, dr := range report.Domains {
			if dr.Domain == "wifi" {
				return dr
			}
		}
		t.Fatalf("wifi domain missing from doctor report: %s", raw)
		return registry.DomainReport{}
	}

	t.Run("nm alone", func(t *testing.T) {
		fakeNM := startFakeNM(t)
		env := append(append([]envOption(nil), base...), fakeNM.EnvOption())
		res := mustRunConf(t, []string{"doctor", "--json"}, env...)
		dr := findWifi(t, res.Stdout)
		if dr.Selected != "networkmanager" {
			t.Errorf("wifi selected = %q, want networkmanager", dr.Selected)
		}
		found := false
		for _, b := range dr.Backends {
			if b.Name == "networkmanager" {
				found = true
				if b.Priority != 120 {
					t.Errorf("networkmanager priority = %d, want 120", b.Priority)
				}
			}
		}
		if !found {
			t.Errorf("networkmanager backend not listed in wifi doctor report: %+v", dr.Backends)
		}
	})

	t.Run("nm and iwd coexistence", func(t *testing.T) {
		addr := startPrivateDBus(t)
		_ = startFakeNMOnAddr(t, addr)
		_ = startFakeIWDOnAddr(t, addr)
		env := append(append([]envOption(nil), base...), withEnv("DBUS_SYSTEM_BUS_ADDRESS", addr))

		res := mustRunConf(t, []string{"doctor", "--json"}, env...)
		dr := findWifi(t, res.Stdout)
		if dr.Selected != "networkmanager" {
			t.Errorf("wifi auto-selected = %q, want networkmanager over iwd", dr.Selected)
		}

		resOverride := mustRunConf(t, []string{"doctor", "--json", "--backend", "wifi=iwd"}, env...)
		drOverride := findWifi(t, resOverride.Stdout)
		if drOverride.Selected != "iwd" {
			t.Errorf("wifi override selected = %q, want iwd", drOverride.Selected)
		}
	})
}
