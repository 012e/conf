package wifi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/dbusmock"
	"conf/internal/dbusx"
	"conf/internal/domain"
	"conf/internal/registry"
)

func newTestNMBackend(t *testing.T) (*dbusmock.NMBus, *nmBackend) {
	t.Helper()
	bus := dbusmock.StartNM(t)
	factory := networkManagerFactoryWithDial(dbusx.DialAddress(bus.Addr()))
	w, err := factory.New()
	if err != nil {
		t.Fatalf("factory.New: %v", err)
	}
	b, ok := w.(*nmBackend)
	if !ok {
		t.Fatalf("expected *nmBackend, got %T", w)
	}
	t.Cleanup(func() { _ = b.Close() })
	return bus, b
}

func findNMNetworkBySSID(dev domain.WifiDevice, ssid string) (domain.WifiNetwork, bool) {
	if dev.Station == nil {
		return domain.WifiNetwork{}, false
	}
	for _, n := range dev.Station.KnownNetworks {
		if n.Name == ssid {
			return n, true
		}
	}
	for _, n := range dev.Station.NewNetworks {
		if n.Name == ssid {
			return n, true
		}
	}
	return domain.WifiNetwork{}, false
}

func findNMKnownBySSID(dev domain.WifiDevice, ssid string) (domain.WifiKnownNetwork, bool) {
	if dev.Station == nil {
		return domain.WifiKnownNetwork{}, false
	}
	for _, n := range dev.Station.KnownNetworks {
		if n.Known != nil && n.Known.Name == ssid {
			return *n.Known, true
		}
	}
	for _, kn := range dev.Station.UnavailableKnownNetworks {
		if kn.Name == ssid {
			return kn, true
		}
	}
	return domain.WifiKnownNetwork{}, false
}

func TestNMBus_Probe(t *testing.T) {
	t.Parallel()

	bus := dbusmock.StartNM(t)

	okFactory := networkManagerFactoryWithDial(dbusx.DialAddress(bus.Addr()))
	res := okFactory.Probe()
	if !res.OK {
		t.Fatalf("expected Probe OK, got fail: %s", res.Reason)
	}

	badFactory := networkManagerFactoryWithDial(dbusx.DialAddress("unix:path=/nonexistent/conf-nm-probe.sock"))
	badRes := badFactory.Probe()
	if badRes.OK || badRes.Kind != registry.KindUnreachable || badRes.Tool != "NetworkManager" {
		t.Fatalf("expected Probe fail for bad bus address, got OK: %s", badRes.Reason)
	}
}

func TestNMBus_StatusPowerAndListDevices(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)

	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Backend != nmBackendName {
		t.Fatalf("Backend = %q, want %q", st.Backend, nmBackendName)
	}
	if st.Mode != string(domain.WifiModeStation) {
		t.Fatalf("Mode = %q, want station", st.Mode)
	}
	if !st.Powered {
		t.Fatal("expected Powered = true")
	}

	devices, err := b.ListDevices(context.Background())
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("len(devices) = %d, want 1", len(devices))
	}
	dev := devices[0]
	if dev.Station == nil {
		t.Fatal("expected non-nil Station")
	}
	if dev.Station.ConnectedNetworkName != "HomeNet" {
		t.Fatalf("ConnectedNetworkName = %q, want HomeNet", dev.Station.ConnectedNetworkName)
	}
	if dev.Station.Diagnostic == nil {
		t.Fatal("expected non-nil Diagnostic when connected")
	}
	if _, ok := findNMNetworkBySSID(dev, "GuestPSK"); !ok {
		t.Fatal("expected GuestPSK in discovered networks")
	}
	if _, ok := findNMKnownBySSID(dev, "OldNet"); !ok {
		t.Fatal("expected OldNet in known networks")
	}
	if len(dev.Station.HiddenNetworks) == 0 {
		t.Fatal("expected at least one hidden network")
	}

	// Power off
	st, err = b.SetPower("off")
	if err != nil {
		t.Fatalf("SetPower(off): %v", err)
	}
	if st.Powered || bus.Powered() {
		t.Fatalf("expected powered off, status=%v bus=%v", st.Powered, bus.Powered())
	}

	// Power on
	st, err = b.SetPower("on")
	if err != nil {
		t.Fatalf("SetPower(on): %v", err)
	}
	if !st.Powered || !bus.Powered() {
		t.Fatalf("expected powered on, status=%v bus=%v", st.Powered, bus.Powered())
	}

	// Power toggle off -> on
	st, err = b.SetPower("toggle")
	if err != nil {
		t.Fatalf("SetPower(toggle 1): %v", err)
	}
	if st.Powered || bus.Powered() {
		t.Fatalf("expected powered off after toggle, status=%v bus=%v", st.Powered, bus.Powered())
	}

	st, err = b.SetPower("toggle")
	if err != nil {
		t.Fatalf("SetPower(toggle 2): %v", err)
	}
	if !st.Powered || !bus.Powered() {
		t.Fatalf("expected powered on after second toggle, status=%v bus=%v", st.Powered, bus.Powered())
	}
}

func TestNMBus_StationOperations(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)
	ctx := context.Background()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	dev := devices[0]

	if err := b.ScanStation(ctx, dev.Path); err != nil {
		t.Fatalf("ScanStation: %v", err)
	}
	if got := bus.ScanCount(); got != 1 {
		t.Fatalf("ScanCount = %d, want 1", got)
	}

	if err := b.DisconnectStation(ctx, dev.Path); err != nil {
		t.Fatalf("DisconnectStation: %v", err)
	}
	if got := bus.ConnectedName(); got != "" {
		t.Fatalf("ConnectedName = %q, want empty", got)
	}

	homeKnown, ok := findNMKnownBySSID(dev, "HomeNet")
	if !ok {
		t.Fatal("HomeNet known network not found")
	}
	if err := b.SetKnownNetworkAutoConnect(ctx, homeKnown.Path, false); err != nil {
		t.Fatalf("SetKnownNetworkAutoConnect(false): %v", err)
	}
	if ac, ok := bus.Known("HomeNet"); !ok || ac {
		t.Fatalf("expected HomeNet autoconnect=false, got ok=%v ac=%v", ok, ac)
	}
	if err := b.SetKnownNetworkAutoConnect(ctx, homeKnown.Path, true); err != nil {
		t.Fatalf("SetKnownNetworkAutoConnect(true): %v", err)
	}
	if ac, ok := bus.Known("HomeNet"); !ok || !ac {
		t.Fatalf("expected HomeNet autoconnect=true, got ok=%v ac=%v", ok, ac)
	}

	oldKnown, ok := findNMKnownBySSID(dev, "OldNet")
	if !ok {
		t.Fatal("OldNet known network not found")
	}
	if err := b.ForgetKnownNetwork(ctx, oldKnown.Path); err != nil {
		t.Fatalf("ForgetKnownNetwork: %v", err)
	}
	if _, ok := bus.Known("OldNet"); ok {
		t.Fatal("expected OldNet to be forgotten")
	}

	pass, err := b.ReadNetworkPassphrase(ctx, "HomeNet")
	if err != nil {
		t.Fatalf("ReadNetworkPassphrase(HomeNet): %v", err)
	}
	if pass != "homesecret" {
		t.Fatalf("ReadNetworkPassphrase = %q, want homesecret", pass)
	}

	if err := b.ConnectHiddenNetwork(ctx, dev.Path, "HiddenCorp"); err != nil {
		t.Fatalf("ConnectHiddenNetwork: %v", err)
	}
	if got := bus.LastHidden(); got != "HiddenCorp" {
		t.Fatalf("LastHidden = %q, want HiddenCorp", got)
	}
}

func TestNMBus_AgentConnectGuestPSK(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)
	ctx := context.Background()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	guest, ok := findNMNetworkBySSID(devices[0], "GuestPSK")
	if !ok {
		t.Fatal("GuestPSK network not found")
	}

	reqCh, stopAgent, err := b.StartAgent(ctx)
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	defer stopAgent()

	if !bus.AgentRegistered() {
		t.Fatal("expected NM secret agent to be registered")
	}

	replyOnce := func(resp domain.WifiAuthResponse) chan error {
		errCh := make(chan error, 1)
		go func() {
			select {
			case req, ok := <-reqCh:
				if !ok {
					errCh <- context.Canceled
					return
				}
				if req.NetworkName != "GuestPSK" {
					t.Errorf("prompt NetworkName = %q, want GuestPSK", req.NetworkName)
				}
				if req.Kind != domain.WifiAuthPassphrase {
					t.Errorf("prompt Kind = %v, want %v", req.Kind, domain.WifiAuthPassphrase)
				}
				req.Reply <- resp
				errCh <- nil
			case <-time.After(2 * time.Second):
				errCh <- context.DeadlineExceeded
			}
		}()
		return errCh
	}

	// Canceled prompt fails.
	promptDone := replyOnce(domain.WifiAuthResponse{Canceled: true})
	if err := b.ConnectNetwork(ctx, guest.Path); err == nil {
		t.Fatal("expected error for canceled prompt")
	}
	if err := <-promptDone; err != nil {
		t.Fatalf("waiting for canceled prompt: %v", err)
	}
	if got := bus.ConnectedName(); got == "GuestPSK" {
		t.Fatal("should not be connected to GuestPSK after canceled prompt")
	}

	// Wrong passphrase fails.
	promptDone = replyOnce(domain.WifiAuthResponse{Submitted: true, Passphrase: "wrong"})
	if err := b.ConnectNetwork(ctx, guest.Path); err == nil {
		t.Fatal("expected error for wrong passphrase")
	}
	if err := <-promptDone; err != nil {
		t.Fatalf("waiting for wrong-passphrase prompt: %v", err)
	}
	if got := bus.ConnectedName(); got == "GuestPSK" {
		t.Fatal("should not be connected to GuestPSK after wrong passphrase")
	}

	// Valid passphrase succeeds.
	promptDone = replyOnce(domain.WifiAuthResponse{Submitted: true, Passphrase: "guestpass"})
	if err := b.ConnectNetwork(ctx, guest.Path); err != nil {
		t.Fatalf("ConnectNetwork(GuestPSK): %v", err)
	}
	if err := <-promptDone; err != nil {
		t.Fatalf("waiting for valid-passphrase prompt: %v", err)
	}
	if got := bus.ConnectedName(); got != "GuestPSK" {
		t.Fatalf("ConnectedName = %q, want GuestPSK", got)
	}

	stopAgent()
	if bus.AgentRegistered() {
		t.Fatal("expected NM secret agent to be unregistered after stop")
	}
}

func TestNMBus_SaveEnterpriseProfile(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)
	ctx := context.Background()

	err := b.SaveEnterpriseProfile(ctx, domain.WifiEnterpriseProfile{
		SSID:     "CorpEAP",
		Method:   domain.WifiEAPPWD,
		Identity: "alice@example.com",
		Password: "secretpassword",
	})
	if err != nil {
		t.Fatalf("SaveEnterpriseProfile: %v", err)
	}

	method, identity, ok := bus.EnterpriseProfile("CorpEAP")
	if !ok {
		t.Fatal("expected CorpEAP enterprise profile to be stored")
	}
	if method != "pwd" {
		t.Fatalf("EAP method = %q, want pwd", method)
	}
	if identity != "alice@example.com" {
		t.Fatalf("EAP identity = %q, want alice@example.com", identity)
	}
}

func TestNMBus_APModeAndLifecycle(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)
	ctx := context.Background()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	devPath := devices[0].Path

	if err := b.SetDeviceMode(ctx, devPath, domain.WifiModeAP); err != nil {
		t.Fatalf("SetDeviceMode(ap): %v", err)
	}

	if err := b.StartAP(ctx, devPath, "NMHotspot", "hotspotpass"); err != nil {
		t.Fatalf("StartAP: %v", err)
	}
	started, ssid := bus.APStarted()
	if !started || ssid != "NMHotspot" {
		t.Fatalf("APStarted = (%v, %q), want (true, NMHotspot)", started, ssid)
	}
	if got := bus.Mode(); got != "ap" {
		t.Fatalf("Mode = %q, want ap", got)
	}

	if err := b.StopAP(ctx, devPath); err != nil {
		t.Fatalf("StopAP: %v", err)
	}
	if started, _ := bus.APStarted(); started {
		t.Fatal("expected AP stopped")
	}

	if err := b.SetDeviceMode(ctx, devPath, domain.WifiModeStation); err != nil {
		t.Fatalf("SetDeviceMode(station): %v", err)
	}
	if got := bus.Mode(); got != "station" {
		t.Fatalf("Mode = %q, want station", got)
	}
}

func TestNMBus_Watch(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)
	ctx := context.Background()

	evCh, stopWatch, err := b.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	if err := bus.EmitWirelessPropertiesChanged(map[string]dbus.Variant{
		"LastScan": dbus.MakeVariant(int64(12345)),
	}); err != nil {
		t.Fatalf("EmitWirelessPropertiesChanged: %v", err)
	}
	if err := bus.EmitAccessPointAdded(dbus.ObjectPath("/org/freedesktop/NetworkManager/AccessPoint/99")); err != nil {
		t.Fatalf("EmitAccessPointAdded: %v", err)
	}

	var gotScanFinished, gotStateChanged bool
	deadline := time.After(2 * time.Second)
	for !gotScanFinished || !gotStateChanged {
		select {
		case ev, ok := <-evCh:
			if !ok {
				t.Fatalf("event channel closed early (scanFinished=%v stateChanged=%v)", gotScanFinished, gotStateChanged)
			}
			switch ev.Kind {
			case domain.WifiEventScanFinished:
				gotScanFinished = true
			case domain.WifiEventStateChanged:
				gotStateChanged = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for events (scanFinished=%v stateChanged=%v)", gotScanFinished, gotStateChanged)
		}
	}

	stopWatch()
	select {
	case _, ok := <-evCh:
		if ok {
			for range evCh {
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for event channel to close after stop")
	}
}

func TestNMBus_Close(t *testing.T) {
	t.Parallel()

	bus, b := newTestNMBackend(t)
	ctx := context.Background()

	if _, _, err := b.StartAgent(ctx); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if !bus.AgentRegistered() {
		t.Fatal("expected secret agent registered before Close")
	}

	evCh, _, err := b.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if bus.AgentRegistered() {
		t.Fatal("expected secret agent unregistered after Close")
	}

	select {
	case _, ok := <-evCh:
		if ok {
			for range evCh {
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for watch channel to close after Close")
	}

	// Double Close is a no-op.
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if _, err := b.Status(); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("Status after Close = %v, want closed error", err)
	}
	if _, err := b.ListDevices(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("ListDevices after Close = %v, want closed error", err)
	}
	if _, _, err := b.StartAgent(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("StartAgent after Close = %v, want closed error", err)
	}
	if _, _, err := b.Watch(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("Watch after Close = %v, want closed error", err)
	}
}
