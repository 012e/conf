package wifi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"conf/internal/domain"
)

const (
	iwdErrCanceled = "net.connman.iwd.Agent.Error.Canceled"
	dbusArgNetwork = "network"
	dbusDirOut     = "out"
)

var agentSeq atomic.Uint64

func (b *iwdBackend) StartAgent(ctx context.Context) (<-chan domain.WifiAuthRequest, func(), error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, nil, err
	}

	agentPath := dbus.ObjectPath(fmt.Sprintf("/org/conf/iwd/agent/%d_%d", os.Getpid(), agentSeq.Add(1)))
	agent := newIWDAgent(func(netPath dbus.ObjectPath) string {
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), iwdCallTimeout)
		defer cancel()
		var v dbus.Variant
		if err := conn.Object(iwdBusName, netPath).CallWithContext(
			lookupCtx, dbusPropertiesGet, 0, iwdNetworkIface, "Name",
		).Store(&v); err == nil {
			if s, ok := v.Value().(string); ok && s != "" {
				return s
			}
		}
		return path.Base(string(netPath))
	})

	if err := conn.Export(agent, agentPath, iwdAgentIface); err != nil {
		agent.close()
		return nil, nil, fmt.Errorf("export iwd agent: %w", err)
	}
	if err := conn.Export(introspect.NewIntrospectable(agentIntrospectNode()), agentPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		_ = conn.Export(nil, agentPath, iwdAgentIface)
		agent.close()
		return nil, nil, fmt.Errorf("export iwd agent introspect: %w", err)
	}

	if err := conn.Object(iwdBusName, iwdBasePath).CallWithContext(
		ctx, iwdAgentManagerIface+".RegisterAgent", 0, agentPath,
	).Err; err != nil {
		_ = conn.Export(nil, agentPath, iwdAgentIface)
		_ = conn.Export(nil, agentPath, "org.freedesktop.DBus.Introspectable")
		agent.close()
		return nil, nil, fmt.Errorf("register iwd agent: %w", formatIWDError(err))
	}

	var once sync.Once
	stop := func() {
		once.Do(func() {
			agent.close()
			unregCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), iwdCloseTimeout)
			defer cancel()
			_ = conn.Object(iwdBusName, iwdBasePath).CallWithContext(
				unregCtx, iwdAgentManagerIface+".UnregisterAgent", 0, agentPath,
			).Err
			_ = conn.Export(nil, agentPath, iwdAgentIface)
			_ = conn.Export(nil, agentPath, "org.freedesktop.DBus.Introspectable")
		})
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		stop()
		return nil, nil, errors.New("iwd backend is closed")
	}
	prevStop := b.agentStop
	b.agentStop = stop
	b.mu.Unlock()

	if prevStop != nil {
		prevStop()
	}

	return agent.reqCh, stop, nil
}

type iwdAgent struct {
	mu         sync.Mutex
	closed     bool
	reqCh      chan domain.WifiAuthRequest
	cancelCh   chan struct{}
	lookupName func(dbus.ObjectPath) string
}

func newIWDAgent(lookupName func(dbus.ObjectPath) string) *iwdAgent {
	if lookupName == nil {
		lookupName = func(p dbus.ObjectPath) string {
			return path.Base(string(p))
		}
	}
	return &iwdAgent{
		reqCh:      make(chan domain.WifiAuthRequest, 16),
		cancelCh:   make(chan struct{}),
		lookupName: lookupName,
	}
}

func (a *iwdAgent) close() {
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

func (a *iwdAgent) cancelPending() {
	a.mu.Lock()
	if !a.closed {
		close(a.cancelCh)
		a.cancelCh = make(chan struct{})
	}
	a.mu.Unlock()
}

func (a *iwdAgent) prompt(req domain.WifiAuthRequest) (domain.WifiAuthResponse, *dbus.Error) {
	replyCh := make(chan domain.WifiAuthResponse, 1)
	req.Reply = replyCh

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return domain.WifiAuthResponse{}, iwdCanceledError()
	}
	select {
	case a.reqCh <- req:
	default:
		a.mu.Unlock()
		return domain.WifiAuthResponse{}, iwdCanceledError()
	}
	cancelCh := a.cancelCh
	a.mu.Unlock()

	select {
	case resp := <-replyCh:
		if resp.Canceled || !resp.Submitted {
			return resp, iwdCanceledError()
		}
		return resp, nil
	case <-cancelCh:
		return domain.WifiAuthResponse{}, iwdCanceledError()
	}
}

func (a *iwdAgent) RequestPassphrase(network dbus.ObjectPath) (string, *dbus.Error) {
	resp, err := a.prompt(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPassphrase,
		NetworkPath: string(network),
		NetworkName: a.lookupName(network),
	})
	if err != nil {
		return "", err
	}
	return resp.Passphrase, nil
}

func (a *iwdAgent) RequestPrivateKeyPassphrase(network dbus.ObjectPath) (string, *dbus.Error) {
	resp, err := a.prompt(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthPrivateKeyPassphrase,
		NetworkPath: string(network),
		NetworkName: a.lookupName(network),
	})
	if err != nil {
		return "", err
	}
	return resp.Passphrase, nil
}

func (a *iwdAgent) RequestUserNameAndPassword(network dbus.ObjectPath) (string, string, *dbus.Error) {
	resp, err := a.prompt(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthUserNameAndPassword,
		NetworkPath: string(network),
		NetworkName: a.lookupName(network),
	})
	if err != nil {
		return "", "", err
	}
	return resp.Username, resp.Password, nil
}

func (a *iwdAgent) RequestUserPassword(network dbus.ObjectPath, user string) (string, *dbus.Error) {
	resp, err := a.prompt(domain.WifiAuthRequest{
		Kind:        domain.WifiAuthUserPassword,
		NetworkPath: string(network),
		NetworkName: a.lookupName(network),
		Username:    user,
	})
	if err != nil {
		return "", err
	}
	return resp.Password, nil
}

func (a *iwdAgent) Cancel(_ string) *dbus.Error {
	a.cancelPending()
	return nil
}

func (a *iwdAgent) Release() *dbus.Error {
	a.cancelPending()
	return nil
}

func iwdCanceledError() *dbus.Error {
	return &dbus.Error{
		Name: iwdErrCanceled,
		Body: []any{"canceled"},
	}
}

func agentIntrospectNode() *introspect.Node {
	return &introspect.Node{
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			{
				Name: iwdAgentIface,
				Methods: []introspect.Method{
					{Name: "Release"},
					{
						Name: "RequestPassphrase",
						Args: []introspect.Arg{
							{Name: dbusArgNetwork, Type: "o", Direction: "in"},
							{Name: "passphrase", Type: "s", Direction: dbusDirOut},
						},
					},
					{
						Name: "RequestPrivateKeyPassphrase",
						Args: []introspect.Arg{
							{Name: dbusArgNetwork, Type: "o", Direction: "in"},
							{Name: "passphrase", Type: "s", Direction: dbusDirOut},
						},
					},
					{
						Name: "RequestUserNameAndPassword",
						Args: []introspect.Arg{
							{Name: dbusArgNetwork, Type: "o", Direction: "in"},
							{Name: "username", Type: "s", Direction: dbusDirOut},
							{Name: "password", Type: "s", Direction: dbusDirOut},
						},
					},
					{
						Name: "RequestUserPassword",
						Args: []introspect.Arg{
							{Name: dbusArgNetwork, Type: "o", Direction: "in"},
							{Name: "user", Type: "s", Direction: "in"},
							{Name: "password", Type: "s", Direction: dbusDirOut},
						},
					},
					{
						Name: "Cancel",
						Args: []introspect.Arg{
							{Name: "reason", Type: "s", Direction: "in"},
						},
					},
				},
			},
		},
	}
}
