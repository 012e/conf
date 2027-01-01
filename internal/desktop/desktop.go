// Package desktop detects the running desktop session so backend probes agree on
// where a setting takes effect.
package desktop

import (
	"os"
	"strings"

	"conf/internal/registry"
)

// Getenv looks up an environment variable. Functions here treat nil as os.Getenv.
type Getenv func(string) string

func (g Getenv) get(key string) string {
	if g == nil {
		return os.Getenv(key)
	}
	return g(key)
}

// Is reports whether XDG_CURRENT_DESKTOP contains any of names, ignoring case.
func Is(getenv Getenv, names ...string) bool {
	for tok := range strings.SplitSeq(getenv.get("XDG_CURRENT_DESKTOP"), ":") {
		tok = strings.TrimSpace(tok)
		for _, name := range names {
			if tok != "" && strings.EqualFold(tok, name) {
				return true
			}
		}
	}
	return false
}

// IsWayland reports whether the session runs on a Wayland compositor.
func IsWayland(getenv Getenv) bool {
	return getenv.get("WAYLAND_DISPLAY") != ""
}

// ProbeX11 passes only in a native X11 session. Tool names the X11 program in the failure reason.
func ProbeX11(getenv Getenv, tool string) registry.ProbeResult {
	if IsWayland(getenv) {
		return registry.NotApplicable("Wayland session (" + tool + " only controls X11/XWayland)")
	}
	if getenv.get("DISPLAY") == "" {
		return registry.NotApplicable("DISPLAY is unset (not in an X11 session)")
	}
	return registry.OK("X11 session")
}

// ProbePlasma passes in a KDE Plasma 5 or 6 session, including one that does not say which.
func ProbePlasma(getenv Getenv) registry.ProbeResult {
	if !Is(getenv, "kde") {
		return registry.OtherDesktop("not a KDE Plasma session")
	}
	switch v := getenv.get("KDE_SESSION_VERSION"); v {
	case "", "5", "6":
		return registry.OK("KDE Plasma session")
	default:
		return registry.NotApplicable("KDE Plasma " + v + " is not supported (needs Plasma 5 or 6)")
	}
}

// PlasmaVersion returns the major version, 5 or 6, of a session that passes ProbePlasma.
// Plasma sets KDE_SESSION_VERSION; when it is missing, the installed KConfig tools decide,
// preferring 6 because Plasma 6 systems often keep the Plasma 5 libraries installed.
func PlasmaVersion(getenv Getenv, lookPath func(string) (string, error)) int {
	switch getenv.get("KDE_SESSION_VERSION") {
	case "5":
		return 5
	case "6":
		return 6
	}
	if _, err := lookPath("kreadconfig6"); err != nil {
		if _, err := lookPath("kreadconfig5"); err == nil {
			return 5
		}
	}
	return 6
}
