package wifi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"conf/internal/domain"
)

const (
	nmSecretAgentIdentifier  = "org.conf.wifi"
	nmErrSecretAgentCanceled = "org.freedesktop.NetworkManager.SecretAgent.UserCanceled"
	dbusArgConnectionPath    = "connection_path"
	dbusSigNestedDict        = "a{sa{sv}}"
)

func (b *nmBackend) StartAgent(ctx context.Context) (<-chan domain.WifiAuthRequest, func(), error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, nil, err
	}

	agent := newNMSecretAgent()
	if err := conn.Export(agent, nmSecretAgentPath, nmSecretAgentIface); err != nil {
		agent.close()
		return nil, nil, fmt.Errorf("export NetworkManager secret agent: %w", err)
	}
	if err := conn.Export(introspect.NewIntrospectable(nmAgentIntrospectNode()), nmSecretAgentPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		_ = conn.Export(nil, nmSecretAgentPath, nmSecretAgentIface)
		agent.close()
		return nil, nil, fmt.Errorf("export NetworkManager secret agent introspect: %w", err)
	}

	if err := conn.Object(nmBusName, nmAgentManagerPath).CallWithContext(
		ctx, nmAgentManagerIface+".Register", 0, nmSecretAgentIdentifier,
	).Err; err != nil {
		_ = conn.Export(nil, nmSecretAgentPath, nmSecretAgentIface)
		_ = conn.Export(nil, nmSecretAgentPath, "org.freedesktop.DBus.Introspectable")
		agent.close()
		return nil, nil, fmt.Errorf("register NetworkManager secret agent: %w", formatNMError(err))
	}

	var once sync.Once
	stop := func() {
		once.Do(func() {
			agent.close()
			unregCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nmCloseTimeout)
			defer cancel()
			_ = conn.Object(nmBusName, nmAgentManagerPath).CallWithContext(
				unregCtx, nmAgentManagerIface+".Unregister", 0,
			).Err
			_ = conn.Export(nil, nmSecretAgentPath, nmSecretAgentIface)
			_ = conn.Export(nil, nmSecretAgentPath, "org.freedesktop.DBus.Introspectable")
		})
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		stop()
		return nil, nil, errors.New("networkmanager backend is closed")
	}
	prevStop := b.agentStop
	b.agentStop = stop
	b.mu.Unlock()

	if prevStop != nil {
		prevStop()
	}

	return agent.reqCh, stop, nil
}

type nmSecretAgent struct {
	mu       sync.Mutex
	closed   bool
	reqCh    chan domain.WifiAuthRequest
	cancelCh chan struct{}
}

func newNMSecretAgent() *nmSecretAgent {
	return &nmSecretAgent{
		reqCh:    make(chan domain.WifiAuthRequest, 16),
		cancelCh: make(chan struct{}),
	}
}

func (a *nmSecretAgent) close() {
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

func (a *nmSecretAgent) cancelPending() {
	a.mu.Lock()
	if !a.closed {
		close(a.cancelCh)
		a.cancelCh = make(chan struct{})
	}
	a.mu.Unlock()
}

func (a *nmSecretAgent) prompt(req domain.WifiAuthRequest) (domain.WifiAuthResponse, *dbus.Error) {
	replyCh := make(chan domain.WifiAuthResponse, 1)
	req.Reply = replyCh

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return domain.WifiAuthResponse{}, nmCanceledError("canceled")
	}
	select {
	case a.reqCh <- req:
	default:
		a.mu.Unlock()
		return domain.WifiAuthResponse{}, nmCanceledError("canceled")
	}
	cancelCh := a.cancelCh
	a.mu.Unlock()

	select {
	case resp := <-replyCh:
		if resp.Canceled || !resp.Submitted {
			return resp, nmCanceledError("canceled")
		}
		return resp, nil
	case <-cancelCh:
		return domain.WifiAuthResponse{}, nmCanceledError("canceled")
	}
}

func nmConnectionName(connection map[string]map[string]dbus.Variant) string {
	if wifiSec := connection[nmSecWireless]; wifiSec != nil {
		if ssid := decodeNMSSID(variantBytes(wifiSec, nmKeySSID)); ssid != "" {
			return ssid
		}
	}
	if connSec := connection[nmSecConnection]; connSec != nil {
		return variantString(connSec, "id")
	}
	return ""
}

func (a *nmSecretAgent) GetSecrets(
	connection map[string]map[string]dbus.Variant,
	connectionPath dbus.ObjectPath,
	settingName string,
	hints []string,
	_ uint32,
) (map[string]map[string]dbus.Variant, *dbus.Error) {
	netName := nmConnectionName(connection)
	netPath := string(connectionPath)

	switch settingName {
	case nmSecWirelessSecurity:
		resp, err := a.prompt(domain.WifiAuthRequest{
			Kind:        domain.WifiAuthPassphrase,
			NetworkPath: netPath,
			NetworkName: netName,
		})
		if err != nil {
			return nil, err
		}
		return map[string]map[string]dbus.Variant{
			nmSecWirelessSecurity: {
				"psk": dbus.MakeVariant(resp.Passphrase),
			},
		}, nil

	case nmSec8021x:
		if slices.Contains(hints, "private-key-password") {
			resp, err := a.prompt(domain.WifiAuthRequest{
				Kind:        domain.WifiAuthPrivateKeyPassphrase,
				NetworkPath: netPath,
				NetworkName: netName,
			})
			if err != nil {
				return nil, err
			}
			return map[string]map[string]dbus.Variant{
				nmSec8021x: {
					"private-key-password": dbus.MakeVariant(resp.Passphrase),
				},
			}, nil
		}

		identity := ""
		if sec := connection[nmSec8021x]; sec != nil {
			identity = variantString(sec, eapFieldIdentity)
		}
		if identity != "" {
			resp, err := a.prompt(domain.WifiAuthRequest{
				Kind:        domain.WifiAuthUserPassword,
				NetworkPath: netPath,
				NetworkName: netName,
				Username:    identity,
			})
			if err != nil {
				return nil, err
			}
			return map[string]map[string]dbus.Variant{
				nmSec8021x: {
					eapFieldPassword: dbus.MakeVariant(resp.Password),
				},
			}, nil
		}

		resp, err := a.prompt(domain.WifiAuthRequest{
			Kind:        domain.WifiAuthUserNameAndPassword,
			NetworkPath: netPath,
			NetworkName: netName,
		})
		if err != nil {
			return nil, err
		}
		return map[string]map[string]dbus.Variant{
			nmSec8021x: {
				eapFieldIdentity: dbus.MakeVariant(resp.Username),
				eapFieldPassword: dbus.MakeVariant(resp.Password),
			},
		}, nil

	default:
		return nil, nmCanceledError("unsupported setting: " + settingName)
	}
}

func (a *nmSecretAgent) CancelGetSecrets(_ dbus.ObjectPath, _ string) *dbus.Error {
	a.cancelPending()
	return nil
}

func (a *nmSecretAgent) SaveSecrets(_ map[string]map[string]dbus.Variant, _ dbus.ObjectPath) *dbus.Error {
	return nil
}

func (a *nmSecretAgent) DeleteSecrets(_ map[string]map[string]dbus.Variant, _ dbus.ObjectPath) *dbus.Error {
	return nil
}

func nmCanceledError(msg string) *dbus.Error {
	return &dbus.Error{
		Name: nmErrSecretAgentCanceled,
		Body: []any{msg},
	}
}

func nmAgentIntrospectNode() *introspect.Node {
	return &introspect.Node{
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			{
				Name: nmSecretAgentIface,
				Methods: []introspect.Method{
					{
						Name: "GetSecrets",
						Args: []introspect.Arg{
							{Name: nmSecConnection, Type: dbusSigNestedDict, Direction: "in"},
							{Name: dbusArgConnectionPath, Type: "o", Direction: "in"},
							{Name: "setting_name", Type: "s", Direction: "in"},
							{Name: "hints", Type: "as", Direction: "in"},
							{Name: "flags", Type: "u", Direction: "in"},
							{Name: "secrets", Type: dbusSigNestedDict, Direction: dbusDirOut},
						},
					},
					{
						Name: "CancelGetSecrets",
						Args: []introspect.Arg{
							{Name: dbusArgConnectionPath, Type: "o", Direction: "in"},
							{Name: "setting_name", Type: "s", Direction: "in"},
						},
					},
					{
						Name: "SaveSecrets",
						Args: []introspect.Arg{
							{Name: nmSecConnection, Type: dbusSigNestedDict, Direction: "in"},
							{Name: dbusArgConnectionPath, Type: "o", Direction: "in"},
						},
					},
					{
						Name: "DeleteSecrets",
						Args: []introspect.Arg{
							{Name: nmSecConnection, Type: dbusSigNestedDict, Direction: "in"},
							{Name: dbusArgConnectionPath, Type: "o", Direction: "in"},
						},
					},
				},
			},
		},
	}
}
