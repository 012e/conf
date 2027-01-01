//go:build e2e

// Wi-Fi with real services. mac80211_hwsim gives the VM two simulated radios: one moves
// into a network namespace and becomes the access point, and NetworkManager or iwd
// manages the other one.
package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"conf/internal/domain"
	"conf/tests/testkit"
)

const (
	wifiSSID = "ConfTestAP" // only letters, so iwd stores it as ConfTestAP.psk
	wifiPSK  = "conf-e2e-secret"

	wifiNetns       = "conf-e2e-ap"
	wifiHostapdUnit = "conf-e2e-hostapd"
	wifiDHCPUnit    = "conf-e2e-dnsmasq"

	// conf gives up on a connection after 60 seconds. NetworkManager asks for a new
	// password within its 25 second association timeout.
	wifiTimeout = 70 * time.Second
)

// wifiService is what differs between NetworkManager and iwd.
type wifiService struct {
	backend string
	// connected and saved ask the service, not conf.
	connected, saved func(t *testing.T) bool
	// rejected waits until conf has reported the wrong password that was just entered.
	rejected func(s *testkit.TUISession)
}

// TestWifi changes system services and radios, so it must not run in parallel.
func TestWifi(t *testing.T) {
	requireSystemVM(t)

	// Registered first, so it runs after the services have stopped and flushed their output.
	t.Cleanup(func() {
		if t.Failed() {
			out, err := wifiSudo(t, "journalctl", "-b", "--no-pager", "-n", "400",
				"-u", wifiHostapdUnit, "-u", wifiDHCPUnit,
				"-u", "NetworkManager", "-u", "wpa_supplicant", "-u", "iwd")
			t.Logf("journal (err %v):\n%s", err, out)
		}
	})
	startAccessPoint(t)

	t.Run("networkmanager", func(t *testing.T) {
		startNetworkManager(t)
		testWifiFlow(t, wifiService{
			backend: "networkmanager",
			connected: func(t *testing.T) bool {
				t.Helper()
				// Not `connection show --active`, which also lists connections still activating.
				return slices.Contains(nmcliFields(t, "TYPE,STATE,CONNECTION", "device"), "wifi:connected:"+wifiSSID)
			},
			saved: func(t *testing.T) bool {
				t.Helper()
				return slices.Contains(nmcliFields(t, "NAME", "connection", "show"), wifiSSID)
			},
			// NetworkManager shows no error but asks again, until the user cancels.
			rejected: func(s *testkit.TUISession) {
				s.WaitForAbsent("Enter Passphrase", wifiTimeout)
				s.WaitFor("Enter Passphrase", wifiTimeout)
				s.PressEsc()
				s.WaitFor("connection failed", wifiTimeout)
			},
		})
	})

	t.Run("iwd", func(t *testing.T) {
		startIWD(t)
		testWifiFlow(t, wifiService{
			backend:   "iwd",
			connected: iwdConnected,
			saved: func(t *testing.T) bool {
				t.Helper()
				_, err := wifiSudo(t, "test", "-e", "/var/lib/iwd/"+wifiSSID+".psk")
				return err == nil
			},
			rejected: func(s *testkit.TUISession) {
				s.WaitFor("operation failed", wifiTimeout)
			},
		})
	})
}

func testWifiFlow(t *testing.T, svc wifiService) {
	t.Helper()
	env := []testkit.EnvOption{
		testkit.WithEnv("XDG_CONFIG_HOME", t.TempDir()),
		testkit.WithEnv("XDG_STATE_HOME", t.TempDir()),
	}
	if got := testkit.SelectedBackend(t, domain.DomainWifi, env...); got != svc.backend {
		t.Fatalf("doctor wifi backend = %q, want %q", got, svc.backend)
	}
	s := testkit.StartTUI(t, []string{"tui", "wifi"}, testkit.WithTUIEnv(env...))
	// Runs before the TUI is closed.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("last screen:\n%s", s.Screen())
		}
	})
	wait := func(desc string, pred func() bool) {
		t.Helper()
		testkit.WaitForCondition(t, desc, wifiTimeout, pred)
	}
	connectWith := func(password string) {
		t.Helper()
		s.WaitForCursorLine(wifiSSID, wifiTimeout)
		s.PressEnter()
		s.WaitFor("Enter Passphrase", wifiTimeout)
		s.SendText(password)
		s.PressEnter()
	}
	// The network's row in the list, with or without the "connected" dot. The security
	// column tells it apart from messages that name the network.
	waitRow := func(connected bool) {
		t.Helper()
		s.WaitForFunc("network row", wifiTimeout, func(screen string) bool {
			for line := range strings.SplitSeq(screen, "\n") {
				if strings.Contains(line, wifiSSID) && strings.Contains(line, "psk") {
					return strings.Contains(line, "●") == connected
				}
			}
			return false
		})
	}

	// The network appears.
	s.WaitForAll(wifiTimeout, "Known Networks", "New Networks", wifiSSID)
	s.PressTab()
	s.WaitFor("▸ New Networks", wifiTimeout)

	// A wrong password is reported and does not connect.
	connectWith("wrong-password")
	svc.rejected(s)
	if svc.connected(t) || svc.saved(t) {
		t.Fatalf("wrong password: connected=%t saved=%t, want neither", svc.connected(t), svc.saved(t))
	}

	// The right password connects.
	connectWith(wifiPSK)
	wait("connected with the right password", func() bool { return svc.connected(t) && svc.saved(t) })

	// Disconnect, then reconnect without a password.
	s.PressShiftTab()
	s.WaitFor("▸ Known Networks", wifiTimeout)
	waitRow(true)
	s.PressEnter()
	wait("disconnected", func() bool { return !svc.connected(t) })
	waitRow(false)
	s.PressEnter()
	wait("reconnected with the saved password", func() bool { return svc.connected(t) })
	waitRow(true)

	// Forget removes the saved profile.
	s.SendText("d")
	wait("forgotten", func() bool { return !svc.saved(t) && !svc.connected(t) })
	s.WaitFor("no known networks", wifiTimeout)

	s.SendText("q")
	s.MustExitZero(testkit.DefaultTUITimeout)
}

// wifiSudo also works in cleanups, where t.Context is already canceled.
func wifiSudo(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), testkit.DefaultCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sudo", args...).CombinedOutput()
	return string(out), err
}

func mustSudo(t *testing.T, args ...string) string {
	t.Helper()
	out, err := wifiSudo(t, args...)
	if err != nil {
		t.Fatalf("sudo %v: %v\n%s", args, err, out)
	}
	return out
}

// cleanupSudo runs a command when the test ends and reports its failure.
func cleanupSudo(t *testing.T, args ...string) {
	t.Helper()
	t.Cleanup(func() {
		if out, err := wifiSudo(t, args...); err != nil {
			t.Errorf("cleanup: sudo %v: %v\n%s", args, err, out)
		}
	})
}

var reIWInterface = regexp.MustCompile(`(?m)^\s*Interface (\S+)$`)

// wirelessInterface returns the only interface that `iw dev` lists, run through prefix.
func wirelessInterface(t *testing.T, prefix ...string) string {
	t.Helper()
	out := mustSudo(t, append(prefix, "iw", "dev")...)
	m := reIWInterface.FindAllStringSubmatch(out, -1)
	if len(m) != 1 {
		t.Fatalf("want one wireless interface, got:\n%s", out)
	}
	return m[0][1]
}

// startAccessPoint runs a WPA2 access point with DHCP on the second radio. DHCP is needed
// because NetworkManager only reports success once it has an address. dnsmasq-base does
// that with one command and no system service of its own.
func startAccessPoint(t *testing.T) {
	t.Helper()
	radios, err := os.ReadDir("/sys/class/ieee80211")
	if err != nil || len(radios) != 2 {
		t.Fatalf("want the two mac80211_hwsim radios, got %v (err %v)", radios, err)
	}
	phy := radios[1].Name()

	mustSudo(t, "ip", "netns", "add", wifiNetns)
	// Deleting the namespace also returns the radio.
	cleanupSudo(t, "ip", "netns", "delete", wifiNetns)
	mustSudo(t, "iw", "phy", phy, "set", "netns", "name", wifiNetns)

	inNetns := []string{"ip", "netns", "exec", wifiNetns}
	iface := wirelessInterface(t, inNetns...)
	mustSudo(t, "ip", "-n", wifiNetns, "addr", "add", "10.77.0.1/24", "dev", iface)

	conf := filepath.Join(t.TempDir(), "hostapd.conf")
	settings := "interface=" + iface + "\nssid=" + wifiSSID + "\nhw_mode=g\nchannel=1\n" +
		"wpa=2\nwpa_key_mgmt=WPA-PSK\nrsn_pairwise=CCMP\nwpa_passphrase=" + wifiPSK + "\n"
	if err := os.WriteFile(conf, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	startUnit := func(unit string, command ...string) {
		t.Helper()
		mustSudo(t, append([]string{"systemd-run", "--collect", "--unit=" + unit,
			"--property=NetworkNamespacePath=/run/netns/" + wifiNetns, "--"}, command...)...)
		cleanupSudo(t, "systemctl", "stop", unit)
	}
	startUnit(wifiHostapdUnit, "hostapd", conf)
	testkit.WaitForCondition(t, "access point "+wifiSSID, 30*time.Second, func() bool {
		out, err := wifiSudo(t, append(inNetns, "iw", "dev", iface, "info")...)
		return err == nil && strings.Contains(out, "ssid "+wifiSSID)
	})
	// No router and no DNS server, so the VM's own network, which SSH uses, stays in charge.
	startUnit(wifiDHCPUnit, "dnsmasq", "--keep-in-foreground", "--conf-file=/dev/null",
		"--log-facility=-", "--port=0", "--bind-interfaces", "--interface="+iface,
		"--dhcp-range=10.77.0.10,10.77.0.20", "--dhcp-option=3", "--dhcp-option=6", "--leasefile-ro")
	mustSudo(t, "systemctl", "is-active", wifiDHCPUnit)
}

// nmcliFields returns the terse output of nmcli.
func nmcliFields(t *testing.T, fields string, args ...string) []string {
	t.Helper()
	out := testkit.MustRunTool(t, "nmcli", append([]string{"-t", "-f", fields}, args...)...)
	return strings.Split(strings.TrimSpace(out), "\n")
}

func startNetworkManager(t *testing.T) {
	t.Helper()
	cleanupSudo(t, "systemctl", "stop", "NetworkManager")
	mustSudo(t, "systemctl", "start", "NetworkManager")
	// A failed test may leave the profile behind; forgetting it is not an error here.
	t.Cleanup(func() { _, _ = wifiSudo(t, "nmcli", "connection", "delete", "id", wifiSSID) })

	testkit.WaitForCondition(t, "NetworkManager's Wi-Fi device", 30*time.Second, func() bool {
		return slices.ContainsFunc(nmcliFields(t, "TYPE,STATE", "device"), func(line string) bool { return line == "wifi:disconnected" })
	})
	for _, line := range nmcliFields(t, "TYPE,STATE", "device") {
		if strings.HasPrefix(line, "ethernet:") && line != "ethernet:unmanaged" {
			t.Fatalf("NetworkManager must not manage the VM's network card: %q", line)
		}
	}
}

// startIWD replaces NetworkManager's supplicant with iwd. The image masks iwd, because
// `conf doctor` would otherwise start it over D-Bus.
func startIWD(t *testing.T) {
	t.Helper()
	mustSudo(t, "systemctl", "stop", "NetworkManager", "wpa_supplicant")
	// Cleanups run in reverse: stop iwd, mask it again, remove a left-over password.
	cleanupSudo(t, "rm", "-f", "/var/lib/iwd/"+wifiSSID+".psk")
	cleanupSudo(t, "systemctl", "mask", "iwd")
	cleanupSudo(t, "systemctl", "stop", "iwd")
	mustSudo(t, "systemctl", "unmask", "iwd")
	mustSudo(t, "systemctl", "start", "iwd")
	// iwd recreates the interface and needs a moment to offer it as a station.
	testkit.WaitForCondition(t, "iwd station", 30*time.Second, func() bool {
		out, err := wifiSudo(t, "iwctl", "station", "list")
		return err == nil && strings.Contains(ansi.Strip(out), "disconnected")
	})
}

var reIWDConnected = regexp.MustCompile(`Connected network\s+` + wifiSSID + `\b`)

func iwdConnected(t *testing.T) bool {
	t.Helper()
	// Not through sudo: the tester user may use iwd through the netdev group, as conf does.
	out := testkit.MustRunTool(t, "iwctl", "station", wirelessInterface(t), "show")
	return reIWDConnected.MatchString(ansi.Strip(out))
}
