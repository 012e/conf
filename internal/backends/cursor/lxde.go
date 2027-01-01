package cursor

import (
	"os"
	"path/filepath"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/inifile"
)

const (
	lxdeBackendName = "lxde"
	lxdeSessionBus  = "org.lxde.SessionManager"
)

// LxdeFactory returns the registry factory for the LXDE cursor.
func LxdeFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return LxdeFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// LxdeFactoryWithEnv is LxdeFactory with custom env and home lookup functions.
func LxdeFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     lxdeBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(env.getenv, "lxde") {
				return registry.OtherDesktop("not an LXDE session")
			}
			return registry.OK("LXSession settings")
		},
		New: func() (domain.Cursor, error) {
			session := env.getenv("DESKTOP_SESSION")
			if session == "" || strings.ContainsRune(session, filepath.Separator) {
				session = "LXDE"
			}
			return &sessionFileBackend{
				xcursor: &xcursorBackend{r: r, env: env},
				file: sessionFile{
					name: lxdeBackendName, path: "lxsession/" + session + "/desktop.conf", section: "GTK",
					themeKey: "sGtk/CursorThemeName", sizeKey: "iGtk/CursorThemeSize",
					encode: inifile.KeyEncode, decode: inifile.KeyDecode,
					replaces: true,
					reload:   func() string { return lxdeReload(r) },
				},
			}, nil
		},
	}
}

// lxdeReload asks lxsession to restart its XSETTINGS daemon with the saved file.
func lxdeReload(r execx.Runner) string {
	const later = "log out and back in to apply the cursor everywhere"
	if owned, err := busctl.HasOwner(r, lxdeSessionBus); err != nil || !owned {
		return "LXSession is not reachable; " + later
	}
	if err := busctl.User(r, lxdeSessionBus, "/org/lxde/SessionManager", lxdeSessionBus).Call("ReloadSettingsDaemon"); err != nil {
		return "LXSession did not reload its settings; " + later
	}
	return ""
}
