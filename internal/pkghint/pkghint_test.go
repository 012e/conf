package pkghint_test

import (
	"testing"

	"conf/internal/pkghint"
)

func TestResolverPackage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		osRelease string
		tool      string
		want      string
	}{
		{"debian", "ID=debian\n", "xset", "x11-xserver-utils"},
		{"ubuntu quoted", "# comment\n\nNAME=\"Ubuntu\"\nID=\"ubuntu\"\n", "gsettings", "libglib2.0-bin"},
		{"arch", "ID=arch", "pactl", "libpulse"},
		{"fedora single quoted", "ID='fedora'\n", "NetworkManager", "NetworkManager"},
		{"rhel", "ID=rhel\n", "xrandr", "xrandr"},
		{"centos", "ID=centos\n", "bluetoothctl", "bluez"},
		{"id wins over id_like", "ID_LIKE=debian\nID=arch\n", "amixer", "alsa-utils"},
		{"id_like in order", "ID=other\nID_LIKE=\"nope arch debian\"\n", "xrandr", "xorg-xrandr"},
		{"commented id", "#ID=arch\nID=debian\n", "bluetoothctl", "bluez"},
		{"unknown distro", "ID=gentoo\n", "xset", ""},
		{"empty", "", "xset", ""},
		{"not packaged", "ID=debian\n", "xidlehook", ""},
		{"packaged elsewhere", "ID=arch\n", "xidlehook", "xidlehook"},
		{"unknown tool", "ID=debian\n", "nope", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := pkghint.FromOSRelease(tt.osRelease).Package(tt.tool)
			if got != tt.want || ok != (tt.want != "") {
				t.Fatalf("Package(%q) = %q, %v; want %q", tt.tool, got, ok, tt.want)
			}
		})
	}
}
