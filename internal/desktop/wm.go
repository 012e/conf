package desktop

import "conf/internal/registry"

// FullDesktops lists the XDG_CURRENT_DESKTOP names of desktops that handle idle time themselves.
// LXDE is not one: it leaves idle handling to separate tools.
var FullDesktops = []string{
	"GNOME", "KDE", "XFCE", "X-Cinnamon", "Cinnamon", "MATE", "Budgie", "Unity", "Pantheon",
	"Deepin", "DDE", "Enlightenment", "LXQt", "COSMIC",
}

// ProbeStandalone passes unless a full desktop owns the session's idle handling.
func ProbeStandalone(getenv Getenv) registry.ProbeResult {
	for _, name := range FullDesktops {
		if Is(getenv, name) {
			return registry.NotApplicable(name + " handles idle time itself")
		}
	}
	return registry.OK("no desktop idle manager")
}

// Wayland compositors with their own control tool.
const (
	CompositorSway     = "sway"
	CompositorHyprland = "hyprland"
	CompositorNiri     = "niri"
	CompositorRiver    = "river"
	CompositorLabwc    = "labwc"
	CompositorWayfire  = "wayfire"
)

// Compositor names the running Wayland compositor, or returns "" when it is not recognised.
// XDG_CURRENT_DESKTOP wins over the IPC variables, which a nested compositor inherits.
func Compositor(getenv Getenv) string {
	for _, name := range []string{
		CompositorSway, CompositorHyprland, CompositorNiri, CompositorRiver, CompositorLabwc, CompositorWayfire,
	} {
		if Is(getenv, name) {
			return name
		}
	}
	switch {
	case getenv.get("HYPRLAND_INSTANCE_SIGNATURE") != "":
		return CompositorHyprland
	case getenv.get("NIRI_SOCKET") != "":
		return CompositorNiri
	case getenv.get("SWAYSOCK") != "":
		return CompositorSway
	}
	return ""
}
