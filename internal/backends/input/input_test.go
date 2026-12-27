package input_test

import (
	"testing"

	"conf/internal/backends/input"
)

func TestParseAndMatchXinput(t *testing.T) {
	sample := `⎡ Virtual core pointer                    	id=2	[master pointer  (3)]
⎜   ↳ Virtual core XTEST pointer              	id=4	[slave  pointer  (2)]
⎜   ↳ ELAN06FA:00 04F3:31BE Touchpad          	id=9	[slave  pointer  (2)]
⎣ Virtual core keyboard                   	id=3	[master keyboard (2)]
    ↳ AT Translated Set 2 keyboard            	id=13	[slave  keyboard (3)]
`
	devs := input.ParseXinputList(sample)
	if len(devs) != 5 {
		t.Fatalf("expected 5 devices, got %d: %+v", len(devs), devs)
	}
	tp, err := input.MatchInputDevice(devs, "touchpad")
	if err != nil || tp.ID != "9" {
		t.Fatalf("expected touchpad id=9 (not hardcoded 13), got %+v err=%v", tp, err)
	}
}

func TestParseXinputProps(t *testing.T) {
	sample := `Device 'ELAN06FA:00 04F3:31BE Touchpad':
	Device Enabled (181):	1
	libinput Tapping Enabled (342):	0
`
	props := input.ParseXinputProps(sample)
	if len(props) != 2 {
		t.Fatalf("expected 2 props, got %d: %+v", len(props), props)
	}
	if props[0].Name != "Device Enabled" || props[0].Value != "1" {
		t.Fatalf("unexpected prop[0]: %+v", props[0])
	}
}

func TestParseSetxkbmap(t *testing.T) {
	sample := `rules:      evdev
model:      pc105
layout:     us
options:    caps:swapescape
`
	st := input.ParseSetxkbmap(sample)
	if st.Layout != "us" || st.Options != "caps:swapescape" {
		t.Fatalf("unexpected keyboard state: %+v", st)
	}
}
