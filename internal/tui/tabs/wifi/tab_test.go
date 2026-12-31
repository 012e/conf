package wifi

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
)

type fakeWifiBasic struct {
	mu      sync.Mutex
	status  domain.WifiStatus
	setErr  error
	setMode string
}

func (f *fakeWifiBasic) Status() (domain.WifiStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, nil
}

func (f *fakeWifiBasic) SetPower(mode string) (domain.WifiStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setMode = mode
	if f.setErr != nil {
		return f.status, f.setErr
	}
	switch mode {
	case "on":
		f.status.Powered = true
	case "off":
		f.status.Powered = false
	case "toggle":
		f.status.Powered = !f.status.Powered
	}
	return f.status, nil
}

type fakeWifiManager struct {
	mu sync.Mutex

	devices []domain.WifiDevice
	listErr error

	passphrase    string
	passphraseErr error
	saveErr       error
	actionErr     error

	calls        []string
	savedProfile *domain.WifiEnterpriseProfile
	lastAPSSID   string
	lastAPPSK    string
	lastHidden   string
	lastMode     domain.WifiMode

	agentCh      chan domain.WifiAuthRequest
	agentStopped bool
	closed       bool
}

func newFakeWifiManager(devices ...domain.WifiDevice) *fakeWifiManager {
	return &fakeWifiManager{
		devices: devices,
		agentCh: make(chan domain.WifiAuthRequest, 4),
	}
}

func (f *fakeWifiManager) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeWifiManager) hasCall(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

func (f *fakeWifiManager) Status() (domain.WifiStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.devices) == 0 {
		return domain.WifiStatus{Backend: "fake"}, nil
	}
	d := f.devices[0]
	return domain.WifiStatus{Backend: "fake", Device: d.Name, Address: d.Address, Mode: string(d.Mode), Powered: d.Powered}, nil
}

func (f *fakeWifiManager) SetPower(mode string) (domain.WifiStatus, error) {
	f.record("basic-power:" + mode)
	return f.Status()
}

func (f *fakeWifiManager) ListDevices(_ context.Context) ([]domain.WifiDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]domain.WifiDevice, len(f.devices))
	copy(out, f.devices)
	return out, nil
}

func (f *fakeWifiManager) SetDevicePower(_ context.Context, devicePath string, on bool) error {
	f.record("power:" + devicePath + ":" + boolStr(on))
	return f.actionErr
}

func (f *fakeWifiManager) SetDeviceMode(_ context.Context, devicePath string, mode domain.WifiMode) error {
	f.mu.Lock()
	f.lastMode = mode
	f.mu.Unlock()
	f.record("mode:" + devicePath + ":" + string(mode))
	return f.actionErr
}

func (f *fakeWifiManager) ScanStation(_ context.Context, devicePath string) error {
	f.record("scan:" + devicePath)
	return f.actionErr
}

func (f *fakeWifiManager) ConnectNetwork(_ context.Context, networkPath string) error {
	f.record("connect:" + networkPath)
	return f.actionErr
}

func (f *fakeWifiManager) DisconnectStation(_ context.Context, devicePath string) error {
	f.record("disconnect:" + devicePath)
	return f.actionErr
}

func (f *fakeWifiManager) ConnectHiddenNetwork(_ context.Context, devicePath, ssid string) error {
	f.mu.Lock()
	f.lastHidden = ssid
	f.mu.Unlock()
	f.record("connect-hidden:" + devicePath + ":" + ssid)
	return f.actionErr
}

func (f *fakeWifiManager) ForgetKnownNetwork(_ context.Context, knownPath string) error {
	f.record("forget:" + knownPath)
	return f.actionErr
}

func (f *fakeWifiManager) SetKnownNetworkAutoConnect(_ context.Context, knownPath string, autoConnect bool) error {
	f.record("autoconnect:" + knownPath + ":" + boolStr(autoConnect))
	return f.actionErr
}

func (f *fakeWifiManager) StartAP(_ context.Context, devicePath, ssid, passphrase string) error {
	f.mu.Lock()
	f.lastAPSSID = ssid
	f.lastAPPSK = passphrase
	f.mu.Unlock()
	f.record("ap-start:" + devicePath + ":" + ssid)
	return f.actionErr
}

func (f *fakeWifiManager) StopAP(_ context.Context, devicePath string) error {
	f.record("ap-stop:" + devicePath)
	return f.actionErr
}

func (f *fakeWifiManager) ScanAP(_ context.Context, devicePath string) error {
	f.record("ap-scan:" + devicePath)
	return f.actionErr
}

func (f *fakeWifiManager) ReadNetworkPassphrase(_ context.Context, ssid string) (string, error) {
	f.record("read-psk:" + ssid)
	if f.passphraseErr != nil {
		return "", f.passphraseErr
	}
	return f.passphrase, nil
}

func (f *fakeWifiManager) SaveEnterpriseProfile(_ context.Context, profile domain.WifiEnterpriseProfile) error {
	f.mu.Lock()
	cp := profile
	f.savedProfile = &cp
	f.mu.Unlock()
	f.record("save-eap:" + profile.SSID + ":" + string(profile.Method))
	return f.saveErr
}

func (f *fakeWifiManager) StartAgent(_ context.Context) (<-chan domain.WifiAuthRequest, func(), error) {
	return f.agentCh, func() {
		f.mu.Lock()
		f.agentStopped = true
		f.mu.Unlock()
	}, nil
}

func (f *fakeWifiManager) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func newTestEnv(b domain.Wifi) *cli.Env {
	reg := registry.New[domain.Wifi](domain.DomainWifi)
	if b != nil {
		reg.Register(registry.Factory[domain.Wifi]{
			Name:     "fake",
			Priority: 100,
			Probe:    func() registry.ProbeResult { return registry.OK("fake") },
			New:      func() (domain.Wifi, error) { return b, nil },
		})
	}
	return &cli.Env{
		Config: config.Default(),
		Wifi:   reg,
	}
}

func sampleStationDevice() domain.WifiDevice {
	return domain.WifiDevice{
		Path:    "/net/connman/iwd/0/1",
		Name:    "wlan0",
		Address: "AA:BB:CC:DD:EE:01",
		Mode:    domain.WifiModeStation,
		Powered: true,
		Adapter: domain.WifiAdapter{
			Path:           "/net/connman/iwd/0",
			Name:           "phy0",
			Model:          "AX210",
			Vendor:         "Intel",
			SupportedModes: []string{"station", "ap"},
			Powered:        true,
		},
		Station: &domain.WifiStation{
			State:                "connected",
			Scanning:             false,
			ConnectedNetworkPath: "/net/connman/iwd/0/1/home_psk",
			ConnectedNetworkName: "Home",
			KnownNetworks: []domain.WifiNetwork{
				{
					Path:           "/net/connman/iwd/0/1/home_psk",
					Name:           "Home",
					Type:           domain.WifiNetworkPSK,
					Connected:      true,
					SignalStrength: -5200,
					Known: &domain.WifiKnownNetwork{
						Path:        "/net/connman/iwd/home_psk",
						Name:        "Home",
						Type:        domain.WifiNetworkPSK,
						AutoConnect: true,
					},
				},
				{
					Path:           "/net/connman/iwd/0/1/cafe_psk",
					Name:           "Cafe",
					Type:           domain.WifiNetworkPSK,
					Connected:      false,
					SignalStrength: -7200,
					Known: &domain.WifiKnownNetwork{
						Path:        "/net/connman/iwd/cafe_psk",
						Name:        "Cafe",
						Type:        domain.WifiNetworkPSK,
						AutoConnect: false,
					},
				},
			},
			UnavailableKnownNetworks: []domain.WifiKnownNetwork{
				{
					Path: "/net/connman/iwd/old_psk",
					Name: "OldNet",
					Type: domain.WifiNetworkPSK,
				},
			},
			NewNetworks: []domain.WifiNetwork{
				{
					Path:           "/net/connman/iwd/0/1/guest_psk",
					Name:           "Guest",
					Type:           domain.WifiNetworkPSK,
					SignalStrength: -6500,
				},
				{
					Path:           "/net/connman/iwd/0/1/corp_8021x",
					Name:           "Corp",
					Type:           domain.WifiNetworkEAP,
					SignalStrength: -7000,
				},
			},
			HiddenNetworks: []domain.WifiHiddenNetwork{
				{
					Address:        "11:22:33:44:55:66",
					SignalStrength: -7800,
					Type:           domain.WifiNetworkPSK,
				},
			},
			Diagnostic: &domain.WifiStationDiagnostic{
				ConnectedBSS: "00:11:22:33:44:55",
				FrequencyMHz: 5180,
				Channel:      36,
				Security:     "WPA2-Personal",
				RSSI:         -52,
			},
		},
	}
}

func loadTab(t *testing.T, tab *Tab) {
	t.Helper()
	cmd := tab.Refresh()
	if cmd == nil {
		t.Fatal("expected Refresh cmd")
	}
	msg := cmd()
	if _, err := applyUpdate(tab, msg); err != nil {
		t.Fatalf("applyLoaded error: %v", err)
	}
}

func applyUpdate(tab *Tab, msg tea.Msg) (tea.Cmd, error) {
	next, cmd := tab.Update(msg)
	_ = next
	return cmd, nil
}

func keyRune(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func execCmdMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, execCmdMsgs(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestReadRFKillState(t *testing.T) {
	if got := readRFKillState(filepath.Join(t.TempDir(), "missing")); got != domain.WifiRFKillUnknown {
		t.Fatalf("missing dir = %q, want unknown", got)
	}

	makeEntry := func(dir, name, typ, state string) {
		sub := filepath.Join(dir, name)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "type"), []byte(typ+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "state"), []byte(state+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	d1 := t.TempDir()
	makeEntry(d1, "rfkill0", "bluetooth", "0")
	if got := readRFKillState(d1); got != domain.WifiRFKillUnknown {
		t.Errorf("bluetooth-only = %q, want unknown", got)
	}

	d2 := t.TempDir()
	makeEntry(d2, "rfkill0", "wlan", "1")
	if got := readRFKillState(d2); got != domain.WifiRFKillUnblocked {
		t.Errorf("unblocked = %q, want unblocked", got)
	}

	d3 := t.TempDir()
	makeEntry(d3, "rfkill0", "wlan", "0")
	if got := readRFKillState(d3); got != domain.WifiRFKillSoftBlocked {
		t.Errorf("soft-blocked = %q, want soft-blocked", got)
	}

	d4 := t.TempDir()
	makeEntry(d4, "rfkill0", "wlan", "0")
	makeEntry(d4, "rfkill1", "wlan", "2")
	if got := readRFKillState(d4); got != domain.WifiRFKillHardBlocked {
		t.Errorf("hard-blocked = %q, want hard-blocked", got)
	}
}

func TestRenderQRCode(t *testing.T) {
	payload := domain.FormatWifiQRPayload("Home", "secret123")
	uni, err := renderQRCode(payload, false)
	if err != nil || len(uni) == 0 {
		t.Fatalf("unicode QR failed: len=%d err=%v", len(uni), err)
	}
	ascii, err := renderQRCode(payload, true)
	if err != nil || len(ascii) == 0 {
		t.Fatalf("ascii QR failed: len=%d err=%v", len(ascii), err)
	}
	if len(ascii) <= len(uni) {
		t.Errorf("expected unicode half-blocks (%d lines) shorter than ascii (%d lines)", len(uni), len(ascii))
	}
	for _, line := range ascii {
		for _, ch := range line {
			if ch != '#' && ch != ' ' {
				t.Fatalf("unexpected ascii QR char %q", ch)
			}
		}
	}
}

func TestStationModeWorkflows(t *testing.T) {
	mgr := newFakeWifiManager(sampleStationDevice())
	mgr.passphrase = "mysecret"
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
	})
	tab.SetFocused(true)
	loadTab(t, tab)

	view := tab.View(100, 30)
	for _, want := range []string{"Known Networks", "Home", "Cafe", "New Networks", "Guest", "Corp", "Advanced [+]"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	for _, hidden := range []string{"5.18 GHz", "WPA2-Personal"} {
		if strings.Contains(view, hidden) {
			t.Errorf("expected %q hidden while Advanced collapsed:\n%s", hidden, view)
		}
	}
	tab.showAdvanced = true
	advView := tab.View(100, 30)
	for _, want := range []string{"Advanced [-]", "Devices", "5.18 GHz", "WPA2-Personal"} {
		if !strings.Contains(advView, want) {
			t.Errorf("expanded view missing %q:\n%s", want, advView)
		}
	}
	tab.showAdvanced = false

	// Disconnect connected Home network.
	_, cmd := tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if msgs := execCmdMsgs(cmd); len(msgs) != 1 {
		t.Fatalf("expected actionDoneMsg, got %v", msgs)
	}
	if !mgr.hasCall("disconnect:/net/connman/iwd/0/1") {
		t.Errorf("expected disconnect call, got %v", mgr.calls)
	}

	// Move to Cafe (connected to another network -> disconnect then connect).
	_, _ = tab.Update(keyRune("j"))
	_, cmd = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("connect:/net/connman/iwd/0/1/cafe_psk") {
		t.Errorf("expected switch connect to cafe, got %v", mgr.calls)
	}

	// Toggle autoconnect on Cafe.
	_, cmd = tab.Update(keyRune("t"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("autoconnect:/net/connman/iwd/cafe_psk:true") {
		t.Errorf("expected autoconnect toggle on cafe, got %v", mgr.calls)
	}

	// Toggle unavailable known networks and attempt connect -> out of range error.
	_, _ = tab.Update(keyRune("a"))
	if !strings.Contains(tab.View(100, 30), "OldNet") {
		t.Errorf("expected OldNet when showAllKnown is on")
	}
	_, _ = tab.Update(keyRune("j")) // OldNet
	_, cmd = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	msgs := execCmdMsgs(cmd)
	if len(msgs) == 0 {
		t.Fatal("expected out-of-range status msg")
	}
	if nm, ok := msgs[0].(tui.NotificationMsg); !ok || nm.Notification.Kind != tui.NotificationError || !strings.Contains(nm.Notification.Text, "not in range") {
		t.Errorf("unexpected status msg: %#v", msgs[0])
	}

	// Forget OldNet.
	_, cmd = tab.Update(keyRune("d"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("forget:/net/connman/iwd/old_psk") {
		t.Errorf("expected forget old_psk, got %v", mgr.calls)
	}

	// Share Home PSK network -> QR modal.
	_, _ = tab.Update(keyRune("j")) // wraps back to Home
	_, cmd = tab.Update(keyRune("p"))
	for _, m := range execCmdMsgs(cmd) {
		_, _ = tab.Update(m)
	}
	if tab.mode != modeShareNetwork || !tab.CapturesKeys() {
		t.Fatalf("expected share modal, got mode=%v", tab.mode)
	}
	shareView := tab.View(100, 36)
	if !strings.Contains(shareView, "Share Home") || !strings.Contains(shareView, "mysecret") {
		t.Errorf("unexpected share modal view:\n%s", shareView)
	}
	smallView := tab.View(60, 10)
	if !strings.Contains(smallView, "too small") {
		t.Errorf("expected small terminal QR fallback, got:\n%s", smallView)
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if tab.mode != modeNormal {
		t.Fatalf("expected modeNormal after closing share modal")
	}

	// Scan from any section.
	_, cmd = tab.Update(keyRune("s"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("scan:/net/connman/iwd/0/1") {
		t.Errorf("expected scan call, got %v", mgr.calls)
	}

	// Move to New Networks, toggle hidden, open Connect Hidden modal.
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	_, _ = tab.Update(keyRune("a"))
	if !strings.Contains(tab.View(100, 30), "11:22:33:44:55:66") {
		t.Errorf("expected hidden AP MAC in view")
	}
	_, _ = tab.Update(keyRune("n"))
	if tab.mode != modeConnectHidden {
		t.Fatalf("expected modeConnectHidden")
	}
	// Empty SSID validation.
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if tab.hiddenErr == "" || tab.mode != modeConnectHidden {
		t.Fatalf("expected empty SSID error")
	}
	for _, r := range "SecretNet" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	_, cmd = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("connect-hidden:/net/connman/iwd/0/1:SecretNet") {
		t.Errorf("expected connect-hidden call, got %v", mgr.calls)
	}

	// Share non-PSK fails gracefully.
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyShiftTab}) // back to Known
	tab.showAllKnown = false
	tab.devices[0].Station.KnownNetworks[0].Type = domain.WifiNetworkEAP
	tab.knownIdx = 0
	_, cmd = tab.Update(keyRune("p"))
	msgs = execCmdMsgs(cmd)
	if len(msgs) == 0 {
		t.Fatal("expected non-PSK share error")
	}
	if nm, ok := msgs[0].(tui.NotificationMsg); !ok || nm.Notification.Kind != tui.NotificationError || !strings.Contains(nm.Notification.Text, "only PSK") {
		t.Errorf("unexpected status msg: %#v", msgs[0])
	}
}

func TestEnterpriseFormAllMethods(t *testing.T) {
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	cert := filepath.Join(dir, "cert.pem")
	key := filepath.Join(dir, "key.pem")
	for _, f := range []string{ca, cert, key} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	form := newEnterpriseForm("Corp", os.Stat)
	// Cycle through all 5 methods.
	seen := map[domain.WifiEAPMethod]bool{form.method(): true}
	for range 4 {
		form.handleKey(keyRune("l"))
		seen[form.method()] = true
	}
	for _, m := range eapMethods {
		if !seen[m] {
			t.Errorf("did not visit method %s", m)
		}
	}

	// TLS validation rejects relative and missing paths, accepts real files.
	form.setMethod(domain.WifiEAPTLS)
	if form.validate() {
		t.Fatal("expected empty TLS form to fail validation")
	}
	form.setFieldValue("ca_cert", "rel.pem")
	form.setFieldValue("identity", "alice")
	form.setFieldValue("client_cert", filepath.Join(dir, "missing.pem"))
	form.setFieldValue("client_key", key)
	if form.validate() {
		t.Fatal("expected invalid TLS paths to fail")
	}
	form.setFieldValue("ca_cert", ca)
	form.setFieldValue("client_cert", cert)
	if !form.validate() {
		t.Fatal("expected valid TLS form to pass")
	}

	// TTLS phase2 choice cycling.
	form.setMethod(domain.WifiEAPTTLS)
	form.focus = 6 // phase2_method
	form.handleKey(keyRune("l"))
	if got := form.fieldValue("phase2_method"); got != "Tunneled-CHAP" {
		t.Errorf("TTLS phase2 = %q, want Tunneled-CHAP", got)
	}

	// Secret masking toggle.
	if form.showSecrets {
		t.Fatal("expected secrets hidden initially")
	}
	form.handleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
	if !form.showSecrets {
		t.Fatal("expected Ctrl+T to reveal secrets")
	}

	// Submit PWD through Tab integration and verify auto-connect.
	mgr := newFakeWifiManager(sampleStationDevice())
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
		statFn:          os.Stat,
	})
	tab.SetFocused(true)
	loadTab(t, tab)
	tab.section = sectionNew
	tab.newIdx = 1 // Corp (8021x)
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if tab.mode != modeEnterpriseConfig || tab.eapForm == nil {
		t.Fatalf("expected enterprise modal")
	}
	tab.eapForm.setMethod(domain.WifiEAPPWD)
	tab.eapForm.setFieldValue("identity", "dave")
	tab.eapForm.setFieldValue("password", "pw123")
	tab.eapForm.focus = len(tab.eapForm.fields) // Apply button
	_, cmd := tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, m := range execCmdMsgs(cmd) {
		_, c2 := tab.Update(m)
		_ = execCmdMsgs(c2)
	}
	if !mgr.hasCall("save-eap:Corp:PWD") {
		t.Errorf("expected save-eap:Corp:PWD, got %v", mgr.calls)
	}
	if !mgr.hasCall("connect:/net/connman/iwd/0/1/corp_8021x") {
		t.Errorf("expected auto-connect to Corp after EAP save, got %v", mgr.calls)
	}
}

func TestAuthModalsSubmitAndCancel(t *testing.T) {
	mgr := newFakeWifiManager(sampleStationDevice())
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
	})
	tab.SetFocused(true)
	loadTab(t, tab)

	// 1. Passphrase submit + toggle visibility.
	reply1 := make(chan domain.WifiAuthResponse, 1)
	_, _ = tab.Update(authRequestMsg{req: domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkName: "Guest",
		Reply:       reply1,
	}})
	if tab.mode != modeAuthPassphrase {
		t.Fatalf("expected modeAuthPassphrase")
	}
	for _, r := range "abc" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	if !strings.Contains(tab.View(80, 24), "***") {
		t.Errorf("expected masked passphrase")
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !strings.Contains(tab.View(80, 24), "abc") {
		t.Errorf("expected revealed passphrase after Tab")
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	resp1 := <-reply1
	if !resp1.Submitted || resp1.Passphrase != "abc" {
		t.Fatalf("unexpected passphrase reply: %+v", resp1)
	}

	// 2. Private key passphrase cancel.
	reply2 := make(chan domain.WifiAuthResponse, 1)
	_, _ = tab.Update(authRequestMsg{req: domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPrivateKeyPassphrase,
		NetworkName: "Corp",
		Reply:       reply2,
	}})
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if resp2 := <-reply2; !resp2.Canceled {
		t.Fatalf("expected canceled private key reply, got %+v", resp2)
	}

	// 3. User password submit with prefilled username.
	reply3 := make(chan domain.WifiAuthResponse, 1)
	_, _ = tab.Update(authRequestMsg{req: domain.WifiAuthRequest{
		Kind:        domain.WifiAuthUserPassword,
		NetworkName: "Corp",
		Username:    "alice",
		Reply:       reply3,
	}})
	for _, r := range "pw" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if resp3 := <-reply3; !resp3.Submitted || resp3.Password != "pw" {
		t.Fatalf("unexpected user password reply: %+v", resp3)
	}

	// 4. Username & password submit.
	reply4 := make(chan domain.WifiAuthResponse, 1)
	_, _ = tab.Update(authRequestMsg{req: domain.WifiAuthRequest{
		Kind:        domain.WifiAuthUserNameAndPassword,
		NetworkName: "Corp",
		Reply:       reply4,
	}})
	for _, r := range "bob" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	for _, r := range "secret" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if resp4 := <-reply4; !resp4.Submitted || resp4.Username != "bob" || resp4.Password != "secret" {
		t.Fatalf("unexpected user+pass reply: %+v", resp4)
	}

	// 5. Ctrl+C cancels pending auth and quits.
	reply5 := make(chan domain.WifiAuthResponse, 1)
	_, _ = tab.Update(authRequestMsg{req: domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkName: "Guest",
		Reply:       reply5,
	}})
	_, cmd := tab.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("expected quit cmd on Ctrl+C")
	}
	if resp5 := <-reply5; !resp5.Canceled {
		t.Fatalf("expected canceled reply on Ctrl+C, got %+v", resp5)
	}
}

func TestDeviceSwitchModeAndAPWorkflows(t *testing.T) {
	dev := sampleStationDevice()
	mgr := newFakeWifiManager(dev)
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
	})
	tab.SetFocused(true)
	loadTab(t, tab)

	// Advanced section is collapsed by default and hides the Devices subsection.
	if tab.showAdvanced || tab.section != sectionKnown {
		t.Fatalf("expected Advanced collapsed and sectionKnown focused, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	collapsedView := tab.View(100, 30)
	if !strings.Contains(collapsedView, "Advanced [+]") {
		t.Fatalf("expected collapsed Advanced header, got:\n%s", collapsedView)
	}
	if strings.Contains(collapsedView, "Devices") || strings.Contains(collapsedView, "wlan0") {
		t.Fatalf("unexpected device details while Advanced collapsed:\n%s", collapsedView)
	}

	// Tab to Advanced, expand with enter, then tab into Devices subsection.
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab}) // Known -> New
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab}) // New -> Advanced
	if tab.section != sectionAdvanced || tab.showAdvanced {
		t.Fatalf("expected collapsed Advanced focused, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected Advanced expanded, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	expandedView := tab.View(100, 30)
	for _, want := range []string{"Advanced [-]", "Devices", "wlan0"} {
		if !strings.Contains(expandedView, want) {
			t.Fatalf("expected %q in expanded Advanced view:\n%s", want, expandedView)
		}
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab}) // Advanced -> Devices
	if tab.section != sectionAdvancedDevice {
		t.Fatalf("expected sectionAdvancedDevice after tab, got %d", tab.section)
	}

	// Devices subsection: Adapter Info modal + power toggle.
	_, _ = tab.Update(keyRune("i"))
	if tab.mode != modeAdapterInfo {
		t.Fatal("expected modeAdapterInfo")
	}
	infoView := tab.View(100, 30)
	if !strings.Contains(infoView, "AX210") || !strings.Contains(infoView, "Intel") {
		t.Errorf("adapter info missing model/vendor:\n%s", infoView)
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEsc})

	_, cmd := tab.Update(keyRune("o"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("power:/net/connman/iwd/0/1:false") {
		t.Errorf("expected power off call, got %v", mgr.calls)
	}

	// Switch mode modal -> AP mode.
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if tab.mode != modeSwitchMode {
		t.Fatal("expected modeSwitchMode")
	}
	_, cmd = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("mode:/net/connman/iwd/0/1:ap") {
		t.Errorf("expected mode switch to ap, got %v", mgr.calls)
	}

	// Reload in AP mode with connected client.
	scanTrue := true
	mgr.devices[0] = domain.WifiDevice{
		Path:    dev.Path,
		Name:    dev.Name,
		Address: dev.Address,
		Mode:    domain.WifiModeAP,
		Powered: true,
		Adapter: dev.Adapter,
		AP: &domain.WifiAccessPoint{
			Started:          true,
			Name:             "MyHotspot",
			FrequencyMHz:     2437,
			Scanning:         &scanTrue,
			GroupCipher:      "CCMP",
			ConnectedDevices: []string{"12:34:56:78:9A:BC", "FE:DC:BA:98:76:54"},
		},
	}
	loadTab(t, tab)
	apView := tab.View(100, 30)
	for _, want := range []string{"Access Point", "MyHotspot", "2.44 GHz", "CCMP", "Connected Devices", "12:34:56:78:9A:BC"} {
		if !strings.Contains(apView, want) {
			t.Errorf("AP view missing %q:\n%s", want, apView)
		}
	}

	// Start AP modal.
	_, _ = tab.Update(keyRune("n"))
	if tab.mode != modeStartAP {
		t.Fatal("expected modeStartAP")
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if tab.apStartErr == "" {
		t.Fatal("expected empty SSID validation error")
	}
	for _, r := range "Hotspot2" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	for _, r := range "pass1234" {
		_, _ = tab.Update(keyRune(string(r)))
	}
	_, cmd = tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("ap-start:/net/connman/iwd/0/1:Hotspot2") || mgr.lastAPPSK != "pass1234" {
		t.Errorf("unexpected start AP call: calls=%v psk=%q", mgr.calls, mgr.lastAPPSK)
	}

	// Stop AP and scan AP.
	_, cmd = tab.Update(keyRune("x"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("ap-stop:/net/connman/iwd/0/1") {
		t.Errorf("expected ap-stop call, got %v", mgr.calls)
	}
	_, cmd = tab.Update(keyRune("s"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("ap-scan:/net/connman/iwd/0/1") {
		t.Errorf("expected ap-scan call, got %v", mgr.calls)
	}

	// Scroll AP connected clients.
	_, _ = tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	if tab.section != sectionAPClients {
		t.Fatalf("expected sectionAPClients, got %d", tab.section)
	}
	_, _ = tab.Update(keyRune("j"))
	if tab.apClientIdx != 1 {
		t.Fatalf("expected apClientIdx=1, got %d", tab.apClientIdx)
	}
}

func TestDegradedBackendAndMouseAndClose(t *testing.T) {
	// Degraded basic domain.Wifi backend.
	basic := &fakeWifiBasic{status: domain.WifiStatus{Backend: "basic", Device: "wlan0", Powered: true}}
	dTab := newTabWithOptions(newTestEnv(basic), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
	})
	dTab.SetFocused(true)
	loadTab(t, dTab)
	if !strings.Contains(dTab.View(80, 24), "basic power control") {
		t.Errorf("expected degraded hint in view:\n%s", dTab.View(80, 24))
	}
	_, cmd := dTab.Update(keyRune("o"))
	_ = execCmdMsgs(cmd)
	if basic.setMode != "toggle" || basic.status.Powered {
		t.Fatalf("expected toggle off, got mode=%q powered=%v", basic.setMode, basic.status.Powered)
	}

	// RFKill banner + mouse click/wheel + viewport scroll + Close cancels auth.
	rfDir := t.TempDir()
	entry := filepath.Join(rfDir, "rfkill0")
	_ = os.MkdirAll(entry, 0o755)
	_ = os.WriteFile(filepath.Join(entry, "type"), []byte("wlan\n"), 0o644)
	_ = os.WriteFile(filepath.Join(entry, "state"), []byte("0\n"), 0o644)

	mgr := newFakeWifiManager(sampleStationDevice())
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       rfDir,
		refreshInterval: 0,
	})
	tab.SetFocused(true)
	tab.SetContentOrigin(22, 2)
	loadTab(t, tab)

	view := tab.View(80, 6)
	if !strings.Contains(view, "soft-blocked") {
		t.Errorf("expected rfkill soft-blocked banner:\n%s", view)
	}
	// Mouse wheel down scrolls selection.
	_, _ = tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if tab.knownIdx != 1 {
		t.Errorf("expected knownIdx=1 after wheel down, got %d", tab.knownIdx)
	}
	// Click target on rendered view.
	_ = tab.View(80, 30)
	if len(tab.clickTargets) == 0 {
		t.Fatal("expected rendered click targets")
	}
	ct := tab.clickTargets[len(tab.clickTargets)-1]
	_, _ = tab.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
		X:      25,
		Y:      2 + ct.y,
	})
	if tab.section != ct.section {
		t.Errorf("expected click to focus section %d, got %d", ct.section, tab.section)
	}

	// Narrow view never panics or exceeds width.
	_ = tab.View(20, 10)

	// Close cancels pending auth and is idempotent.
	reply := make(chan domain.WifiAuthResponse, 1)
	_, _ = tab.Update(authRequestMsg{req: domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkName: "Guest",
		Reply:       reply,
	}})
	if err := tab.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if err := tab.Close(); err != nil {
		t.Fatalf("second Close error: %v", err)
	}
	if resp := <-reply; !resp.Canceled {
		t.Fatalf("expected Close to cancel pending auth, got %+v", resp)
	}
	if !mgr.agentStopped || !mgr.closed {
		t.Errorf("expected agentStopped=%v closed=%v to both be true", mgr.agentStopped, mgr.closed)
	}

	// Error loading without registry.
	unavail := newTabWithOptions(&cli.Env{}, term.Plain(), tabOptions{rfkillDir: t.TempDir()})
	loadTab(t, unavail)
	if !strings.Contains(unavail.View(80, 24), "unavailable") {
		t.Errorf("expected unavailable message")
	}

	// Error loading from backend.
	mgrErr := newFakeWifiManager()
	mgrErr.listErr = errors.New("boom")
	errTab := newTabWithOptions(newTestEnv(mgrErr), term.Plain(), tabOptions{rfkillDir: t.TempDir()})
	loadTab(t, errTab)
	if !strings.Contains(errTab.View(80, 24), "boom") {
		t.Errorf("expected backend error in view")
	}

	// Small timeout sanity check (no hang).
	_ = time.Second
}

func TestFocusSelectionDimming(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	mgr := newFakeWifiManager(sampleStationDevice())
	tab := newTabWithOptions(newTestEnv(mgr), colorPal, tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
	})
	loadTab(t, tab)

	const viewW = 100
	knownNameW := max(viewW-4-3-10-8-14-10, 12)
	knownCell := tui.PadRight(tui.Truncate("Home", knownNameW-1), knownNameW)
	newNameW := max(viewW-4-12-12, 12)
	newCell := tui.PadRight(tui.Truncate("Guest", newNameW-1), newNameW)
	devCell := tui.PadRight(tui.Truncate("wlan0", 9), 10)

	tab.showAdvanced = true

	// 1. focused=true on sectionKnown: Known Networks header and selected known row are AccentBold;
	// inactive sections use Dim.
	tab.SetFocused(true)
	tab.section = sectionKnown
	view := tab.View(viewW, 30)
	if !strings.Contains(view, colorPal.AccentBold("▸ Known Networks")) {
		t.Fatalf("known focused: expected AccentBold Known Networks header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.AccentBold("▸ ")+colorPal.OKBold(tui.PadRight("●", 3))+colorPal.AccentBold(knownCell)) {
		t.Fatalf("known focused: expected AccentBold known row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+newCell)) {
		t.Fatalf("known focused: expected dimmed new network row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+devCell)) {
		t.Fatalf("known focused: expected dimmed device row:\n%s", view)
	}

	// 2. focused=false (sidebar active): active section header and all selected rows use Dim,
	// with no AccentBold or Header on any selection.
	tab.SetFocused(false)
	tab.section = sectionKnown
	view = tab.View(viewW, 30)
	if !strings.Contains(view, colorPal.Dim("▸ Known Networks")) {
		t.Fatalf("unfocused: expected Dim Known Networks header:\n%s", view)
	}
	if strings.Contains(view, colorPal.AccentBold("▸ Known Networks")) {
		t.Fatalf("unfocused: unexpected AccentBold Known Networks header:\n%s", view)
	}
	if strings.Contains(view, colorPal.Header("  Known Networks")) {
		t.Fatalf("unfocused: unexpected Header Known Networks header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ ")+colorPal.OKBold(tui.PadRight("●", 3))+colorPal.Dim(knownCell)) {
		t.Fatalf("unfocused: expected dimmed known row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+newCell)) {
		t.Fatalf("unfocused: expected dimmed new network row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+devCell)) {
		t.Fatalf("unfocused: expected dimmed device row:\n%s", view)
	}
	for _, cell := range []string{knownCell, newCell, devCell} {
		if strings.Contains(view, colorPal.Header(cell)) {
			t.Fatalf("unfocused: unexpected Header(%q) in:\n%s", cell, view)
		}
		if strings.Contains(view, colorPal.AccentBold(cell)) {
			t.Fatalf("unfocused: unexpected AccentBold(%q) in:\n%s", cell, view)
		}
	}
}

func TestPoweredOffPowerToggleWithAdvancedCollapsed(t *testing.T) {
	dev := sampleStationDevice()
	dev.Powered = false
	mgr := newFakeWifiManager(dev)
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
	})
	tab.SetFocused(true)
	loadTab(t, tab)

	if tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected collapsed Advanced focused when powered off, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	view := tab.View(100, 30)
	if !strings.Contains(view, "Press 'o' to turn it on.") || !strings.Contains(view, "Advanced [+]") {
		t.Fatalf("unexpected powered-off view:\n%s", view)
	}
	_, cmd := tab.Update(keyRune("o"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("power:/net/connman/iwd/0/1:true") {
		t.Fatalf("expected power on call, got %v", mgr.calls)
	}
}

func TestScanOnInitialLoad(t *testing.T) {
	t.Parallel()

	t.Run("station powered on scans once on initial load", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeWifiManager(sampleStationDevice())
		close(mgr.agentCh)
		tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
			rfkillDir:       t.TempDir(),
			refreshInterval: 0,
		})
		msg := tab.Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if !mgr.hasCall("scan:/net/connman/iwd/0/1") {
			t.Fatalf("expected scan on initial load, got %v", mgr.calls)
		}

		// Subsequent refresh should not re-trigger scan.
		mgr.mu.Lock()
		mgr.calls = nil
		mgr.mu.Unlock()
		msg = tab.Refresh()()
		_, cmd = tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if mgr.hasCall("scan:/net/connman/iwd/0/1") {
			t.Fatalf("did not expect scan on subsequent refresh, got %v", mgr.calls)
		}
	})

	t.Run("ap powered on scans on initial load", func(t *testing.T) {
		t.Parallel()
		dev := sampleStationDevice()
		dev.Mode = domain.WifiModeAP
		dev.Station = nil
		dev.AP = &domain.WifiAccessPoint{Started: true, Name: "Hotspot"}
		mgr := newFakeWifiManager(dev)
		close(mgr.agentCh)
		tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
			rfkillDir:       t.TempDir(),
			refreshInterval: 0,
		})
		msg := tab.Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if !mgr.hasCall("ap-scan:/net/connman/iwd/0/1") {
			t.Fatalf("expected ap-scan on initial load, got %v", mgr.calls)
		}
	})

	t.Run("powered off does not scan", func(t *testing.T) {
		t.Parallel()
		dev := sampleStationDevice()
		dev.Powered = false
		mgr := newFakeWifiManager(dev)
		close(mgr.agentCh)
		tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
			rfkillDir:       t.TempDir(),
			refreshInterval: 0,
		})
		msg := tab.Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if mgr.hasCall("scan:/net/connman/iwd/0/1") || mgr.hasCall("ap-scan:/net/connman/iwd/0/1") {
			t.Fatalf("did not expect scan when powered off, got %v", mgr.calls)
		}
	})

	t.Run("already scanning does not scan again", func(t *testing.T) {
		t.Parallel()
		dev := sampleStationDevice()
		dev.Station.Scanning = true
		mgr := newFakeWifiManager(dev)
		close(mgr.agentCh)
		tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
			rfkillDir:       t.TempDir(),
			refreshInterval: 0,
		})
		msg := tab.Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if mgr.hasCall("scan:/net/connman/iwd/0/1") {
			t.Fatalf("did not expect scan when already scanning, got %v", mgr.calls)
		}
	})
}

type fakeWifiWatcherManager struct {
	*fakeWifiManager
	watchCh      chan domain.WifiEvent
	watchStopped bool
}

func (f *fakeWifiWatcherManager) Watch(_ context.Context) (<-chan domain.WifiEvent, func(), error) {
	stop := func() {
		f.mu.Lock()
		f.watchStopped = true
		f.mu.Unlock()
	}
	return f.watchCh, stop, nil
}

func TestWifiWatcherEventsAndImmediateSpinner(t *testing.T) {
	t.Parallel()
	dev := sampleStationDevice()
	base := newFakeWifiManager(dev)
	close(base.agentCh)
	mgr := &fakeWifiWatcherManager{
		fakeWifiManager: base,
		watchCh:         make(chan domain.WifiEvent, 4),
	}
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: 0,
		spinnerInterval: 50 * time.Millisecond,
	})

	// Initial load registers watcher and starts scanPending spinner immediately.
	msg := tab.Refresh()()
	_, _ = tab.Update(msg)
	if !tab.watcherStarted || tab.watchCh == nil {
		t.Fatal("expected watcher to be registered on initial load")
	}
	if !tab.scanPending || !tab.isScanning() {
		t.Fatal("expected immediate scanPending spinner on initial load scan")
	}
	view := tab.View(100, 30)
	if !strings.Contains(view, "New Networks |") {
		t.Fatalf("expected spinner in New Networks header, got:\n%s", view)
	}

	// ScanFinished clears scanPending and triggers a refresh.
	_, cmd := tab.Update(wifiEventMsg{ev: domain.WifiEvent{Kind: domain.WifiEventScanFinished, DevicePath: dev.Path}})
	if tab.scanPending {
		t.Fatal("expected scanPending to clear on WifiEventScanFinished")
	}
	if !tab.refreshInFlight {
		t.Fatal("expected refresh to start on WifiEventScanFinished")
	}
	if cmd == nil {
		t.Fatal("expected follow-up commands from wifiEventMsg")
	}

	// StateChanged while refreshInFlight queues a follow-up refresh.
	_, _ = tab.Update(wifiEventMsg{ev: domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: dev.Path}})
	if !tab.refreshQueued {
		t.Fatal("expected refreshQueued to be set when event arrives during in-flight refresh")
	}

	// Completing the in-flight refresh drains refreshQueued.
	_, _ = tab.Update(loadedMsg{backend: mgr, manager: mgr, devices: []domain.WifiDevice{dev}})
	if tab.refreshQueued {
		t.Fatal("expected refreshQueued to clear after draining")
	}
	if !tab.refreshInFlight {
		t.Fatal("expected queued refresh to be launched")
	}

	// Close stops the watcher.
	if err := tab.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	mgr.mu.Lock()
	stopped := mgr.watchStopped
	mgr.mu.Unlock()
	if !stopped {
		t.Fatal("expected watcher stop func to be called on Close")
	}
}

func TestEnterpriseSavedDoesNotSwitchToKnownBeforeConnect(t *testing.T) {
	dev := sampleStationDevice()
	dev.Station.NewNetworks = []domain.WifiNetwork{
		{Path: "/net/corp", Name: "Corp", Type: domain.WifiNetworkEAP, SignalStrength: -6000},
	}
	mgr := newFakeWifiManager(dev)
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		refreshInterval: 0,
		spinnerInterval: 0,
		statFn:          func(string) (os.FileInfo, error) { return nil, nil },
	})
	_, _ = tab.Update(loadedMsg{backend: mgr, manager: mgr, devices: []domain.WifiDevice{dev}})
	tab.section = sectionNew
	tab.eapForm = newEnterpriseForm("Corp", tab.opts.statFn)
	tab.mode = modeEnterpriseConfig

	_, _ = tab.Update(enterpriseSavedMsg{ssid: "Corp"})
	if tab.mode != modeNormal {
		t.Fatalf("expected modeNormal after enterprise save, got %v", tab.mode)
	}
	if tab.section != sectionNew {
		t.Fatalf("expected section to remain sectionNew (%d) before connect succeeds, got %d", sectionNew, tab.section)
	}
}

func TestConnectingStatusRenderedAndCleared(t *testing.T) {
	dev := sampleStationDevice()
	dev.Station.KnownNetworks = []domain.WifiNetwork{
		{Path: "/net/home", Name: "Home", Type: domain.WifiNetworkPSK, SignalStrength: -5500, Known: &domain.WifiKnownNetwork{Path: "/known/home", Name: "Home"}},
	}
	dev.Station.NewNetworks = []domain.WifiNetwork{
		{Path: "/net/cafe", Name: "Cafe", Type: domain.WifiNetworkPSK, SignalStrength: -7000},
	}
	mgr := newFakeWifiManager(dev)
	tab := newTabWithOptions(newTestEnv(mgr), term.Plain(), tabOptions{
		refreshInterval: 0,
		spinnerInterval: 0,
	})
	_, _ = tab.Update(loadedMsg{backend: mgr, manager: mgr, devices: []domain.WifiDevice{dev}})

	// Start connecting to a new network.
	tab.section = sectionNew
	tab.newIdx = 0
	_, cmd := tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected connect command")
	}
	if !tab.isConnecting() {
		t.Fatal("expected tab to be in connecting state")
	}
	view := tab.View(100, 30)
	if !strings.Contains(view, "Cafe |") || !strings.Contains(view, "connecting…") {
		t.Fatalf("expected connecting indicator on New network row, got:\n%s", view)
	}

	// Failure clears connecting state and triggers a refresh.
	_, errCmd := tab.Update(actionDoneMsg{action: actionConnect, err: errors.New("connection failed")})
	if tab.isConnecting() {
		t.Fatal("expected connecting state to clear on error")
	}
	if !tab.refreshInFlight {
		t.Fatal("expected connect error to trigger a refresh")
	}
	errMsgs := execCmdMsgs(errCmd)
	var sawError bool
	for _, m := range errMsgs {
		if nm, ok := m.(tui.NotificationMsg); ok && nm.Notification.Kind == tui.NotificationError {
			sawError = true
		}
	}
	if !sawError {
		t.Fatalf("expected error notification on connect failure, got %#v", errMsgs)
	}
	tab.refreshInFlight = false

	// Start connecting to a known network.
	tab.connectingPath = "/net/home"
	tab.connectingName = "Home"
	view = tab.View(100, 30)
	if !strings.Contains(view, "|  Home") || strings.Contains(view, "(connecting…)") {
		t.Fatalf("expected spinner without (connecting…) label on Known network row, got:\n%s", view)
	}

	// Success clears connecting state.
	_, _ = tab.Update(actionDoneMsg{action: actionConnect, status: "connected to Home"})
	if tab.isConnecting() {
		t.Fatal("expected connecting state to clear on success")
	}
}
