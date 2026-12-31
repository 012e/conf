package wifi_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
)

func TestDeviceSwitchModeAndAPWorkflows(t *testing.T) {
	t.Parallel()

	dev := sampleStationDevice()
	mgr := newFakeWifiManager(dev)
	close(mgr.agentCh)
	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
	tab.(tui.FocusableTab).SetFocused(true)
	loadTab(t, tab)

	// Advanced section is collapsed by default and hides the Devices subsection.
	if !strings.Contains(tab.ShortHelp(), "dis/connect") {
		t.Fatalf("expected Known Networks focused initially, got ShortHelp=%q", tab.ShortHelp())
	}
	collapsedView := tab.View(100, 30)
	if !strings.Contains(collapsedView, "Advanced [+]") {
		t.Fatalf("expected collapsed Advanced header, got:\n%s", collapsedView)
	}
	if strings.Contains(collapsedView, "Devices") || strings.Contains(collapsedView, "wlan0") {
		t.Fatalf("unexpected device details while Advanced collapsed:\n%s", collapsedView)
	}

	// Tab to Advanced, expand with enter, then tab into Devices subsection.
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Known -> New
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // New -> Advanced
	if !strings.Contains(tab.ShortHelp(), "enter expand") {
		t.Fatalf("expected collapsed Advanced focused, got ShortHelp=%q", tab.ShortHelp())
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(tab.ShortHelp(), "enter collapse") {
		t.Fatalf("expected Advanced expanded, got ShortHelp=%q", tab.ShortHelp())
	}
	expandedView := tab.View(100, 30)
	for _, want := range []string{"Advanced [-]", "Devices", "wlan0"} {
		if !strings.Contains(expandedView, want) {
			t.Fatalf("expected %q in expanded Advanced view:\n%s", want, expandedView)
		}
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Advanced -> Devices
	if !strings.Contains(tab.ShortHelp(), "j/k device") {
		t.Fatalf("expected Devices subsection focused after tab, got ShortHelp=%q", tab.ShortHelp())
	}

	// Devices subsection: Adapter Info modal + power toggle.
	_, _ = tab.Update(keyRune("i"))
	if !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected adapter info modal to capture keys")
	}
	infoView := tab.View(100, 30)
	if !strings.Contains(infoView, "AX210") || !strings.Contains(infoView, "Intel") {
		t.Errorf("adapter info missing model/vendor:\n%s", infoView)
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	_, cmd := tab.Update(keyRune("o"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("power:/net/connman/iwd/0/1:false") {
		t.Errorf("expected power off call, got %v", mgr.callList())
	}

	// Switch mode modal -> AP mode.
	_, _ = tab.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected switch mode modal to capture keys")
	}
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("mode:/net/connman/iwd/0/1:ap") {
		t.Errorf("expected mode switch to ap, got %v", mgr.callList())
	}

	// Reload in AP mode with connected client.
	scanTrue := true
	mgr.mu.Lock()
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
	mgr.mu.Unlock()
	loadTab(t, tab)
	apView := tab.View(100, 30)
	for _, want := range []string{"Access Point", "MyHotspot", "2.44 GHz", "CCMP", "Connected Devices", "12:34:56:78:9A:BC"} {
		if !strings.Contains(apView, want) {
			t.Errorf("AP view missing %q:\n%s", want, apView)
		}
	}

	// Start AP modal.
	_, _ = tab.Update(keyRune("n"))
	if !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected start AP modal to capture keys")
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(tab.View(100, 30), "SSID cannot be empty") {
		t.Fatalf("expected empty SSID validation error in view:\n%s", tab.View(100, 30))
	}
	typeText(t, tab, "Hotspot2")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	typeText(t, tab, "pass1234")
	_, cmd = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = execCmdMsgs(cmd)
	mgr.mu.Lock()
	apPSK := mgr.lastAPPSK
	mgr.mu.Unlock()
	if !mgr.hasCall("ap-start:/net/connman/iwd/0/1:Hotspot2") || apPSK != "pass1234" {
		t.Errorf("unexpected start AP call: calls=%v psk=%q", mgr.callList(), apPSK)
	}

	// Stop AP and scan AP.
	_, cmd = tab.Update(keyRune("x"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("ap-stop:/net/connman/iwd/0/1") {
		t.Errorf("expected ap-stop call, got %v", mgr.callList())
	}
	_, cmd = tab.Update(keyRune("s"))
	_ = execCmdMsgs(cmd)
	if !mgr.hasCall("ap-scan:/net/connman/iwd/0/1") {
		t.Errorf("expected ap-scan call, got %v", mgr.callList())
	}

	// Scroll AP connected clients.
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.Contains(tab.ShortHelp(), "j/k scroll") {
		t.Fatalf("expected AP clients section focused, got ShortHelp=%q", tab.ShortHelp())
	}
	_, _ = tab.Update(keyRune("j"))
	if !strings.Contains(tab.View(100, 30), "▸ FE:DC:BA:98:76:54") {
		t.Fatalf("expected second AP client selected after j:\n%s", tab.View(100, 30))
	}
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
	var closeWatchOnce sync.Once
	closeWatch := func() { closeWatchOnce.Do(func() { close(mgr.watchCh) }) }
	runner := newAsyncRunner(t, closeWatch)

	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)

	// Initial load registers watcher and starts scanPending spinner immediately.
	msg := tab.(tui.RefreshableTab).Refresh()()
	_, followCmd := tab.Update(msg)
	runner.spawn(followCmd)
	view := tab.View(100, 30)
	if !strings.Contains(view, "New Networks |") {
		t.Fatalf("expected spinner in New Networks header, got:\n%s", view)
	}

	// Block the next ListDevices call so we can observe refreshInFlight + refreshQueued behavior.
	listBlock := make(chan struct{})
	var releaseListOnce sync.Once
	releaseList := func() { releaseListOnce.Do(func() { close(listBlock) }) }
	t.Cleanup(releaseList)
	listHit := make(chan int, 8)
	mgr.mu.Lock()
	mgr.listBlock = listBlock
	mgr.listHit = listHit
	mgr.mu.Unlock()

	// ScanFinished clears scanPending and triggers a refresh (call #2, blocked).
	mgr.watchCh <- domain.WifiEvent{Kind: domain.WifiEventScanFinished, DevicePath: dev.Path}
	hitDeadline := time.After(2 * time.Second)
	for blocked := false; !blocked; {
		select {
		case <-listHit:
			blocked = true
		case m := <-runner.msgCh:
			_, next := tab.Update(m)
			runner.spawn(next)
		case <-hitDeadline:
			t.Fatalf("timed out waiting for blocked ListDevices call #2 (got %d calls)", mgr.getListCalls())
		}
	}

	// Send StateChanged while refresh call #2 is still blocked so it queues call #3.
	mgr.watchCh <- domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: dev.Path}
	// Pump until the watcher message is delivered into the tab while call #2 is still blocked.
	for {
		m := runner.nextMsg(t, 2*time.Second)
		_, next := tab.Update(m)
		runner.spawn(next)
		if _, isNote := m.(tui.NotificationMsg); !isNote {
			if _, isMut := m.(tui.MutatedMsg); !isMut {
				break
			}
		}
	}
	// Release call #2 and verify call #3 fires from the queued refresh.
	releaseList()

	deadline := time.After(2 * time.Second)
waitCall3:
	for mgr.getListCalls() < 3 {
		select {
		case n := <-listHit:
			if n >= 3 {
				break waitCall3
			}
		case m := <-runner.msgCh:
			_, next := tab.Update(m)
			runner.spawn(next)
		case <-deadline:
			t.Fatalf("expected queued refresh call #3 after StateChanged during in-flight refresh; got %d ListDevices calls", mgr.getListCalls())
		}
	}

	// Close stops the watcher.
	if err := tab.(tui.CloserTab).Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	mgr.mu.Lock()
	stopped := mgr.watchStopped
	mgr.mu.Unlock()
	if !stopped {
		t.Fatal("expected watcher stop func to be called on Close")
	}
}
