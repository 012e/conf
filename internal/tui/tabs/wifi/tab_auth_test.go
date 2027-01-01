package wifi_test

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
)

func TestEnterpriseSubmitAndAutoConnect(t *testing.T) {
	t.Parallel()

	mgr := newFakeWifiManager(sampleStationDevice())
	close(mgr.agentCh)
	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), os.Stat)
	tab.(tui.FocusableTab).SetFocused(true)
	loadTab(t, tab)

	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Known -> New
	_, _ = tab.Update(keyRune("j"))                 // Guest -> Corp (8021x)
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !tab.(tui.ModalTab).CapturesKeys() || !strings.Contains(tab.View(100, 30), "Configure Corp") {
		t.Fatalf("expected enterprise modal, got view:\n%s", tab.View(100, 30))
	}

	// Cycle method from TLS (0) -> TTLS (1) -> PEAP (2) -> PWD (3).
	for range 3 {
		_, _ = tab.Update(keyRune("l"))
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // identity
	typeText(t, tab, "dave")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // password
	typeText(t, tab, "pw123")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Apply button
	_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, m := range execCmdMsgs(cmd) {
		_, c2 := tab.Update(m)
		_ = execCmdMsgs(c2)
	}
	if !mgr.hasCall("save-eap:Corp:PWD") {
		t.Errorf("expected save-eap:Corp:PWD, got %v", mgr.callList())
	}
	if !mgr.hasCall("connect:/net/connman/iwd/0/1/corp_8021x") {
		t.Errorf("expected auto-connect to Corp after EAP save, got %v", mgr.callList())
	}
}

func TestEnterpriseSavedDoesNotSwitchToKnownBeforeConnect(t *testing.T) {
	t.Parallel()

	dev := sampleStationDevice()
	dev.Station.NewNetworks = []domain.WifiNetwork{
		{Path: "/net/corp", Name: "Corp", Type: domain.WifiNetworkEAP, SignalStrength: -6000},
	}
	mgr := newFakeWifiManager(dev)
	close(mgr.agentCh)
	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), func(string) (os.FileInfo, error) { return nil, nil })
	loadTab(t, tab)

	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Known -> New (Corp)
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected enterprise modal to open")
	}
	for range 3 {
		_, _ = tab.Update(keyRune("l")) // PWD
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // identity
	typeText(t, tab, "dave")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // password
	typeText(t, tab, "pw123")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // Apply
	_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, m := range execCmdMsgs(cmd) {
		_, _ = tab.Update(m)
	}
	if tab.(tui.ModalTab).CapturesKeys() {
		t.Fatal("expected enterprise modal to close after save")
	}
	if !strings.Contains(tab.ShortHelp(), "enter connect") {
		t.Fatalf("expected focus to remain on New Networks before connect succeeds, got ShortHelp=%q", tab.ShortHelp())
	}
}

func TestAuthModalsSubmitAndCancel(t *testing.T) {
	t.Parallel()

	mgr := newFakeWifiManager(sampleStationDevice())
	var closeAgentOnce sync.Once
	closeAgent := func() { closeAgentOnce.Do(func() { close(mgr.agentCh) }) }
	runner := newAsyncRunner(t, closeAgent)

	tab := newTestTab(t, newTestEnv(mgr), term.Plain(), t.TempDir(), nil)
	tab.(tui.FocusableTab).SetFocused(true)
	refreshCmd := tab.(tui.RefreshableTab).Refresh()
	_, followCmd := tab.Update(refreshCmd())
	runner.spawn(followCmd)

	sendAuth := func(req domain.WifiAuthRequest) {
		t.Helper()
		mgr.agentCh <- req
		for !tab.(tui.ModalTab).CapturesKeys() {
			_, next := tab.Update(runner.nextMsg(t, 2*time.Second))
			runner.spawn(next)
		}
	}

	// 1. Passphrase submit + toggle visibility.
	reply1 := make(chan domain.WifiAuthResponse, 1)
	sendAuth(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkName: "Guest",
		Reply:       reply1,
	})
	typeText(t, tab, "abc")
	if !strings.Contains(tab.View(80, 24), "***") {
		t.Errorf("expected masked passphrase")
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.Contains(tab.View(80, 24), "abc") {
		t.Errorf("expected revealed passphrase after Tab")
	}
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	resp1 := <-reply1
	if !resp1.Submitted || resp1.Passphrase != "abc" {
		t.Fatalf("unexpected passphrase reply: %+v", resp1)
	}

	// 2. Private key passphrase cancel.
	reply2 := make(chan domain.WifiAuthResponse, 1)
	sendAuth(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPrivateKeyPassphrase,
		NetworkName: "Corp",
		Reply:       reply2,
	})
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if resp2 := <-reply2; !resp2.Canceled {
		t.Fatalf("expected canceled private key reply, got %+v", resp2)
	}

	// 3. User password submit with prefilled username.
	reply3 := make(chan domain.WifiAuthResponse, 1)
	sendAuth(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthUserPassword,
		NetworkName: "Corp",
		Username:    "alice",
		Reply:       reply3,
	})
	typeText(t, tab, "pw")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if resp3 := <-reply3; !resp3.Submitted || resp3.Password != "pw" {
		t.Fatalf("unexpected user password reply: %+v", resp3)
	}

	// 4. Username & password submit.
	reply4 := make(chan domain.WifiAuthResponse, 1)
	sendAuth(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthUserNameAndPassword,
		NetworkName: "Corp",
		Reply:       reply4,
	})
	typeText(t, tab, "bob")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	typeText(t, tab, "secret")
	_, _ = tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if resp4 := <-reply4; !resp4.Submitted || resp4.Username != "bob" || resp4.Password != "secret" {
		t.Fatalf("unexpected user+pass reply: %+v", resp4)
	}

	// 5. Ctrl+C cancels pending auth and quits.
	reply5 := make(chan domain.WifiAuthResponse, 1)
	sendAuth(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkName: "Guest",
		Reply:       reply5,
	})
	_, cmd := tab.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("expected quit cmd on Ctrl+C")
	}
	if resp5 := <-reply5; !resp5.Canceled {
		t.Fatalf("expected canceled reply on Ctrl+C, got %+v", resp5)
	}
}
