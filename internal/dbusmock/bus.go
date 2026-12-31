package dbusmock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conf/internal/dbusx"

	"github.com/godbus/dbus/v5"
)

const (
	errUnknownInterface = "org.freedesktop.DBus.Error.UnknownInterface"
	errUnknownProperty  = "org.freedesktop.DBus.Error.UnknownProperty"
	errInvalidArgs      = "org.freedesktop.DBus.Error.InvalidArgs"
	msgExpectedBool     = "expected bool"

	modeStation = "station"
	modeAP      = "ap"

	netNameHome = "HomeNet"
	netNameOld  = "OldNet"
	netNamePSK  = "GuestPSK"
	netNameEAP  = "CorpEAP"
	netTypePSK  = "psk"

	defaultDeviceName = "wlan0"
	defaultDeviceMAC  = "AA:BB:CC:DD:EE:11"

	propName      = "Name"
	propPowered   = "Powered"
	propAddress   = "Address"
	propAlias     = "Alias"
	propMode      = "Mode"
	propState     = "State"
	propFrequency = "Frequency"
	propHwAddress = "HwAddress"
)

// StartPrivateBus spawns a private dbus-daemon bound to a temp directory and
// returns its bus address. If dbus-daemon is missing, it fails when
// CONF_E2E_STRICT=1 and skips the test otherwise.
func StartPrivateBus(tb testing.TB) string {
	tb.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		if os.Getenv("CONF_E2E_STRICT") == "1" {
			tb.Fatalf("dbus-daemon not found in PATH (CONF_E2E_STRICT=1)")
		}
		tb.Skip("dbus-daemon not found in PATH")
	}

	tmpDir := tb.TempDir()
	confPath := filepath.Join(tmpDir, "dbus.conf")
	conf := fmt.Sprintf(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
  "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`, tmpDir)
	if err := os.WriteFile(confPath, []byte(conf), 0o600); err != nil {
		tb.Fatalf("write private dbus config: %v", err)
	}

	cmd := exec.CommandContext(tb.Context(), "dbus-daemon", "--config-file="+confPath, "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		tb.Fatalf("dbus-daemon stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		tb.Fatalf("start dbus-daemon: %v", err)
	}
	tb.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			addrCh <- strings.TrimSpace(sc.Text())
			return
		}
		if err := sc.Err(); err != nil {
			errCh <- err
			return
		}
		errCh <- errors.New("dbus-daemon exited before printing address")
	}()

	select {
	case addr := <-addrCh:
		if addr == "" {
			tb.Fatal("dbus-daemon printed empty address")
		}
		return addr
	case err := <-errCh:
		tb.Fatalf("read dbus-daemon address: %v", err)
	case <-time.After(5 * time.Second):
		tb.Fatal("timed out waiting for dbus-daemon address")
	}
	return ""
}

// DialAndOwn connects to addr, requests primary ownership of busName with
// NameFlagDoNotQueue, and closes the connection on test cleanup.
func DialAndOwn(tb testing.TB, addr, busName string) *dbus.Conn {
	tb.Helper()
	conn, err := dbusx.ConnectAddress(addr)
	if err != nil {
		tb.Fatalf("connect private dbus %q: %v", addr, err)
	}
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		tb.Fatalf("request name %s: %v", busName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		tb.Fatalf("request name %s got reply %d, want primary owner", busName, reply)
	}
	tb.Cleanup(func() {
		_ = conn.Close()
	})
	return conn
}

func toDBusError(err error) *dbus.Error {
	if de, ok := errors.AsType[dbus.Error](err); ok {
		return &de
	}
	return dbus.NewError("org.bluez.Error.Failed", []any{err.Error()})
}
