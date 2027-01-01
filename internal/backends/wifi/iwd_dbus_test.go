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

func newTestIWDBackend(t *testing.T) (*dbusmock.IWDBus, *iwdBackend) {
	t.Helper()
	bus := dbusmock.StartIWD(t)
	storageDir := t.TempDir()
	factory := iwdFactoryWithDial(dbusx.DialAddress(bus.Addr()), func() string { return storageDir })
	w, err := factory.New()
	if err != nil {
		t.Fatalf("factory.New: %v", err)
	}
	b, ok := w.(*iwdBackend)
	if !ok {
		t.Fatalf("expected *iwdBackend, got %T", w)
	}
	t.Cleanup(func() { _ = b.Close() })
	return bus, b
}

func findIWDNetworkBySSID(dev domain.WifiDevice, ssid string) (domain.WifiNetwork, bool) {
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

func findIWDKnownBySSID(dev domain.WifiDevice, ssid string) (domain.WifiKnownNetwork, bool) {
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

func TestIWDBus_Probe(t *testing.T) {
	t.Parallel()

	bus := dbusmock.StartIWD(t)
	storageDir := t.TempDir()

	okFactory := iwdFactoryWithDial(dbusx.DialAddress(bus.Addr()), func() string { return storageDir })
	res := okFactory.Probe()
	if !res.OK {
		t.Fatalf("expected Probe OK, got fail: %s", res.Reason)
	}

	badFactory := iwdFactoryWithDial(dbusx.DialAddress("unix:path=/nonexistent/conf-iwd-probe.sock"), func() string { return storageDir })
	badRes := badFactory.Probe()
	if badRes.OK || badRes.Kind != registry.KindUnreachable || badRes.Tool != "iwd" {
		t.Fatalf("expected Probe fail for bad bus address, got OK: %s", badRes.Reason)
	}
}

func TestIWDBus_StatusPowerAndListDevices(t *testing.T) {
	t.Parallel()

	bus, b := newTestIWDBackend(t)

	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Backend != iwdBackendName {
		t.Fatalf("Backend = %q, want %q", st.Backend, iwdBackendName)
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
	if _, ok := findIWDNetworkBySSID(dev, "GuestPSK"); !ok {
		t.Fatal("expected GuestPSK in discovered networks")
	}
	if _, ok := findIWDKnownBySSID(dev, "OldNet"); !ok {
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

func TestIWDBus_StationOperations(t *testing.T) {
	t.Parallel()

	bus, b := newTestIWDBackend(t)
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

	homeKnown, ok := findIWDKnownBySSID(dev, "HomeNet")
	if !ok {
		t.Fatal("HomeNet known network not found")
	}
	if err := b.SetKnownNetworkAutoConnect(ctx, homeKnown.Path, false); err != nil {
		t.Fatalf("SetKnownNetworkAutoConnect(false): %v", err)
	}
	if kn, ok := bus.Known("HomeNet"); !ok || kn.AutoConnect {
		t.Fatalf("expected HomeNet AutoConnect=false, got ok=%v ac=%v", ok, kn.AutoConnect)
	}
	if err := b.SetKnownNetworkAutoConnect(ctx, homeKnown.Path, true); err != nil {
		t.Fatalf("SetKnownNetworkAutoConnect(true): %v", err)
	}
	if kn, ok := bus.Known("HomeNet"); !ok || !kn.AutoConnect {
		t.Fatalf("expected HomeNet AutoConnect=true, got ok=%v ac=%v", ok, kn.AutoConnect)
	}

	oldKnown, ok := findIWDKnownBySSID(dev, "OldNet")
	if !ok {
		t.Fatal("OldNet known network not found")
	}
	if err := b.ForgetKnownNetwork(ctx, oldKnown.Path); err != nil {
		t.Fatalf("ForgetKnownNetwork: %v", err)
	}
	if _, ok := bus.Known("OldNet"); ok {
		t.Fatal("expected OldNet to be forgotten")
	}

	if err := b.ConnectHiddenNetwork(ctx, dev.Path, "SecretOffice"); err != nil {
		t.Fatalf("ConnectHiddenNetwork: %v", err)
	}
	if got := bus.LastHidden(); got != "SecretOffice" {
		t.Fatalf("LastHidden = %q, want SecretOffice", got)
	}
}

func TestIWDBus_AgentConnectGuestPSK(t *testing.T) {
	t.Parallel()

	bus, b := newTestIWDBackend(t)
	ctx := context.Background()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	guest, ok := findIWDNetworkBySSID(devices[0], "GuestPSK")
	if !ok {
		t.Fatal("GuestPSK network not found")
	}

	reqCh, stopAgent, err := b.StartAgent(ctx)
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	defer stopAgent()

	if !bus.AgentRegistered() {
		t.Fatal("expected iwd agent to be registered")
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

	// Wrong passphrase fails.
	promptDone := replyOnce(domain.WifiAuthResponse{Submitted: true, Passphrase: "wrong"})
	if err := b.ConnectNetwork(ctx, guest.Path); err == nil {
		t.Fatal("expected error for wrong passphrase")
	}
	if err := <-promptDone; err != nil {
		t.Fatalf("waiting for wrong-passphrase prompt: %v", err)
	}
	if got := bus.ConnectedName(); got == "GuestPSK" {
		t.Fatal("should not be connected to GuestPSK after wrong passphrase")
	}

	// Canceled prompt fails.
	promptDone = replyOnce(domain.WifiAuthResponse{Canceled: true})
	if err := b.ConnectNetwork(ctx, guest.Path); err == nil {
		t.Fatal("expected error for canceled prompt")
	}
	if err := <-promptDone; err != nil {
		t.Fatalf("waiting for canceled prompt: %v", err)
	}
	if got := bus.ConnectedName(); got == "GuestPSK" {
		t.Fatal("should not be connected to GuestPSK after canceled prompt")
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
		t.Fatal("expected iwd agent to be unregistered after stop")
	}
}

func TestIWDBus_APModeAndLifecycle(t *testing.T) {
	t.Parallel()

	bus, b := newTestIWDBackend(t)
	ctx := context.Background()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	devPath := devices[0].Path

	if err := b.SetDeviceMode(ctx, devPath, domain.WifiModeAP); err != nil {
		t.Fatalf("SetDeviceMode(ap): %v", err)
	}
	if got := bus.Mode(); got != "ap" {
		t.Fatalf("Mode = %q, want ap", got)
	}

	if err := b.StartAP(ctx, devPath, "ConfHotspot", "hotspotpass"); err != nil {
		t.Fatalf("StartAP: %v", err)
	}
	started, ssid := bus.APStarted()
	if !started || ssid != "ConfHotspot" {
		t.Fatalf("APStarted = (%v, %q), want (true, ConfHotspot)", started, ssid)
	}

	apDevices, err := b.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices(ap): %v", err)
	}
	if apDevices[0].Mode != domain.WifiModeAP || apDevices[0].AP == nil || !apDevices[0].AP.Started {
		t.Fatalf("expected AP started in ListDevices, got %+v", apDevices[0])
	}
	if apDevices[0].AP.Name != "ConfHotspot" {
		t.Fatalf("AP.Name = %q, want ConfHotspot", apDevices[0].AP.Name)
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

func TestIWDBus_Watch(t *testing.T) {
	t.Parallel()

	bus, b := newTestIWDBackend(t)
	ctx := context.Background()

	evCh, stopWatch, err := b.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	if err := bus.EmitStationPropertiesChanged(map[string]dbus.Variant{
		"Scanning": dbus.MakeVariant(false),
	}); err != nil {
		t.Fatalf("EmitStationPropertiesChanged: %v", err)
	}

	select {
	case ev, ok := <-evCh:
		if !ok {
			t.Fatal("event channel closed before receiving scan finished event")
		}
		if ev.Kind != domain.WifiEventScanFinished {
			t.Fatalf("event Kind = %v, want %v", ev.Kind, domain.WifiEventScanFinished)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WifiEventScanFinished")
	}

	stopWatch()
	select {
	case _, ok := <-evCh:
		if ok {
			// Drain any buffered events until closed.
			for range evCh {
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for event channel to close after stop")
	}
}

func TestIWDBus_Close(t *testing.T) {
	t.Parallel()

	bus, b := newTestIWDBackend(t)
	ctx := context.Background()

	if _, _, err := b.StartAgent(ctx); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if !bus.AgentRegistered() {
		t.Fatal("expected agent registered before Close")
	}

	evCh, _, err := b.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if bus.AgentRegistered() {
		t.Fatal("expected agent unregistered after Close")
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
