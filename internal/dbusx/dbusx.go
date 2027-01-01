package dbusx

import (
	"context"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

const (
	ObjectManagerIface             = "org.freedesktop.DBus.ObjectManager"
	ObjectManagerGetManagedObjects = "org.freedesktop.DBus.ObjectManager.GetManagedObjects"
	InterfacesAddedMember          = "InterfacesAdded"
	InterfacesRemovedMember        = "InterfacesRemoved"

	PropertiesIface         = "org.freedesktop.DBus.Properties"
	PropertiesGet           = "org.freedesktop.DBus.Properties.Get"
	PropertiesGetAll        = "org.freedesktop.DBus.Properties.GetAll"
	PropertiesSet           = "org.freedesktop.DBus.Properties.Set"
	PropertiesChangedMember = "PropertiesChanged"

	IntrospectableIface = "org.freedesktop.DBus.Introspectable"
)

// DialFunc opens a D-Bus connection.
type DialFunc func() (*dbus.Conn, error)

// ConnectSystemBus connects to the system D-Bus daemon.
func ConnectSystemBus() (*dbus.Conn, error) {
	return dbus.ConnectSystemBus()
}

// ConnectSessionBus connects to the user's session D-Bus daemon.
func ConnectSessionBus() (*dbus.Conn, error) {
	return dbus.ConnectSessionBus()
}

// ConnectAddress dials addr, authenticates, and performs the D-Bus Hello handshake.
// The connection is closed if authentication or Hello fails.
func ConnectAddress(addr string) (*dbus.Conn, error) {
	conn, err := dbus.Dial(addr)
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// DialAddress returns a DialFunc that connects to the given D-Bus address.
func DialAddress(addr string) DialFunc {
	return func() (*dbus.Conn, error) {
		return ConnectAddress(addr)
	}
}

// ExportWithIntrospect exports v on (objPath, iface) along with an Introspectable
// node on (objPath, IntrospectableIface). On failure of the second export, the
// first export is rolled back. The returned cleanup function is idempotent.
func ExportWithIntrospect(conn *dbus.Conn, v any, objPath dbus.ObjectPath, iface string, node *introspect.Node) (cleanup func(), err error) {
	if err := conn.Export(v, objPath, iface); err != nil {
		return nil, err
	}
	if err := conn.Export(introspect.NewIntrospectable(node), objPath, IntrospectableIface); err != nil {
		_ = conn.Export(nil, objPath, iface)
		return nil, err
	}

	var once sync.Once
	cleanup = func() {
		once.Do(func() {
			_ = conn.Export(nil, objPath, IntrospectableIface)
			_ = conn.Export(nil, objPath, iface)
		})
	}
	return cleanup, nil
}

// WatchSignals registers match rules on conn, dispatches received signals to handle
// on a background goroutine, and invokes onDone (if non-nil) when the loop exits.
// On match registration failure, previously added rules are removed. The returned
// stop function is idempotent and waits for the dispatch goroutine to finish.
func WatchSignals(ctx context.Context, conn *dbus.Conn, matches [][]dbus.MatchOption, handle func(*dbus.Signal), onDone func()) (stop func(), err error) {
	var added [][]dbus.MatchOption
	cleanupMatches := func() {
		for _, opts := range added {
			_ = conn.RemoveMatchSignal(opts...)
		}
	}

	for _, opts := range matches {
		if err := conn.AddMatchSignalContext(ctx, opts...); err != nil {
			cleanupMatches()
			return nil, err
		}
		added = append(added, opts)
	}

	sigCh := make(chan *dbus.Signal, 64)
	conn.Signal(sigCh)

	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer func() {
			if onDone != nil {
				onDone()
			}
		}()
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case sig, ok := <-sigCh:
				if !ok {
					return
				}
				if handle != nil {
					handle(sig)
				}
			}
		}
	})

	var once sync.Once
	stop = func() {
		once.Do(func() {
			close(stopCh)
			conn.RemoveSignal(sigCh)
			cleanupMatches()
			wg.Wait()
		})
	}
	return stop, nil
}
