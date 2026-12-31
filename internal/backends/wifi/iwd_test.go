package wifi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/dbusx"
	"conf/internal/domain"
)

func TestIwdFactoryMetadata(t *testing.T) {
	t.Parallel()
	f := IwdFactory()
	if f.Name != "iwd" {
		t.Fatalf("Name = %q, want %q", f.Name, "iwd")
	}
	if f.Priority != 110 {
		t.Fatalf("Priority = %d, want 110", f.Priority)
	}
	if f.Probe == nil || f.New == nil {
		t.Fatalf("expected Probe and New to be non-nil")
	}
}

func TestParseManagedObjects(t *testing.T) {
	t.Parallel()
	scanningFalse := false
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		"/net/connman/iwd/0": {
			iwdAdapterIface: {
				"Name":           dbus.MakeVariant("phy0"),
				"Model":          dbus.MakeVariant("AX210"),
				"Vendor":         dbus.MakeVariant("Intel"),
				"SupportedModes": dbus.MakeVariant([]string{"station", "ap"}),
				"Powered":        dbus.MakeVariant(true),
			},
		},
		"/net/connman/iwd/0/2": {
			iwdDeviceIface: {
				"Name":    dbus.MakeVariant("wlan1"),
				"Address": dbus.MakeVariant("AA:BB:CC:DD:EE:02"),
				"Adapter": dbus.MakeVariant(dbus.ObjectPath("/net/connman/iwd/0")),
				"Mode":    dbus.MakeVariant("ap"),
				"Powered": dbus.MakeVariant(true),
			},
			iwdAPIface: {
				"Started":         dbus.MakeVariant(true),
				"Name":            dbus.MakeVariant("Hotspot"),
				"Frequency":       dbus.MakeVariant(uint32(2437)),
				"Scanning":        dbus.MakeVariant(scanningFalse),
				"GroupCipher":     dbus.MakeVariant("CCMP"),
				"PairwiseCiphers": dbus.MakeVariant([]string{"CCMP"}),
			},
			iwdAPDiagIface: {},
		},
		"/net/connman/iwd/0/1": {
			iwdDeviceIface: {
				"Name":    dbus.MakeVariant("wlan0"),
				"Address": dbus.MakeVariant("AA:BB:CC:DD:EE:01"),
				"Adapter": dbus.MakeVariant(dbus.ObjectPath("/net/connman/iwd/0")),
				"Mode":    dbus.MakeVariant("station"),
				"Powered": dbus.MakeVariant(true),
			},
			iwdStationIface: {
				"State":            dbus.MakeVariant("connected"),
				"Scanning":         dbus.MakeVariant(false),
				"ConnectedNetwork": dbus.MakeVariant(dbus.ObjectPath("/net/connman/iwd/0/1/486f6d65_psk")),
			},
			iwdStationDiagIface: {},
		},
		"/net/connman/iwd/0/1/486f6d65_psk": {
			iwdNetworkIface: {
				"Name":         dbus.MakeVariant("Home"),
				"Type":         dbus.MakeVariant("psk"),
				"Connected":    dbus.MakeVariant(true),
				"KnownNetwork": dbus.MakeVariant(dbus.ObjectPath("/net/connman/iwd/486f6d65_psk")),
			},
		},
		"/net/connman/iwd/486f6d65_psk": {
			iwdKnownNetworkIface: {
				"Name":              dbus.MakeVariant("Home"),
				"Type":              dbus.MakeVariant("psk"),
				"Hidden":            dbus.MakeVariant(false),
				"AutoConnect":       dbus.MakeVariant(true),
				"LastConnectedTime": dbus.MakeVariant("2026-12-29T10:00:00Z"),
			},
		},
		"/net/connman/iwd/4f6666696365_8021x": {
			iwdKnownNetworkIface: {
				"Name":        dbus.MakeVariant("Office"),
				"Type":        dbus.MakeVariant("8021x"),
				"Hidden":      dbus.MakeVariant(true),
				"AutoConnect": dbus.MakeVariant(false),
			},
		},
	}

	snap := parseManagedObjects(objs)
	if len(snap.devices) != 2 {
		t.Fatalf("len(devices) = %d, want 2", len(snap.devices))
	}
	// Sorted by device Name ascending: wlan0 then wlan1.
	d0, d1 := snap.devices[0], snap.devices[1]
	if d0.device.Name != "wlan0" || d0.device.Mode != domain.WifiModeStation || !d0.hasStation || !d0.hasStationDiag {
		t.Fatalf("unexpected device[0]: %+v", d0)
	}
	if d0.device.Adapter.Model != "AX210" || d0.device.Adapter.Vendor != "Intel" || len(d0.device.Adapter.SupportedModes) != 2 {
		t.Fatalf("unexpected adapter[0]: %+v", d0.device.Adapter)
	}
	if d0.device.Station == nil || d0.device.Station.ConnectedNetworkName != "Home" {
		t.Fatalf("unexpected station[0]: %+v", d0.device.Station)
	}
	if d0.device.Station.KnownNetworks == nil || d0.device.Station.NewNetworks == nil || d0.device.Station.HiddenNetworks == nil || d0.device.Station.UnavailableKnownNetworks == nil {
		t.Fatalf("expected non-nil station slices")
	}

	if d1.device.Name != "wlan1" || d1.device.Mode != domain.WifiModeAP || !d1.hasAP || !d1.hasAPDiag {
		t.Fatalf("unexpected device[1]: %+v", d1)
	}
	if d1.device.AP == nil || !d1.device.AP.Started || d1.device.AP.Name != "Hotspot" || d1.device.AP.FrequencyMHz != 2437 || d1.device.AP.Scanning == nil || *d1.device.AP.Scanning {
		t.Fatalf("unexpected ap[1]: %+v", d1.device.AP)
	}
	if d1.device.AP.ConnectedDevices == nil || len(d1.device.AP.PairwiseCiphers) != 1 {
		t.Fatalf("unexpected ap slices: %+v", d1.device.AP)
	}
}

func TestValidateIWDObjectPath(t *testing.T) {
	t.Parallel()
	valid := []string{
		"/net/connman/iwd/0",
		"/net/connman/iwd/0/1/486f6d65_psk",
	}
	for _, p := range valid {
		if _, err := validateIWDObjectPath(p); err != nil {
			t.Errorf("validateIWDObjectPath(%q) unexpected error: %v", p, err)
		}
	}
	invalid := []string{
		"",
		"   ",
		"/org/bluez/hci0",
		"/net/connman/iwd/",
		"/net/connman/iwd/0/",
		"/net/connman/iwd//0",
		"/net/connman/iwd/../0",
		"/net/connman/iwd/0/bad path",
	}
	for _, p := range invalid {
		if _, err := validateIWDObjectPath(p); err == nil {
			t.Errorf("validateIWDObjectPath(%q) expected error, got nil", p)
		}
	}
}

func TestFormatIWDError(t *testing.T) {
	t.Parallel()
	if formatIWDError(nil) != nil {
		t.Fatal("expected nil for nil error")
	}
	cases := []struct {
		name string
		want string
	}{
		{"org.freedesktop.DBus.Error.AccessDenied", "insufficient permissions"},
		{"net.connman.iwd.Aborted", "operation aborted"},
		{"net.connman.iwd.Busy", "already in progress"},
		{"net.connman.iwd.InProgress", "already in progress"},
		{"net.connman.iwd.Failed", "operation failed"},
		{"net.connman.iwd.NoAgent", "no credential agent"},
		{"net.connman.iwd.NotSupported", "not supported"},
		{"net.connman.iwd.NotAvailable", "not available"},
		{"net.connman.iwd.NotConnected", "not connected"},
		{"net.connman.iwd.NotConfigured", "not configured"},
		{"net.connman.iwd.InvalidFormat", "invalid network format"},
		{"net.connman.iwd.InvalidArguments", "invalid arguments"},
		{"net.connman.iwd.AlreadyExists", "already exists"},
		{"net.connman.iwd.NotFound", "not found"},
	}
	for _, tc := range cases {
		got := formatIWDError(dbus.Error{Name: tc.name, Body: []any{"raw"}})
		if got == nil || !strings.Contains(got.Error(), tc.want) {
			t.Errorf("formatIWDError(%s) = %v, want substring %q", tc.name, got, tc.want)
		}
	}
}

func TestIWDNetworkFilename(t *testing.T) {
	t.Parallel()
	if _, err := iwdNetworkFilename(""); err == nil {
		t.Fatal("expected error for empty SSID")
	}
	if got, err := iwdNetworkFilename("My_Home-WiFi 5"); err != nil || got != "My_Home-WiFi 5" {
		t.Fatalf("got (%q, %v), want (My_Home-WiFi 5, nil)", got, err)
	}
	if got, err := iwdNetworkFilename("Café/5G"); err != nil || got != "=436166c3a92f3547" {
		t.Fatalf("got (%q, %v), want (=436166c3a92f3547, nil)", got, err)
	}
}

func TestReadNetworkPassphrase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	b := &iwdBackend{storageDir: dir}

	pskPath := filepath.Join(dir, "HomeNet.psk")
	if err := os.WriteFile(pskPath, []byte("[Security]\nPassphrase=s3cr3t=pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := b.ReadNetworkPassphrase(context.Background(), "HomeNet")
	if err != nil || got != "s3cr3t=pass" {
		t.Fatalf("ReadNetworkPassphrase(HomeNet) = (%q, %v), want (s3cr3t=pass, nil)", got, err)
	}

	// Hex-encoded SSID with special characters.
	enc, err := iwdNetworkFilename("Cafe:5G")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, enc+".psk"), []byte("[Security]\nPassphrase=latte\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = b.ReadNetworkPassphrase(context.Background(), "Cafe:5G")
	if err != nil || got != "latte" {
		t.Fatalf("ReadNetworkPassphrase(Cafe:5G) = (%q, %v), want (latte, nil)", got, err)
	}

	// Missing file.
	if _, err := b.ReadNetworkPassphrase(context.Background(), "NoSuchNet"); err == nil {
		t.Fatal("expected error for missing psk file")
	}

	// Missing Passphrase line.
	if err := os.WriteFile(filepath.Join(dir, "NoPass.psk"), []byte("[Security]\nPreSharedKey=deadbeef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReadNetworkPassphrase(context.Background(), "NoPass"); err == nil || !strings.Contains(err.Error(), "no plaintext Passphrase") {
		t.Fatalf("expected missing passphrase error, got %v", err)
	}
}

func TestFormatAndSaveEnterpriseProfile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	cert := filepath.Join(dir, "client.pem")
	key := filepath.Join(dir, "client.key")
	for _, f := range []string{ca, cert, key} {
		if err := os.WriteFile(f, []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("TLS", func(t *testing.T) {
		t.Parallel()
		out, err := FormatEnterpriseProfile(domain.WifiEnterpriseProfile{
			SSID:          "CorpTLS",
			Method:        domain.WifiEAPTLS,
			CACert:        ca,
			Identity:      "alice@corp",
			ClientCert:    cert,
			ClientKey:     key,
			KeyPassphrase: "kpw",
		}, os.Stat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{
			"[Security]",
			"EAP-Method=TLS",
			"EAP-TLS-CACert=" + ca,
			"EAP-Identity=alice@corp",
			"EAP-TLS-ClientCert=" + cert,
			"EAP-TLS-ClientKey=" + key,
			"EAP-TLS-ClientKeyPassphrase=kpw",
			"[Settings]",
			"AutoConnect=true",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("TLS profile missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("TTLS", func(t *testing.T) {
		t.Parallel()
		out, err := FormatEnterpriseProfile(domain.WifiEnterpriseProfile{
			SSID:             "CorpTTLS",
			Method:           domain.WifiEAPTTLS,
			Identity:         "anon",
			ServerDomainMask: "*.corp.example",
			CACert:           ca,
			Phase2Method:     "Tunneled-PAP",
			Phase2Identity:   "bob",
			Phase2Password:   "pw",
		}, os.Stat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{
			"EAP-Method=TTLS",
			"EAP-TTLS-ServerDomainMask=*.corp.example",
			"EAP-TTLS-CACert=" + ca,
			"EAP-TTLS-Phase2-Method=Tunneled-PAP",
			"EAP-TTLS-Phase2-Identity=bob",
			"EAP-TTLS-Phase2-Password=pw",
			"AutoConnect=true",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("TTLS profile missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("PEAP", func(t *testing.T) {
		t.Parallel()
		out, err := FormatEnterpriseProfile(domain.WifiEnterpriseProfile{
			SSID:           "CorpPEAP",
			Method:         domain.WifiEAPPEAP,
			Identity:       "anon",
			Phase2Method:   "GTC",
			Phase2Identity: "carol",
			Phase2Password: "secret",
		}, os.Stat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{
			"EAP-Method=PEAP",
			"EAP-PEAP-Phase2-Method=GTC",
			"EAP-PEAP-Phase2-Identity=carol",
			"EAP-PEAP-Phase2-Password=secret",
			"AutoConnect=true",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("PEAP profile missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("PWD and SaveEnterpriseProfile", func(t *testing.T) {
		t.Parallel()
		b := &iwdBackend{storageDir: dir}
		err := b.SaveEnterpriseProfile(context.Background(), domain.WifiEnterpriseProfile{
			SSID:     "Corp/PWD",
			Method:   domain.WifiEAPPWD,
			Identity: "dave",
			Password: "pwdsecret",
		})
		if err != nil {
			t.Fatalf("SaveEnterpriseProfile: %v", err)
		}
		enc, _ := iwdNetworkFilename("Corp/PWD")
		savedPath := filepath.Join(dir, enc+".8021x")
		info, err := os.Stat(savedPath)
		if err != nil {
			t.Fatalf("stat saved profile: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %o, want 0600", info.Mode().Perm())
		}
		data, err := os.ReadFile(savedPath)
		if err != nil {
			t.Fatal(err)
		}
		body := string(data)
		for _, want := range []string{"EAP-Method=PWD", "EAP-Identity=dave", "EAP-Password=pwdsecret", "AutoConnect=true"} {
			if !strings.Contains(body, want) {
				t.Errorf("saved PWD profile missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("Eduroam", func(t *testing.T) {
		t.Parallel()
		out, err := FormatEnterpriseProfile(domain.WifiEnterpriseProfile{
			SSID:           "eduroam",
			Method:         domain.WifiEAPEduroam,
			Identity:       "anon@uni.edu",
			Phase2Identity: "eve@uni.edu",
			Phase2Password: "pw",
		}, os.Stat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{
			"EAP-Method=PEAP",
			"EAP-Identity=anon@uni.edu",
			"EAP-PEAP-Phase2-Method=MSCHAPV2",
			"EAP-PEAP-Phase2-Identity=eve@uni.edu",
			"EAP-PEAP-Phase2-Password=pw",
			"AutoConnect=true",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("Eduroam profile missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		t.Parallel()
		badCases := []domain.WifiEnterpriseProfile{
			{SSID: "x", Method: domain.WifiEAPTLS, CACert: "relative.pem", Identity: "a", ClientCert: cert, ClientKey: key},
			{SSID: "x", Method: domain.WifiEAPTLS, CACert: filepath.Join(dir, "missing.pem"), Identity: "a", ClientCert: cert, ClientKey: key},
			{SSID: "x", Method: domain.WifiEAPTTLS, Identity: "a", Phase2Method: "BAD", Phase2Identity: "b", Phase2Password: "c"},
			{SSID: "x", Method: domain.WifiEAPPEAP, Identity: "a", Phase2Method: "BAD", Phase2Identity: "b", Phase2Password: "c"},
			{SSID: "x", Method: domain.WifiEAPPWD, Identity: "a", Password: "line1\nline2"},
			{SSID: "x", Method: "UNKNOWN"},
		}
		for i, p := range badCases {
			if _, err := FormatEnterpriseProfile(p, os.Stat); err == nil {
				t.Errorf("case %d (%+v): expected validation error", i, p)
			}
		}
	})
}

func TestIWDAgent(t *testing.T) {
	t.Parallel()
	newTestAgent := func(t *testing.T) *iwdAgent {
		t.Helper()
		a := newIWDAgent(func(p dbus.ObjectPath) string {
			if p == "/net/connman/iwd/0/1/home" {
				return "Home"
			}
			return "Other"
		})
		t.Cleanup(a.close)
		return a
	}

	t.Run("RequestPassphrase submit", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		var wg sync.WaitGroup
		wg.Go(func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthPassphrase || req.NetworkName != "Home" {
				t.Errorf("unexpected req: %+v", req)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Passphrase: "secret"}
		})
		got, derr := a.RequestPassphrase("/net/connman/iwd/0/1/home")
		wg.Wait()
		if derr != nil || got != "secret" {
			t.Fatalf("got (%q, %v), want (secret, nil)", got, derr)
		}
	})

	t.Run("RequestPrivateKeyPassphrase submit", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthPrivateKeyPassphrase {
				t.Errorf("unexpected kind: %s", req.Kind)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Passphrase: "keypw"}
		}()
		got, derr := a.RequestPrivateKeyPassphrase("/net/connman/iwd/0/1/eap")
		if derr != nil || got != "keypw" {
			t.Fatalf("got (%q, %v), want (keypw, nil)", got, derr)
		}
	})

	t.Run("RequestUserNameAndPassword submit", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthUserNameAndPassword {
				t.Errorf("unexpected kind: %s", req.Kind)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Username: "alice", Password: "pw"}
		}()
		u, p, derr := a.RequestUserNameAndPassword("/net/connman/iwd/0/1/eap")
		if derr != nil || u != "alice" || p != "pw" {
			t.Fatalf("got (%q, %q, %v), want (alice, pw, nil)", u, p, derr)
		}
	})

	t.Run("RequestUserPassword submit", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthUserPassword || req.Username != "bob" {
				t.Errorf("unexpected req: %+v", req)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Password: "upw"}
		}()
		got, derr := a.RequestUserPassword("/net/connman/iwd/0/1/eap", "bob")
		if derr != nil || got != "upw" {
			t.Fatalf("got (%q, %v), want (upw, nil)", got, derr)
		}
	})

	t.Run("Cancel aborts pending prompt", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		done := make(chan *dbus.Error, 1)
		go func() {
			_, derr := a.RequestPassphrase("/net/connman/iwd/0/1/home")
			done <- derr
		}()
		<-a.reqCh
		if derr := a.Cancel("user-canceled"); derr != nil {
			t.Fatalf("Cancel: %v", derr)
		}
		select {
		case derr := <-done:
			if derr == nil || derr.Name != iwdErrCanceled {
				t.Fatalf("got err %v, want %s", derr, iwdErrCanceled)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for canceled prompt")
		}
	})

	t.Run("Release aborts pending prompt", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		done := make(chan *dbus.Error, 1)
		go func() {
			_, derr := a.RequestUserPassword("/net/connman/iwd/0/1/home", "u")
			done <- derr
		}()
		<-a.reqCh
		if derr := a.Release(); derr != nil {
			t.Fatalf("Release: %v", derr)
		}
		select {
		case derr := <-done:
			if derr == nil || derr.Name != iwdErrCanceled {
				t.Fatalf("got err %v, want %s", derr, iwdErrCanceled)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for released prompt")
		}
	})

	t.Run("Close rejects new prompts", func(t *testing.T) {
		t.Parallel()
		a := newTestAgent(t)
		a.close()
		_, derr := a.RequestPassphrase("/net/connman/iwd/0/1/home")
		if derr == nil || derr.Name != iwdErrCanceled {
			t.Fatalf("got err %v, want %s", derr, iwdErrCanceled)
		}
	})
}

func TestIWDBackendCloseIdempotent(t *testing.T) {
	t.Parallel()
	b := &iwdBackend{}
	stops := 0
	watchStops := 0
	b.agentStop = func() { stops++ }
	b.watchStop = func() { watchStops++ }

	if err := b.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if stops != 1 {
		t.Fatalf("agentStop called %d times, want 1", stops)
	}
	if watchStops != 1 {
		t.Fatalf("watchStop called %d times, want 1", watchStops)
	}
	if _, err := b.getConn(); err == nil {
		t.Fatal("expected error from getConn after Close")
	}
}

func TestMapIWDSignalToWifiEvent(t *testing.T) {
	t.Parallel()
	devPath := dbus.ObjectPath("/net/connman/iwd/0/1")

	cases := []struct {
		name   string
		sig    *dbus.Signal
		wantOK bool
		wantEv domain.WifiEvent
	}{
		{
			name:   "nil signal",
			sig:    nil,
			wantOK: false,
		},
		{
			name: "InterfacesAdded -> state changed",
			sig: &dbus.Signal{
				Path: iwdRootPath,
				Name: dbusx.ObjectManagerIface + "." + dbusx.InterfacesAddedMember,
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged},
		},
		{
			name: "InterfacesRemoved -> state changed",
			sig: &dbus.Signal{
				Path: iwdRootPath,
				Name: dbusx.ObjectManagerIface + "." + dbusx.InterfacesRemovedMember,
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged},
		},
		{
			name: "Scanning true -> scan started",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					iwdStationIface,
					map[string]dbus.Variant{"Scanning": dbus.MakeVariant(true)},
					[]string{},
				},
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventScanStarted, DevicePath: string(devPath)},
		},
		{
			name: "Scanning false -> scan finished",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					iwdStationIface,
					map[string]dbus.Variant{"Scanning": dbus.MakeVariant(false)},
					[]string{},
				},
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventScanFinished, DevicePath: string(devPath)},
		},
		{
			name: "State changed -> state changed",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					iwdStationIface,
					map[string]dbus.Variant{"State": dbus.MakeVariant("connected")},
					[]string{},
				},
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: string(devPath)},
		},
		{
			name: "ConnectedNetwork changed -> state changed",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					iwdStationIface,
					map[string]dbus.Variant{"ConnectedNetwork": dbus.MakeVariant(dbus.ObjectPath("/net/connman/iwd/0/1/home"))},
					[]string{},
				},
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: string(devPath)},
		},
		{
			name: "other path ignored for PropertiesChanged",
			sig: &dbus.Signal{
				Path: iwdRootPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					iwdStationIface,
					map[string]dbus.Variant{"Scanning": dbus.MakeVariant(true)},
					[]string{},
				},
			},
			wantOK: false,
		},
		{
			name: "other interface ignored",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					iwdDeviceIface,
					map[string]dbus.Variant{"Powered": dbus.MakeVariant(true)},
					[]string{},
				},
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ev, ok := mapIWDSignalToWifiEvent(tc.sig)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && ev != tc.wantEv {
				t.Fatalf("ev = %+v, want %+v", ev, tc.wantEv)
			}
		})
	}
}
