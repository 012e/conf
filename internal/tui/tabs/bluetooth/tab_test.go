package bluetooth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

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

func newTestTab(t *testing.T, b domain.Bluetooth, rfkillDir, favPath string) *Tab {
	t.Helper()
	if favPath == "" {
		favPath = filepath.Join(t.TempDir(), "bluetooth-favorites.txt")
	}
	if rfkillDir == "" {
		rfkillDir = t.TempDir()
	}
	env := &cli.Env{}
	if b != nil {
		env.Bluetooth = makeBluetoothReg(b, false)
	}
	tab := newTabWithOptions(env, term.Plain(), tabOptions{
		favoritesPath:   favPath,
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
		tab := newTestTab(t, nil, "", "")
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
		tab := newTestTab(t, mgr, "", "")
		if view := tab.View(80, 24); !strings.Contains(view, "dbus unavailable") {
			t.Fatalf("expected error message, got:\n%s", view)
		}
	})

	t.Run("degraded basic backend", func(t *testing.T) {
		t.Parallel()
		basic := &fakeBasicBluetooth{
			status: domain.BluetoothStatus{Backend: "rfkill", Name: "hci0", Powered: false},
		}
		tab := newTestTab(t, basic, "", "")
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
		tab := newTestTab(t, newFakeManager(defaultAdapters()), dir, "")
		view := tab.View(100, 30)
		if !strings.Contains(view, "Bluetooth is soft-blocked — run: sudo rfkill unblock bluetooth") {
			t.Fatalf("expected soft-block banner, got:\n%s", view)
		}
	})

	t.Run("hard blocked", func(t *testing.T) {
		t.Parallel()
		dir := writeRFKill(t, "2")
		tab := newTestTab(t, newFakeManager(defaultAdapters()), dir, "")
		view := tab.View(100, 30)
		if !strings.Contains(view, "Bluetooth is hard-blocked") {
			t.Fatalf("expected hard-block banner, got:\n%s", view)
		}
	})

	t.Run("unblocked", func(t *testing.T) {
		t.Parallel()
		dir := writeRFKill(t, "1")
		tab := newTestTab(t, newFakeManager(defaultAdapters()), dir, "")
		view := tab.View(100, 30)
		if strings.Contains(view, "blocked") {
			t.Fatalf("unexpected block banner:\n%s", view)
		}
	})
}

func TestEmptyAdapterAndHotplug(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(nil)
	tab := newTestTab(t, mgr, "", "")
	view := tab.View(100, 24)
	if !strings.Contains(view, "No Bluetooth adapters found. Automatically refreshing when an adapter is detected…") {
		t.Fatalf("expected empty adapter message, got:\n%s", view)
	}
	tab.Update(keyRune('a'))
	if tab.mode != modeNormal {
		t.Fatalf("expected modeNormal when pressing a with no adapters, got %d", tab.mode)
	}

	// Simulate hotplug.
	mgr.mu.Lock()
	mgr.adapters = defaultAdapters()
	mgr.mu.Unlock()
	pumpCmd(tab, tab.Refresh())
	view = tab.View(100, 24)
	if !strings.Contains(view, "Paired Devices") || !strings.Contains(view, "Mouse") {
		t.Fatalf("expected hotplugged paired devices, got:\n%s", view)
	}
	if strings.Contains(view, "Adapter") || strings.Contains(view, "hci0") {
		t.Fatalf("unexpected adapter section or name in view:\n%s", view)
	}

	tab.Update(keyRune('a'))
	if tab.mode != modeAdvanced {
		t.Fatalf("expected modeAdvanced after hotplug, got %d", tab.mode)
	}
	modalView := tab.View(100, 24)
	if !strings.Contains(modalView, "Advanced") || !strings.Contains(modalView, "hci0") {
		t.Fatalf("expected Advanced modal with hci0, got:\n%s", modalView)
	}
}

func TestSectionCyclingAndScanToggle(t *testing.T) {
	t.Parallel()
	mgr := newFakeManager(defaultAdapters())
	tab := newTestTab(t, mgr, "", "")

	// Not scanning: only Paired section exists.
	if tab.section != sectionPaired {
		t.Fatalf("expected initial sectionPaired, got %d", tab.section)
	}
	if help := tab.ShortHelp(); strings.Contains(help, "tab section") {
		t.Fatalf("unexpected 'tab section' in ShortHelp while not scanning: %q", help)
	}
	tab.Update(keyType(tea.KeyTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected tab to stay on sectionPaired when not scanning, got %d", tab.section)
	}
	tab.Update(keyType(tea.KeyShiftTab))
	if tab.section != sectionPaired {
		t.Fatalf("expected shift+tab to stay on sectionPaired when not scanning, got %d", tab.section)
	}

	// Start scanning: Paired <-> Discovered.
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
	tab.Update(keyType(tea.KeyTab)) // Discovered -> Paired
	if tab.section != sectionPaired {
		t.Fatalf("expected wrap to sectionPaired while scanning, got %d", tab.section)
	}
	tab.Update(keyRune('h')) // Paired -> Discovered
	if tab.section != sectionDiscovered {
		t.Fatalf("expected h to wrap to sectionDiscovered, got %d", tab.section)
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
	favPath := filepath.Join(t.TempDir(), "favs.txt")
	tab := newTestTab(t, mgr, "", favPath)

	// Default sorting (no favorites): AA (Mouse, connected, untrusted) then BB (Headphones, disconnected, trusted).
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

	// Select Headphones (index 1) and favorite it -> re-sorts to index 0 and persists.
	tab.Update(keyRune('j'))
	_, cmd = tab.Update(keyRune('f'))
	msgs := pumpCmd(tab, cmd)
	if tab.paired[0].Address != "BB:BB:BB:BB:BB:BB" {
		t.Fatalf("expected favorited Headphones sorted first, got %s", tab.paired[0].Address)
	}
	if _, err := os.Stat(favPath); err != nil {
		t.Fatalf("expected favorites file written: %v", err)
	}
	var gotFavStatus bool
	for _, m := range msgs {
		if sm, ok := m.(tui.StatusMsg); ok && strings.Contains(sm.Text, "favorited") {
			gotFavStatus = true
		}
	}
	if !gotFavStatus {
		t.Errorf("expected StatusMsg for favorite toggle")
	}

	// Reload from disk verifies persistence.
	reloaded := loadFavorites(favPath)
	if !isFavorite(reloaded, "BB:BB:BB:BB:BB:BB") {
		t.Fatalf("expected favorite persisted in %s", favPath)
	}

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
	if tab.paired[0].Alias != "Sony" {
		t.Fatalf("expected renamed alias Sony, got %q", tab.paired[0].Alias)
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
	tab := newTestTab(t, mgr, "", "")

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

func TestAdvancedAdapterModalAndMultiAdapterDevices(t *testing.T) {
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
	tab := newTestTab(t, mgr, "", "")

	if help := tab.ShortHelp(); !strings.Contains(help, "a advanced") {
		t.Fatalf("expected 'a advanced' in ShortHelp, got %q", help)
	}

	view := tab.View(100, 30)
	for _, want := range []string{"Mouse", "Headphones", "Dongle Headset"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in view, got:\n%s", want, view)
		}
	}
	for _, unwanted := range []string{"Adapter", "hci0", "hci1", "Laptop BT", "USB Dongle"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("unexpected %q in view:\n%s", unwanted, view)
		}
	}

	// Adapter shortcut keys do nothing in normal mode.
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

	// Open Advanced modal with 'a'; defaults to powered hci1 (index 1).
	tab.Update(keyRune('a'))
	if tab.mode != modeAdvanced || !tab.CapturesKeys() {
		t.Fatalf("expected modeAdvanced with CapturesKeys=true, got mode=%d", tab.mode)
	}
	if tab.selectedAdapter != 1 {
		t.Fatalf("expected default selectedAdapter=1 (hci1), got %d", tab.selectedAdapter)
	}

	// Render modal at narrow and wide sizes and verify clamping and contents.
	for _, size := range []struct{ w, h int }{{50, 18}, {120, 35}} {
		modalView := tab.View(size.w, size.h)
		lines := strings.Split(modalView, "\n")
		if len(lines) > size.h {
			t.Errorf("%dx%d: got %d lines, want <= %d", size.w, size.h, len(lines), size.h)
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > size.w {
				t.Errorf("%dx%d line %d width %d > %d: %q", size.w, size.h, i, w, size.w, l)
			}
		}
		for _, want := range []string{"Advanced", "hci0", "hci1"} {
			if !strings.Contains(modalView, want) {
				t.Errorf("%dx%d: expected %q in modal view:\n%s", size.w, size.h, want, modalView)
			}
		}
		if size.w >= 120 {
			for _, want := range []string{"Laptop BT", "USB Dongle"} {
				if !strings.Contains(modalView, want) {
					t.Errorf("%dx%d: expected %q in modal view:\n%s", size.w, size.h, want, modalView)
				}
			}
		}
	}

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

	// Close modal with Esc -> normal view excludes adapter info again.
	tab.Update(keyType(tea.KeyEsc))
	if tab.mode != modeNormal || tab.CapturesKeys() {
		t.Fatalf("expected modeNormal after Esc, got mode=%d", tab.mode)
	}
	view = tab.View(100, 30)
	for _, unwanted := range []string{"Adapter", "hci0", "hci1"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("unexpected %q after closing modal:\n%s", unwanted, view)
		}
	}

	// Scan follows the adapter selected in Advanced (now hci0).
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

	// 'a' toggles Advanced modal open and closed.
	tab.Update(keyRune('a'))
	if tab.mode != modeAdvanced {
		t.Fatalf("expected modeAdvanced on 'a', got %d", tab.mode)
	}
	tab.Update(keyRune('a'))
	if tab.mode != modeNormal {
		t.Fatalf("expected modeNormal on second 'a', got %d", tab.mode)
	}

	// Auto-close modal if all adapters disappear on refresh.
	tab.Update(keyRune('a'))
	mgr.mu.Lock()
	mgr.adapters = nil
	mgr.mu.Unlock()
	pumpCmd(tab, tab.Refresh())
	if tab.mode != modeNormal {
		t.Fatalf("expected modal auto-closed when adapters disappear, got mode=%d", tab.mode)
	}
}

func TestAuthModals(t *testing.T) {
	t.Parallel()

	t.Run("confirm passkey", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "", "")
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
		tab := newTestTab(t, mgr, "", "")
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
		tab := newTestTab(t, mgr, "", "")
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
		tab := newTestTab(t, mgr, "", "")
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
		tab := newTestTab(t, mgr, "", "")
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
	tab := newTestTab(t, mgr, "", "")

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
	tab := newTestTab(t, mgr, "", "")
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

	// Verify battery column renders when battery info exists and Adapter section is absent.
	view := tab.View(120, 35)
	if !strings.Contains(view, "85%") {
		t.Fatalf("expected battery percentage in view:\n%s", view)
	}
	if strings.Contains(view, "Adapter") {
		t.Fatalf("unexpected Adapter section in view:\n%s", view)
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
