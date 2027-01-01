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
// or a single name when all three agree.
var packages = map[string]string{
	"xset":                 "x11-xserver-utils,xorg-xset,xset",
	"xrandr":               "x11-xserver-utils,xorg-xrandr,xrandr",
	"setxkbmap":            "x11-xkb-utils,xorg-setxkbmap,setxkbmap",
	"xinput":               "xinput,xorg-xinput,xinput",
	"wpctl":                "wireplumber",
	"pactl":                "pulseaudio-utils,libpulse,pulseaudio-utils",
	"amixer":               "alsa-utils",
	"bluetoothctl":         "bluez,bluez-utils,bluez",
	"bluetoothd":           "bluez",
	"upower":               "upower",
	"powerprofilesctl":     "power-profiles-daemon",
	"dunstctl":             "dunst",
	"feh":                  "feh",
	"xwallpaper":           "xwallpaper",
	"xdg-mime":             "xdg-utils",
	"xdg-user-dir":         "xdg-user-dirs",
	"xdg-user-dirs-update": "xdg-user-dirs",
	"gsettings":            "libglib2.0-bin,glib2,glib2",
	"busctl":               "systemd",
	"NetworkManager":       "network-manager,networkmanager,NetworkManager",
	"iwd":                  "iwd",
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
	if len(names) == 1 {
		return names[0], true
	}
	return names[r.family-debian], true
}
