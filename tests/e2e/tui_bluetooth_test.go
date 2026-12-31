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

func waitForBluezCondition(t *testing.T, desc string, timeout time.Duration, pred func() bool) {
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

func TestTUIBluetoothDegradedBluetoothctl(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	binDir := t.TempDir()
	xdgData := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "bt-connected")
	if err := os.WriteFile(stateFile, []byte("no\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeShim(t, binDir, "bluetoothctl", `#!/bin/sh
state_file="${BT_STATE_FILE:?}"
connected="no"
if [ -r "$state_file" ]; then
  IFS= read -r connected < "$state_file" || true
fi
case "${1:-}" in
  show)
    printf 'Controller AA:BB:CC:DD:EE:FF (public)\n'
    printf '\tName: E2E-Host\n'
    printf '\tPowered: yes\n'
    ;;
  devices)
    printf 'Device 11:22:33:44:55:66 E2E Headphones\n'
    ;;
  info)
    printf 'Device 11:22:33:44:55:66 (public)\n'
    printf '\tName: E2E Headphones\n'
    printf '\tAlias: E2E Headphones\n'
    printf '\tIcon: audio-headphones\n'
    printf '\tPaired: yes\n'
    printf '\tTrusted: yes\n'
    printf '\tConnected: %s\n' "$connected"
    ;;
  connect)
    printf 'yes\n' > "$state_file"
    ;;
  disconnect)
    printf 'no\n' > "$state_file"
    ;;
  *)
    printf 'unexpected command: %s\n' "${1:-}" >&2
    exit 1
    ;;
esac
`)

	envOpts := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", xdgData),
		withEnv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent"),
		withPrependedPath(binDir),
		withEnv("BT_STATE_FILE", stateFile),
	)

	sess := startTUI(t, []string{"tui", "bluetooth"}, withTUIEnv(envOpts...))
	sess.WaitForAll(defaultTUITimeout, "Paired Devices", "E2E Headphones", "Advanced [+]")

	screen := sess.Screen()
	if strings.Contains(screen, "Adapter") || strings.Contains(screen, "E2E-Host") {
		t.Fatalf("unexpected adapter info in screen:\n%s", screen)
	}

	// Connect paired device with Enter.
	sess.PressEnter()
	sess.WaitFor("connected E2E Headphones", defaultTUITimeout)

	// Expand and collapse Advanced section to verify adapter info is available there.
	sess.PressTab()
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Advanced [-]", "Adapters", "E2E-Host")
	sess.PressEnter()
	sess.WaitForAbsent("E2E-Host", defaultTUITimeout)
	sess.WaitFor("Advanced [+]", defaultTUITimeout)

	sess.SendText("q")
	sess.MustExitZero(defaultTUITimeout)

	raw, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != "yes" {
		t.Fatalf("bluetooth state file = %q, want %q", got, "yes")
	}
}

func TestTUIBluetoothBluezFullLifecycle(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	xdgData := t.TempDir()

	bat85 := byte(85)
	fakeBluez := dbusmock.StartBluez(t, &dbusmock.BluezAdapter{
		Name:         "hci0",
		Address:      "00:11:22:33:44:55",
		Alias:        "E2E-Adapter",
		Powered:      true,
		Pairable:     false,
		Discoverable: false,
		Devices: []*dbusmock.BluezDevice{
			{
				Address:   "AA:BB:CC:DD:EE:01",
				Name:      "WH-1000XM5",
				Alias:     "WH-1000XM5",
				Icon:      "audio-headphones",
				Paired:    true,
				Trusted:   true,
				Connected: true,
				Battery:   &bat85,
			},
			{
				Address:   "AA:BB:CC:DD:EE:02",
				Name:      "MX Master 3",
				Alias:     "MX Master 3",
				Icon:      "input-mouse",
				Paired:    true,
				Trusted:   false,
				Connected: false,
			},
			{
				Address:     "AA:BB:CC:DD:EE:03",
				Name:        "Keychron K2",
				Alias:       "Keychron K2",
				Icon:        "input-keyboard",
				Paired:      false,
				PairMode:    dbusmock.BluezPairConfirmPasskey,
				PairPasskey: 123456,
			},
			{
				Address:  "AA:BB:CC:DD:EE:04",
				Name:     "Legacy Speaker",
				Alias:    "Legacy Speaker",
				Icon:     "audio-card",
				Paired:   false,
				PairMode: dbusmock.BluezPairEnterPin,
				PairPin:  "4321",
			},
		},
	})

	envOpts := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", xdgData),
		dbusEnv(fakeBluez.Addr()),
	)

	sess := startTUI(t, []string{"tui", "bluetooth"}, withTUIEnv(envOpts...))
	sess.WaitForAll(defaultTUITimeout, "Paired Devices", "WH-1000XM5", "85%", "MX Master 3", "Advanced [+]")
	screen := sess.Screen()
	for _, unwanted := range []string{"Adapter", "hci0", "E2E-Adapter", "Fav", "[hp]", "[ms]"} {
		if strings.Contains(screen, unwanted) {
			t.Fatalf("unexpected %q in screen:\n%s", unwanted, screen)
		}
	}

	// Paired device actions on MX Master 3 (sorted second by address ascending).
	sess.SendText("j")

	// Connect
	sess.PressEnter()
	waitForBluezCondition(t, "MX Master 3 connected", defaultTUITimeout, func() bool {
		d, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:02")
		return ok && d.Connected
	})

	// Trust
	sess.SendText("t")
	waitForBluezCondition(t, "MX Master 3 trusted", defaultTUITimeout, func() bool {
		d, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:02")
		return ok && d.Trusted
	})

	// Rename
	sess.SendText("e")
	sess.WaitFor("Rename Device", defaultTUITimeout)
	for range len("MX Master 3") {
		sess.PressBackspace()
	}
	sess.SendText("Work Mouse")
	sess.PressEnter()
	sess.WaitFor("Work Mouse", defaultTUITimeout)
	waitForBluezCondition(t, "Work Mouse alias updated in fakeBluez", defaultTUITimeout, func() bool {
		d, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:02")
		return ok && d.Alias == "Work Mouse"
	})

	// Unpair (cancel then confirm with immediate 'y')
	sess.SendText("u")
	sess.WaitFor("Unpair Device", defaultTUITimeout)
	sess.PressEsc()
	sess.WaitForAbsent("Unpair Device", defaultTUITimeout)
	sess.WaitFor("Work Mouse", defaultTUITimeout)

	sess.SendText("u")
	sess.WaitFor("Unpair Device", defaultTUITimeout)
	sess.SendText("y")
	sess.WaitFor("unpaired Work Mouse", defaultTUITimeout)
	sess.WaitForFunc("Work Mouse removed from paired list", defaultTUITimeout, func(screen string) bool {
		for line := range strings.SplitSeq(screen, "\n") {
			if strings.Contains(line, "Work Mouse") && !strings.Contains(line, "unpaired Work Mouse") {
				return false
			}
		}
		return true
	})
	waitForBluezCondition(t, "Work Mouse removed from fakeBluez", defaultTUITimeout, func() bool {
		_, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:02")
		return !ok
	})

	// Advanced adapter section (focus with Tab, expand with Enter, enter Adapters with Tab, toggle controls, collapse with Shift+Tab + Enter).
	sess.PressTab()
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Advanced [-]", "Adapters", "hci0", "E2E-Adapter")
	sess.PressTab()

	sess.SendText("p")
	waitForBluezCondition(t, "hci0 pairable on", defaultTUITimeout, func() bool {
		return fakeBluez.Adapter("hci0").Pairable
	})

	sess.SendText("d")
	waitForBluezCondition(t, "hci0 discoverable on", defaultTUITimeout, func() bool {
		return fakeBluez.Adapter("hci0").Discoverable
	})

	sess.SendText("o")
	waitForBluezCondition(t, "hci0 powered off", defaultTUITimeout, func() bool {
		return !fakeBluez.Adapter("hci0").Powered
	})
	sess.WaitForFunc("hci0 row refreshed to Off", defaultTUITimeout, func(screen string) bool {
		for line := range strings.SplitSeq(screen, "\n") {
			if strings.Contains(line, "hci0") && strings.Contains(line, "Off") {
				return true
			}
		}
		return false
	})
	sess.SendText("o")
	waitForBluezCondition(t, "hci0 powered back on", defaultTUITimeout, func() bool {
		return fakeBluez.Adapter("hci0").Powered
	})
	sess.WaitForFunc("hci0 row refreshed to On", defaultTUITimeout, func(screen string) bool {
		for line := range strings.SplitSeq(screen, "\n") {
			if strings.Contains(line, "hci0") && strings.Contains(line, "On") {
				return true
			}
		}
		return false
	})

	sess.PressShiftTab()
	sess.PressEnter()
	sess.WaitForAbsent("E2E-Adapter", defaultTUITimeout)
	sess.WaitFor("Advanced [+]", defaultTUITimeout)
	sess.PressTab() // Return focus to Paired Devices before scanning.

	// Discovery and interactive pairing agent (confirms focus remained in content pane).
	sess.SendText("s")
	sess.WaitForAll(defaultTUITimeout, "Scanning", "Keychron K2")

	// Navigate from Paired Devices -> Scanning (Tab) and pair Keychron K2 (confirm passkey).
	sess.PressTab()
	sess.PressEnter()
	sess.WaitForAll(defaultTUITimeout, "Confirm Passkey", "123456")
	sess.SendText("y")
	sess.WaitForAbsent("Confirm Passkey", defaultTUITimeout)
	waitForBluezCondition(t, "Keychron K2 paired, trusted, and connected", defaultTUITimeout, func() bool {
		d, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:03")
		return ok && d.Paired && d.Trusted && d.Connected
	})

	// handlePairDone moves focus back to Paired Devices; Tab enters Scanning again.
	sess.WaitFor("paired Keychron K2", defaultTUITimeout)
	sess.PressTab()
	sess.WaitFor("Legacy Speaker", defaultTUITimeout)
	sess.PressEnter()
	sess.WaitFor("Enter PIN Code", defaultTUITimeout)
	sess.SendText("4321")
	sess.PressEnter()
	sess.WaitForAbsent("Enter PIN Code", defaultTUITimeout)
	waitForBluezCondition(t, "Legacy Speaker paired", defaultTUITimeout, func() bool {
		d, ok := fakeBluez.Device("hci0", "AA:BB:CC:DD:EE:04")
		return ok && d.Paired
	})

	// Clean shutdown while scanning is still active.
	sess.SendText("q")
	sess.MustExitZero(defaultTUITimeout)

	if got := fakeBluez.StopDiscoveryCount("hci0"); got < 1 {
		t.Errorf("StopDiscoveryCount(hci0) = %d, want >= 1", got)
	}
	if fakeBluez.AgentRegistered() {
		t.Errorf("expected pairing agent to be unregistered on exit")
	}
}
