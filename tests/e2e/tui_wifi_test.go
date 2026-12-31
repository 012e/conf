//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conf/internal/dbusmock"
)

func waitForWifiCondition(t *testing.T, desc string, timeout time.Duration, pred func() bool) {
	t.Helper()
	if timeout <= 0 {
		timeout = defaultTUITimeout
	}
	deadline := time.Now().Add(timeout)
	for {
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, desc)
		}
		time.Sleep(tuiPollInterval)
	}
}

func waitForCursorLine(sess *tuiSession, substr string, timeout time.Duration) {
	sess.t.Helper()
	sess.WaitForFunc("cursor on "+substr, timeout, func(screen string) bool {
		for line := range strings.SplitSeq(screen, "\n") {
			if strings.Contains(line, "▸") && strings.Contains(line, substr) {
				return true
			}
		}
		return false
	})
}

func TestTUIWifiIWDFullLifecycle(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	storageDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(storageDir, "HomeNet.psk"), []byte("[Security]\nPassphrase=homesecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fakeIWD := dbusmock.StartIWD(t)
	envOpts := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		withEnv("CONF_IWD_STORAGE_DIR", storageDir),
		dbusEnv(fakeIWD.Addr()),
	)

	sess := startTUI(t, []string{"tui", "wifi"}, withTUIEnv(envOpts...))
	sess.WaitForAll(defaultTUITimeout, "Known Networks", "HomeNet", "New Networks", "GuestPSK", "CorpEAP", "Advanced [+]")

	// Toggle autoconnect off on HomeNet.
	sess.SendText("t")
	waitForWifiCondition(t, "HomeNet autoconnect false", defaultTUITimeout, func() bool {
		kn, ok := fakeIWD.Known("HomeNet")
		return ok && !kn.AutoConnect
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
		_, ok := fakeIWD.Known("OldNet")
		return !ok
	})
	sess.WaitFor("forgot OldNet", defaultTUITimeout)

	// Scan from Station mode.
	sess.SendText("s")
	waitForWifiCondition(t, "station scan count >= 1", defaultTUITimeout, func() bool {
		return fakeIWD.ScanCount() >= 1
	})

	// Disconnect HomeNet.
	waitForCursorLine(sess, "HomeNet", defaultTUITimeout)
	sess.PressEnter()
	waitForWifiCondition(t, "HomeNet disconnected", defaultTUITimeout, func() bool {
		return fakeIWD.ConnectedName() == ""
	})

	// Move to New Networks and connect to GuestPSK via real D-Bus Agent.RequestPassphrase modal.
	sess.PressTab()
	sess.WaitFor("▸ New Networks", defaultTUITimeout)
	waitForCursorLine(sess, "GuestPSK", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Enter Passphrase", "GuestPSK")
	sess.SendText("guestpass")
	sess.PressEnter()
	sess.WaitForAbsent("Enter Passphrase", defaultTUITimeout)
	waitForWifiCondition(t, "GuestPSK connected", defaultTUITimeout, func() bool {
		return fakeIWD.ConnectedName() == "GuestPSK"
	})

	// Connect hidden network modal.
	sess.SendText("n")
	sess.WaitFor("Connect Hidden Network", defaultTUITimeout)
	sess.SendText("HiddenLab")
	sess.PressEnter()
	sess.WaitForAbsent("Connect Hidden Network", defaultTUITimeout)
	waitForWifiCondition(t, "lastHidden == HiddenLab", defaultTUITimeout, func() bool {
		return fakeIWD.LastHidden() == "HiddenLab"
	})

	// Configure WPA Enterprise CorpEAP with PWD method and verify .8021x written.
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

	eapPath := filepath.Join(storageDir, "CorpEAP.8021x")
	waitForWifiCondition(t, "CorpEAP.8021x written", defaultTUITimeout, func() bool {
		data, err := os.ReadFile(eapPath)
		return err == nil && strings.Contains(string(data), "EAP-Method=PWD") && strings.Contains(string(data), "EAP-Identity=alice")
	})

	// From New Networks, Tab moves to Advanced, Enter expands it, and Tab moves into Devices.
	sess.WaitFor("▸ New Networks", defaultTUITimeout)
	sess.PressTab()
	sess.WaitFor("▸ Advanced [+]", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Advanced [-]", "Devices", "5.18 GHz", "WPA2-Personal")
	sess.PressTab()
	sess.WaitFor("▸ Devices", defaultTUITimeout)
	sess.SendText("i")
	sess.WaitForAll(defaultTUITimeout, "Adapter Info", "AX210-E2E", "Intel-E2E")
	sess.PressEsc()
	sess.WaitForAbsent("Adapter Info", defaultTUITimeout)

	// Switch mode to AP via Ctrl+R.
	sess.SendText("\x12") // Ctrl+R
	sess.WaitFor("Switch Mode", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAbsent("Switch Mode", defaultTUITimeout)
	waitForWifiCondition(t, "mode switched to ap", defaultTUITimeout, func() bool {
		return fakeIWD.Mode() == "ap"
	})

	// Start AP, see connected device, stop AP.
	sess.WaitFor("▸ Access Point", defaultTUITimeout)
	sess.SendText("n")
	sess.WaitFor("Start Access Point", defaultTUITimeout)
	sess.SendText("ConfAP")
	sess.PressTab()
	sess.SendText("appass1234")
	sess.PressEnter()
	sess.WaitForAbsent("Start Access Point", defaultTUITimeout)
	waitForWifiCondition(t, "AP started as ConfAP", defaultTUITimeout, func() bool {
		started, name := fakeIWD.APStarted()
		return started && name == "ConfAP"
	})
	sess.WaitForAll(defaultTUITimeout, "ConfAP", "Connected Devices", "12:34:56:78:9A:BC")
	sess.SendText("x")
	waitForWifiCondition(t, "AP stopped", defaultTUITimeout, func() bool {
		started, _ := fakeIWD.APStarted()
		return !started
	})
	sess.WaitFor("AP stopped", defaultTUITimeout)

	// Switch back to Station mode.
	sess.SendText("\x12")
	sess.WaitFor("Switch Mode", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAbsent("Switch Mode", defaultTUITimeout)
	waitForWifiCondition(t, "mode switched back to station", defaultTUITimeout, func() bool {
		return fakeIWD.Mode() == "station"
	})

	// Device power off/on.
	sess.WaitFor("▸ Known Networks", defaultTUITimeout)
	sess.PressShiftTab()
	sess.WaitFor("▸ Devices", defaultTUITimeout)
	sess.SendText("o")
	waitForWifiCondition(t, "device powered off", defaultTUITimeout, func() bool {
		return !fakeIWD.Powered()
	})
	sess.WaitFor("Wireless device is powered off", defaultTUITimeout)
	sess.SendText("o")
	waitForWifiCondition(t, "device powered back on", defaultTUITimeout, func() bool {
		return fakeIWD.Powered()
	})

	// Clean exit unregisters agent.
	sess.SendText("q")
	sess.MustExitZero(defaultTUITimeout)
	if fakeIWD.AgentRegistered() {
		t.Errorf("expected iwd agent to be unregistered on exit")
	}
}

func TestTUIWifiIWDErrorAndEdgeCases(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	storageDir := t.TempDir()
	fakeIWD := dbusmock.StartIWD(t)
	envOpts := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		withEnv("CONF_IWD_STORAGE_DIR", storageDir),
		dbusEnv(fakeIWD.Addr()),
	)

	sess := startTUI(t, []string{"tui", "wifi"}, withTUIEnv(envOpts...))
	sess.WaitForAll(defaultTUITimeout, "Known Networks", "HomeNet", "New Networks", "GuestPSK", "Advanced [+]")

	// Disconnect HomeNet so ConnectedName() checks stay unambiguous.
	waitForCursorLine(sess, "HomeNet", defaultTUITimeout)
	sess.PressEnter()
	waitForWifiCondition(t, "HomeNet disconnected", defaultTUITimeout, func() bool {
		return fakeIWD.ConnectedName() == ""
	})

	// Move to New Networks.
	sess.PressTab()
	sess.WaitFor("▸ New Networks", defaultTUITimeout)

	// 1. Empty SSID validation in Connect Hidden Network modal.
	sess.SendText("n")
	sess.WaitFor("Connect Hidden Network", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitFor("SSID cannot be empty", defaultTUITimeout)
	sess.PressEsc()
	sess.WaitForAbsent("Connect Hidden Network", defaultTUITimeout)

	// 2. Hidden networks list toggle ('a' shows seeded hidden AP, 'a' again hides it).
	sess.SendText("a")
	sess.WaitForAll(defaultTUITimeout, "(hidden)", "11:22:33:44:55:66")
	sess.SendText("a")
	sess.WaitForAbsent("11:22:33:44:55:66", defaultTUITimeout)
	sess.WaitForAbsent("(hidden)", defaultTUITimeout)

	// 3. Auth modal cancellation (Esc on GuestPSK passphrase prompt).
	waitForCursorLine(sess, "GuestPSK", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Enter Passphrase", "GuestPSK")
	sess.PressEsc()
	sess.WaitForAbsent("Enter Passphrase", defaultTUITimeout)
	if got := fakeIWD.ConnectedName(); got != "" {
		t.Fatalf("expected no connected network after canceling auth modal, got %q", got)
	}

	// 4. Wrong passphrase failure on GuestPSK.
	waitForCursorLine(sess, "GuestPSK", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Enter Passphrase", "GuestPSK")
	sess.SendText("wrongpass")
	sess.PressEnter()
	sess.WaitForAbsent("Enter Passphrase", defaultTUITimeout)
	sess.WaitFor("operation failed", defaultTUITimeout)
	if got := fakeIWD.ConnectedName(); got != "" {
		t.Fatalf("expected no connected network after wrong passphrase, got %q", got)
	}

	// 6. Direct switch between two known networks (connect GuestPSK so both HomeNet and GuestPSK are known).
	waitForCursorLine(sess, "GuestPSK", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Enter Passphrase", "GuestPSK")
	sess.SendText("guestpass")
	sess.PressEnter()
	sess.WaitForAbsent("Enter Passphrase", defaultTUITimeout)
	waitForWifiCondition(t, "GuestPSK connected", defaultTUITimeout, func() bool {
		return fakeIWD.ConnectedName() == "GuestPSK"
	})

	// Return to Known Networks and press Enter on HomeNet to switch directly without disconnecting first.
	sess.PressShiftTab()
	sess.WaitFor("▸ Known Networks", defaultTUITimeout)
	waitForCursorLine(sess, "HomeNet", defaultTUITimeout)
	sess.PressEnter()
	waitForWifiCondition(t, "directly switched to HomeNet", defaultTUITimeout, func() bool {
		return fakeIWD.ConnectedName() == "HomeNet"
	})

	// 5. Empty SSID validation in Start Access Point modal.
	sess.SendText("\x12") // Ctrl+R
	sess.WaitFor("Switch Mode", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitForAbsent("Switch Mode", defaultTUITimeout)
	waitForWifiCondition(t, "mode switched to ap", defaultTUITimeout, func() bool {
		return fakeIWD.Mode() == "ap"
	})
	sess.WaitFor("▸ Access Point", defaultTUITimeout)
	sess.SendText("n")
	sess.WaitFor("Start Access Point", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitFor("SSID cannot be empty", defaultTUITimeout)
	sess.PressEsc()
	sess.WaitForAbsent("Start Access Point", defaultTUITimeout)

	// 8. Clean exit unregisters agent.
	sess.SendText("q")
	sess.MustExitZero(defaultTUITimeout)
	if fakeIWD.AgentRegistered() {
		t.Errorf("expected iwd agent to be unregistered on exit")
	}
}

func TestTUIWifiIWDPoweredOffShortcut(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	fakeIWD := dbusmock.StartIWD(t)
	fakeIWD.SetPowered(false)

	envOpts := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		withEnv("CONF_IWD_STORAGE_DIR", t.TempDir()),
		dbusEnv(fakeIWD.Addr()),
	)

	sess := startTUI(t, []string{"tui", "wifi"}, withTUIEnv(envOpts...))
	sess.WaitForAll(defaultTUITimeout, "Wireless device is powered off", "Advanced [+]")

	// Press 'o' directly while Advanced [+] is collapsed to power the device back on.
	sess.SendText("o")
	waitForWifiCondition(t, "device powered on via shortcut", defaultTUITimeout, func() bool {
		return fakeIWD.Powered()
	})
	sess.WaitForAbsent("Wireless device is powered off", defaultTUITimeout)
	sess.WaitFor("HomeNet", defaultTUITimeout)

	sess.SendText("q")
	sess.MustExitZero(defaultTUITimeout)
	if fakeIWD.AgentRegistered() {
		t.Errorf("expected iwd agent to be unregistered on exit")
	}
}
