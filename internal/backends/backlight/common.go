package backlight

import (
	"os"
	"strings"
)

const (
	// DefaultBacklightBase is the default Linux sysfs directory for backlight devices.
	DefaultBacklightBase = "/sys/class/backlight"
	// EnvBacklightSysfsDir overrides DefaultBacklightBase when set.
	EnvBacklightSysfsDir = "CONF_BACKLIGHT_SYSFS_DIR"
	// useDefaultBacklightBase tells factories to resolve baseDir via resolveDefaultBacklightBase().
	useDefaultBacklightBase = ""
)

func resolveDefaultBacklightBase() string {
	if v := strings.TrimSpace(os.Getenv(EnvBacklightSysfsDir)); v != "" {
		return v
	}
	return DefaultBacklightBase
}
