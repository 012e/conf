package bluetooth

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

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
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

	adapters   []domain.BluetoothAdapter
	listErr    error
	actionErr  error
	pairErr    error
	closeErr   error
	closeCalls int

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

// pumpCmd executes non-blocking commands recursively, skipping waitAuthRequestCmd
// and tick commands (which have infinite/blocking semantics).
func pumpCmd(tab *Tab, cmd tea.Cmd) []tea.Msg {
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

func newTestTab(t *testing.T, b domain.Bluetooth, rfkillDir string) *Tab {
	t.Helper()
	if rfkillDir == "" {
		rfkillDir = t.TempDir()
	}
	env := &cli.Env{}
	if b != nil {
		env.Bluetooth = makeBluetoothReg(b, false)
	}
	tab := newTabWithOptions(env, term.Plain(), tabOptions{
		rfkillDir:       rfkillDir,
		refreshInterval: -1, // disable background ticks in unit tests
		spinnerInterval: -1,
	})
	tab.SetFocused(true)
	// Load initial state synchronously without blocking on agent channel.
	msg := tab.loadCmd()()
	tab.Update(msg)
	return tab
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

func keyRune(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func keyType(kt tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: kt}
}

func typeString(tab *Tab, s string) {
	for _, r := range s {
		tab.Update(keyRune(r))
	}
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
	view := tab.View(100, 24)
	if !strings.Contains(view, "No Bluetooth adapters found. Automatically refreshing when an adapter is detected…") {
		t.Fatalf("expected empty adapter message, got:\n%s", view)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected tab to stay on sectionPaired with no adapters, got %d", tab.section)
	}
	tab.Update(keyRune('a'))
	if tab.showAdvanced || tab.section != sectionPaired {
		t.Fatalf("expected showAdvanced=false and sectionPaired when pressing a with no adapters, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}

	// Simulate hotplug.
	mgr.mu.Lock()
	mgr.adapters = defaultAdapters()
	mgr.mu.Unlock()
	pumpCmd(tab, tab.Refresh())
	view = tab.View(100, 24)
	if !strings.Contains(view, "Paired Devices") || !strings.Contains(view, "Mouse") || !strings.Contains(view, "Advanced [+]") {
		t.Fatalf("expected hotplugged paired devices and collapsed Advanced header, got:\n%s", view)
	}
	if strings.Contains(view, "Adapter") || strings.Contains(view, "hci0") {
		t.Fatalf("unexpected adapter section or name in view:\n%s", view)
	}

	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvanced || tab.showAdvanced {
		t.Fatalf("expected collapsed Advanced section focused on tab, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	if collapsedView := tab.View(100, 24); strings.Contains(collapsedView, "hci0") {
		t.Fatalf("unexpected adapter details while Advanced collapsed:\n%s", collapsedView)
	}

	tab.Update(keyType(tea.KeyEnter))
	if !tab.showAdvanced || tab.section != sectionAdvanced || tab.mode != modeNormal || tab.CapturesKeys() {
		t.Fatalf("expected inline advanced section expanded after hotplug, got showAdvanced=%v section=%d mode=%d captures=%v",
			tab.showAdvanced, tab.section, tab.mode, tab.CapturesKeys())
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
	if tab.section != sectionPaired {
		t.Fatalf("expected initial sectionPaired, got %d", tab.section)
	}
	help := tab.ShortHelp()
	if !strings.Contains(help, "tab section") {
		t.Fatalf("expected 'tab section' in ShortHelp with adapters present, got %q", help)
	}
	for _, unwanted := range []string{"a advanced", "a hide advanced", "R refresh"} {
		if strings.Contains(help, unwanted) {
			t.Fatalf("unexpected %q in ShortHelp: %q", unwanted, help)
		}
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvanced {
		t.Fatalf("expected tab to reach sectionAdvanced when not scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected tab to wrap back to sectionPaired, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyShiftTab))
	if tab.section != sectionAdvanced {
		t.Fatalf("expected shift+tab to wrap to sectionAdvanced, got %d", tab.section)
	}
	tab.Update(keyRune('l'))
	if tab.section != sectionPaired {
		t.Fatalf("expected l to wrap from Advanced to Paired, got %d", tab.section)
	}
	tab.Update(keyRune('h'))
	if tab.section != sectionAdvanced {
		t.Fatalf("expected h to wrap from Paired to Advanced, got %d", tab.section)
	}
	tab.Update(keyRune('l'))

	// Start scanning: Paired -> Discovered -> Advanced -> Paired.
	_, cmd := tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !tab.isScanning() {
		t.Fatalf("expected scanning true")
	}
	if help := tab.ShortHelp(); !strings.Contains(help, "tab section") {
		t.Fatalf("expected 'tab section' in ShortHelp while scanning, got %q", help)
	}
	tab.Update(keyRune('l')) // Paired -> Discovered
	if tab.section != sectionDiscovered {
		t.Fatalf("expected sectionDiscovered while scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab)) // Discovered -> Advanced
	if tab.section != sectionAdvanced {
		t.Fatalf("expected sectionAdvanced after Discovered while scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab)) // Advanced -> Paired
	if tab.section != sectionPaired {
		t.Fatalf("expected wrap to sectionPaired while scanning, got %d", tab.section)
	}
	tab.Update(keyRune('h')) // Paired -> Advanced
	if tab.section != sectionAdvanced {
		t.Fatalf("expected h to wrap to sectionAdvanced, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyShiftTab)) // Advanced -> Discovered
	if tab.section != sectionDiscovered {
		t.Fatalf("expected shift+tab to reach sectionDiscovered, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyShiftTab)) // Discovered -> Paired
	if tab.section != sectionPaired {
		t.Fatalf("expected shift+tab to return to sectionPaired, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab)) // Paired -> Discovered

	// Stop scanning while focused on Discovered -> auto-switches to Paired.
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if tab.section != sectionPaired {
		t.Fatalf("expected fallback to sectionPaired when scan stops, got %d", tab.section)
	}
}

func TestPairedDeviceActions(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(defaultAdapters())
	tab := newTestTab(t, mgr, "")

	if help := tab.ShortHelp(); strings.Contains(help, "f fav") {
		t.Fatalf("unexpected 'f fav' in ShortHelp: %q", help)
	}

	// Default sorting: AA (Mouse, connected, untrusted) then BB (Headphones, disconnected, trusted).
	if tab.paired[0].Address != "AA:AA:AA:AA:AA:AA" {
		t.Fatalf("expected Mouse first, got %s", tab.paired[0].Address)
	}

	// Toggle connect (Mouse is connected -> disconnect).
	_, cmd := tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if tab.paired[0].Connected {
		t.Fatalf("expected Mouse disconnected")
	}

	// Toggle trust (Mouse is untrusted -> trust).
	_, cmd = tab.Update(keyRune('t'))
	pumpCmd(tab, cmd)
	if !tab.paired[0].Trusted {
		t.Fatalf("expected Mouse trusted")
	}

	// Select Headphones (index 1).
	tab.Update(keyRune('j'))

	// Rename modal: open, edit, save.
	tab.Update(keyRune('e'))
	if !tab.CapturesKeys() {
		t.Fatalf("expected CapturesKeys in modeSetAlias")
	}
	// Clear existing "Headphones" and type "Sony".
	for range len("Headphones") {
		tab.Update(keyType(tea.KeyBackspace))
	}
	typeString(tab, "Sony")
	_, cmd = tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if tab.CapturesKeys() {
		t.Fatalf("expected CapturesKeys false after rename")
	}
	if tab.paired[1].Alias != "Sony" {
		t.Fatalf("expected renamed alias Sony, got %q", tab.paired[1].Alias)
	}

	// Unpair confirm: default No, cancel, reopen, confirm Yes.
	tab.Update(keyRune('u'))
	if !tab.CapturesKeys() {
		t.Fatalf("expected CapturesKeys in modeUnpairConfirm")
	}
	if tab.unpairConfirm {
		t.Fatalf("expected default unpairConfirm = false")
	}
	tab.Update(keyType(tea.KeyEnter)) // cancels because default is No
	if len(tab.paired) != 2 {
		t.Fatalf("expected device not removed on default No")
	}
	tab.Update(keyRune('u'))
	tab.Update(keyRune('l')) // toggle to Yes
	_, cmd = tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if len(tab.paired) != 1 {
		t.Fatalf("expected 1 paired device after unpair, got %d", len(tab.paired))
	}
}

func TestDiscoveredSortingAndPairWorkflow(t *testing.T) {
	t.Parallel()
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")

	// Discovered sorting: named first (Alpha Keyboard, Zebra Speaker), then MAC aliases (EE, FF).
	wantOrder := []string{
		"DD:DD:DD:DD:DD:DD",
		"CC:CC:CC:CC:CC:CC",
		"EE:EE:EE:EE:EE:EE",
		"FF:FF:FF:FF:FF:FF",
	}
	if len(tab.discovered) != len(wantOrder) {
		t.Fatalf("got %d discovered, want %d", len(tab.discovered), len(wantOrder))
	}
	for i, want := range wantOrder {
		if tab.discovered[i].Address != want {
			t.Errorf("discovered[%d] = %s, want %s", i, tab.discovered[i].Address, want)
		}
	}

	// Move to Discovered section and simulate an open display passkey modal during pairing.
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionDiscovered {
		t.Fatalf("expected sectionDiscovered, got %d", tab.section)
	}
	tab.Update(authRequestMsg{
		req: domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthDisplayPasskey,
			Device:  "DD:DD:DD:DD:DD:DD",
			Passkey: 1234,
			Entered: 2,
		},
	})
	if tab.mode != modeAuthDisplayPasskey || !tab.CapturesKeys() {
		t.Fatalf("expected modeAuthDisplayPasskey")
	}

	// Initiate pair directly (bypassing modal key capture for the test of pairDoneMsg).
	cmd := tab.pairDeviceCmd("hci0", tab.discovered[0].BluetoothDevice)
	msgs := pumpCmd(tab, cmd)

	if tab.mode != modeNormal {
		t.Fatalf("expected display passkey modal auto-dismissed on pair completion")
	}
	if tab.section != sectionPaired {
		t.Fatalf("expected focus moved to sectionPaired after pair, got %d", tab.section)
	}

	calls := mgr.getCalls()
	var sawPair, sawTrust, sawConnect bool
	for _, c := range calls {
		if c == "pair:hci0:DD:DD:DD:DD:DD:DD" {
			sawPair = true
		}
		if c == "trust:hci0:DD:DD:DD:DD:DD:DD:on" {
			sawTrust = true
		}
		if c == "connect:hci0:DD:DD:DD:DD:DD:DD" {
			sawConnect = true
		}
	}
	if !sawPair || !sawTrust || !sawConnect {
		t.Fatalf("expected pair+trust+connect sequence, got %v", calls)
	}
	var sawMutated bool
	for _, m := range msgs {
		if mm, ok := m.(tui.MutatedMsg); ok && mm.Action == "pair" {
			sawMutated = true
		}
	}
	if !sawMutated {
		t.Errorf("expected MutatedMsg for pair")
	}
}

func TestAdvancedAdapterSectionAndMultiAdapterDevices(t *testing.T) {
	t.Parallel()
	adapters := defaultAdapters()
	adapters[0].Powered = false
	adapters = append(adapters, domain.BluetoothAdapter{
		Name:         "hci1",
		Address:      "66:77:88:99:AA:BB",
		Alias:        "USB Dongle",
		Powered:      true,
		Pairable:     false,
		Discoverable: false,
		Devices: []domain.BluetoothDevice{
			{
				Address:   "11:22:33:44:55:66",
				Alias:     "Dongle Headset",
				Icon:      "audio-headphones",
				Paired:    true,
				Trusted:   true,
				Connected: false,
			},
		},
	})
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")

	if tab.showAdvanced || tab.section != sectionPaired {
		t.Fatalf("expected Advanced collapsed by default, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	initHelp := tab.ShortHelp()
	for _, unwanted := range []string{"a advanced", "a hide advanced", "R refresh"} {
		if strings.Contains(initHelp, unwanted) {
			t.Fatalf("unexpected %q in ShortHelp: %q", unwanted, initHelp)
		}
	}

	view := tab.View(100, 30)
	for _, want := range []string{"Mouse", "Headphones", "Dongle Headset", "Advanced [+]"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in view, got:\n%s", want, view)
		}
	}
	for _, unwanted := range []string{"Adapter", "hci0", "hci1", "Laptop BT", "USB Dongle"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("unexpected %q in view:\n%s", unwanted, view)
		}
	}

	// Pressing 'a' is a no-op.
	tab.Update(keyRune('a'))
	if tab.showAdvanced || tab.section != sectionPaired {
		t.Fatalf("expected 'a' to do nothing, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}

	// Adapter shortcut keys do nothing while Advanced is hidden / focus is on Paired.
	for _, r := range []rune{'o', 'p', 'd'} {
		_, cmd := tab.Update(keyRune(r))
		pumpCmd(tab, cmd)
	}
	if calls := mgr.getCalls(); len(calls) != 0 {
		t.Fatalf("expected no backend calls for o/p/d in normal mode, got %v", calls)
	}

	hasCall := func(want string) bool {
		return slices.Contains(mgr.getCalls(), want)
	}

	// Dongle Headset (11:22:...) sorts first -> connect targets hci1.
	_, cmd := tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if !hasCall("connect:hci1:11:22:33:44:55:66") {
		t.Fatalf("expected connect:hci1:11:22:33:44:55:66, got %v", mgr.getCalls())
	}

	// Mouse (AA:AA:..., connected) sorts second -> disconnect targets hci0.
	tab.Update(keyRune('j'))
	_, cmd = tab.Update(keyType(tea.KeyEnter))
	pumpCmd(tab, cmd)
	if !hasCall("disconnect:hci0:AA:AA:AA:AA:AA:AA") {
		t.Fatalf("expected disconnect:hci0:AA:AA:AA:AA:AA:AA, got %v", mgr.getCalls())
	}

	// Scan prefers powered adapter (hci1) and stops it when toggled off.
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !hasCall("start-discovery:hci1") {
		t.Fatalf("expected start-discovery:hci1, got %v", mgr.getCalls())
	}
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !hasCall("stop-discovery:hci1") {
		t.Fatalf("expected stop-discovery:hci1, got %v", mgr.getCalls())
	}

	// Focus collapsed Advanced header with Tab.
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvanced || tab.showAdvanced {
		t.Fatalf("expected collapsed Advanced focused, got section=%d showAdvanced=%v", tab.section, tab.showAdvanced)
	}
	collapsedHelp := tab.ShortHelp()
	if !strings.Contains(collapsedHelp, "enter expand") {
		t.Fatalf("expected 'enter expand' in collapsed ShortHelp, got %q", collapsedHelp)
	}
	for _, unwanted := range []string{"o power", "a advanced", "a hide advanced", "R refresh"} {
		if strings.Contains(collapsedHelp, unwanted) {
			t.Fatalf("unexpected %q in collapsed ShortHelp: %q", unwanted, collapsedHelp)
		}
	}
	// o/p/d, j/k, and mouse wheel do nothing while collapsed.
	callsBeforeCollapsed := len(mgr.getCalls())
	selBeforeCollapsed := tab.selectedAdapter
	for _, r := range []rune{'o', 'p', 'd', 'j', 'k'} {
		_, cmd = tab.Update(keyRune(r))
		pumpCmd(tab, cmd)
	}
	tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if len(mgr.getCalls()) != callsBeforeCollapsed {
		t.Fatalf("expected no calls while Advanced collapsed, got %v", mgr.getCalls()[callsBeforeCollapsed:])
	}
	if tab.selectedAdapter != selBeforeCollapsed {
		t.Fatalf("expected selectedAdapter unchanged while collapsed: got %d want %d", tab.selectedAdapter, selBeforeCollapsed)
	}

	// Expand Advanced inline section with Enter; focus remains on container header.
	tab.Update(keyType(tea.KeyEnter))
	if !tab.showAdvanced || tab.section != sectionAdvanced || tab.mode != modeNormal || tab.CapturesKeys() {
		t.Fatalf("expected inline Advanced section focused with modeNormal, got showAdvanced=%v section=%d mode=%d captures=%v",
			tab.showAdvanced, tab.section, tab.mode, tab.CapturesKeys())
	}
	if tab.selectedAdapter != 1 {
		t.Fatalf("expected default selectedAdapter=1 (hci1), got %d", tab.selectedAdapter)
	}

	containerHelp := tab.ShortHelp()
	for _, want := range []string{"tab section", "enter collapse"} {
		if !strings.Contains(containerHelp, want) {
			t.Fatalf("expected %q in Advanced container ShortHelp, got %q", want, containerHelp)
		}
	}
	for _, unwanted := range []string{"o power", "a advanced", "a hide advanced", "R refresh"} {
		if strings.Contains(containerHelp, unwanted) {
			t.Fatalf("unexpected %q in Advanced container ShortHelp: %q", unwanted, containerHelp)
		}
	}

	// Adapter shortcuts do nothing while focused on the Advanced container header.
	callsBeforeContainer := len(mgr.getCalls())
	for _, r := range []rune{'o', 'p', 'd'} {
		_, cmd = tab.Update(keyRune(r))
		pumpCmd(tab, cmd)
	}
	if len(mgr.getCalls()) != callsBeforeContainer {
		t.Fatalf("expected no adapter calls on Advanced container header, got %v", mgr.getCalls()[callsBeforeContainer:])
	}

	// Move into the Adapters child subsection with Tab.
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected tab from Advanced to focus Adapters subsection (%d), got %d", sectionAdvancedAdapters, tab.section)
	}
	help := tab.ShortHelp()
	for _, want := range []string{"tab section", "j/k select", "o power", "p pairable", "d discoverable"} {
		if !strings.Contains(help, want) {
			t.Fatalf("expected %q in Adapters ShortHelp, got %q", want, help)
		}
	}
	for _, unwanted := range []string{"enter collapse", "a advanced", "a hide advanced", "R refresh"} {
		if strings.Contains(help, unwanted) {
			t.Fatalf("unexpected %q in Adapters ShortHelp: %q", unwanted, help)
		}
	}

	// Render section at narrow and wide sizes and verify clamping and contents.
	for _, size := range []struct{ w, h int }{{50, 18}, {120, 35}} {
		secView := tab.View(size.w, size.h)
		lines := strings.Split(secView, "\n")
		if len(lines) > size.h {
			t.Errorf("%dx%d: got %d lines, want <= %d", size.w, size.h, len(lines), size.h)
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > size.w {
				t.Errorf("%dx%d line %d width %d > %d: %q", size.w, size.h, i, w, size.w, l)
			}
		}
		for _, want := range []string{"Paired Devices", "Advanced [-]", "Adapters", "hci0", "hci1"} {
			if !strings.Contains(secView, want) {
				t.Errorf("%dx%d: expected %q in view:\n%s", size.w, size.h, want, secView)
			}
		}
		if strings.Contains(secView, "Advanced — Adapters") {
			t.Errorf("%dx%d: unexpected combined 'Advanced — Adapters' header in view:\n%s", size.w, size.h, secView)
		}
		if size.w >= 120 {
			for _, want := range []string{"Laptop BT", "USB Dongle"} {
				if !strings.Contains(secView, want) {
					t.Errorf("%dx%d: expected %q in view:\n%s", size.w, size.h, want, secView)
				}
			}
		}
	}

	// Section cycling: Paired -> Advanced -> Adapters -> Paired (and reverse).
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected tab from Adapters to wrap to Paired, got %d", tab.section)
	}
	// Adapter shortcut keys do nothing while focused on Paired even with Advanced visible.
	callsBefore := len(mgr.getCalls())
	for _, r := range []rune{'o', 'p', 'd'} {
		_, cmd = tab.Update(keyRune(r))
		pumpCmd(tab, cmd)
	}
	if len(mgr.getCalls()) != callsBefore {
		t.Fatalf("expected no adapter calls for o/p/d when focused on Paired, got %v", mgr.getCalls()[callsBefore:])
	}
	tab.Update(keyType(tea.KeyShiftTab))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected shift+tab from Paired to reach Adapters, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyShiftTab))
	if tab.section != sectionAdvanced {
		t.Fatalf("expected shift+tab from Adapters to reach Advanced, got %d", tab.section)
	}
	tab.Update(keyRune('l'))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected l from Advanced to reach Adapters, got %d", tab.section)
	}
	tab.Update(keyRune('l'))
	if tab.section != sectionPaired {
		t.Fatalf("expected l from Adapters to wrap to Paired, got %d", tab.section)
	}
	tab.Update(keyRune('h'))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected h from Paired to wrap to Adapters, got %d", tab.section)
	}

	// Include Discovered when scanning: Paired -> Discovered -> Advanced -> Adapters -> Paired.
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	tab.section = sectionPaired
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionDiscovered {
		t.Fatalf("expected Paired -> Discovered while scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvanced {
		t.Fatalf("expected Discovered -> Advanced while scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected Advanced -> Adapters while scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected Adapters -> Paired wrap while scanning, got %d", tab.section)
	}
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	tab.section = sectionAdvancedAdapters

	// Toggle power, pairable, discoverable on hci1.
	for _, r := range []rune{'o', 'p', 'd'} {
		_, cmd = tab.Update(keyRune(r))
		pumpCmd(tab, cmd)
	}
	if tab.adapters[1].Powered || !tab.adapters[1].Pairable || !tab.adapters[1].Discoverable {
		t.Fatalf("unexpected hci1 state: %+v", tab.adapters[1])
	}
	for _, want := range []string{
		"adapter-power:hci1:off",
		"adapter-pairable:hci1:on",
		"adapter-discoverable:hci1:on",
	} {
		if !hasCall(want) {
			t.Fatalf("expected call %q, got %v", want, mgr.getCalls())
		}
	}

	// Switch to hci0 and power it on.
	tab.Update(keyRune('k'))
	if tab.selectedAdapter != 0 {
		t.Fatalf("expected selectedAdapter=0 (hci0), got %d", tab.selectedAdapter)
	}
	_, cmd = tab.Update(keyRune('o'))
	pumpCmd(tab, cmd)
	if !tab.adapters[0].Powered {
		t.Fatalf("expected hci0 powered on: %+v", tab.adapters[0])
	}

	// Mouse click selects Adapters row and wheel moves selectedAdapter.
	tab.SetContentOrigin(4, 2)
	tab.View(120, 35)
	var hci1Target clickTarget
	var foundTarget bool
	for _, ct := range tab.clickTargets {
		if ct.section == sectionAdvancedAdapters && ct.index == 1 {
			hci1Target = ct
			foundTarget = true
			break
		}
	}
	if !foundTarget {
		t.Fatalf("expected click target for Adapters index 1, got %+v", tab.clickTargets)
	}
	tab.section = sectionPaired
	tab.Update(tea.MouseMsg{
		X:      10,
		Y:      hci1Target.y + 2,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if tab.section != sectionAdvancedAdapters || tab.selectedAdapter != 1 {
		t.Fatalf("expected click to focus sectionAdvancedAdapters idx 1, got section=%d selectedAdapter=%d", tab.section, tab.selectedAdapter)
	}
	tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if tab.selectedAdapter != 0 {
		t.Fatalf("expected wheel down to wrap selectedAdapter to 0 (hci0), got %d", tab.selectedAdapter)
	}

	// Clicking the Adapters subsection header (index -1) focuses it without collapsing Advanced.
	var adaptersHdrTarget clickTarget
	var foundAdaptersHdr bool
	for _, ct := range tab.clickTargets {
		if ct.section == sectionAdvancedAdapters && ct.index == -1 {
			adaptersHdrTarget = ct
			foundAdaptersHdr = true
			break
		}
	}
	if !foundAdaptersHdr {
		t.Fatalf("expected click target for Adapters header, got %+v", tab.clickTargets)
	}
	tab.section = sectionPaired
	tab.Update(tea.MouseMsg{
		X:      10,
		Y:      adaptersHdrTarget.y + 2,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if !tab.showAdvanced || tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected click on Adapters header to focus subsection without collapsing, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}

	// Scan follows the adapter selected in Adapters (now hci0).
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !hasCall("start-discovery:hci0") {
		t.Fatalf("expected start-discovery:hci0, got %v", mgr.getCalls())
	}
	_, cmd = tab.Update(keyRune('s'))
	pumpCmd(tab, cmd)
	if !hasCall("stop-discovery:hci0") {
		t.Fatalf("expected stop-discovery:hci0, got %v", mgr.getCalls())
	}

	// Clicking the Advanced header (index -1) collapses and re-expands it.
	var hdrTarget clickTarget
	var foundHdr bool
	for _, ct := range tab.clickTargets {
		if ct.section == sectionAdvanced && ct.index == -1 {
			hdrTarget = ct
			foundHdr = true
			break
		}
	}
	if !foundHdr {
		t.Fatalf("expected click target for Advanced header, got %+v", tab.clickTargets)
	}
	tab.Update(tea.MouseMsg{
		X:      10,
		Y:      hdrTarget.y + 2,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected click on Advanced header to collapse, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	tab.Update(tea.MouseMsg{
		X:      10,
		Y:      hdrTarget.y + 2,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if !tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected second click on Advanced header to re-expand, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}

	// Pressing Space or Enter while focused on expanded Advanced collapses it and stays on Advanced.
	tab.Update(keyRune(' '))
	if tab.showAdvanced || tab.section != sectionAdvanced || tab.CapturesKeys() {
		t.Fatalf("expected Space to collapse Advanced while keeping focus, got showAdvanced=%v section=%d captures=%v",
			tab.showAdvanced, tab.section, tab.CapturesKeys())
	}
	view = tab.View(100, 30)
	if !strings.Contains(view, "Advanced [+]") {
		t.Fatalf("expected collapsed header after collapsing Advanced:\n%s", view)
	}
	for _, unwanted := range []string{"Adapter", "hci0", "hci1"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("unexpected %q after collapsing Advanced section:\n%s", unwanted, view)
		}
	}
	tab.Update(keyType(tea.KeyEnter))
	if !tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected Enter to re-expand Advanced, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
	tab.Update(keyType(tea.KeyEnter))
	if tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected Enter to collapse Advanced, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}

	// Auto-collapse and return to Paired if all adapters disappear on refresh while focused on Adapters.
	tab.Update(keyType(tea.KeyEnter))
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected focus on Adapters before disconnect, got %d", tab.section)
	}
	mgr.mu.Lock()
	mgr.adapters = nil
	mgr.mu.Unlock()
	pumpCmd(tab, tab.Refresh())
	if tab.showAdvanced || tab.section != sectionPaired {
		t.Fatalf("expected Advanced auto-collapsed when adapters disappear, got showAdvanced=%v section=%d", tab.showAdvanced, tab.section)
	}
}

func TestAdvancedMultipleSections(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(defaultAdapters())
	tab := newTestTab(t, mgr, "")

	const sectionDiagnostics = 100
	diagVisible := true
	diagIdx := 0
	diagRows := []string{"diag-alpha", "diag-beta"}
	diagActions := 0

	tab.advancedSections = append(tab.advancedSections, advancedSection{
		id:            sectionDiagnostics,
		title:         "Diagnostics",
		visible:       func() bool { return diagVisible },
		shortHelp:     func() string { return "j/k select  x run diag" },
		selectedIndex: func() int { return diagIdx },
		moveSelection: func(delta int) { diagIdx = wrapIndex(diagIdx+delta, len(diagRows)) },
		onClick: func(index int) {
			if index >= 0 && index < len(diagRows) {
				diagIdx = index
			}
		},
		handleKey: func(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
			switch msg.String() {
			case "j", "down":
				diagIdx = wrapIndex(diagIdx+1, len(diagRows))
			case "k", "up":
				diagIdx = wrapIndex(diagIdx-1, len(diagRows))
			case "x":
				diagActions++
			}
			return tab, nil
		},
		render: func(_ int, startY int) ([]string, []clickTarget) {
			lines := []string{tab.subSectionHeader(sectionDiagnostics, "Diagnostics")}
			targets := []clickTarget{{y: startY, section: sectionDiagnostics, index: -1}}
			for i, r := range diagRows {
				cursor := "  "
				if i == diagIdx {
					cursor = "▸ "
				}
				targets = append(targets, clickTarget{y: startY + len(lines), section: sectionDiagnostics, index: i})
				lines = append(lines, "    "+cursor+r)
			}
			return lines, targets
		},
	})

	// Collapsed view hides both subsections.
	collapsed := tab.View(100, 30)
	if !strings.Contains(collapsed, "Advanced [+]") {
		t.Fatalf("expected Advanced [+] when collapsed:\n%s", collapsed)
	}
	for _, hidden := range []string{"Adapters", "Diagnostics", "diag-alpha"} {
		if strings.Contains(collapsed, hidden) {
			t.Fatalf("unexpected %q while Advanced collapsed:\n%s", hidden, collapsed)
		}
	}

	// Expand Advanced: both subsections render with a blank line separating them.
	tab.Update(keyType(tea.KeyTab))
	tab.Update(keyType(tea.KeyEnter))
	expanded := tab.View(100, 30)
	for _, want := range []string{"Advanced [-]", "Adapters", "Diagnostics", "diag-alpha", "diag-beta"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expected %q in expanded view:\n%s", want, expanded)
		}
	}
	if strings.Contains(expanded, "Advanced — Adapters") {
		t.Fatalf("unexpected combined 'Advanced — Adapters' header:\n%s", expanded)
	}
	expLines := strings.Split(expanded, "\n")
	diagLine := -1
	for i, l := range expLines {
		if strings.Contains(l, "Diagnostics") {
			diagLine = i
			break
		}
	}
	if diagLine <= 0 || strings.TrimSpace(expLines[diagLine-1]) != "" {
		t.Fatalf("expected blank line separating Adapters and Diagnostics:\n%s", expanded)
	}

	// Tab cycles Paired -> Advanced -> Adapters -> Diagnostics -> Paired.
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected Adapters focused, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionDiagnostics {
		t.Fatalf("expected Diagnostics focused, got %d", tab.section)
	}
	if help := tab.ShortHelp(); !strings.Contains(help, "x run diag") {
		t.Fatalf("expected Diagnostics ShortHelp, got %q", help)
	}
	// Key routing goes to Diagnostics, not Adapters.
	tab.Update(keyRune('j'))
	tab.Update(keyRune('x'))
	if diagIdx != 1 || diagActions != 1 {
		t.Fatalf("expected diagIdx=1 diagActions=1, got idx=%d actions=%d", diagIdx, diagActions)
	}
	tab.Update(keyRune('o'))
	if len(mgr.getCalls()) != 0 {
		t.Fatalf("expected no adapter calls when focused on Diagnostics, got %v", mgr.getCalls())
	}

	// Shift+Tab cycles back cleanly.
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected wrap to Paired, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyShiftTab))
	if tab.section != sectionDiagnostics {
		t.Fatalf("expected shift+tab to Diagnostics, got %d", tab.section)
	}

	// Mouse click on Diagnostics header focuses without collapsing; click on row selects it; wheel wraps.
	tab.SetContentOrigin(0, 0)
	tab.View(100, 30)
	var diagHdr, diagRow0 clickTarget
	for _, ct := range tab.clickTargets {
		if ct.section == sectionDiagnostics && ct.index == -1 {
			diagHdr = ct
		}
		if ct.section == sectionDiagnostics && ct.index == 0 {
			diagRow0 = ct
		}
	}
	tab.section = sectionPaired
	tab.Update(tea.MouseMsg{X: 5, Y: diagHdr.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !tab.showAdvanced || tab.section != sectionDiagnostics {
		t.Fatalf("expected Diagnostics header click to focus without collapsing, got show=%v sec=%d", tab.showAdvanced, tab.section)
	}
	tab.Update(tea.MouseMsg{X: 5, Y: diagRow0.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if diagIdx != 0 {
		t.Fatalf("expected click on Diagnostics row 0 to select idx 0, got %d", diagIdx)
	}
	tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if diagIdx != 1 {
		t.Fatalf("expected wheel down in Diagnostics to move to idx 1, got %d", diagIdx)
	}

	// When Adapters disappears while focused on Adapters and Diagnostics remains visible,
	// Advanced stays expanded and focus falls back to sectionAdvanced.
	tab.section = sectionAdvancedAdapters
	mgr.mu.Lock()
	mgr.adapters = nil
	mgr.mu.Unlock()
	pumpCmd(tab, tab.Refresh())
	if !tab.showAdvanced || tab.section != sectionAdvanced {
		t.Fatalf("expected Advanced to stay expanded and focus container header when another subsection remains visible, got show=%v sec=%d",
			tab.showAdvanced, tab.section)
	}

	// When Diagnostics also becomes hidden, Advanced collapses and focus returns to Paired.
	diagVisible = false
	tab.ensureValidSection()
	if !tab.hasAdvancedSections() {
		tab.showAdvanced = false
	}
	if tab.showAdvanced || tab.section != sectionPaired {
		t.Fatalf("expected Advanced collapsed and sectionPaired when no subsections remain visible, got show=%v sec=%d",
			tab.showAdvanced, tab.section)
	}
}

func TestAuthModals(t *testing.T) {
	t.Parallel()

	t.Run("confirm passkey", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(authRequestMsg{req: domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthConfirmPasskey,
			Device:  "AA:BB:CC:DD:EE:FF",
			Passkey: 42,
			Reply:   reply,
		}})
		if !tab.CapturesKeys() || tab.mode != modeAuthConfirm {
			t.Fatalf("expected modeAuthConfirm")
		}
		if view := tab.View(80, 24); !strings.Contains(view, "000042") {
			t.Fatalf("expected zero-padded passkey, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyEnter)) // default Yes
		resp := <-reply
		if !resp.Accepted || resp.Canceled {
			t.Fatalf("expected accepted, got %+v", resp)
		}
	})

	t.Run("enter pin validation and submit", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(authRequestMsg{req: domain.BluetoothAuthRequest{
			Kind:   domain.BluetoothAuthEnterPinCode,
			Device: "AA:BB:CC:DD:EE:FF",
			Reply:  reply,
		}})
		// Empty error.
		tab.Update(keyType(tea.KeyEnter))
		if tab.authErr == "" || tab.mode != modeAuthEnterPin {
			t.Fatalf("expected validation error for empty PIN")
		}
		// Too long error.
		typeString(tab, "12345678901234567")
		tab.Update(keyType(tea.KeyEnter))
		if !strings.Contains(tab.authErr, "16") {
			t.Fatalf("expected length validation error, got %q", tab.authErr)
		}
		tab.Update(keyType(tea.KeyBackspace))
		tab.Update(keyType(tea.KeyTab)) // focus Submit
		tab.Update(keyType(tea.KeyEnter))
		resp := <-reply
		if !resp.Accepted || resp.PinCode != "1234567890123456" {
			t.Fatalf("unexpected PIN response: %+v", resp)
		}
	})

	t.Run("enter passkey validation and submit", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(authRequestMsg{req: domain.BluetoothAuthRequest{
			Kind:   domain.BluetoothAuthEnterPasskey,
			Device: "AA:BB:CC:DD:EE:FF",
			Reply:  reply,
		}})
		typeString(tab, "abc")
		tab.Update(keyType(tea.KeyEnter))
		if tab.authErr == "" {
			t.Fatalf("expected validation error for non-numeric passkey")
		}
		for range 3 {
			tab.Update(keyType(tea.KeyBackspace))
		}
		typeString(tab, "123456")
		tab.Update(keyType(tea.KeyEnter))
		resp := <-reply
		if !resp.Accepted || resp.Passkey != 123456 {
			t.Fatalf("unexpected passkey response: %+v", resp)
		}
	})

	t.Run("display pin dismiss", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(authRequestMsg{req: domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthDisplayPinCode,
			Device:  "AA:BB:CC:DD:EE:FF",
			PinCode: "9876",
			Reply:   reply,
		}})
		if view := tab.View(80, 24); !strings.Contains(view, "9876") {
			t.Fatalf("expected PIN in view, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyEsc))
		resp := <-reply
		if !resp.Canceled || tab.CapturesKeys() {
			t.Fatalf("expected canceled and modal closed, got %+v", resp)
		}
	})

	t.Run("display passkey cancel", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(authRequestMsg{req: domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthDisplayPasskey,
			Device:  "AA:BB:CC:DD:EE:FF",
			Passkey: 555,
			Entered: 3,
			Reply:   reply,
		}})
		view := tab.View(80, 24)
		if !strings.Contains(view, "000555") || !strings.Contains(view, "3") {
			t.Fatalf("expected passkey and entered count, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyEsc))
		resp := <-reply
		if !resp.Canceled || tab.CapturesKeys() {
			t.Fatalf("expected canceled and modal closed, got %+v", resp)
		}
	})
}

func TestCloseCleanupAndIdempotence(t *testing.T) {
	t.Parallel()
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")

	if err := tab.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := tab.Close(); err != nil {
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
	tab.SetContentOrigin(4, 2)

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

	// Left-click second paired device row.
	if len(tab.clickTargets) < 2 {
		t.Fatalf("expected click targets populated")
	}
	target := tab.clickTargets[1]
	tab.Update(tea.MouseMsg{
		X:      10,
		Y:      target.y + 2, // + contentOriginY
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if tab.section != target.section || tab.pairedIdx != target.index {
		t.Fatalf("expected mouse click to select section=%d idx=%d, got section=%d idx=%d",
			target.section, target.index, tab.section, tab.pairedIdx)
	}

	// Wheel down wraps/advances selection.
	prevIdx := tab.pairedIdx
	tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if tab.pairedIdx == prevIdx {
		t.Fatalf("expected wheel down to move selection")
	}
}

func TestConnectErrorFormatting(t *testing.T) {
	t.Parallel()

	findNotification := func(msgs []tea.Msg) (tui.Notification, bool) {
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

	cases := []struct {
		name      string
		rfkill    domain.BluetoothRFKillState
		actionErr error
		wantText  string
	}{
		{
			name:      "page timeout",
			actionErr: errors.New("br-connection-page-timeout"),
			wantText:  "couldn't connect to Headphones: device didn't respond (check power and range)",
		},
		{
			name:      "profile unavailable",
			actionErr: errors.New("br-connection-profile-unavailable"),
			wantText:  "couldn't connect to Headphones: profile unavailable (check PipeWire/PulseAudio)",
		},
		{
			name:      "adapter off without rfkill",
			rfkill:    domain.BluetoothRFKillUnblocked,
			actionErr: domain.ErrBluetoothAdapterOff,
			wantText:  "couldn't connect to Headphones: bluetooth adapter is turned off",
		},
		{
			name:      "adapter off with soft rfkill",
			rfkill:    domain.BluetoothRFKillSoftBlocked,
			actionErr: domain.ErrBluetoothAdapterOff,
			wantText:  "couldn't connect to Headphones: bluetooth is blocked by rfkill",
		},
		{
			name:      "adapter off with hard rfkill",
			rfkill:    domain.BluetoothRFKillHardBlocked,
			actionErr: domain.ErrBluetoothAdapterOff,
			wantText:  "couldn't connect to Headphones: bluetooth is blocked by rfkill",
		},
		{
			name:      "already connected",
			actionErr: domain.ErrBluetoothAlreadyConnected,
			wantText:  "Headphones is already connected",
		},
		{
			name:      "generic connect failed",
			actionErr: domain.ErrBluetoothConnectFailed,
			wantText:  "couldn't connect to Headphones — check that it's powered on and in range",
		},
		{
			name:      "multiline bluetoothctl error",
			actionErr: errors.New("bluetoothctl connect BB:BB:BB:BB:BB:BB: exit status 1: Attempting to connect to BB:BB:BB:BB:BB:BB\nFailed to connect: org.bluez.Error.Failed br-connection-refused"),
			wantText:  "couldn't connect to Headphones: device refused the connection",
		},
		{
			name:      "context deadline exceeded",
			actionErr: context.DeadlineExceeded,
			wantText:  "couldn't connect to Headphones: device didn't respond (check power and range)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newFakeManager(defaultAdapters())
			mgr.actionErr = tc.actionErr
			tab := newTestTab(t, mgr, "")
			if tc.rfkill != "" {
				tab.rfkill = tc.rfkill
			}

			// Select Headphones (index 1, disconnected).
			tab.Update(keyRune('j'))
			_, cmd := tab.Update(keyType(tea.KeyEnter))
			msgs := pumpCmd(tab, cmd)

			notif, ok := findNotification(msgs)
			if !ok {
				t.Fatalf("expected NotificationMsg, got %v", msgs)
			}
			if notif.Kind != tui.NotificationError {
				t.Fatalf("expected NotificationError, got %+v", notif)
			}
			if notif.Text != tc.wantText {
				t.Fatalf("Notification.Text = %q, want %q", notif.Text, tc.wantText)
			}
			if !strings.Contains(notif.Text, "Headphones") {
				t.Fatalf("expected device alias in notification text, got %q", notif.Text)
			}
			if strings.ContainsAny(notif.Text, "\r\n") {
				t.Fatalf("notification text must be single-line, got %q", notif.Text)
			}
		})
	}

	t.Run("post-pair connect failure", func(t *testing.T) {
		t.Parallel()
		adapters := defaultAdapters()
		adapters[0].Discovering = true
		mgr := newFakeManager(adapters)
		mgr.actionErr = errors.New("br-connection-page-timeout")
		// Let trust succeed only by returning nil for SetDeviceTrusted? Here fakeManager shares
		// actionErr for trust & connect, so check trust failure separately, and connect failure via custom helper.
		tab := newTestTab(t, mgr, "")
		tab.section = sectionDiscovered

		msg := tab.pairDeviceCmd("hci0", tab.discovered[0].BluetoothDevice)()
		_, next := tab.Update(msg)
		msgs := pumpCmd(tab, next)
		notif, ok := findNotification(msgs)
		if !ok || notif.Kind != tui.NotificationError {
			t.Fatalf("expected error NotificationMsg, got %+v", msgs)
		}
		if !strings.Contains(notif.Text, "paired Alpha Keyboard, but couldn't mark trusted:") {
			t.Fatalf("unexpected trust-fail notification text: %q", notif.Text)
		}
		if tab.section != sectionPaired {
			t.Fatalf("expected focus moved to sectionPaired, got %d", tab.section)
		}

		// Directly exercise handlePairDone with post-pair connect error formatting.
		errText := formatConnectError("Alpha Keyboard", true, domain.BluetoothRFKillUnblocked, errors.New("br-connection-page-timeout"))
		_, cmd := tab.Update(pairDoneMsg{
			alias:   "Alpha Keyboard",
			paired:  true,
			err:     errors.New("br-connection-page-timeout"),
			errText: errText,
		})
		msgs = pumpCmd(tab, cmd)
		notif, ok = findNotification(msgs)
		if !ok || notif.Kind != tui.NotificationError {
			t.Fatalf("expected error NotificationMsg, got %+v", msgs)
		}
		want := "paired Alpha Keyboard, but couldn't connect: device didn't respond (check power and range)"
		if notif.Text != want {
			t.Fatalf("Notification.Text = %q, want %q", notif.Text, want)
		}
		var sawMutated bool
		for _, m := range msgs {
			if mm, ok := m.(tui.MutatedMsg); ok && mm.Action == "pair" {
				sawMutated = true
			}
		}
		if !sawMutated {
			t.Fatalf("expected MutatedMsg for pair, got %v", msgs)
		}
	})
}

func TestLoadingStatus(t *testing.T) {
	t.Parallel()

	findNotification := func(msgs []tea.Msg) (tui.Notification, bool) {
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
		if !tab.isBusy() {
			t.Fatalf("expected tab.isBusy() == true after pressing Enter")
		}
		assertNoNotification(t, cmd, "connect start")

		// Inline indicator in View().
		if view := tab.View(100, 30); !strings.Contains(view, "| Connecting") {
			t.Fatalf("expected inline '| Connecting' in view:\n%s", view)
		}

		// Duplicate Enter while busy is ignored.
		_, dupCmd := tab.Update(keyType(tea.KeyEnter))
		if dupCmd != nil || len(tab.pendingOps) != 1 {
			t.Fatalf("expected duplicate Enter ignored while busy, got cmd=%v pending=%d", dupCmd != nil, len(tab.pendingOps))
		}

		// Spinner tick advances inline frame without emitting a notification.
		_, tickCmd := tab.Update(spinnerTickMsg{})
		if view := tab.View(100, 30); !strings.Contains(view, "/ Connecting") {
			t.Fatalf("expected inline '/ Connecting' after spinner tick:\n%s", view)
		}
		assertNoNotification(t, tickCmd, "spinner tick")

		// Completion clears busy state and emits final NotificationSuccess.
		opID := tab.pendingOps[0].id
		_, doneCmd := tab.Update(actionDoneMsg{opID: opID, action: "connect", status: "connected Headphones"})
		if tab.isBusy() {
			t.Fatalf("expected tab.isBusy() == false after completion")
		}
		if view := tab.View(100, 30); strings.Contains(view, "Connecting") {
			t.Fatalf("expected inline 'Connecting' cleared after completion:\n%s", view)
		}
		notif, ok := findNotification(collectMsgs(doneCmd))
		if !ok || notif.Kind != tui.NotificationSuccess || notif.Text != "connected Headphones" {
			t.Fatalf("unexpected final NotificationMsg: ok=%v %+v", ok, notif)
		}
	})

	t.Run("paired disconnect", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		// Mouse (index 0, connected).
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		assertNoNotification(t, cmd, "disconnect start")
		if view := tab.View(100, 30); !strings.Contains(view, "| Disconnecting") {
			t.Fatalf("expected inline '| Disconnecting' in view:\n%s", view)
		}

		opID := tab.pendingOps[0].id
		tab.Update(actionDoneMsg{opID: opID, action: "disconnect", status: "disconnected Mouse"})
		if tab.isBusy() {
			t.Fatalf("expected busy cleared after disconnect")
		}
	})

	t.Run("paired unpair", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		tab.Update(keyRune('u'))
		_, cmd := tab.Update(keyRune('y'))
		assertNoNotification(t, cmd, "unpair start")
		if view := tab.View(100, 30); !strings.Contains(view, "| Unpairing") {
			t.Fatalf("expected inline '| Unpairing' in view:\n%s", view)
		}

		opID := tab.pendingOps[0].id
		tab.Update(actionDoneMsg{opID: opID, action: "unpair", status: "unpaired Mouse"})
		if tab.isBusy() {
			t.Fatalf("expected busy cleared after unpair")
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
		assertNoNotification(t, cmd, "pair start")
		if view := tab.View(100, 30); !strings.Contains(view, "(| Pairing…)") {
			t.Fatalf("expected inline '(| Pairing…)' in view:\n%s", view)
		}

		opID := tab.pendingOps[0].id
		tab.Update(pairDoneMsg{opID: opID, alias: "Alpha Keyboard", paired: true})
		if tab.isBusy() {
			t.Fatalf("expected busy cleared after pair")
		}
	})

	t.Run("narrow viewport clamping with disconnecting", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")

		// Mouse (index 0, connected).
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

func TestFocusSelectionDimming(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	adapters := defaultAdapters()
	adapters[0].Discovering = true
	mgr := newFakeManager(adapters)
	tab := newTestTab(t, mgr, "")
	tab.palette = colorPal
	tab.showAdvanced = true

	// Compute padded names matching view.go for width 100 (defaultAdapters has battery column).
	const viewW = 100
	pairedNameW := max(viewW-4-9-16-7, 12)
	pairedCell := tui.PadRight(tui.Truncate("Mouse", pairedNameW-1), pairedNameW)
	discNameW := max(viewW-4-19, 12)
	discCell := tui.PadRight(tui.Truncate("Alpha Keyboard", discNameW-1), discNameW)
	discAddrCell := tui.PadRight(tui.Truncate("DD:DD:DD:DD:DD:DD", 18), 19)
	adapterCell := tui.PadRight(tui.Truncate("hci0", 9), 10)

	// 1. focused=true on sectionAdvanced: only Advanced [-] is AccentBold;
	// selected rows in Paired, Discovered, and Adapters use Dim.
	tab.SetFocused(true)
	tab.section = sectionAdvanced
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

	// 2. focused=true on sectionPaired: Paired Devices header and selected paired device are AccentBold,
	// while inactive Adapters selected row uses Dim.
	tab.section = sectionPaired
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
	tab.SetFocused(false)
	tab.section = sectionPaired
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
