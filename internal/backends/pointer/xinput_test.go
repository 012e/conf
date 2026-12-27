package pointer_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/pointer"
)

type fakeRunner struct {
	bins  map[string]bool
	runFn func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	if f.runFn == nil {
		return "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	return f.runFn(name, args...)
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParseAndMatchXinput(t *testing.T) {
	sample := `⎡ Virtual core pointer                    	id=2	[master pointer  (3)]
⎜   ↳ Virtual core XTEST pointer              	id=4	[slave  pointer  (2)]
⎜   ↳ ELAN06FA:00 04F3:31BE Touchpad          	id=9	[slave  pointer  (2)]
⎣ Virtual core keyboard                   	id=3	[master keyboard (2)]
    ↳ AT Translated Set 2 keyboard            	id=13	[slave  keyboard (3)]
`
	devs := pointer.ParseXinputList(sample)
	if len(devs) != 5 {
		t.Fatalf("expected 5 devices, got %d: %+v", len(devs), devs)
	}
	tp, err := pointer.MatchInputDevice(devs, "touchpad")
	if err != nil || tp.ID != "9" {
		t.Fatalf("expected touchpad id=9 (not hardcoded 13), got %+v err=%v", tp, err)
	}
}

func TestParseXinputProps(t *testing.T) {
	sample := `Device 'ELAN06FA:00 04F3:31BE Touchpad':
	Device Enabled (181):	1
	libinput Tapping Enabled (342):	0
`
	props := pointer.ParseXinputProps(sample)
	if len(props) != 2 {
		t.Fatalf("expected 2 props, got %d: %+v", len(props), props)
	}
	if props[0].Name != "Device Enabled" || props[0].Value != "1" {
		t.Fatalf("unexpected prop[0]: %+v", props[0])
	}
}

func TestXinputFactoryWithEnvProbe(t *testing.T) {
	cases := []struct {
		name   string
		env    map[string]string
		bins   map[string]bool
		wantOK bool
	}{
		{
			name:   "display unset",
			env:    map[string]string{},
			bins:   map[string]bool{"xinput": true, "setxkbmap": true},
			wantOK: false,
		},
		{
			name:   "only setxkbmap present",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]bool{"setxkbmap": true},
			wantOK: false,
		},
		{
			name:   "only xinput present",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]bool{"xinput": true},
			wantOK: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := pointer.XinputFactoryWithEnv(&fakeRunner{bins: tc.bins}, envMap(tc.env))
			res := f.Probe()
			if res.OK != tc.wantOK {
				t.Fatalf("Probe() = %+v, want OK=%v", res, tc.wantOK)
			}
		})
	}
}
