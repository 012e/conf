package wifi_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
	"conf/internal/tui/tabs/wifi"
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

	devices   []domain.WifiDevice
	listErr   error
	listCalls int
	listBlock chan struct{}
	listHit   chan int

	connectBlock chan struct{}
	connectHit   chan string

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
	return slices.Contains(f.calls, call)
}

func (f *fakeWifiManager) clearCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *fakeWifiManager) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeWifiManager) getListCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listCalls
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
	f.listCalls++
	n := f.listCalls
	block := f.listBlock
	hit := f.listHit
	f.mu.Unlock()

	if hit != nil {
		select {
		case hit <- n:
		default:
		}
	}
	if block != nil {
		<-block
	}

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
	f.mu.Lock()
	block := f.connectBlock
	hit := f.connectHit
	f.mu.Unlock()

	f.record("connect:" + networkPath)
	if hit != nil {
		select {
		case hit <- networkPath:
		default:
		}
	}
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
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

func newTestTab(t *testing.T, env *cli.Env, p term.Palette, rfkillDir string, statFn func(string) (os.FileInfo, error)) tui.Tab {
	t.Helper()
	tab := wifi.NewForTest(env, p, rfkillDir, statFn)
	t.Cleanup(func() {
		_ = tab.(tui.CloserTab).Close()
	})
	return tab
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

// loadTab runs Refresh and applies the resulting loadedMsg without blocking on
// open agentCh/watchCh channels. Callers that don't test live agent/watcher
// events should close those channels beforehand.
func loadTab(t *testing.T, tab tui.Tab) {
	t.Helper()
	cmd := tab.(tui.RefreshableTab).Refresh()
	if cmd == nil {
		t.Fatal("expected Refresh cmd")
	}
	msg := cmd()
	_, _ = tab.Update(msg)
}

func keyRune(s string) tea.KeyPressMsg {
	var code rune
	if r := []rune(s); len(r) > 0 {
		code = r[0]
	}
	return tea.KeyPressMsg{Code: code, Text: s}
}

func typeText(t *testing.T, tab tui.Tab, s string) {
	t.Helper()
	for _, r := range s {
		_, _ = tab.Update(keyRune(string(r)))
	}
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

// flattenCmds recursively unpacks a tea.Cmd without blocking on leaf channel cmds
// that stay open until test cleanup.
func flattenCmds(cmd tea.Cmd) []tea.Cmd {
	if cmd == nil {
		return nil
	}
	return []tea.Cmd{cmd}
}

// asyncRunner spawns tea.Cmds on background goroutines and delivers their
// resulting messages on msgCh so tests can drive live agentCh/watchCh streams
// and blocked backend calls without deadlocking or leaking goroutines.
type asyncRunner struct {
	wg    sync.WaitGroup
	msgCh chan tea.Msg
}

func newAsyncRunner(t *testing.T, cleanups ...func()) *asyncRunner {
	t.Helper()
	r := &asyncRunner{msgCh: make(chan tea.Msg, 64)}
	t.Cleanup(func() {
		for _, fn := range cleanups {
			fn()
		}
		r.wg.Wait()
	})
	return r
}

func (r *asyncRunner) spawn(cmd tea.Cmd) {
	for _, c := range flattenCmds(cmd) {
		if c == nil {
			continue
		}
		r.wg.Add(1)
		go func(fn tea.Cmd) {
			defer r.wg.Done()
			msg := fn()
			if msg == nil {
				return
			}
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, sub := range batch {
					r.spawn(sub)
				}
				return
			}
			r.msgCh <- msg
		}(c)
	}
}

func (r *asyncRunner) nextMsg(t *testing.T, timeout time.Duration) tea.Msg {
	t.Helper()
	select {
	case msg := <-r.msgCh:
		return msg
	case <-time.After(timeout):
		t.Fatalf("timed out after %v waiting for async tea.Msg", timeout)
		return nil
	}
}

func findViewText(view, substr string) (x, y int, ok bool) {
	for row, line := range strings.Split(view, "\n") {
		if col := strings.Index(line, substr); col >= 0 {
			return col, row, true
		}
	}
	return 0, 0, false
}

func expandAdvanced(t *testing.T, tab tui.Tab) {
	t.Helper()
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Known -> New
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // New -> Advanced
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestStationModeWorkflows(t *testing.T) {
	t.Parallel()

	mgr := newFakeWifiManager(sampleStationDevice())
	close(mgr.agentCh)
	mgr.passphrase = "mysecret"
	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
	tab.(tui.FocusableTab).SetFocused(true)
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

	// Expand Advanced via keyboard.
	expandAdvanced(t, tab)
	advView := tab.View(100, 30)
	for _, want := range []string{"Advanced [-]", "Devices", "5.18 GHz", "WPA2-Personal"} {
		if !strings.Contains(advView, want) {
			t.Errorf("expanded view missing %q:\n%s", want, advView)
		}
	}
	// Collapse Advanced and return to Known Networks.
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // Advanced -> New
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // New -> Known

	// Disconnect connected Home network.
	_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if msgs := execCmdMsgs(cmd); len(msgs) != 1 {
		t.Fatalf("expected actionDoneMsg, got %v", msgs)
	}
	if !mgr.hasCall("disconnect:/net/connman/iwd/0/1") {
		t.Errorf("expected disconnect call, got %v", mgr.callList())
	}

	// Move to Cafe (connected to another network -> disconnect then connect).
	_, _ = tab.Update(keyRune("j"))
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("connect:/net/connman/iwd/0/1/cafe_psk") {
		t.Errorf("expected switch connect to cafe, got %v", mgr.callList())
	}

	// Toggle autoconnect on Cafe.
	_, cmd = tab.Update(keyRune("t"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("autoconnect:/net/connman/iwd/cafe_psk:true") {
		t.Errorf("expected autoconnect toggle on cafe, got %v", mgr.callList())
	}

	// Toggle unavailable known networks and attempt connect -> out of range error.
	_, _ = tab.Update(keyRune("a"))
	if !strings.Contains(tab.View(100, 30), "OldNet") {
		t.Errorf("expected OldNet when showAllKnown is on")
	}
	_, _ = tab.Update(keyRune("j")) // OldNet
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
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
		t.Errorf("expected forget old_psk, got %v", mgr.callList())
	}

	// Share Home PSK network -> QR modal.
	_, _ = tab.Update(keyRune("j")) // wraps back to Home
	_, cmd = tab.Update(keyRune("p"))
	for _, m := range execCmdMsgs(cmd) {
		_, _ = tab.Update(m)
	}
	if !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected share modal to capture keys")
	}
	shareView := tab.View(100, 36)
	if !strings.Contains(shareView, "Share Home") || !strings.Contains(shareView, "mysecret") {
		t.Errorf("unexpected share modal view:\n%s", shareView)
	}
	smallView := tab.View(60, 10)
	if !strings.Contains(smallView, "too small") {
		t.Errorf("expected small terminal QR fallback, got:\n%s", smallView)
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected modal closed after Esc")
	}

	// Scan from any section.
	_, cmd = tab.Update(keyRune("s"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("scan:/net/connman/iwd/0/1") {
		t.Errorf("expected scan call, got %v", mgr.callList())
	}

	// Move to New Networks, toggle hidden, open Connect Hidden modal.
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	_, _ = tab.Update(keyRune("a"))
	if !strings.Contains(tab.View(100, 30), "11:22:33:44:55:66") {
		t.Errorf("expected hidden AP MAC in view")
	}
	_, _ = tab.Update(keyRune("n"))
	if !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected connect hidden modal to capture keys")
	}
	// Empty SSID validation.
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(tab.View(100, 30), "SSID cannot be empty") || !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatalf("expected empty SSID error in view:\n%s", tab.View(100, 30))
	}
	typeText(t, tab, "SecretNet")
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("connect-hidden:/net/connman/iwd/0/1:SecretNet") {
		t.Errorf("expected connect-hidden call, got %v", mgr.callList())
	}

	// Share non-PSK fails gracefully.
	mgr.mu.Lock()
	mgr.devices[0].Station.KnownNetworks[0].Type = domain.WifiNetworkEAP
	mgr.mu.Unlock()
	loadTab(t, tab)
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // back to Known (Home is selected)
	_, cmd = tab.Update(keyRune("p"))
	msgs = execCmdMsgs(cmd)
	if len(msgs) == 0 {
		t.Fatal("expected non-PSK share error")
	}
	if nm, ok := msgs[0].(tui.NotificationMsg); !ok || nm.Notification.Kind != tui.NotificationError || !strings.Contains(nm.Notification.Text, "only PSK") {
		t.Errorf("unexpected status msg: %#v", msgs[0])
	}
}

func TestDegradedBackendAndMouseAndClose(t *testing.T) {
	t.Parallel()

	// Degraded basic domain.Wifi backend.
	basic := &fakeWifiBasic{status: domain.WifiStatus{Backend: "basic", Device: "wlan0", Powered: true}}
	dTab := newTestTab(t, newTestEnv(basic), term.Plain(), t.TempDir(), nil)
	dTab.(tui.FocusableTab).SetFocused(true)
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
	if err := os.MkdirAll(entry, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entry, "type"), []byte("wlan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entry, "state"), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := newFakeWifiManager(sampleStationDevice())
	var closeAgentOnce sync.Once
	closeAgent := func() { closeAgentOnce.Do(func() { close(mgr.agentCh) }) }
	runner := newAsyncRunner(t, closeAgent)

	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), rfDir, nil)
	tab.(tui.FocusableTab).SetFocused(true)
	tab.(tui.MouseOriginAware).SetContentOrigin(22, 2)
	refreshCmd := tab.(tui.RefreshableTab).Refresh()
	_, followCmd := tab.Update(refreshCmd())
	runner.spawn(followCmd)

	view := tab.View(80, 6)
	if !strings.Contains(view, "soft-blocked") {
		t.Errorf("expected rfkill soft-blocked banner:\n%s", view)
	}

	// Mouse wheel down scrolls selection from Home to Cafe; Enter disconnects/connects Cafe.
	_, _ = tab.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("connect:/net/connman/iwd/0/1/cafe_psk") {
		t.Errorf("expected wheel-down to select Cafe, got calls %v", mgr.callList())
	}

	// Click target on rendered view (click "Guest" in New Networks).
	fullView := tab.View(80, 30)
	_, y, ok := findViewText(fullView, "Guest")
	if !ok {
		t.Fatalf("could not find Guest in view:\n%s", fullView)
	}
	_, _ = tab.Update(tea.MouseClickMsg{
		Button: tea.MouseLeft,
		X:      25,
		Y:      2 + y,
	})
	if !strings.Contains(tab.ShortHelp(), "hidden ssid") {
		t.Errorf("expected click on Guest to focus New Networks, got ShortHelp=%q", tab.ShortHelp())
	}

	// Narrow view never panics or exceeds width.
	_ = tab.View(20, 10)

	// Close cancels pending auth and is idempotent.
	reply := make(chan domain.WifiAuthResponse, 1)
	mgr.agentCh <- domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkName: "Guest",
		Reply:       reply,
	}
	for !tab.(tui.ModalTab).CapturesKeys() {
		_, next := tab.Update(runner.nextMsg(t, 2*time.Second))
		runner.spawn(next)
	}
	closer := tab.(tui.CloserTab)
	if err := closer.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("second Close error: %v", err)
	}
	if resp := <-reply; !resp.Canceled {
		t.Fatalf("expected Close to cancel pending auth, got %+v", resp)
	}
	mgr.mu.Lock()
	stopped, closed := mgr.agentStopped, mgr.closed
	mgr.mu.Unlock()
	if !stopped || !closed {
		t.Errorf("expected agentStopped=%v closed=%v to both be true", stopped, closed)
	}

	// Error loading without registry.
	unavail := newTestTab(t, &cli.Env{}, term.Plain(), t.TempDir(), nil)
	loadTab(t, unavail)
	if !strings.Contains(unavail.View(80, 24), "unavailable") {
		t.Errorf("expected unavailable message")
	}

	// Error loading from backend.
	mgrErr := newFakeWifiManager()
	close(mgrErr.agentCh)
	mgrErr.listErr = errors.New("boom")
	errTab := newTestTab(t, newTestEnv(mgrErr), term.Plain(), t.TempDir(), nil)
	loadTab(t, errTab)
	if !strings.Contains(errTab.View(80, 24), "boom") {
		t.Errorf("expected backend error in view")
	}
}

func TestFocusSelectionDimming(t *testing.T) {
	t.Parallel()

	colorPal := term.NewPaletteWithProfile(io.Discard, colorprofile.TrueColor)
	mgr := newFakeWifiManager(sampleStationDevice())
	close(mgr.agentCh)
	tab := newTestTab(t, newTestEnv(mgr), colorPal, t.TempDir(), nil)
	loadTab(t, tab)

	const viewW = 100
	knownNameW := max(viewW-4-3-10-8-14-10, 12)
	knownCell := tui.PadRight(tui.Truncate("Home", knownNameW-1), knownNameW)
	newNameW := max(viewW-4-12-12, 12)
	newCell := tui.PadRight(tui.Truncate("Guest", newNameW-1), newNameW)
	devCell := tui.PadRight(tui.Truncate("wlan0", 9), 10)

	// Expand Advanced via keyboard and return focus to Known Networks.
	expandAdvanced(t, tab)
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // Advanced -> New
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // New -> Known

	// 1. focused=true on Known Networks: header and selected known row are AccentBold;
	// inactive sections use Dim.
	tab.(tui.FocusableTab).SetFocused(true)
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
	tab.(tui.FocusableTab).SetFocused(false)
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
	t.Parallel()

	dev := sampleStationDevice()
	dev.Powered = false
	mgr := newFakeWifiManager(dev)
	close(mgr.agentCh)
	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
	tab.(tui.FocusableTab).SetFocused(true)
	loadTab(t, tab)

	if !strings.Contains(tab.ShortHelp(), "o power") || !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected collapsed Advanced focused when powered off, got ShortHelp=%q", tab.ShortHelp())
	}
	view := tab.View(100, 30)
	if !strings.Contains(view, "Press 'o' to turn it on.") || !strings.Contains(view, "Advanced [+]") {
		t.Fatalf("unexpected powered-off view:\n%s", view)
	}
	_, cmd := tab.Update(keyRune("o"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("power:/net/connman/iwd/0/1:true") {
		t.Fatalf("expected power on call, got %v", mgr.callList())
	}
}

func TestScanOnInitialLoad(t *testing.T) {
	t.Parallel()

	t.Run("station powered on scans once on initial load", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeWifiManager(sampleStationDevice())
		close(mgr.agentCh)
		tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
		msg := tab.(tui.RefreshableTab).Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if !mgr.hasCall("scan:/net/connman/iwd/0/1") {
			t.Fatalf("expected scan on initial load, got %v", mgr.callList())
		}

		// Subsequent refresh should not re-trigger scan.
		mgr.clearCalls()
		msg = tab.(tui.RefreshableTab).Refresh()()
		_, cmd = tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if mgr.hasCall("scan:/net/connman/iwd/0/1") {
			t.Fatalf("did not expect scan on subsequent refresh, got %v", mgr.callList())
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
		tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
		msg := tab.(tui.RefreshableTab).Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if !mgr.hasCall("ap-scan:/net/connman/iwd/0/1") {
			t.Fatalf("expected ap-scan on initial load, got %v", mgr.callList())
		}
	})

	t.Run("powered off does not scan", func(t *testing.T) {
		t.Parallel()
		dev := sampleStationDevice()
		dev.Powered = false
		mgr := newFakeWifiManager(dev)
		close(mgr.agentCh)
		tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
		msg := tab.(tui.RefreshableTab).Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if mgr.hasCall("scan:/net/connman/iwd/0/1") || mgr.hasCall("ap-scan:/net/connman/iwd/0/1") {
			t.Fatalf("did not expect scan when powered off, got %v", mgr.callList())
		}
	})

	t.Run("already scanning does not scan again", func(t *testing.T) {
		t.Parallel()
		dev := sampleStationDevice()
		dev.Station.Scanning = true
		mgr := newFakeWifiManager(dev)
		close(mgr.agentCh)
		tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
		msg := tab.(tui.RefreshableTab).Refresh()()
		_, cmd := tab.Update(msg)
		_ = execCmdMsgs(cmd)
		if mgr.hasCall("scan:/net/connman/iwd/0/1") {
			t.Fatalf("did not expect scan when already scanning, got %v", mgr.callList())
		}
	})
}

func TestConnectingStatusRenderedAndCleared(t *testing.T) {
	t.Parallel()

	dev := sampleStationDevice()
	dev.Station.ConnectedNetworkPath = ""
	dev.Station.ConnectedNetworkName = ""
	dev.Station.KnownNetworks = []domain.WifiNetwork{
		{Path: "/net/home", Name: "Home", Type: domain.WifiNetworkPSK, SignalStrength: -5500, Known: &domain.WifiKnownNetwork{Path: "/known/home", Name: "Home"}},
	}
	dev.Station.NewNetworks = []domain.WifiNetwork{
		{Path: "/net/cafe", Name: "Cafe", Type: domain.WifiNetworkPSK, SignalStrength: -7000},
	}
	mgr := newFakeWifiManager(dev)
	close(mgr.agentCh)
	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
	loadTab(t, tab)

	// Start connecting to a new network.
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Known -> New (Cafe)
	_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected connect command")
	}
	view := tab.View(100, 30)
	if !strings.Contains(view, "Cafe |") || !strings.Contains(view, "connecting…") {
		t.Fatalf("expected connecting indicator on New network row, got:\n%s", view)
	}

	// Failure clears connecting state, emits error notification, and triggers a refresh.
	mgr.mu.Lock()
	mgr.actionErr = errors.New("connection failed")
	mgr.mu.Unlock()
	listBefore := mgr.getListCalls()
	var sawError bool
	for _, m := range execCmdMsgs(cmd) {
		if nm, ok := m.(tui.NotificationMsg); ok && nm.Notification.Kind == tui.NotificationError {
			sawError = true
		}
		_, follow := tab.Update(m)
		for _, fm := range execCmdMsgs(follow) {
			if nm, ok := fm.(tui.NotificationMsg); ok && nm.Notification.Kind == tui.NotificationError {
				sawError = true
			}
			_, _ = tab.Update(fm)
		}
	}
	if !sawError {
		t.Fatal("expected error notification on connect failure")
	}
	if mgr.getListCalls() <= listBefore {
		t.Fatal("expected connect error to trigger a refresh")
	}
	view = tab.View(100, 30)
	if strings.Contains(view, "connecting…") {
		t.Fatalf("expected connecting indicator cleared on failure, got:\n%s", view)
	}

	// Start connecting to a known network.
	mgr.mu.Lock()
	mgr.actionErr = nil
	mgr.mu.Unlock()
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // New -> Known (Home)
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	view = tab.View(100, 30)
	if !strings.Contains(view, "|  Home") || strings.Contains(view, "(connecting…)") {
		t.Fatalf("expected spinner without (connecting…) label on Known network row, got:\n%s", view)
	}

	// Success clears connecting state.
	for _, m := range execCmdMsgs(cmd) {
		_, follow := tab.Update(m)
		for _, fm := range execCmdMsgs(follow) {
			_, _ = tab.Update(fm)
		}
	}
	view = tab.View(100, 30)
	if strings.Contains(view, "|  Home") {
		t.Fatalf("expected connecting spinner cleared on success, got:\n%s", view)
	}
}
