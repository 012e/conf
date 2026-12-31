package bluetooth_test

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

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
	"conf/internal/tui/tabs/bluetooth"
)

type fakeBasicBluetooth struct {
	status    domain.BluetoothStatus
	statusErr error
	setErr    error
	modes     []string
}

func (f *fakeBasicBluetooth) Status() (domain.BluetoothStatus, error) {
	if f.statusErr != nil {
		return domain.BluetoothStatus{}, f.statusErr
	}
	return f.status, nil
}

func (f *fakeBasicBluetooth) SetPower(mode string) (domain.BluetoothStatus, error) {
	f.modes = append(f.modes, mode)
	if f.setErr != nil {
		return domain.BluetoothStatus{}, f.setErr
	}
	if mode == "toggle" {
		f.status.Powered = !f.status.Powered
	} else {
		f.status.Powered = mode == "on"
	}
	return f.status, nil
}

type fakeBluetoothManager struct {
	mu sync.Mutex

	adapters      []domain.BluetoothAdapter
	listErr       error
	actionErr     error
	pairErr       error
	trustErr      error
	connectErr    error
	disconnectErr error
	unpairErr     error
	closeErr      error
	closeCalls    int

	agentCh     chan domain.BluetoothAuthRequest
	agentStarts int
	agentStops  int

	calls []string
}

func newFakeManager(adapters []domain.BluetoothAdapter) *fakeBluetoothManager {
	return &fakeBluetoothManager{
		adapters: cloneAdapters(adapters),
		agentCh:  make(chan domain.BluetoothAuthRequest, 4),
	}
}

func (f *fakeBluetoothManager) setAdapters(adapters []domain.BluetoothAdapter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adapters = cloneAdapters(adapters)
}

func (f *fakeBluetoothManager) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeBluetoothManager) getCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeBluetoothManager) Status() (domain.BluetoothStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.adapters) == 0 {
		return domain.BluetoothStatus{Backend: "fake"}, nil
	}
	a := f.adapters[0]
	return domain.BluetoothStatus{
		Backend:    "fake",
		Controller: a.Address,
		Name:       a.Alias,
		Powered:    a.Powered,
	}, nil
}

func (f *fakeBluetoothManager) SetPower(mode string) (domain.BluetoothStatus, error) {
	f.record("set-power:" + mode)
	return f.Status()
}

func (f *fakeBluetoothManager) ListAdapters(context.Context) ([]domain.BluetoothAdapter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	return cloneAdapters(f.adapters), nil
}

func (f *fakeBluetoothManager) SetAdapterPower(_ context.Context, adapter string, on bool) error {
	f.record(boolCall("adapter-power", adapter, on))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	for i := range f.adapters {
		if f.adapters[i].Name == adapter {
			f.adapters[i].Powered = on
		}
	}
	return nil
}

func (f *fakeBluetoothManager) SetAdapterPairable(_ context.Context, adapter string, on bool) error {
	f.record(boolCall("adapter-pairable", adapter, on))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	for i := range f.adapters {
		if f.adapters[i].Name == adapter {
			f.adapters[i].Pairable = on
		}
	}
	return nil
}

func (f *fakeBluetoothManager) SetAdapterDiscoverable(_ context.Context, adapter string, on bool) error {
	f.record(boolCall("adapter-discoverable", adapter, on))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	for i := range f.adapters {
		if f.adapters[i].Name == adapter {
			f.adapters[i].Discoverable = on
		}
	}
	return nil
}

func (f *fakeBluetoothManager) StartDiscovery(_ context.Context, adapter string) error {
	f.record("start-discovery:" + adapter)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	for i := range f.adapters {
		if f.adapters[i].Name == adapter {
			f.adapters[i].Discovering = true
		}
	}
	return nil
}

func (f *fakeBluetoothManager) StopDiscovery(_ context.Context, adapter string) error {
	f.record("stop-discovery:" + adapter)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	for i := range f.adapters {
		if f.adapters[i].Name == adapter {
			f.adapters[i].Discovering = false
		}
	}
	return nil
}

func (f *fakeBluetoothManager) ConnectDevice(_ context.Context, adapter, address string) error {
	f.record("connect:" + adapter + ":" + address)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connectErr != nil {
		return f.connectErr
	}
	if f.actionErr != nil {
		return f.actionErr
	}
	f.updateDevice(adapter, address, func(d *domain.BluetoothDevice) { d.Connected = true })
	return nil
}

func (f *fakeBluetoothManager) DisconnectDevice(_ context.Context, adapter, address string) error {
	f.record("disconnect:" + adapter + ":" + address)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disconnectErr != nil {
		return f.disconnectErr
	}
	if f.actionErr != nil {
		return f.actionErr
	}
	f.updateDevice(adapter, address, func(d *domain.BluetoothDevice) { d.Connected = false })
	return nil
}

func (f *fakeBluetoothManager) PairDevice(_ context.Context, adapter, address string) error {
	f.record("pair:" + adapter + ":" + address)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pairErr != nil {
		return f.pairErr
	}
	f.updateDevice(adapter, address, func(d *domain.BluetoothDevice) { d.Paired = true })
	return nil
}

func (f *fakeBluetoothManager) RemoveDevice(_ context.Context, adapter, address string) error {
	f.record("remove:" + adapter + ":" + address)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unpairErr != nil {
		return f.unpairErr
	}
	if f.actionErr != nil {
		return f.actionErr
	}
	for i := range f.adapters {
		if f.adapters[i].Name != adapter {
			continue
		}
		var next []domain.BluetoothDevice
		for _, d := range f.adapters[i].Devices {
			if d.Address != address {
				next = append(next, d)
			}
		}
		f.adapters[i].Devices = next
	}
	return nil
}

func (f *fakeBluetoothManager) SetDeviceTrusted(_ context.Context, adapter, address string, trusted bool) error {
	f.record(boolCall("trust:"+adapter, address, trusted))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.trustErr != nil {
		return f.trustErr
	}
	if f.actionErr != nil {
		return f.actionErr
	}
	f.updateDevice(adapter, address, func(d *domain.BluetoothDevice) { d.Trusted = trusted })
	return nil
}

func (f *fakeBluetoothManager) SetDeviceAlias(_ context.Context, adapter, address, alias string) error {
	f.record("alias:" + adapter + ":" + address + ":" + alias)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.updateDevice(adapter, address, func(d *domain.BluetoothDevice) { d.Alias = alias })
	return nil
}

func (f *fakeBluetoothManager) StartAgent(context.Context) (<-chan domain.BluetoothAuthRequest, func(), error) {
	f.mu.Lock()
	f.agentStarts++
	ch := f.agentCh
	f.mu.Unlock()
	stop := func() {
		f.mu.Lock()
		f.agentStops++
		f.mu.Unlock()
	}
	return ch, stop, nil
}

func (f *fakeBluetoothManager) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCalls++
	return f.closeErr
}

func (f *fakeBluetoothManager) updateDevice(adapter, address string, fn func(*domain.BluetoothDevice)) {
	for i := range f.adapters {
		if f.adapters[i].Name != adapter {
			continue
		}
		for j := range f.adapters[i].Devices {
			if f.adapters[i].Devices[j].Address == address {
				fn(&f.adapters[i].Devices[j])
			}
		}
	}
}

func boolCall(op, target string, val bool) string {
	s := "off"
	if val {
		s = "on"
	}
	return op + ":" + target + ":" + s
}

func cloneAdapters(src []domain.BluetoothAdapter) []domain.BluetoothAdapter {
	if src == nil {
		return nil
	}
	out := make([]domain.BluetoothAdapter, len(src))
	for i, a := range src {
		a.Devices = append([]domain.BluetoothDevice(nil), a.Devices...)
		out[i] = a
	}
	return out
}

func defaultAdapters() []domain.BluetoothAdapter {
	return []domain.BluetoothAdapter{
		{
			Name:         "hci0",
			Address:      "00:11:22:33:44:55",
			Alias:        "Laptop BT",
			Powered:      true,
			Pairable:     true,
			Discoverable: false,
			Discovering:  false,
			Devices: []domain.BluetoothDevice{
				{
					Address:           "BB:BB:BB:BB:BB:BB",
					Alias:             "Headphones",
					Icon:              "audio-headphones",
					Paired:            true,
					Trusted:           true,
					Connected:         false,
					BatteryPercentage: new(85),
				},
				{
					Address:   "AA:AA:AA:AA:AA:AA",
					Alias:     "Mouse",
					Icon:      "input-mouse",
					Paired:    true,
					Trusted:   false,
					Connected: true,
				},
				{
					Address: "FF:FF:FF:FF:FF:FF",
					Alias:   "FF:FF:FF:FF:FF:FF",
					Paired:  false,
				},
				{
					Address: "CC:CC:CC:CC:CC:CC",
					Alias:   "Zebra Speaker",
					Icon:    "audio-card",
					Paired:  false,
				},
				{
					Address: "DD:DD:DD:DD:DD:DD",
					Alias:   "Alpha Keyboard",
					Icon:    "input-keyboard",
					Paired:  false,
				},
				{
					Address: "EE:EE:EE:EE:EE:EE",
					Alias:   "EE:EE:EE:EE:EE:EE",
					Paired:  false,
				},
			},
		},
	}
}

func makeBluetoothReg(b domain.Bluetooth, probeErr bool) *registry.Registry[domain.Bluetooth] {
	reg := registry.New[domain.Bluetooth](domain.DomainBluetooth)
	reg.Register(registry.Factory[domain.Bluetooth]{
		Name:     "fake-bt",
		Priority: 10,
		Probe: func() registry.ProbeResult {
			if probeErr {
				return registry.Fail("probe failed")
			}
			return registry.OK("ok")
		},
		New: func() (domain.Bluetooth, error) {
			return b, nil
		},
	})
	return reg
}

func collectMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, collectMsgs(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

// pumpCmd executes non-blocking commands recursively. It must only be called
// after loadTab has performed the initial load (so applyLoaded will not emit a
// blocking waitAuthRequestCmd).
func pumpCmd(tab tui.Tab, cmd tea.Cmd) []tea.Msg {
	var seen []tea.Msg
	for _, msg := range collectMsgs(cmd) {
		seen = append(seen, msg)
		_, next := tab.Update(msg)
		if next != nil {
			seen = append(seen, pumpCmd(tab, next)...)
		}
	}
	return seen
}

func loadTab(t *testing.T, tab tui.Tab) {
	t.Helper()
	cmd := tab.(tui.RefreshableTab).Refresh()
	if cmd == nil {
		return
	}
	// Apply initial loadedMsg without executing the returned waitAuthRequestCmd,
	// which would block waiting on the fake agent channel.
	tab.Update(cmd())
}

func newTestTabWithPalette(t *testing.T, b domain.Bluetooth, p term.Palette, rfkillDir string) tui.Tab {
	t.Helper()
	if rfkillDir == "" {
		rfkillDir = t.TempDir()
	}
	env := &cli.Env{}
	if b != nil {
		env.Bluetooth = makeBluetoothReg(b, false)
	}
	tab := bluetooth.NewForTest(env, p, rfkillDir)
	t.Cleanup(func() {
		if closer, ok := tab.(tui.CloserTab); ok {
			_ = closer.Close()
		}
	})
	tab.(tui.FocusableTab).SetFocused(true)
	loadTab(t, tab)
	return tab
}

func newTestTab(t *testing.T, b domain.Bluetooth, rfkillDir string) tui.Tab {
	t.Helper()
	return newTestTabWithPalette(t, b, term.Plain(), rfkillDir)
}

func writeRFKill(t *testing.T, state string) string {
	t.Helper()
	dir := t.TempDir()
	dev := filepath.Join(dir, "rfkill0")
	if err := os.MkdirAll(dev, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "type"), []byte("bluetooth\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "state"), []byte(state+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func keyRune(r rune) tea.KeyPressMsg {
	if r == ' ' {
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keyType(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func keyShiftTab() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
}

func typeString(tab tui.Tab, s string) {
	for _, r := range s {
		tab.Update(keyRune(r))
	}
}

func findViewText(view, substr string) (col, row int, ok bool) {
	for i, line := range strings.Split(view, "\n") {
		plain := ansi.Strip(line)
		if idx := strings.Index(plain, substr); idx >= 0 {
			return idx, i, true
		}
	}
	return 0, 0, false
}

func findNotification(msgs []tea.Msg) (tui.Notification, bool) {
	var found tui.Notification
	var ok bool
	for _, m := range msgs {
		if nm, isNotif := m.(tui.NotificationMsg); isNotif {
			found = nm.Notification
			ok = true
		}
	}
	return found, ok
}

func hasMutated(msgs []tea.Msg, action string) bool {
	for _, m := range msgs {
		if mm, ok := m.(tui.MutatedMsg); ok && mm.Action == action {
			return true
		}
	}
	return false
}

func TestIdentityAndStates(t *testing.T) {
	t.Parallel()
	t.Run("unavailable", func(t *testing.T) {
		t.Parallel()
		tab := newTestTab(t, nil, "")
		if tab.ID() != "bluetooth" || tab.Title() != "Bluetooth" {
			t.Fatalf("unexpected id=%q title=%q", tab.ID(), tab.Title())
		}
		if view := tab.View(80, 24); !strings.Contains(view, "unavailable") {
			t.Fatalf("expected unavailable message, got:\n%s", view)
		}
	})

	t.Run("load error", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(nil)
		mgr.listErr = errors.New("dbus unavailable")
		tab := newTestTab(t, mgr, "")
		if view := tab.View(80, 24); !strings.Contains(view, "dbus unavailable") {
			t.Fatalf("expected error message, got:\n%s", view)
		}
	})

	t.Run("degraded basic backend", func(t *testing.T) {
		t.Parallel()
		basic := &fakeBasicBluetooth{
			status: domain.BluetoothStatus{Backend: "rfkill", Name: "hci0", Powered: false},
		}
		tab := newTestTab(t, basic, "")
		view := tab.View(80, 24)
		if !strings.Contains(view, "Off") {
			t.Fatalf("expected Off status, got:\n%s", view)
		}
		_, cmd := tab.Update(keyRune('o'))
		pumpCmd(tab, cmd)
		if len(basic.modes) != 1 || basic.modes[0] != "toggle" {
			t.Fatalf("expected SetPower(toggle), got %v", basic.modes)
		}
	})
}

func TestRFKillBanners(t *testing.T) {
	t.Parallel()
	t.Run("soft blocked", func(t *testing.T) {
		t.Parallel()
		dir := writeRFKill(t, "0")
		tab := newTestTab(t, newFakeManager(defaultAdapters()), dir)
		view := tab.View(100, 30)
		if !strings.Contains(view, "Bluetooth is soft-blocked — run: sudo rfkill unblock bluetooth") {
			t.Fatalf("expected soft-block banner, got:\n%s", view)
		}
	})

	t.Run("hard blocked", func(t *testing.T) {
		t.Parallel()
		dir := writeRFKill(t, "2")
		tab := newTestTab(t, newFakeManager(defaultAdapters()), dir)
		view := tab.View(100, 30)
		if !strings.Contains(view, "Bluetooth is hard-blocked") {
			t.Fatalf("expected hard-block banner, got:\n%s", view)
		}
	})

	t.Run("unblocked", func(t *testing.T) {
		t.Parallel()
		dir := writeRFKill(t, "1")
		tab := newTestTab(t, newFakeManager(defaultAdapters()), dir)
		view := tab.View(100, 30)
		if strings.Contains(view, "blocked") {
			t.Fatalf("unexpected block banner:\n%s", view)
		}
	})
}

func TestEmptyAdapterAndHotplug(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(nil)
	tab := newTestTab(t, mgr, "")
	modal := tab.(tui.ModalTab)

	view := tab.View(100, 24)
	if !strings.Contains(view, "No Bluetooth adapters found. Automatically refreshing when an adapter is detected…") {
		t.Fatalf("expected empty adapter message, got:\n%s", view)
	}
	tab.Update(keyType(tea.KeyTab))
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected tab to stay on Paired with no adapters, got %q", tab.ShortHelp())
	}
	tab.Update(keyRune('a'))
	if strings.Contains(tab.View(100, 24), "Advanced") || !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected Advanced hidden when pressing a with no adapters")
	}

	// Simulate hotplug.
	mgr.setAdapters(defaultAdapters())
	pumpCmd(tab, tab.(tui.RefreshableTab).Refresh())
	view = tab.View(100, 24)
	if !strings.Contains(view, "Paired Devices") || !strings.Contains(view, "Mouse") || !strings.Contains(view, "Advanced [+]") {
		t.Fatalf("expected hotplugged paired devices and collapsed Advanced header, got:\n%s", view)
	}
	if strings.Contains(view, "Adapter") || strings.Contains(view, "hci0") {
		t.Fatalf("unexpected adapter section or name in view:\n%s", view)
	}

	tab.Update(keyType(tea.KeyTab))
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected collapsed Advanced focused on tab, got %q", tab.ShortHelp())
	}
	if collapsedView := tab.View(100, 24); strings.Contains(collapsedView, "hci0") {
		t.Fatalf("unexpected adapter details while Advanced collapsed:\n%s", collapsedView)
	}

	tab.Update(keyType(tea.KeyEnter))
	if !strings.Contains(tab.ShortHelp(), "enter collapse") || modal.CapturesKeys() {
		t.Fatalf("expected inline advanced section expanded after hotplug, help=%q captures=%v",
			tab.ShortHelp(), modal.CapturesKeys())
	}
	advView := tab.View(100, 24)
	for _, want := range []string{"Paired Devices", "Advanced [-]", "Adapters", "hci0"} {
		if !strings.Contains(advView, want) {
			t.Fatalf("expected %q in view with Advanced section open, got:\n%s", want, advView)
		}
	}
	if strings.Contains(advView, "Advanced — Adapters") {
		t.Fatalf("unexpected combined 'Advanced — Adapters' header in view:\n%s", advView)
	}
}

func TestSectionCyclingAndScanToggle(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(defaultAdapters())
	tab := newTestTab(t, mgr, "")

	// Not scanning (with adapters): Paired <-> Advanced.
	help := tab.ShortHelp()
	if !strings.Contains(help, "tab section") || !strings.Contains(help, "enter connect") {
		t.Fatalf("expected initial Paired ShortHelp with 'tab section', got %q", help)
	}
	for _, unwanted := range []string{"a advanced", "a hide advanced", "R refresh"} {
		if strings.Contains(help, unwanted) {
			t.Fatalf("unexpected %q in ShortHelp: %q", unwanted, help)
		}
	}
	tab.Update(keyType(tea.KeyTab))
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected Advanced when not scanning, got %q", tab.ShortHelp())
	}
	tab.Update(keyType(tea.KeyTab))
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected wrap back to Paired, got %q", tab.ShortHelp())
	}
	tab.Update(keyShiftTab())
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected shift+tab to wrap to Advanced, got %q", tab.ShortHelp())
	}
	tab.Update(keyRune('l'))
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected l to wrap from Advanced to Paired, got %q", tab.ShortHelp())
	}
	tab.Update(keyRune('h'))
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected h to wrap from Paired to Advanced, got %q", tab.ShortHelp())
	}
	tab.Update(keyRune('l'))

	// Start scanning: Paired -> Discovered -> Advanced -> Paired.
	_, cmd := tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !strings.Contains(tab.ShortHelp(), "s stop scan") {
		t.Fatalf("expected scanning ShortHelp, got %q", tab.ShortHelp())
	}
	tab.Update(keyRune('l')) // Paired -> Discovered
	if !strings.Contains(tab.ShortHelp(), "enter pair") {
		t.Fatalf("expected Discovered while scanning, got %q", tab.ShortHelp())
	}
	tab.Update(keyType(tea.KeyTab)) // Discovered -> Advanced
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected Advanced after Discovered while scanning, got %q", tab.ShortHelp())
	}
	tab.Update(keyType(tea.KeyTab)) // Advanced -> Paired
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected wrap to Paired while scanning, got %q", tab.ShortHelp())
	}
	tab.Update(keyRune('h')) // Paired -> Advanced
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected h to wrap to Advanced, got %q", tab.ShortHelp())
	}
	tab.Update(keyShiftTab()) // Advanced -> Discovered
	if !strings.Contains(tab.ShortHelp(), "enter pair") {
		t.Fatalf("expected shift+tab to reach Discovered, got %q", tab.ShortHelp())
	}
	tab.Update(keyShiftTab()) // Discovered -> Paired
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected shift+tab to return to Paired, got %q", tab.ShortHelp())
	}
	tab.Update(keyType(tea.KeyTab)) // Paired -> Discovered

	// Stop scanning while focused on Discovered -> auto-switches to Paired.
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected fallback to Paired when scan stops, got %q", tab.ShortHelp())
	}
}

func TestPairedDeviceActions(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(defaultAdapters())
	tab := newTestTab(t, mgr, "")
	modal := tab.(tui.ModalTab)

	if help := tab.ShortHelp(); strings.Contains(help, "f fav") {
		t.Fatalf("unexpected 'f fav' in ShortHelp: %q", help)
	}

	// Default sorting: AA (Mouse, connected, untrusted) then BB (Headphones, disconnected, trusted).
	view := tab.View(100, 30)
	mouseIdx := strings.Index(view, "Mouse")
	hpIdx := strings.Index(view, "Headphones")
	if mouseIdx < 0 || hpIdx < 0 || mouseIdx >= hpIdx {
		t.Fatalf("expected Mouse before Headphones in:\n%s", view)
	}

	// Toggle connect (Mouse is connected -> disconnect).
	_, cmd := tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if !slices.Contains(mgr.getCalls(), "disconnect:hci0:AA:AA:AA:AA:AA:AA") {
		t.Fatalf("expected Mouse disconnect call, got %v", mgr.getCalls())
	}

	// Toggle trust (Mouse is untrusted -> trust).
	_, cmd = tab.Update(keyRune('t'))
	pumpCmd(tab, cmd)
	if !slices.Contains(mgr.getCalls(), "trust:hci0:AA:AA:AA:AA:AA:AA:on") {
		t.Fatalf("expected Mouse trust call, got %v", mgr.getCalls())
	}

	// Select Headphones (index 1).
	tab.Update(keyRune('j'))

	// Rename modal: open, edit, save.
	tab.Update(keyRune('e'))
	if !modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys in alias modal")
	}
	for range len("Headphones") {
		tab.Update(keyType(tea.KeyBackspace))
	}
	typeString(tab, "Sony")
	_, cmd = tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys false after rename")
	}
	if !slices.Contains(mgr.getCalls(), "alias:hci0:BB:BB:BB:BB:BB:BB:Sony") {
		t.Fatalf("expected rename call for Sony, got %v", mgr.getCalls())
	}
	if !strings.Contains(tab.View(100, 30), "Sony") {
		t.Fatalf("expected renamed alias Sony in view:\n%s", tab.View(100, 30))
	}

	// Unpair confirm: default No, cancel, reopen, confirm Yes.
	tab.Update(keyRune('u'))
	if !modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys in unpair confirm modal")
	}
	tab.Update(keyType(tea.KeyEnter)) // cancels because default is No
	if slices.Contains(mgr.getCalls(), "remove:hci0:BB:BB:BB:BB:BB:BB") {
		t.Fatalf("expected device not removed on default No, got %v", mgr.getCalls())
	}
	tab.Update(keyRune('u'))
	tab.Update(keyRune('l')) // toggle to Yes
	_, cmd = tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if !slices.Contains(mgr.getCalls(), "remove:hci0:BB:BB:BB:BB:BB:BB") {
		t.Fatalf("expected remove call after confirming Yes, got %v", mgr.getCalls())
	}
	if strings.Contains(tab.View(100, 30), "Sony") {
		t.Fatalf("expected Sony removed from view:\n%s", tab.View(100, 30))
	}
}

func TestDiscoveredSortingAndPairWorkflow(t *testing.T) {
	t.Parallel()
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")
	modal := tab.(tui.ModalTab)

	// Discovered sorting: named first (Alpha Keyboard, Zebra Speaker), then MAC aliases (EE, FF).
	view := tab.View(100, 30)
	order := []string{
		"Alpha Keyboard",
		"Zebra Speaker",
		"EE:EE:EE:EE:EE:EE",
		"FF:FF:FF:FF:FF:FF",
	}
	prev := -1
	for _, label := range order {
		idx := strings.Index(view, label)
		if idx < 0 {
			t.Fatalf("expected %q in view:\n%s", label, view)
		}
		if idx <= prev {
			t.Fatalf("expected %q after previous item in view:\n%s", label, view)
		}
		prev = idx
	}

	// Move to Discovered section and initiate pair via Enter.
	tab.Update(keyType(tea.KeyTab))
	if !strings.Contains(tab.ShortHelp(), "enter pair") {
		t.Fatalf("expected Discovered section focused, got %q", tab.ShortHelp())
	}
	_, cmd := tab.Update(keyType(tea.KeyEnter))

	// Deliver a display passkey modal while pair is in flight.
	tab.Update(bluetooth.AuthRequestMsg(domain.BluetoothAuthRequest{
		Kind:    domain.BluetoothAuthDisplayPasskey,
		Device:  "DD:DD:DD:DD:DD:DD",
		Passkey: 1234,
		Entered: 2,
	}))
	if !modal.CapturesKeys() {
		t.Fatalf("expected display passkey modal open")
	}

	// Complete the in-flight pair command.
	msgs := pumpCmd(tab, cmd)
	if modal.CapturesKeys() {
		t.Fatalf("expected display passkey modal auto-dismissed on pair completion")
	}
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected focus moved to Paired after pair, got %q", tab.ShortHelp())
	}

	calls := mgr.getCalls()
	for _, want := range []string{
		"pair:hci0:DD:DD:DD:DD:DD:DD",
		"trust:hci0:DD:DD:DD:DD:DD:DD:on",
		"connect:hci0:DD:DD:DD:DD:DD:DD",
	} {
		if !slices.Contains(calls, want) {
			t.Fatalf("expected %q in calls %v", want, calls)
		}
	}
	if !hasMutated(msgs, "pair") {
		t.Errorf("expected MutatedMsg for pair, got %v", msgs)
	}
}

func TestConnectErrorWorkflow(t *testing.T) {
	t.Parallel()

	t.Run("paired connect error", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		mgr.connectErr = errors.New("br-connection-page-timeout")
		tab := newTestTab(t, mgr, "")

		// Select Headphones (index 1, disconnected).
		tab.Update(keyRune('j'))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		msgs := pumpCmd(tab, cmd)

		notif, ok := findNotification(msgs)
		if !ok || notif.Kind != tui.NotificationError {
			t.Fatalf("expected NotificationError, got ok=%v %+v", ok, notif)
		}
		if !strings.Contains(notif.Text, "Headphones") || !strings.Contains(notif.Text, "didn't respond") {
			t.Fatalf("expected alias and error class in notification, got %q", notif.Text)
		}
	})

	t.Run("post-pair trust failure", func(t *testing.T) {
		t.Parallel()
		adapters := defaultAdapters()
		adapters[0].Discovering = true
		mgr := newFakeManager(adapters)
		mgr.trustErr = errors.New("trust denied")
		tab := newTestTab(t, mgr, "")

		tab.Update(keyType(tea.KeyTab))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		msgs := pumpCmd(tab, cmd)

		notif, ok := findNotification(msgs)
		if !ok || notif.Kind != tui.NotificationError {
			t.Fatalf("expected NotificationError, got ok=%v %+v", ok, notif)
		}
		if !strings.Contains(notif.Text, "Alpha Keyboard") || !strings.Contains(notif.Text, "trusted") {
			t.Fatalf("expected device alias and trust error in notification, got %q", notif.Text)
		}
		calls := mgr.getCalls()
		if !slices.Contains(calls, "pair:hci0:DD:DD:DD:DD:DD:DD") || !slices.Contains(calls, "trust:hci0:DD:DD:DD:DD:DD:DD:on") {
			t.Fatalf("expected pair and trust calls, got %v", calls)
		}
		if slices.Contains(calls, "connect:hci0:DD:DD:DD:DD:DD:DD") {
			t.Fatalf("expected connect skipped after trust error, got %v", calls)
		}
		if !hasMutated(msgs, "pair") {
			t.Fatalf("expected MutatedMsg for pair, got %v", msgs)
		}
		if !strings.Contains(tab.ShortHelp(), "enter connect") {
			t.Fatalf("expected focus moved to Paired, got %q", tab.ShortHelp())
		}
	})

	t.Run("post-pair connect failure", func(t *testing.T) {
		t.Parallel()
		adapters := defaultAdapters()
		adapters[0].Discovering = true
		mgr := newFakeManager(adapters)
		mgr.connectErr = errors.New("br-connection-page-timeout")
		tab := newTestTab(t, mgr, "")

		tab.Update(keyType(tea.KeyTab))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		msgs := pumpCmd(tab, cmd)

		notif, ok := findNotification(msgs)
		if !ok || notif.Kind != tui.NotificationError {
			t.Fatalf("expected NotificationError, got ok=%v %+v", ok, notif)
		}
		if !strings.Contains(notif.Text, "Alpha Keyboard") || !strings.Contains(notif.Text, "paired") || !strings.Contains(notif.Text, "connect") {
			t.Fatalf("expected paired connect error with alias, got %q", notif.Text)
		}
		if !hasMutated(msgs, "pair") {
			t.Fatalf("expected MutatedMsg for pair, got %v", msgs)
		}
		if !strings.Contains(tab.ShortHelp(), "enter connect") {
			t.Fatalf("expected focus moved to Paired, got %q", tab.ShortHelp())
		}
	})
}

func TestLoadingStatus(t *testing.T) {
	t.Parallel()

	assertNoNotification := func(t *testing.T, cmd tea.Cmd, label string) {
		t.Helper()
		for _, sub := range collectMsgs(cmd) {
			if nm, ok := sub.(tui.NotificationMsg); ok {
				t.Fatalf("%s: expected no NotificationMsg while loading, got %+v", label, nm)
			}
		}
	}

	t.Run("paired connect spinner duplicate guard and completion", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		// Select Headphones (index 1, disconnected).
		tab.Update(keyRune('j'))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		if cmd == nil {
			t.Fatalf("expected connect command after Enter")
		}

		viewBefore := tab.View(100, 30)
		if !strings.Contains(viewBefore, "Connecting") {
			t.Fatalf("expected loading 'Connecting' state in view:\n%s", viewBefore)
		}

		// Duplicate Enter while busy is ignored and produces no extra command/backend calls.
		_, dupCmd := tab.Update(keyType(tea.KeyEnter))
		if dupCmd != nil {
			t.Fatalf("expected nil cmd from duplicate Enter while busy")
		}
		if calls := mgr.getCalls(); len(calls) != 0 {
			t.Fatalf("expected 0 backend calls from duplicate Enter before cmd runs, got %v", calls)
		}

		// Spinner tick updates the rendered view without emitting a notification.
		_, tickCmd := tab.Update(bluetooth.SpinnerTickMsg())
		viewAfter := tab.View(100, 30)
		if viewAfter == viewBefore || !strings.Contains(viewAfter, "Connecting") {
			t.Fatalf("expected spinner tick to update loading view:\nbefore:\n%s\nafter:\n%s", viewBefore, viewAfter)
		}
		assertNoNotification(t, tickCmd, "spinner tick")

		// Completing the command clears busy state and emits NotificationSuccess.
		msgs := pumpCmd(tab, cmd)
		if view := tab.View(100, 30); strings.Contains(view, "Connecting") {
			t.Fatalf("expected inline 'Connecting' cleared after completion:\n%s", view)
		}
		notif, ok := findNotification(msgs)
		if !ok || notif.Kind != tui.NotificationSuccess || !strings.Contains(notif.Text, "Headphones") {
			t.Fatalf("unexpected final NotificationMsg: ok=%v %+v", ok, notif)
		}
		if calls := mgr.getCalls(); len(calls) != 1 {
			t.Fatalf("expected exactly 1 connect call, got %v", calls)
		}
	})

	t.Run("paired disconnect", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		_, cmd := tab.Update(keyType(tea.KeyEnter))
		if cmd == nil {
			t.Fatalf("expected disconnect command")
		}
		if view := tab.View(100, 30); !strings.Contains(view, "Disconnecting") {
			t.Fatalf("expected 'Disconnecting' in view:\n%s", view)
		}

		pumpCmd(tab, cmd)
		if view := tab.View(100, 30); strings.Contains(view, "Disconnecting") {
			t.Fatalf("expected 'Disconnecting' cleared after completion:\n%s", view)
		}
		if calls := mgr.getCalls(); len(calls) != 1 {
			t.Fatalf("expected 1 disconnect call, got %v", calls)
		}
	})

	t.Run("paired unpair", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		tab.Update(keyRune('u'))
		_, cmd := tab.Update(keyRune('y'))
		if cmd == nil {
			t.Fatalf("expected unpair command")
		}
		if view := tab.View(100, 30); !strings.Contains(view, "Unpairing") {
			t.Fatalf("expected 'Unpairing' in view:\n%s", view)
		}

		pumpCmd(tab, cmd)
		if view := tab.View(100, 30); strings.Contains(view, "Unpairing") {
			t.Fatalf("expected 'Unpairing' cleared after completion:\n%s", view)
		}
		if calls := mgr.getCalls(); len(calls) != 1 {
			t.Fatalf("expected 1 remove call, got %v", calls)
		}
	})

	t.Run("discovered pair", func(t *testing.T) {
		t.Parallel()
		adapters := defaultAdapters()
		adapters[0].Discovering = true
		mgr := newFakeManager(adapters)
		tab := newTestTab(t, mgr, "")

		tab.Update(keyType(tea.KeyTab))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		if cmd == nil {
			t.Fatalf("expected pair command")
		}
		if view := tab.View(100, 30); !strings.Contains(view, "Pairing") {
			t.Fatalf("expected 'Pairing' in view:\n%s", view)
		}

		pumpCmd(tab, cmd)
		if view := tab.View(100, 30); strings.Contains(view, "Pairing") {
			t.Fatalf("expected 'Pairing' cleared after completion:\n%s", view)
		}
	})

	t.Run("narrow viewport clamping with disconnecting", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		tab.Update(keyType(tea.KeyEnter))
		view := tab.View(50, 18)
		lines := strings.Split(view, "\n")
		if len(lines) > 18 {
			t.Fatalf("got %d lines, want <= 18", len(lines))
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > 50 {
				t.Errorf("line %d width %d > 50: %q", i, w, l)
			}
		}
	})
}

func TestCloseCleanupAndIdempotence(t *testing.T) {
	t.Parallel()
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")
	closer := tab.(tui.CloserTab)

	if err := closer.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	if mgr.agentStops != 1 {
		t.Errorf("expected 1 agent stop, got %d", mgr.agentStops)
	}
	if mgr.closeCalls != 1 {
		t.Errorf("expected 1 backend close, got %d", mgr.closeCalls)
	}
}

func TestMouseAndViewDimensions(t *testing.T) {
	t.Parallel()
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")
	tab.(tui.MouseOriginAware).SetContentOrigin(4, 2)

	// Render at both required sizes and verify clamping.
	for _, size := range []struct{ w, h int }{{50, 18}, {120, 35}} {
		view := tab.View(size.w, size.h)
		lines := strings.Split(view, "\n")
		if len(lines) > size.h {
			t.Errorf("%dx%d: got %d lines, want <= %d", size.w, size.h, len(lines), size.h)
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > size.w {
				t.Errorf("%dx%d line %d width %d > %d: %q", size.w, size.h, i, w, size.w, l)
			}
		}
	}

	// Verify battery column renders when battery info exists, headers are clean, and icon prefixes/Adapter section are absent.
	view := tab.View(120, 35)
	for _, want := range []string{"85%", "Name", "Trusted", "Connected"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in view:\n%s", want, view)
		}
	}
	for _, unwanted := range []string{"Adapter", "Fav", "[hp]", "[ms]", "[kb]", "[sp]", "[bt]"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("unexpected %q in view:\n%s", unwanted, view)
		}
	}

	// Left-click second paired device row ("Headphones").
	col, row, ok := findViewText(view, "Headphones")
	if !ok {
		t.Fatalf("expected Headphones row in view:\n%s", view)
	}
	tab.Update(tea.MouseClickMsg{
		X:      col + 4, // + contentOriginX
		Y:      row + 2, // + contentOriginY
		Button: tea.MouseLeft,
	})
	// Pressing Enter should now connect Headphones (not disconnect Mouse).
	_, cmd := tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if !slices.Contains(mgr.getCalls(), "connect:hci0:BB:BB:BB:BB:BB:BB") {
		t.Fatalf("expected click on Headphones to select it for connect, got %v", mgr.getCalls())
	}

	// Wheel down wraps from Headphones (index 1) to Mouse (index 0) -> Enter disconnects Mouse.
	tab.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	_, cmd = tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if !slices.Contains(mgr.getCalls(), "disconnect:hci0:AA:AA:AA:AA:AA:AA") {
		t.Fatalf("expected wheel down to select Mouse, got %v", mgr.getCalls())
	}
}

func TestFocusSelectionDimming(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, colorprofile.TrueColor)
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTabWithPalette(t, mgr, colorPal, "")
	focusable := tab.(tui.FocusableTab)

	// Expand Advanced via real keyboard navigation:
	// Paired -> Discovered -> Advanced (expand with Enter).
	tab.Update(keyType(tea.KeyTab))
	tab.Update(keyType(tea.KeyTab))
	tab.Update(keyType(tea.KeyEnter))

	// Compute padded names matching view.go for width 100 (defaultAdapters has battery column).
	const viewW = 100
	pairedNameW := max(viewW-4-9-16-7, 12)
	pairedCell := tui.PadRight(tui.Truncate("Mouse", pairedNameW-1), pairedNameW)
	discNameW := max(viewW-4-19, 12)
	discCell := tui.PadRight(tui.Truncate("Alpha Keyboard", discNameW-1), discNameW)
	discAddrCell := tui.PadRight(tui.Truncate("DD:DD:DD:DD:DD:DD", 18), 19)
	adapterCell := tui.PadRight(tui.Truncate("hci0", 9), 10)

	// 1. focused=true on Advanced: only Advanced [-] is AccentBold;
	// selected rows in Paired, Discovered, and Adapters use Dim.
	focusable.SetFocused(true)
	view := tab.View(viewW, 30)

	if !strings.Contains(view, colorPal.AccentBold("▸ Advanced [-]")) {
		t.Fatalf("expected AccentBold Advanced [-] header:\n%s", view)
	}
	for _, tc := range []struct {
		name string
		cell string
		want string
	}{
		{"paired", pairedCell, colorPal.Dim("▸ " + pairedCell)},
		{"discovered", discCell, colorPal.Dim("▸ ") + discAddrCell + colorPal.Dim(discCell)},
		{"adapter", adapterCell, colorPal.Dim("▸ " + adapterCell)},
	} {
		if !strings.Contains(view, tc.want) {
			t.Fatalf("advanced focused: expected dimmed %s row %q in:\n%s", tc.name, tc.want, view)
		}
		if strings.Contains(view, colorPal.Header(tc.cell)) {
			t.Fatalf("advanced focused: unexpected Header(%s) in:\n%s", tc.name, view)
		}
		if strings.Contains(view, colorPal.AccentBold(tc.cell)) {
			t.Fatalf("advanced focused: unexpected AccentBold(%s) in:\n%s", tc.name, view)
		}
	}

	// 2. focused=true on Paired (Advanced -> Adapters -> Paired):
	// Paired Devices header and selected paired device are AccentBold,
	// while inactive Adapters selected row uses Dim.
	tab.Update(keyType(tea.KeyTab))
	tab.Update(keyType(tea.KeyTab))
	view = tab.View(viewW, 30)
	if !strings.Contains(view, colorPal.AccentBold("▸ Paired Devices")) {
		t.Fatalf("paired focused: expected AccentBold Paired Devices header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.AccentBold("▸ "+pairedCell)) {
		t.Fatalf("paired focused: expected AccentBold paired row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+adapterCell)) {
		t.Fatalf("paired focused: expected dimmed adapter row:\n%s", view)
	}

	// 3. focused=false (sidebar active): active section header and all selected rows use Dim,
	// with no AccentBold or Header on any selection.
	focusable.SetFocused(false)
	view = tab.View(viewW, 30)
	if !strings.Contains(view, colorPal.Dim("▸ Paired Devices")) {
		t.Fatalf("unfocused: expected Dim Paired Devices header:\n%s", view)
	}
	if strings.Contains(view, colorPal.AccentBold("▸ Paired Devices")) {
		t.Fatalf("unfocused: unexpected AccentBold Paired Devices header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+pairedCell)) {
		t.Fatalf("unfocused: expected dimmed paired row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ ")+discAddrCell+colorPal.Dim(discCell)) {
		t.Fatalf("unfocused: expected dimmed discovered row:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ "+adapterCell)) {
		t.Fatalf("unfocused: expected dimmed adapter row:\n%s", view)
	}
	for _, cell := range []string{pairedCell, discCell, adapterCell} {
		if strings.Contains(view, colorPal.Header(cell)) {
			t.Fatalf("unfocused: unexpected Header(%q) in:\n%s", cell, view)
		}
		if strings.Contains(view, colorPal.AccentBold(cell)) {
			t.Fatalf("unfocused: unexpected AccentBold(%q) in:\n%s", cell, view)
		}
	}
}
