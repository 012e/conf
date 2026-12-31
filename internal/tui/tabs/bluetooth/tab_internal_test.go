package bluetooth

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
)

type internalFakeManager struct {
	adapters []domain.BluetoothAdapter
	calls    []string
}

func (f *internalFakeManager) Status() (domain.BluetoothStatus, error) {
	return domain.BluetoothStatus{Backend: "fake"}, nil
}

func (f *internalFakeManager) SetPower(mode string) (domain.BluetoothStatus, error) {
	f.calls = append(f.calls, "set-power:"+mode)
	return f.Status()
}

func (f *internalFakeManager) ListAdapters(context.Context) ([]domain.BluetoothAdapter, error) {
	out := make([]domain.BluetoothAdapter, len(f.adapters))
	for i, a := range f.adapters {
		a.Devices = append([]domain.BluetoothDevice(nil), a.Devices...)
		out[i] = a
	}
	return out, nil
}

func (f *internalFakeManager) SetAdapterPower(context.Context, string, bool) error {
	f.calls = append(f.calls, "adapter-power")
	return nil
}

func (f *internalFakeManager) SetAdapterPairable(context.Context, string, bool) error {
	f.calls = append(f.calls, "adapter-pairable")
	return nil
}

func (f *internalFakeManager) SetAdapterDiscoverable(context.Context, string, bool) error {
	f.calls = append(f.calls, "adapter-discoverable")
	return nil
}

func (f *internalFakeManager) StartDiscovery(context.Context, string) error {
	f.calls = append(f.calls, "start-discovery")
	return nil
}

func (f *internalFakeManager) StopDiscovery(context.Context, string) error {
	f.calls = append(f.calls, "stop-discovery")
	return nil
}

func (f *internalFakeManager) ConnectDevice(context.Context, string, string) error {
	f.calls = append(f.calls, "connect")
	return nil
}

func (f *internalFakeManager) DisconnectDevice(context.Context, string, string) error {
	f.calls = append(f.calls, "disconnect")
	return nil
}

func (f *internalFakeManager) PairDevice(context.Context, string, string) error {
	f.calls = append(f.calls, "pair")
	return nil
}

func (f *internalFakeManager) RemoveDevice(context.Context, string, string) error {
	f.calls = append(f.calls, "remove")
	return nil
}

func (f *internalFakeManager) SetDeviceTrusted(context.Context, string, string, bool) error {
	f.calls = append(f.calls, "trust")
	return nil
}

func (f *internalFakeManager) SetDeviceAlias(context.Context, string, string, string) error {
	f.calls = append(f.calls, "alias")
	return nil
}

func newInternalTestTab(t *testing.T, mgr *internalFakeManager) *Tab {
	t.Helper()
	reg := registry.New[domain.Bluetooth](domain.DomainBluetooth)
	reg.Register(registry.Factory[domain.Bluetooth]{
		Name:     "fake-bt",
		Priority: 10,
		Probe:    func() registry.ProbeResult { return registry.OK("ok") },
		New:      func() (domain.Bluetooth, error) { return mgr, nil },
	})
	env := &cli.Env{Bluetooth: reg}
	tab := newTabWithOptions(env, term.Plain(), tabOptions{
		rfkillDir:       t.TempDir(),
		refreshInterval: -1,
		spinnerInterval: -1,
	})
	tab.SetFocused(true)
	tab.Update(tab.loadCmd()())
	return tab
}

func TestFormatConnectError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		alias     string
		afterPair bool
		rfkill    domain.BluetoothRFKillState
		err       error
		want      string
	}{
		{
			name:  "page timeout",
			alias: "Headphones",
			err:   errors.New("br-connection-page-timeout"),
			want:  "couldn't connect to Headphones: device didn't respond (check power and range)",
		},
		{
			name:  "profile unavailable",
			alias: "Headphones",
			err:   errors.New("br-connection-profile-unavailable"),
			want:  "couldn't connect to Headphones: profile unavailable (check PipeWire/PulseAudio)",
		},
		{
			name:   "adapter off without rfkill",
			alias:  "Headphones",
			rfkill: domain.BluetoothRFKillUnblocked,
			err:    domain.ErrBluetoothAdapterOff,
			want:   "couldn't connect to Headphones: bluetooth adapter is turned off",
		},
		{
			name:   "adapter off with soft rfkill",
			alias:  "Headphones",
			rfkill: domain.BluetoothRFKillSoftBlocked,
			err:    domain.ErrBluetoothAdapterOff,
			want:   "couldn't connect to Headphones: bluetooth is blocked by rfkill",
		},
		{
			name:   "adapter off with hard rfkill",
			alias:  "Headphones",
			rfkill: domain.BluetoothRFKillHardBlocked,
			err:    domain.ErrBluetoothAdapterOff,
			want:   "couldn't connect to Headphones: bluetooth is blocked by rfkill",
		},
		{
			name:  "already connected",
			alias: "Headphones",
			err:   domain.ErrBluetoothAlreadyConnected,
			want:  "Headphones is already connected",
		},
		{
			name:      "already connected after pair",
			alias:     "Alpha Keyboard",
			afterPair: true,
			err:       domain.ErrBluetoothAlreadyConnected,
			want:      "paired Alpha Keyboard (already connected)",
		},
		{
			name:  "generic connect failed",
			alias: "Headphones",
			err:   domain.ErrBluetoothConnectFailed,
			want:  "couldn't connect to Headphones — check that it's powered on and in range",
		},
		{
			name:      "generic connect failed after pair",
			alias:     "Alpha Keyboard",
			afterPair: true,
			err:       domain.ErrBluetoothConnectFailed,
			want:      "paired Alpha Keyboard, but couldn't connect — check power and range",
		},
		{
			name:  "multiline bluetoothctl error",
			alias: "Headphones",
			err:   errors.New("bluetoothctl connect BB:BB:BB:BB:BB:BB: exit status 1: Attempting to connect to BB:BB:BB:BB:BB:BB\nFailed to connect: org.bluez.Error.Failed br-connection-refused"),
			want:  "couldn't connect to Headphones: device refused the connection",
		},
		{
			name:  "context deadline exceeded",
			alias: "Headphones",
			err:   context.DeadlineExceeded,
			want:  "couldn't connect to Headphones: device didn't respond (check power and range)",
		},
		{
			name:      "post-pair page timeout",
			alias:     "Alpha Keyboard",
			afterPair: true,
			rfkill:    domain.BluetoothRFKillUnblocked,
			err:       errors.New("br-connection-page-timeout"),
			want:      "paired Alpha Keyboard, but couldn't connect: device didn't respond (check power and range)",
		},
		{
			name:  "empty alias falls back to device",
			alias: "   ",
			err:   domain.ErrBluetoothConnectFailed,
			want:  "couldn't connect to device — check that it's powered on and in range",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := formatConnectError(tc.alias, tc.afterPair, tc.rfkill, tc.err)
			if got != tc.want {
				t.Fatalf("formatConnectError(%q, %v, %q, %v) = %q, want %q",
					tc.alias, tc.afterPair, tc.rfkill, tc.err, got, tc.want)
			}
			if strings.ContainsAny(got, "\r\n") {
				t.Fatalf("formatted error must be single-line, got %q", got)
			}
		})
	}
}

func TestAdvancedMultipleSections(t *testing.T) {
	t.Parallel()
	mgr := &internalFakeManager{
		adapters: []domain.BluetoothAdapter{
			{
				Name:    "hci0",
				Address: "00:11:22:33:44:55",
				Alias:   "Laptop BT",
				Powered: true,
			},
		},
	}
	tab := newInternalTestTab(t, mgr)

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
	tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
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
	tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	if tab.section != sectionAdvancedAdapters {
		t.Fatalf("expected Adapters focused, got %d", tab.section)
	}
	tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	if tab.section != sectionDiagnostics {
		t.Fatalf("expected Diagnostics focused, got %d", tab.section)
	}
	if help := tab.ShortHelp(); !strings.Contains(help, "x run diag") {
		t.Fatalf("expected Diagnostics ShortHelp, got %q", help)
	}
	// Key routing goes to Diagnostics, not Adapters.
	tab.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	tab.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if diagIdx != 1 || diagActions != 1 {
		t.Fatalf("expected diagIdx=1 diagActions=1, got idx=%d actions=%d", diagIdx, diagActions)
	}
	tab.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if len(mgr.calls) != 0 {
		t.Fatalf("expected no adapter calls when focused on Diagnostics, got %v", mgr.calls)
	}

	// Shift+Tab cycles back cleanly.
	tab.Update(tea.KeyMsg{Type: tea.KeyTab})
	if tab.section != sectionPaired {
		t.Fatalf("expected wrap to Paired, got %d", tab.section)
	}
	tab.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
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
	mgr.adapters = nil
	tab.Update(tab.loadCmd()())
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
