package colorscheme

import (
	"os"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// EnlightenmentFactory returns the color scheme backend for Enlightenment, which has no
// color scheme of its own: apps read GNOME's key through xdg-desktop-portal-gtk, the
// portal Enlightenment configures.
func EnlightenmentFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return EnlightenmentFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// EnlightenmentFactoryWithEnv is EnlightenmentFactory with a custom environment lookup and portal poll delay.
func EnlightenmentFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	scheme := gnomeColors
	scheme.name = "enlightenment"
	return gsettingsFactory(r, sleep, scheme, 110, func() registry.ProbeResult {
		if !desktop.Is(getenv, "Enlightenment") {
			return registry.OtherDesktop("not an Enlightenment session")
		}
		return registry.OK("")
	})
}
