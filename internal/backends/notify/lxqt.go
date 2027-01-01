package notify

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/inifile"
)

const (
	lxqtBackendName = "lxqt"
	lxqtDaemon      = "lxqt-notificationd"
	lxqtConfig      = "lxqt/notifications.conf"
	lxqtDNDKey      = "doNotDisturb"
)

// LxqtFactory returns the registry factory for lxqt-notificationd.
func LxqtFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return LxqtFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// LxqtFactoryWithEnv is LxqtFactory with custom environment and home lookups.
func LxqtFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.Factory[domain.Notify] {
	return registry.Factory[domain.Notify]{
		Name:     lxqtBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "lxqt") {
				return registry.OtherDesktop("not an LXQt session")
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			if owned, err := busctl.HasOwner(r, notifyBus); err != nil || !owned {
				return registry.Unreachable(lxqtDaemon, "no notification daemon is running")
			}
			var server string
			daemon := busctl.User(r, notifyBus, "/org/freedesktop/Notifications", notifyBus)
			if err := daemon.Query(&server, "GetServerInformation"); err != nil {
				return registry.Unreachable(lxqtDaemon, "the notification daemon does not answer")
			}
			if server != lxqtDaemon {
				return registry.NotApplicable("notifications are shown by " + server)
			}
			return registry.OK("lxqt-notificationd is running")
		},
		New: func() (domain.Notify, error) { return &lxqtNotify{getenv: getenv, home: home}, nil },
	}
}

type lxqtNotify struct {
	getenv func(string) string
	home   func() (string, error)
}

// Status implements domain.Notify.
func (b *lxqtNotify) Status() (domain.NotifyStatus, error) {
	dirs, err := inifile.ConfigDirs(b.getenv, b.home)
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	stack, err := inifile.LoadStack(dirs, lxqtConfig)
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	raw, _ := stack.Lookup("General", lxqtDNDKey)
	return domain.NotifyStatus{Backend: lxqtBackendName, Paused: inifile.QtDecode(raw) == "true"}, nil
}

// SetPaused implements domain.Notify.
func (b *lxqtNotify) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, b.write)
}

// CloseAll implements domain.Notify.
func (b *lxqtNotify) CloseAll() error {
	return errors.New("lxqt-notificationd has no way to close all notifications")
}

func (b *lxqtNotify) write(on bool) error {
	dirs, err := inifile.ConfigDirs(b.getenv, b.home)
	if err != nil {
		return err
	}
	path := filepath.Join(dirs[0], lxqtConfig)
	_, statErr := os.Stat(path)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	f, err := inifile.Load(path)
	if err != nil {
		return err
	}
	f.Set("General", lxqtDNDKey, strconv.FormatBool(on))
	if err := f.Save(path); err != nil {
		return err
	}
	// The daemon only watches a file that existed when it started.
	if statErr != nil {
		return errors.New("setting saved, but lxqt-notificationd only reads a new settings file after you log out and back in")
	}
	return nil
}
