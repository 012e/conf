package wifi

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/dbusx"
	"conf/internal/domain"
)

func TestNetworkManagerFactoryMetadata(t *testing.T) {
	t.Parallel()
	f := NetworkManagerFactory()
	if f.Name != "networkmanager" {
		t.Fatalf("Name = %q, want %q", f.Name, "networkmanager")
	}
	if f.Priority != 120 {
		t.Fatalf("Priority = %d, want 120", f.Priority)
	}
	if f.Probe == nil {
		t.Fatal("Probe is nil")
	}
	if f.New == nil {
		t.Fatal("New is nil")
	}
}

func TestNMStrengthToSignalRoundTrip(t *testing.T) {
	t.Parallel()
	cases := []struct {
		strength byte
		wantSig  int16
		wantPct  int
	}{
		{0, -10000, 0},
		{25, -8750, 26},
		{50, -7500, 50},
		{75, -6250, 76},
		{100, -5000, 100},
		{150, -5000, 100}, // clamped to 100
	}
	for _, tc := range cases {
		sig := nmStrengthToSignal(tc.strength)
		if sig != tc.wantSig {
			t.Errorf("nmStrengthToSignal(%d) = %d, want %d", tc.strength, sig, tc.wantSig)
		}
		pct := domain.WifiSignalPercent(sig)
		if pct != tc.wantPct {
			t.Errorf("WifiSignalPercent(nmStrengthToSignal(%d)) = %d, want %d", tc.strength, pct, tc.wantPct)
		}
	}
}

func TestWifiFreqToChannel(t *testing.T) {
	t.Parallel()
	cases := []struct {
		freq uint32
		want uint16
	}{
		{2412, 1},
		{2437, 6},
		{2472, 13},
		{2484, 14},
		{5180, 36},
		{5745, 149},
		{5885, 177},
		{5955, 1},
		{6115, 33},
		{7115, 233},
		{0, 0},
		{4900, 0},
		{7200, 0},
	}
	for _, tc := range cases {
		got := wifiFreqToChannel(tc.freq)
		if got != tc.want {
			t.Errorf("wifiFreqToChannel(%d) = %d, want %d", tc.freq, got, tc.want)
		}
	}
}

func TestClassifyNMSecurity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		flags     uint32
		wpaFlags  uint32
		rsnFlags  uint32
		wantType  domain.WifiNetworkType
		wantLabel string
	}{
		{"open", 0, 0, 0, domain.WifiNetworkOpen, "Open"},
		{"wep", nmAPFlagsPrivacy, 0, 0, domain.WifiNetworkWEP, "WEP"},
		{"wpa1-psk", nmAPFlagsPrivacy, nmAPSecKeyMgmtPSK, 0, domain.WifiNetworkPSK, "WPA-Personal"},
		{"wpa2-psk", nmAPFlagsPrivacy, 0, nmAPSecKeyMgmtPSK, domain.WifiNetworkPSK, "WPA2-Personal"},
		{"wpa3-sae", nmAPFlagsPrivacy, 0, nmAPSecKeyMgmtSAE, domain.WifiNetworkPSK, "WPA3-Personal"},
		{"wpa2-wpa3", nmAPFlagsPrivacy, 0, nmAPSecKeyMgmtPSK | nmAPSecKeyMgmtSAE, domain.WifiNetworkPSK, "WPA2/WPA3-Personal"},
		{"wpa2-eap", nmAPFlagsPrivacy, 0, nmAPSecKeyMgmt8021X, domain.WifiNetworkEAP, "WPA2-Enterprise"},
		{"wpa3-eap", nmAPFlagsPrivacy, 0, nmAPSecKeyMgmt8021X | nmAPSecKeyMgmtSAE, domain.WifiNetworkEAP, "WPA3-Enterprise"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotType, gotLabel := classifyNMSecurity(tc.flags, tc.wpaFlags, tc.rsnFlags)
			if gotType != tc.wantType || gotLabel != tc.wantLabel {
				t.Fatalf("classifyNMSecurity(%#x, %#x, %#x) = (%q, %q), want (%q, %q)",
					tc.flags, tc.wpaFlags, tc.rsnFlags, gotType, gotLabel, tc.wantType, tc.wantLabel)
			}
		})
	}
}

func TestNMDeviceStateString(t *testing.T) {
	t.Parallel()
	cases := []struct {
		state uint32
		want  string
	}{
		{10, "disconnected"},
		{20, "disconnected"},
		{30, "disconnected"},
		{40, "connecting"},
		{70, "connecting"},
		{90, "connecting"},
		{100, "connected"},
		{110, "disconnecting"},
		{120, "disconnected"},
		{999, "disconnected"},
	}
	for _, tc := range cases {
		if got := nmDeviceStateString(tc.state); got != tc.want {
			t.Errorf("nmDeviceStateString(%d) = %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestNMPathValidation(t *testing.T) {
	t.Parallel()
	t.Run("device", func(t *testing.T) {
		t.Parallel()
		if _, err := validateNMDevicePath("/org/freedesktop/NetworkManager/Devices/1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, bad := range []string{"", "/", "/org/freedesktop/NetworkManager/Devices/", "/org/freedesktop/NetworkManager/Devices/1/", "/org/freedesktop/NetworkManager/Devices/../1", "/net/connman/iwd/0/1"} {
			if _, err := validateNMDevicePath(bad); err == nil {
				t.Errorf("expected error for device path %q", bad)
			}
		}
	})

	t.Run("ap", func(t *testing.T) {
		t.Parallel()
		if _, err := validateNMAPPath("/org/freedesktop/NetworkManager/AccessPoint/42"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, bad := range []string{"", "/org/freedesktop/NetworkManager/AccessPoint/", "/org/freedesktop/NetworkManager/Devices/1", "/org/freedesktop/NetworkManager/AccessPoint//1"} {
			if _, err := validateNMAPPath(bad); err == nil {
				t.Errorf("expected error for AP path %q", bad)
			}
		}
	})

	t.Run("settings", func(t *testing.T) {
		t.Parallel()
		if _, err := validateNMSettingsPath("/org/freedesktop/NetworkManager/Settings/7"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, bad := range []string{"", "/org/freedesktop/NetworkManager/Settings/", "/org/freedesktop/NetworkManager/Settings/7/", "/org/freedesktop/NetworkManager/AccessPoint/1"} {
			if _, err := validateNMSettingsPath(bad); err == nil {
				t.Errorf("expected error for settings path %q", bad)
			}
		}
	})
}

func TestFormatNMError(t *testing.T) {
	t.Parallel()
	if err := formatNMError(nil); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	err := formatNMError(dbus.Error{Name: "org.freedesktop.NetworkManager.PermissionDenied"})
	if err == nil || !strings.Contains(err.Error(), "insufficient permissions") {
		t.Fatalf("unexpected error: %v", err)
	}
	err = formatNMError(dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"})
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("unexpected error: %v", err)
	}
	err = formatNMError(dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject", Body: []any{`Object does not exist at path "/org/freedesktop/NetworkManager/ActiveConnection/44"`}})
	if err == nil || strings.Contains(err.Error(), "Object does not exist") {
		t.Fatalf("expected user-friendly error for UnknownObject, got: %v", err)
	}
	if !isNMObjectMissingError(dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}) {
		t.Fatal("expected UnknownObject to match isNMObjectMissingError")
	}
	if !isNMObjectMissingError(errors.New(`Object does not exist at path "/org/freedesktop/NetworkManager/ActiveConnection/44"`)) {
		t.Fatal("expected raw UnknownObject message to match isNMObjectMissingError")
	}
	raw := errors.New("boom")
	if got := formatNMError(raw); !errors.Is(got, raw) {
		t.Fatalf("expected passthrough error, got %v", got)
	}
}

func TestParseNMSavedProfile(t *testing.T) {
	t.Parallel()
	ts := uint64(1700000000)
	prof, ok := parseNMSavedProfile("/org/freedesktop/NetworkManager/Settings/1", map[string]map[string]dbus.Variant{
		"connection": {
			"type":           dbus.MakeVariant("802-11-wireless"),
			"id":             dbus.MakeVariant("Home Profile"),
			"interface-name": dbus.MakeVariant("wlan0"),
			"timestamp":      dbus.MakeVariant(ts),
		},
		"802-11-wireless": {
			"ssid":   dbus.MakeVariant([]byte("HomeSSID")),
			"hidden": dbus.MakeVariant(true),
		},
		"802-11-wireless-security": {
			"key-mgmt": dbus.MakeVariant("wpa-psk"),
		},
	})
	if !ok {
		t.Fatal("expected profile to parse")
	}
	if prof.ssid != "HomeSSID" {
		t.Errorf("ssid = %q, want HomeSSID", prof.ssid)
	}
	if prof.interfaceName != "wlan0" {
		t.Errorf("interfaceName = %q, want wlan0", prof.interfaceName)
	}
	if prof.timestamp != ts {
		t.Errorf("timestamp = %d, want %d", prof.timestamp, ts)
	}
	if !prof.autoConnect {
		t.Error("expected omitted autoconnect to default to true")
	}
	if !prof.hidden {
		t.Error("expected hidden=true")
	}
	if prof.secType != domain.WifiNetworkPSK {
		t.Errorf("secType = %q, want psk", prof.secType)
	}
	wantTime := time.Unix(int64(ts), 0).UTC().Format(time.RFC3339)
	if prof.lastConnectedTime != wantTime {
		t.Errorf("lastConnectedTime = %q, want %q", prof.lastConnectedTime, wantTime)
	}

	// Explicit autoconnect=false
	prof2, ok := parseNMSavedProfile("/org/freedesktop/NetworkManager/Settings/2", map[string]map[string]dbus.Variant{
		"connection": {
			"type":        dbus.MakeVariant("802-11-wireless"),
			"id":          dbus.MakeVariant("FallbackID"),
			"autoconnect": dbus.MakeVariant(false),
		},
		"802-11-wireless": {},
	})
	if !ok {
		t.Fatal("expected profile2 to parse")
	}
	if prof2.autoConnect {
		t.Error("expected explicit autoconnect=false")
	}
	if prof2.ssid != "FallbackID" {
		t.Errorf("ssid = %q, want FallbackID", prof2.ssid)
	}

	// AP mode must be filtered out
	if _, ok := parseNMSavedProfile("/org/freedesktop/NetworkManager/Settings/3", map[string]map[string]dbus.Variant{
		"connection":      {"type": dbus.MakeVariant("802-11-wireless"), "id": dbus.MakeVariant("Hotspot")},
		"802-11-wireless": {"mode": dbus.MakeVariant("ap"), "ssid": dbus.MakeVariant([]byte("Hotspot"))},
	}); ok {
		t.Error("expected AP-mode connection to be filtered out")
	}

	// Non-wifi must be filtered out
	if _, ok := parseNMSavedProfile("/org/freedesktop/NetworkManager/Settings/4", map[string]map[string]dbus.Variant{
		"connection": {"type": dbus.MakeVariant("802-3-ethernet"), "id": dbus.MakeVariant("Eth")},
	}); ok {
		t.Error("expected ethernet connection to be filtered out")
	}
}

func TestClassifyNMAPsAndProfiles(t *testing.T) {
	t.Parallel()
	aps := []nmAPSnapshot{
		{path: "/ap/1", ssid: "Home", bssid: "00:00:00:00:00:01", strength: 40, secType: domain.WifiNetworkPSK},
		{path: "/ap/2", ssid: "Home", bssid: "00:00:00:00:00:02", strength: 85, secType: domain.WifiNetworkPSK}, // stronger dup
		{path: "/ap/3", ssid: "Cafe", bssid: "00:00:00:00:00:03", strength: 90, secType: domain.WifiNetworkOpen},
		{path: "/ap/4", ssid: "Work", bssid: "00:00:00:00:00:04", strength: 60, secType: domain.WifiNetworkEAP, active: true},
		{path: "/ap/5", ssid: "Alpha", bssid: "00:00:00:00:00:05", strength: 70, secType: domain.WifiNetworkPSK},
		{path: "/ap/6", ssid: "", bssid: "00:00:00:00:00:06", strength: 55, secType: domain.WifiNetworkPSK},
		{path: "/ap/7", ssid: decodeNMSSID([]byte{0, 0, 0}), bssid: "00:00:00:00:00:07", strength: 30, secType: domain.WifiNetworkOpen},
	}
	profiles := []nmSavedProfile{
		{path: "/conn/1", ssid: "Home", secType: domain.WifiNetworkPSK, autoConnect: true},
		{path: "/conn/2", ssid: "Work", secType: domain.WifiNetworkEAP, autoConnect: true},
		{path: "/conn/3", ssid: "Zebra", secType: domain.WifiNetworkPSK, autoConnect: false},
		{path: "/conn/4", ssid: "Airport", secType: domain.WifiNetworkOpen, autoConnect: true},
	}

	known, unavail, newNets := classifyNMAPsAndProfiles(aps, profiles, true)

	if len(known) != 2 {
		t.Fatalf("len(known) = %d, want 2", len(known))
	}
	if known[0].Name != "Work" || !known[0].Connected {
		t.Errorf("known[0] = %+v, want connected Work", known[0])
	}
	if known[1].Name != "Home" || known[1].Path != "/ap/2" {
		t.Errorf("known[1] = %+v, want stronger Home (/ap/2)", known[1])
	}

	if len(unavail) != 2 || unavail[0].Name != "Airport" || unavail[1].Name != "Zebra" {
		t.Errorf("unavail = %+v, want [Airport Zebra]", unavail)
	}

	if len(newNets) != 2 || newNets[0].Name != "Cafe" || newNets[1].Name != "Alpha" {
		t.Errorf("newNets = %+v, want [Cafe Alpha]", newNets)
	}
}

func TestCompatibleProfilesForInterface(t *testing.T) {
	t.Parallel()
	profiles := []nmSavedProfile{
		{path: "/conn/old-wlp", ssid: "Danh_Viettel", interfaceName: "wlp0s20f3", timestamp: 100},
		{path: "/conn/new-wlan0", ssid: "Danh_Viettel", interfaceName: "wlan0", timestamp: 200},
		{path: "/conn/only-wlp", ssid: "OnlyOld", interfaceName: "wlp0s20f3", timestamp: 150},
		{path: "/conn/unbound-new", ssid: "Shared", interfaceName: "", timestamp: 300},
		{path: "/conn/exact-old", ssid: "Shared", interfaceName: "wlan0", timestamp: 50},
		{path: "/conn/dup-a", ssid: "Dup", interfaceName: "wlan0", timestamp: 10},
		{path: "/conn/dup-b", ssid: "Dup", interfaceName: "wlan0", timestamp: 99},
	}

	got := compatibleProfilesForInterface(profiles, "wlan0")
	bySSID := make(map[string]string, len(got))
	for _, p := range got {
		bySSID[p.ssid] = p.path
	}

	if _, ok := bySSID["OnlyOld"]; ok {
		t.Errorf("expected OnlyOld (wlp0s20f3) to be excluded on wlan0, got %+v", bySSID)
	}
	if bySSID["Danh_Viettel"] != "/conn/new-wlan0" {
		t.Errorf("Danh_Viettel = %q, want /conn/new-wlan0", bySSID["Danh_Viettel"])
	}
	if bySSID["Shared"] != "/conn/exact-old" {
		t.Errorf("Shared = %q, want /conn/exact-old (exact iface match beats newer unbound)", bySSID["Shared"])
	}
	if bySSID["Dup"] != "/conn/dup-b" {
		t.Errorf("Dup = %q, want /conn/dup-b (newer timestamp)", bySSID["Dup"])
	}

	// Empty ifaceName keeps incompatible profiles and prefers newest timestamp.
	all := compatibleProfilesForInterface(profiles, "")
	allBySSID := make(map[string]string, len(all))
	for _, p := range all {
		allBySSID[p.ssid] = p.path
	}
	if allBySSID["OnlyOld"] != "/conn/only-wlp" {
		t.Errorf("empty iface OnlyOld = %q, want /conn/only-wlp", allBySSID["OnlyOld"])
	}
	if allBySSID["Shared"] != "/conn/unbound-new" {
		t.Errorf("empty iface Shared = %q, want /conn/unbound-new", allBySSID["Shared"])
	}
}

func TestBuildMinimalConnectionSettingsWithPassphrase(t *testing.T) {
	t.Parallel()
	s := buildMinimalConnectionSettings("Cafe", domain.WifiNetworkPSK, "supersecret")
	sec := s["802-11-wireless-security"]
	if sec["key-mgmt"].Value() != "wpa-psk" {
		t.Errorf("key-mgmt = %#v, want wpa-psk", sec["key-mgmt"].Value())
	}
	if sec["psk"].Value() != "supersecret" {
		t.Errorf("psk = %#v, want supersecret", sec["psk"].Value())
	}
	if _, hasIface := s["connection"]["interface-name"]; hasIface {
		t.Errorf("expected interface-name to be omitted from new connection settings")
	}

	sEmpty := buildMinimalConnectionSettings("Cafe", domain.WifiNetworkPSK, "")
	if _, hasPSK := sEmpty["802-11-wireless-security"]["psk"]; hasPSK {
		t.Errorf("expected empty passphrase to omit psk")
	}
}

func TestBuildNMEnterpriseSettings(t *testing.T) {
	t.Parallel()
	fakeStat := func(string) (os.FileInfo, error) { return nil, nil }

	t.Run("TLS", func(t *testing.T) {
		t.Parallel()
		s, err := BuildNMEnterpriseSettings(domain.WifiEnterpriseProfile{
			SSID:          "CorpTLS",
			Method:        domain.WifiEAPTLS,
			Identity:      "alice@corp",
			CACert:        "/etc/ssl/ca.pem",
			ClientCert:    "/etc/ssl/client.pem",
			ClientKey:     "/etc/ssl/client.key",
			KeyPassphrase: "secret",
		}, fakeStat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		eap := s["802-1x"]
		if !reflect.DeepEqual(eap["eap"].Value(), []string{"tls"}) {
			t.Errorf("eap = %#v", eap["eap"].Value())
		}
		wantCA := []byte("file:///etc/ssl/ca.pem\x00")
		if !reflect.DeepEqual(eap["ca-cert"].Value(), wantCA) {
			t.Errorf("ca-cert = %#v, want %#v", eap["ca-cert"].Value(), wantCA)
		}
		if eap["private-key-password"].Value() != "secret" {
			t.Errorf("private-key-password = %#v", eap["private-key-password"].Value())
		}
	})

	t.Run("TTLS", func(t *testing.T) {
		t.Parallel()
		s, err := BuildNMEnterpriseSettings(domain.WifiEnterpriseProfile{
			SSID:             "CorpTTLS",
			Method:           domain.WifiEAPTTLS,
			Identity:         "anon@corp",
			Phase2Method:     "Tunneled-PAP",
			Phase2Identity:   "alice",
			Phase2Password:   "pw",
			ServerDomainMask: "radius.corp",
			CACert:           "/etc/ssl/ca.pem",
		}, fakeStat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		eap := s["802-1x"]
		if !reflect.DeepEqual(eap["eap"].Value(), []string{"ttls"}) {
			t.Errorf("eap = %#v", eap["eap"].Value())
		}
		if eap["phase2-auth"].Value() != "pap" {
			t.Errorf("phase2-auth = %#v, want pap", eap["phase2-auth"].Value())
		}
		if eap["anonymous-identity"].Value() != "anon@corp" {
			t.Errorf("anonymous-identity = %#v", eap["anonymous-identity"].Value())
		}
		if eap["domain-suffix-match"].Value() != "radius.corp" {
			t.Errorf("domain-suffix-match = %#v", eap["domain-suffix-match"].Value())
		}
	})

	t.Run("PEAP", func(t *testing.T) {
		t.Parallel()
		s, err := BuildNMEnterpriseSettings(domain.WifiEnterpriseProfile{
			SSID:           "CorpPEAP",
			Method:         domain.WifiEAPPEAP,
			Identity:       "anon@corp",
			Phase2Method:   "MSCHAPV2",
			Phase2Identity: "alice",
			Phase2Password: "pw",
		}, fakeStat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		eap := s["802-1x"]
		if !reflect.DeepEqual(eap["eap"].Value(), []string{"peap"}) {
			t.Errorf("eap = %#v", eap["eap"].Value())
		}
		if eap["phase2-auth"].Value() != "mschapv2" {
			t.Errorf("phase2-auth = %#v, want mschapv2", eap["phase2-auth"].Value())
		}
	})

	t.Run("PWD", func(t *testing.T) {
		t.Parallel()
		s, err := BuildNMEnterpriseSettings(domain.WifiEnterpriseProfile{
			SSID:     "CorpPWD",
			Method:   domain.WifiEAPPWD,
			Identity: "alice",
			Password: "secret",
		}, fakeStat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		eap := s["802-1x"]
		if !reflect.DeepEqual(eap["eap"].Value(), []string{"pwd"}) {
			t.Errorf("eap = %#v", eap["eap"].Value())
		}
		if eap["password"].Value() != "secret" {
			t.Errorf("password = %#v", eap["password"].Value())
		}
	})

	t.Run("Eduroam", func(t *testing.T) {
		t.Parallel()
		s, err := BuildNMEnterpriseSettings(domain.WifiEnterpriseProfile{
			SSID:           "eduroam",
			Method:         domain.WifiEAPEduroam,
			Identity:       "anon@uni.edu",
			Phase2Identity: "alice@uni.edu",
			Phase2Password: "pw",
		}, fakeStat)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		eap := s["802-1x"]
		if !reflect.DeepEqual(eap["eap"].Value(), []string{"peap"}) {
			t.Errorf("eap = %#v", eap["eap"].Value())
		}
		if eap["phase2-auth"].Value() != "mschapv2" {
			t.Errorf("phase2-auth = %#v, want mschapv2", eap["phase2-auth"].Value())
		}
	})

	t.Run("ValidationErrors", func(t *testing.T) {
		t.Parallel()
		missingStat := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		cases := []domain.WifiEnterpriseProfile{
			{SSID: "", Method: domain.WifiEAPPWD, Identity: "a", Password: "b"},
			{SSID: "s", Method: domain.WifiEAPTLS, Identity: "a"},
			{SSID: "s", Method: domain.WifiEAPTLS, Identity: "a", CACert: "relative.pem", ClientCert: "/c", ClientKey: "/k"},
			{SSID: "s", Method: domain.WifiEAPTLS, Identity: "a", CACert: "/ca", ClientCert: "/c", ClientKey: "/k"},
			{SSID: "s", Method: domain.WifiEAPTTLS, Identity: "a\nb", Phase2Identity: "u", Phase2Password: "p"},
			{SSID: "s", Method: domain.WifiEAPTTLS, Identity: "a", Phase2Method: "NOPE", Phase2Identity: "u", Phase2Password: "p"},
			{SSID: "s", Method: domain.WifiEAPPEAP, Identity: "a", Phase2Method: "BAD", Phase2Identity: "u", Phase2Password: "p"},
			{SSID: "s", Method: domain.WifiEAPPWD, Identity: "a"},
			{SSID: "s", Method: domain.WifiEAPEduroam, Identity: "a", Phase2Identity: "u"},
			{SSID: "s", Method: "UNKNOWN"},
		}
		for i, prof := range cases {
			statFn := fakeStat
			if i == 3 {
				statFn = missingStat
			}
			if _, err := BuildNMEnterpriseSettings(prof, statFn); err == nil {
				t.Errorf("case %d: expected validation error for %+v", i, prof)
			}
		}
	})
}

func TestNMSecretAgent(t *testing.T) {
	t.Parallel()
	connBase := func(ssid string) map[string]map[string]dbus.Variant {
		return map[string]map[string]dbus.Variant{
			"connection":      {"id": dbus.MakeVariant(ssid)},
			"802-11-wireless": {"ssid": dbus.MakeVariant([]byte(ssid))},
		}
	}

	t.Run("Passphrase", func(t *testing.T) {
		t.Parallel()
		a := newNMSecretAgent()
		defer a.close()

		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthPassphrase || req.NetworkName != "Home" {
				t.Errorf("unexpected req: %+v", req)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Passphrase: "secret"}
		}()

		secrets, derr := a.GetSecrets(connBase("Home"), "/org/freedesktop/NetworkManager/Settings/1", "802-11-wireless-security", nil, 0)
		if derr != nil {
			t.Fatalf("unexpected dbus error: %v", derr)
		}
		if secrets["802-11-wireless-security"]["psk"].Value() != "secret" {
			t.Fatalf("unexpected secrets: %#v", secrets)
		}
	})

	t.Run("PrivateKeyPassphrase", func(t *testing.T) {
		t.Parallel()
		a := newNMSecretAgent()
		defer a.close()

		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthPrivateKeyPassphrase {
				t.Errorf("unexpected kind: %q", req.Kind)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Passphrase: "keypw"}
		}()

		secrets, derr := a.GetSecrets(connBase("Corp"), "/conn/2", "802-1x", []string{"private-key-password"}, 0)
		if derr != nil {
			t.Fatalf("unexpected dbus error: %v", derr)
		}
		if secrets["802-1x"]["private-key-password"].Value() != "keypw" {
			t.Fatalf("unexpected secrets: %#v", secrets)
		}
	})

	t.Run("UserPassword", func(t *testing.T) {
		t.Parallel()
		a := newNMSecretAgent()
		defer a.close()

		conn := connBase("Corp")
		conn["802-1x"] = map[string]dbus.Variant{"identity": dbus.MakeVariant("alice")}

		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthUserPassword || req.Username != "alice" {
				t.Errorf("unexpected req: %+v", req)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Password: "pw"}
		}()

		secrets, derr := a.GetSecrets(conn, "/conn/3", "802-1x", nil, 0)
		if derr != nil {
			t.Fatalf("unexpected dbus error: %v", derr)
		}
		if secrets["802-1x"]["password"].Value() != "pw" {
			t.Fatalf("unexpected secrets: %#v", secrets)
		}
	})

	t.Run("UserNameAndPassword", func(t *testing.T) {
		t.Parallel()
		a := newNMSecretAgent()
		defer a.close()

		go func() {
			req := <-a.reqCh
			if req.Kind != domain.WifiAuthUserNameAndPassword {
				t.Errorf("unexpected kind: %q", req.Kind)
			}
			req.Reply <- domain.WifiAuthResponse{Submitted: true, Username: "bob", Password: "pw2"}
		}()

		secrets, derr := a.GetSecrets(connBase("Edu"), "/conn/4", "802-1x", nil, 0)
		if derr != nil {
			t.Fatalf("unexpected dbus error: %v", derr)
		}
		if secrets["802-1x"]["identity"].Value() != "bob" || secrets["802-1x"]["password"].Value() != "pw2" {
			t.Fatalf("unexpected secrets: %#v", secrets)
		}
	})

	t.Run("CancelGetSecrets", func(t *testing.T) {
		t.Parallel()
		a := newNMSecretAgent()
		defer a.close()

		done := make(chan *dbus.Error, 1)
		go func() {
			_, derr := a.GetSecrets(connBase("Home"), "/conn/1", "802-11-wireless-security", nil, 0)
			done <- derr
		}()

		<-a.reqCh
		if derr := a.CancelGetSecrets("/conn/1", "802-11-wireless-security"); derr != nil {
			t.Fatalf("CancelGetSecrets unexpected error: %v", derr)
		}

		select {
		case derr := <-done:
			if derr == nil || derr.Name != nmErrSecretAgentCanceled {
				t.Fatalf("expected UserCanceled error, got %v", derr)
			}
		case <-time.After(time.Second):
			t.Fatal("GetSecrets did not cancel in time")
		}
	})

	t.Run("CloseCancelsAndRejects", func(t *testing.T) {
		t.Parallel()
		a := newNMSecretAgent()
		done := make(chan *dbus.Error, 1)
		go func() {
			_, derr := a.GetSecrets(connBase("Home"), "/conn/1", "802-11-wireless-security", nil, 0)
			done <- derr
		}()

		<-a.reqCh
		a.close()
		a.close() // idempotent

		select {
		case derr := <-done:
			if derr == nil || derr.Name != nmErrSecretAgentCanceled {
				t.Fatalf("expected UserCanceled error, got %v", derr)
			}
		case <-time.After(time.Second):
			t.Fatal("GetSecrets did not unblock on close")
		}

		if _, derr := a.GetSecrets(connBase("Home"), "/conn/1", "802-11-wireless-security", nil, 0); derr == nil {
			t.Fatal("expected error after close")
		}
	})
}

func TestNMBackendCloseIdempotent(t *testing.T) {
	t.Parallel()
	b := newNMBackend(nil)
	stops := 0
	watchStops := 0
	b.agentStop = func() { stops++ }
	b.watchStop = func() { watchStops++ }

	if err := b.Close(); err != nil {
		t.Fatalf("first Close error: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("second Close error: %v", err)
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

func TestMapNMSignalToWifiEvent(t *testing.T) {
	t.Parallel()
	devPath := dbus.ObjectPath("/org/freedesktop/NetworkManager/Devices/2")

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
			name: "non-device path ignored",
			sig: &dbus.Signal{
				Path: dbus.ObjectPath("/org/freedesktop/NetworkManager"),
				Name: nmDeviceWirelessIface + ".AccessPointAdded",
			},
			wantOK: false,
		},
		{
			name: "LastScan changed -> scan finished",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					nmDeviceWirelessIface,
					map[string]dbus.Variant{"LastScan": dbus.MakeVariant(int64(12345))},
					[]string{},
				},
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventScanFinished, DevicePath: string(devPath)},
		},
		{
			name: "AccessPointAdded -> state changed",
			sig: &dbus.Signal{
				Path: devPath,
				Name: nmDeviceWirelessIface + "." + nmAccessPointAddedMember,
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: string(devPath)},
		},
		{
			name: "AccessPointRemoved -> state changed",
			sig: &dbus.Signal{
				Path: devPath,
				Name: nmDeviceWirelessIface + "." + nmAccessPointRemovedMember,
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: string(devPath)},
		},
		{
			name: "ActiveAccessPoint changed -> state changed",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					nmDeviceWirelessIface,
					map[string]dbus.Variant{"ActiveAccessPoint": dbus.MakeVariant(dbus.ObjectPath("/"))},
					[]string{},
				},
			},
			wantOK: true,
			wantEv: domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: string(devPath)},
		},
		{
			name: "Bitrate changed ignored",
			sig: &dbus.Signal{
				Path: devPath,
				Name: dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember,
				Body: []any{
					nmDeviceWirelessIface,
					map[string]dbus.Variant{"Bitrate": dbus.MakeVariant(uint32(130000))},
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
					nmDeviceIface,
					map[string]dbus.Variant{"LastScan": dbus.MakeVariant(int64(99))},
					[]string{},
				},
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ev, ok := mapNMSignalToWifiEvent(tc.sig)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && ev != tc.wantEv {
				t.Fatalf("ev = %+v, want %+v", ev, tc.wantEv)
			}
		})
	}
}

func TestNMUpdateScanningState(t *testing.T) {
	t.Parallel()
	b := newNMBackend(nil)
	dev := "/org/freedesktop/NetworkManager/Devices/2"
	t0 := time.Now()

	b.lastScanAt[dev] = 100
	b.scanUntil[dev] = t0.Add(nmScanWindow)

	// Still scanning past the old 3s window.
	if !b.updateScanningState(dev, 100, t0.Add(5*time.Second)) {
		t.Fatal("expected scanning to remain true at 5s when LastScan has not advanced")
	}

	// Zero/lower LastScan should not falsely clear scanning.
	if !b.updateScanningState(dev, 0, t0.Add(6*time.Second)) {
		t.Fatal("expected scanning to remain true when LastScan is 0")
	}

	// Advancing LastScan clears scanning immediately.
	if b.updateScanningState(dev, 200, t0.Add(6*time.Second)) {
		t.Fatal("expected scanning to clear when LastScan advances")
	}

	// Fallback timeout clears scanning even if LastScan never changes.
	b.scanUntil[dev] = t0.Add(nmScanWindow)
	if b.updateScanningState(dev, 200, t0.Add(nmScanWindow)) {
		t.Fatal("expected scanning to clear after nmScanWindow expires")
	}

	// markScanFinished clears scanUntil immediately.
	b.scanUntil[dev] = t0.Add(nmScanWindow)
	b.markScanFinished(dev)
	if b.updateScanningState(dev, 200, t0.Add(time.Second)) {
		t.Fatal("expected scanning to clear after markScanFinished")
	}
}

func TestNMPendingConnsLifecycle(t *testing.T) {
	t.Parallel()
	b := newNMBackend(nil)
	connPath := dbus.ObjectPath("/org/freedesktop/NetworkManager/Settings/42")

	// Empty and root paths are ignored.
	b.addPendingConn("")
	b.addPendingConn("/")
	if b.isPendingConn("") || b.isPendingConn("/") {
		t.Fatal("expected empty/root paths not to be tracked as pending")
	}

	b.addPendingConn(connPath)
	if !b.isPendingConn(string(connPath)) {
		t.Fatal("expected added connection path to be tracked as pending")
	}

	b.removePendingConn(connPath)
	if b.isPendingConn(string(connPath)) {
		t.Fatal("expected removed connection path not to be tracked as pending")
	}
}

func TestMergeConnectionPSK(t *testing.T) {
	t.Parallel()
	settings := map[string]map[string]dbus.Variant{
		"connection": {
			"id":   dbus.MakeVariant("Cafe"),
			"type": dbus.MakeVariant("802-11-wireless"),
		},
	}
	mergeConnectionPSK(settings, "newpass123")
	sec := settings["802-11-wireless-security"]
	if got := sec["key-mgmt"].Value(); got != "wpa-psk" {
		t.Errorf("key-mgmt = %#v, want wpa-psk", got)
	}
	if got := sec["psk"].Value(); got != "newpass123" {
		t.Errorf("psk = %#v, want newpass123", got)
	}

	// Preserves existing key-mgmt (e.g. sae).
	settingsSAE := map[string]map[string]dbus.Variant{
		"802-11-wireless-security": {
			"key-mgmt": dbus.MakeVariant("sae"),
		},
	}
	mergeConnectionPSK(settingsSAE, "sae-secret")
	if got := settingsSAE["802-11-wireless-security"]["key-mgmt"].Value(); got != "sae" {
		t.Errorf("key-mgmt = %#v, want sae", got)
	}
	if got := settingsSAE["802-11-wireless-security"]["psk"].Value(); got != "sae-secret" {
		t.Errorf("psk = %#v, want sae-secret", got)
	}
}

func TestNMStationDiagnostic_DropsIWDPlaceholders(t *testing.T) {
	t.Parallel()

	got := *nmStationDiagnostic(nmAPSnapshot{bssid: "00:01:02:00:00:01", freqMHz: 2417, strength: 80, secLabel: "WPA2-Personal"})
	if want := (domain.WifiStationDiagnostic{RSSI: -60}); got != want {
		t.Fatalf("placeholder diagnostic = %+v, want %+v", got, want)
	}
	got = *nmStationDiagnostic(nmAPSnapshot{bssid: "00:01:02:00:00:01", freqMHz: 5180, strength: 80, secLabel: "WPA2-Personal"})
	if got.FrequencyMHz != 5180 || got.Channel != 36 || got.ConnectedBSS == "" || got.Security == "" {
		t.Fatalf("real access point details were dropped: %+v", got)
	}
}
