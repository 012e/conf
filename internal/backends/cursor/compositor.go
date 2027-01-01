package cursor

import (
	"regexp"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/execx"
)

// reCursorThemeName excludes quotes and the ; , \ characters that would start another
// swaymsg or hyprctl command.
var reCursorThemeName = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.+() -]*$`)

// applyToCompositor tells the running compositor about the cursor, which it does not learn
// from the config files. It returns warnings; the saved settings stand either way.
func (b *xcursorBackend) applyToCompositor(theme string, size int) []string {
	getenv := desktop.Getenv(b.env.getenv)
	if b.r == nil || !desktop.IsWayland(getenv) || !desktop.ProbeStandalone(getenv).OK {
		return nil
	}
	compositor := desktop.Compositor(getenv)
	var tool string
	var args []string
	switch compositor {
	case desktop.CompositorSway:
		// swaymsg joins its arguments into one command line.
		name := theme
		if strings.Contains(name, " ") {
			name = `"` + name + `"`
		}
		tool, args = "swaymsg", []string{"seat", "*", "xcursor_theme", name, strconv.Itoa(size)}
	case desktop.CompositorHyprland:
		tool, args = "hyprctl", []string{"setcursor", theme, strconv.Itoa(size)}
	case desktop.CompositorRiver:
		tool, args = "riverctl", []string{"xcursor-theme", theme, strconv.Itoa(size)}
	case desktop.CompositorNiri:
		return []string{"niri keeps its own cursor: set xcursor-theme and xcursor-size in the cursor section of config.kdl"}
	case desktop.CompositorLabwc:
		return []string{"labwc keeps its own cursor: set XCURSOR_THEME and XCURSOR_SIZE in ~/.config/labwc/environment"}
	case desktop.CompositorWayfire:
		return []string{"Wayfire keeps its own cursor: set cursor_theme and cursor_size in the [input] section of wayfire.ini"}
	default:
		return nil
	}
	if !reCursorThemeName.MatchString(theme) {
		return []string{"the theme name has unusual characters, so it was not sent to " + compositor}
	}
	if ok, _ := execx.HasCommand(b.r, tool); !ok {
		return []string{tool + " not found, so the running " + compositor + " session keeps its cursor"}
	}
	out, err := b.r.Run(tool, args...)
	// hyprctl reports failures on stdout and exits 0.
	if err == nil && tool == "hyprctl" && strings.TrimSpace(out) != "ok" {
		return []string{"hyprctl setcursor failed: " + strings.TrimSpace(out)}
	}
	if err != nil {
		return []string{tool + " failed: " + err.Error()}
	}
	return []string{compositor + " applies this cursor until it restarts or reloads its config"}
}
