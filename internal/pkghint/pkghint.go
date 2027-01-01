// Package pkghint maps a tool to the distro package that provides it.
package pkghint

import (
	"os"
	"strings"
)

type family int

const (
	unknown family = iota
	debian
	arch
	fedora
)

var families = map[string]family{
	"debian": debian,
	"ubuntu": debian,
	"arch":   arch,
	"fedora": fedora,
	"rhel":   fedora,
	"centos": fedora,
}

// packages lists package names per tool as "debian,arch,fedora",
// or a single name when all three agree. "-" marks a distro that does not package the tool.
var packages = map[string]string{
	"xset":                     "x11-xserver-utils,xorg-xset,xset",
	"xrandr":                   "x11-xserver-utils,xorg-xrandr,xrandr",
	"wpctl":                    "wireplumber",
	"pactl":                    "pulseaudio-utils,libpulse,pulseaudio-utils",
	"amixer":                   "alsa-utils",
	"bluetoothctl":             "bluez,bluez-utils,bluez",
	"bluetoothd":               "bluez",
	"upower":                   "upower",
	"powerprofilesctl":         "power-profiles-daemon",
	"dunstctl":                 "dunst",
	"feh":                      "feh",
	"xwallpaper":               "xwallpaper",
	"xdg-mime":                 "xdg-utils",
	"xdg-user-dir":             "xdg-user-dirs",
	"xdg-user-dirs-update":     "xdg-user-dirs",
	"gsettings":                "libglib2.0-bin,glib2,glib2",
	"kreadconfig6":             "libkf6config-bin,kconfig,kf6-kconfig",
	"kwriteconfig6":            "libkf6config-bin,kconfig,kf6-kconfig",
	"busctl":                   "systemd",
	"plasma-apply-cursortheme": "plasma-workspace",
	"plasma-apply-colorscheme": "plasma-workspace",
	"kscreen-doctor":           "libkscreen-bin,libkscreen,libkscreen",
	"wlr-randr":                "wlr-randr",
	"swaync-client":            "sway-notification-center,swaync,SwayNotificationCenter",
	"kreadconfig5":             "libkf5config-bin,kconfig5,kf5-kconfig-core",
	"kwriteconfig5":            "libkf5config-bin,kconfig5,kf5-kconfig-core",
	"xfconf-query":             "xfconf",
	"xfce4-power-manager":      "xfce4-power-manager",
	"xfdesktop":                "xfdesktop4,xfdesktop,xfdesktop",
	"pcmanfm-qt":               "pcmanfm-qt",
	"pcmanfm":                  "pcmanfm",
	"xscreensaver-command":     "xscreensaver",
	"swayidle":                 "swayidle",
	"xautolock":                "xautolock",
	"xidlehook":                "-,xidlehook,-",
	"wlopm":                    "wlopm",
	"xss-lock":                 "xss-lock",
	"slock":                    "suckless-tools,slock,slock",
	"NetworkManager":           "network-manager,networkmanager,NetworkManager",
	"iwd":                      "iwd",
}

// Resolver looks up package names for one distro family. The zero value knows none.
type Resolver struct {
	family family
}

// FromOSRelease builds a Resolver from os-release content; ID wins over ID_LIKE.
func FromOSRelease(content string) Resolver {
	var id, like string
	for line := range strings.Lines(content) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		value = strings.Trim(value, `"'`)
		switch key {
		case "ID":
			id = value
		case "ID_LIKE":
			like = value
		}
	}
	for _, name := range append([]string{id}, strings.Fields(like)...) {
		if f, ok := families[name]; ok {
			return Resolver{family: f}
		}
	}
	return Resolver{}
}

// Detect reads the running system's os-release, returning a zero Resolver on failure.
func Detect() Resolver {
	for _, path := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		if content, err := os.ReadFile(path); err == nil {
			return FromOSRelease(string(content))
		}
	}
	return Resolver{}
}

// Package returns the package providing tool, or false if the distro or tool is unknown.
func (r Resolver) Package(tool string) (string, bool) {
	names := strings.Split(packages[tool], ",")
	if names[0] == "" || r.family == unknown {
		return "", false
	}
	name := names[0]
	if len(names) > 1 {
		name = names[r.family-debian]
	}
	if name == "-" {
		return "", false
	}
	return name, true
}
