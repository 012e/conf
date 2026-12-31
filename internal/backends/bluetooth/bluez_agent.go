package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"conf/internal/domain"
)

const (
	bluezErrCanceled = "org.bluez.Error.Canceled"
	bluezErrRejected = "org.bluez.Error.Rejected"
)

var agentSeq atomic.Uint64

func (b *bluezBackend) StartAgent(ctx context.Context) (<-chan domain.BluetoothAuthRequest, func(), error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, nil, err
	}

	agentPath := dbus.ObjectPath(fmt.Sprintf("/org/conf/agent/%d_%d", os.Getpid(), agentSeq.Add(1)))
	agent := newBluezAgent()

	if err := conn.Export(agent, agentPath, bluezAgentIface); err != nil {
		agent.close()
		return nil, nil, fmt.Errorf("export bluez agent: %w", err)
	}
	if err := conn.Export(introspect.NewIntrospectable(agentIntrospectNode()), agentPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		_ = conn.Export(nil, agentPath, bluezAgentIface)
		agent.close()
		return nil, nil, fmt.Errorf("export bluez agent introspect: %w", err)
	}

	if err := conn.Object(bluezBusName, bluezBasePath).CallWithContext(
		ctx, bluezAgentManagerIface+".RegisterAgent", 0, agentPath, "KeyboardDisplay",
	).Err; err != nil {
		_ = conn.Export(nil, agentPath, bluezAgentIface)
		_ = conn.Export(nil, agentPath, "org.freedesktop.DBus.Introspectable")
		agent.close()
		return nil, nil, fmt.Errorf("register bluez agent: %w", err)
	}

	var once sync.Once
	stop := func() { //nolint:contextcheck // cleanup uses a fresh timeout context so unregistering succeeds after caller cancellation
		once.Do(func() {
			agent.close()
			unregCtx, cancel := context.WithTimeout(context.Background(), bluezCloseTimeout)
			defer cancel()
			_ = conn.Object(bluezBusName, bluezBasePath).CallWithContext(
				unregCtx, bluezAgentManagerIface+".UnregisterAgent", 0, agentPath,
			).Err
			_ = conn.Export(nil, agentPath, bluezAgentIface)
			_ = conn.Export(nil, agentPath, "org.freedesktop.DBus.Introspectable")
		})
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		stop()
		return nil, nil, errors.New("bluez backend is closed")
	}
	prevStop := b.agentStop
	b.agentStop = stop
	b.mu.Unlock()

	if prevStop != nil {
		prevStop()
	}

	return agent.reqCh, stop, nil
}

type bluezAgent struct {
	mu       sync.Mutex
	closed   bool
	reqCh    chan domain.BluetoothAuthRequest
	cancelCh chan struct{}
}

func newBluezAgent() *bluezAgent {
	return &bluezAgent{
		reqCh:    make(chan domain.BluetoothAuthRequest, 16),
		cancelCh: make(chan struct{}),
	}
}

func (a *bluezAgent) close() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	close(a.cancelCh)
	close(a.reqCh)
	a.mu.Unlock()
}

func (a *bluezAgent) cancelPending() {
	a.mu.Lock()
	if !a.closed {
		close(a.cancelCh)
		a.cancelCh = make(chan struct{})
	}
	a.mu.Unlock()
}

func (a *bluezAgent) notify(req domain.BluetoothAuthRequest) {
	a.mu.Lock()
	if !a.closed {
		select {
		case a.reqCh <- req:
		default:
		}
	}
	a.mu.Unlock()
}

func (a *bluezAgent) prompt(req domain.BluetoothAuthRequest) (domain.BluetoothAuthResponse, *dbus.Error) {
	replyCh := make(chan domain.BluetoothAuthResponse, 1)
	req.Reply = replyCh

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return domain.BluetoothAuthResponse{}, bluezError(bluezErrCanceled, "agent closed")
	}
	select {
	case a.reqCh <- req:
	default:
		a.mu.Unlock()
		return domain.BluetoothAuthResponse{}, bluezError(bluezErrCanceled, "agent request queue full")
	}
	cancelCh := a.cancelCh
	a.mu.Unlock()

	select {
	case resp := <-replyCh:
		if resp.Canceled {
			return resp, bluezError(bluezErrCanceled, "pairing canceled")
		}
		if !resp.Accepted {
			return resp, bluezError(bluezErrRejected, "pairing rejected")
		}
		return resp, nil
	case <-cancelCh:
		return domain.BluetoothAuthResponse{}, bluezError(bluezErrCanceled, "pairing canceled")
	}
}

func (a *bluezAgent) RequestConfirmation(device dbus.ObjectPath, passkey uint32) *dbus.Error {
	adapter, mac := parseDevicePath(device)
	_, err := a.prompt(domain.BluetoothAuthRequest{
		Kind:    domain.BluetoothAuthConfirmPasskey,
		Adapter: adapter,
		Device:  mac,
		Passkey: passkey,
	})
	return err
}

func (a *bluezAgent) RequestPinCode(device dbus.ObjectPath) (string, *dbus.Error) {
	adapter, mac := parseDevicePath(device)
	resp, err := a.prompt(domain.BluetoothAuthRequest{
		Kind:    domain.BluetoothAuthEnterPinCode,
		Adapter: adapter,
		Device:  mac,
	})
	if err != nil {
		return "", err
	}
	return resp.PinCode, nil
}

func (a *bluezAgent) RequestPasskey(device dbus.ObjectPath) (uint32, *dbus.Error) {
	adapter, mac := parseDevicePath(device)
	resp, err := a.prompt(domain.BluetoothAuthRequest{
		Kind:    domain.BluetoothAuthEnterPasskey,
		Adapter: adapter,
		Device:  mac,
	})
	if err != nil {
		return 0, err
	}
	return resp.Passkey, nil
}

func (a *bluezAgent) DisplayPinCode(device dbus.ObjectPath, pincode string) *dbus.Error {
	adapter, mac := parseDevicePath(device)
	a.notify(domain.BluetoothAuthRequest{
		Kind:    domain.BluetoothAuthDisplayPinCode,
		Adapter: adapter,
		Device:  mac,
		PinCode: pincode,
	})
	return nil
}

func (a *bluezAgent) DisplayPasskey(device dbus.ObjectPath, passkey uint32, entered uint16) *dbus.Error {
	adapter, mac := parseDevicePath(device)
	a.notify(domain.BluetoothAuthRequest{
		Kind:    domain.BluetoothAuthDisplayPasskey,
		Adapter: adapter,
		Device:  mac,
		Passkey: passkey,
		Entered: entered,
	})
	return nil
}

func (a *bluezAgent) RequestAuthorization(_ dbus.ObjectPath) *dbus.Error {
	return nil
}

func (a *bluezAgent) AuthorizeService(_ dbus.ObjectPath, _ string) *dbus.Error {
	return nil
}

func (a *bluezAgent) Cancel() *dbus.Error {
	a.cancelPending()
	return nil
}

func (a *bluezAgent) Release() *dbus.Error {
	a.cancelPending()
	return nil
}

func parseDevicePath(p dbus.ObjectPath) (adapter, mac string) {
	rest, ok := strings.CutPrefix(string(p), "/org/bluez/")
	if !ok {
		return "", ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 2 {
		return "", ""
	}
	adapter = parts[0]
	if adapter == "" || adapter == "." || adapter == ".." {
		return "", ""
	}
	devSeg, ok := strings.CutPrefix(parts[1], "dev_")
	if !ok {
		return "", ""
	}
	candidate := strings.ToUpper(strings.ReplaceAll(devSeg, "_", ":"))
	if !domain.IsBluetoothMACAlias(candidate) {
		return "", ""
	}
	return adapter, candidate
}

func bluezError(name, msg string) *dbus.Error {
	return &dbus.Error{
		Name: name,
		Body: []any{msg},
	}
}

func agentIntrospectNode() *introspect.Node {
	const (
		argDevice  = "device"
		argPasskey = "passkey"
	)
	return &introspect.Node{
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			{
				Name: bluezAgentIface,
				Methods: []introspect.Method{
					{Name: "Release"},
					{
						Name: "RequestPinCode",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
							{Name: "pincode", Type: "s", Direction: "out"},
						},
					},
					{
						Name: "DisplayPinCode",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
							{Name: "pincode", Type: "s", Direction: "in"},
						},
					},
					{
						Name: "RequestPasskey",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
							{Name: argPasskey, Type: "u", Direction: "out"},
						},
					},
					{
						Name: "DisplayPasskey",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
							{Name: argPasskey, Type: "u", Direction: "in"},
							{Name: "entered", Type: "q", Direction: "in"},
						},
					},
					{
						Name: "RequestConfirmation",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
							{Name: argPasskey, Type: "u", Direction: "in"},
						},
					},
					{
						Name: "RequestAuthorization",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
						},
					},
					{
						Name: "AuthorizeService",
						Args: []introspect.Arg{
							{Name: argDevice, Type: "o", Direction: "in"},
							{Name: "uuid", Type: "s", Direction: "in"},
						},
					},
					{Name: "Cancel"},
				},
			},
		},
	}
}
