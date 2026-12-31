package bluetooth_test

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"conf/internal/domain"
	"conf/internal/tui"
)

func multiAdapterFixture() []domain.BluetoothAdapter {
	adapters := defaultAdapters()
	adapters[0].Powered = false
	return append(adapters, domain.BluetoothAdapter{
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
}

func openExpandedAdapters(t *testing.T, tab tui.Tab) {
	t.Helper()
	tab.Update(keyType(tea.KeyTab))   // Paired -> Advanced (collapsed)
	tab.Update(keyType(tea.KeyEnter)) // Expand Advanced
	tab.Update(keyType(tea.KeyTab))   // Advanced -> Adapters
}

func TestAdvancedAdapterSectionAndMultiAdapterDevices(t *testing.T) {
	t.Parallel()

	t.Run("collapsed defaults and paired guards", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")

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

		// Pressing 'a' or adapter shortcuts while on Paired is a no-op.
		for _, r := range []rune{'a', 'o', 'p', 'd'} {
			_, cmd := tab.Update(keyRune(r))
			pumpCmd(tab, cmd)
		}
		if calls := mgr.getCalls(); len(calls) != 0 {
			t.Fatalf("expected no backend calls for a/o/p/d in normal mode, got %v", calls)
		}
	})

	t.Run("multi-adapter device routing and scan preference", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")

		// Dongle Headset (11:22:...) sorts first -> connect targets hci1.
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "connect:hci1:11:22:33:44:55:66") {
			t.Fatalf("expected connect:hci1:11:22:33:44:55:66, got %v", mgr.getCalls())
		}

		// Mouse (AA:AA:..., connected) sorts second -> disconnect targets hci0.
		tab.Update(keyRune('j'))
		_, cmd = tab.Update(keyType(tea.KeyEnter))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "disconnect:hci0:AA:AA:AA:AA:AA:AA") {
			t.Fatalf("expected disconnect:hci0:AA:AA:AA:AA:AA:AA, got %v", mgr.getCalls())
		}

		// Scan prefers powered adapter (hci1) and stops it when toggled off.
		_, cmd = tab.Update(keyRune('s'))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "start-discovery:hci1") {
			t.Fatalf("expected start-discovery:hci1, got %v", mgr.getCalls())
		}
		_, cmd = tab.Update(keyRune('s'))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "stop-discovery:hci1") {
			t.Fatalf("expected stop-discovery:hci1, got %v", mgr.getCalls())
		}
	})

	t.Run("collapsed header focus and expand", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")
		modal := tab.(tui.ModalTab)

		tab.Update(keyType(tea.KeyTab))
		collapsedHelp := tab.ShortHelp()
		if !strings.Contains(collapsedHelp, "enter expand") {
			t.Fatalf("expected 'enter expand' in collapsed ShortHelp, got %q", collapsedHelp)
		}
		for _, unwanted := range []string{"o power", "a advanced", "a hide advanced", "R refresh"} {
			if strings.Contains(collapsedHelp, unwanted) {
				t.Fatalf("unexpected %q in collapsed ShortHelp: %q", unwanted, collapsedHelp)
			}
		}

		// o/p/d, j/k, and wheel do nothing while collapsed.
		for _, r := range []rune{'o', 'p', 'd', 'j', 'k'} {
			_, cmd := tab.Update(keyRune(r))
			pumpCmd(tab, cmd)
		}
		tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
		if calls := mgr.getCalls(); len(calls) != 0 {
			t.Fatalf("expected no calls while Advanced collapsed, got %v", calls)
		}

		// Expand Advanced inline section with Enter; focus stays on container header.
		tab.Update(keyType(tea.KeyEnter))
		if modal.CapturesKeys() {
			t.Fatalf("expected inline Advanced section not to capture keys")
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

		// Adapter shortcuts do nothing on the Advanced container header.
		for _, r := range []rune{'o', 'p', 'd'} {
			_, cmd := tab.Update(keyRune(r))
			pumpCmd(tab, cmd)
		}
		if calls := mgr.getCalls(); len(calls) != 0 {
			t.Fatalf("expected no adapter calls on Advanced container header, got %v", calls)
		}
	})

	t.Run("adapters subsection view clamping and help", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")
		openExpandedAdapters(t, tab)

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
	})

	t.Run("section cycling with and without scanning", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")
		openExpandedAdapters(t, tab)

		// Adapters -> Paired
		tab.Update(keyType(tea.KeyTab))
		if !strings.Contains(tab.ShortHelp(), "enter connect") {
			t.Fatalf("expected Paired after Adapters tab wrap, got %q", tab.ShortHelp())
		}
		// Adapter shortcut keys do nothing while focused on Paired even with Advanced visible.
		for _, r := range []rune{'o', 'p', 'd'} {
			_, cmd := tab.Update(keyRune(r))
			pumpCmd(tab, cmd)
		}
		if calls := mgr.getCalls(); len(calls) != 0 {
			t.Fatalf("expected no adapter calls on Paired, got %v", calls)
		}

		// Reverse cycling: Paired -> Adapters -> Advanced
		tab.Update(keyType(tea.KeyShiftTab))
		if !strings.Contains(tab.ShortHelp(), "o power") {
			t.Fatalf("expected Adapters on shift+tab from Paired, got %q", tab.ShortHelp())
		}
		tab.Update(keyType(tea.KeyShiftTab))
		if !strings.Contains(tab.ShortHelp(), "enter collapse") {
			t.Fatalf("expected Advanced on shift+tab from Adapters, got %q", tab.ShortHelp())
		}
		tab.Update(keyRune('l'))
		if !strings.Contains(tab.ShortHelp(), "o power") {
			t.Fatalf("expected Adapters on l from Advanced, got %q", tab.ShortHelp())
		}
		tab.Update(keyRune('l'))
		if !strings.Contains(tab.ShortHelp(), "enter connect") {
			t.Fatalf("expected Paired on l from Adapters, got %q", tab.ShortHelp())
		}
		tab.Update(keyRune('h'))
		if !strings.Contains(tab.ShortHelp(), "o power") {
			t.Fatalf("expected Adapters on h from Paired, got %q", tab.ShortHelp())
		}

		// Include Discovered when scanning: Paired -> Discovered -> Advanced -> Adapters -> Paired.
		_, cmd := tab.Update(keyRune('s'))
		pumpCmd(tab, cmd)
		tab.Update(keyType(tea.KeyTab)) // Adapters -> Paired
		tab.Update(keyType(tea.KeyTab)) // Paired -> Discovered
		if !strings.Contains(tab.ShortHelp(), "enter pair") {
			t.Fatalf("expected Discovered while scanning, got %q", tab.ShortHelp())
		}
		tab.Update(keyType(tea.KeyTab)) // Discovered -> Advanced
		if !strings.Contains(tab.ShortHelp(), "enter collapse") {
			t.Fatalf("expected Advanced after Discovered while scanning, got %q", tab.ShortHelp())
		}
		tab.Update(keyType(tea.KeyTab)) // Advanced -> Adapters
		if !strings.Contains(tab.ShortHelp(), "o power") {
			t.Fatalf("expected Adapters after Advanced while scanning, got %q", tab.ShortHelp())
		}
		tab.Update(keyType(tea.KeyTab)) // Adapters -> Paired
		if !strings.Contains(tab.ShortHelp(), "enter connect") {
			t.Fatalf("expected Paired wrap while scanning, got %q", tab.ShortHelp())
		}
	})

	t.Run("toggle adapter flags and scan follows selection", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")
		openExpandedAdapters(t, tab)

		// Default selection is hci1 (powered adapter).
		for _, r := range []rune{'o', 'p', 'd'} {
			_, cmd := tab.Update(keyRune(r))
			pumpCmd(tab, cmd)
		}
		for _, want := range []string{
			"adapter-power:hci1:off",
			"adapter-pairable:hci1:on",
			"adapter-discoverable:hci1:on",
		} {
			if !slices.Contains(mgr.getCalls(), want) {
				t.Fatalf("expected call %q, got %v", want, mgr.getCalls())
			}
		}

		// Switch to hci0 and power it on.
		tab.Update(keyRune('k'))
		_, cmd := tab.Update(keyRune('o'))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "adapter-power:hci0:on") {
			t.Fatalf("expected adapter-power:hci0:on, got %v", mgr.getCalls())
		}

		// Scan follows selected adapter (hci0).
		_, cmd = tab.Update(keyRune('s'))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "start-discovery:hci0") {
			t.Fatalf("expected start-discovery:hci0, got %v", mgr.getCalls())
		}
		_, cmd = tab.Update(keyRune('s'))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "stop-discovery:hci0") {
			t.Fatalf("expected stop-discovery:hci0, got %v", mgr.getCalls())
		}
	})

	t.Run("mouse clicks wheel collapse and hot-unplug", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(multiAdapterFixture())
		tab := newTestTab(t, mgr, "")
		openExpandedAdapters(t, tab)

		tab.(tui.MouseOriginAware).SetContentOrigin(4, 2)
		view := tab.View(120, 35)

		// Click hci1 row from Paired to focus Adapters and select hci1.
		tab.Update(keyType(tea.KeyTab)) // back to Paired
		col, row, ok := findViewText(view, "hci1")
		if !ok {
			t.Fatalf("expected hci1 in view:\n%s", view)
		}
		tab.Update(tea.MouseMsg{
			X:      col + 4,
			Y:      row + 2,
			Button: tea.MouseButtonLeft,
			Action: tea.MouseActionPress,
		})
		if !strings.Contains(tab.ShortHelp(), "o power") {
			t.Fatalf("expected Adapters focused after clicking hci1, got %q", tab.ShortHelp())
		}
		// Wheel wraps from hci1 to hci0 -> toggling power targets hci0.
		tab.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
		_, cmd := tab.Update(keyRune('o'))
		pumpCmd(tab, cmd)
		if !slices.Contains(mgr.getCalls(), "adapter-power:hci0:on") {
			t.Fatalf("expected wheel down to wrap to hci0, got calls %v", mgr.getCalls())
		}

		// Click Adapters subsection header from Paired to focus without collapsing.
		tab.Update(keyType(tea.KeyTab)) // back to Paired
		col, row, ok = findViewText(view, "Adapters")
		if !ok {
			t.Fatalf("expected Adapters header in view:\n%s", view)
		}
		tab.Update(tea.MouseMsg{
			X:      col + 4,
			Y:      row + 2,
			Button: tea.MouseButtonLeft,
			Action: tea.MouseActionPress,
		})
		if !strings.Contains(tab.ShortHelp(), "o power") {
			t.Fatalf("expected Adapters focused after clicking header, got %q", tab.ShortHelp())
		}

		// Click Advanced header to collapse and re-expand.
		col, row, ok = findViewText(view, "Advanced [-]")
		if !ok {
			t.Fatalf("expected Advanced [-] header in view:\n%s", view)
		}
		tab.Update(tea.MouseMsg{
			X:      col + 4,
			Y:      row + 2,
			Button: tea.MouseButtonLeft,
			Action: tea.MouseActionPress,
		})
		if !strings.Contains(tab.View(100, 30), "Advanced [+]") {
			t.Fatalf("expected Advanced collapsed after clicking header:\n%s", tab.View(100, 30))
		}
		tab.Update(tea.MouseMsg{
			X:      col + 4,
			Y:      row + 2,
			Button: tea.MouseButtonLeft,
			Action: tea.MouseActionPress,
		})
		if !strings.Contains(tab.View(100, 30), "Advanced [-]") {
			t.Fatalf("expected Advanced re-expanded after second click:\n%s", tab.View(100, 30))
		}

		// Space and Enter collapse and re-expand Advanced.
		tab.Update(keyRune(' '))
		collapsedView := tab.View(100, 30)
		if !strings.Contains(collapsedView, "Advanced [+]") {
			t.Fatalf("expected collapsed header after Space:\n%s", collapsedView)
		}
		for _, unwanted := range []string{"Adapter", "hci0", "hci1"} {
			if strings.Contains(collapsedView, unwanted) {
				t.Fatalf("unexpected %q after collapsing Advanced:\n%s", unwanted, collapsedView)
			}
		}
		tab.Update(keyType(tea.KeyEnter)) // re-expand
		tab.Update(keyType(tea.KeyTab))   // focus Adapters

		// Auto-collapse and return to Paired if all adapters disappear on refresh.
		mgr.setAdapters(nil)
		pumpCmd(tab, tab.(tui.RefreshableTab).Refresh())
		if view := tab.View(100, 30); !strings.Contains(view, "No Bluetooth adapters found") {
			t.Fatalf("expected empty adapter message after unplug, got:\n%s", view)
		}
		if !strings.Contains(tab.ShortHelp(), "enter connect") {
			t.Fatalf("expected focus returned to Paired after unplug, got %q", tab.ShortHelp())
		}
	})
}
