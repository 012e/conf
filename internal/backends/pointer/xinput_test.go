package pointer_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/pointer"
	"conf/internal/domain"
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
∼ Disabled Touchpad                           	id=14	[floating slave]
`
	devs := pointer.ParseXinputList(sample)
	if len(devs) != 6 {
		t.Fatalf("expected 6 devices, got %d: %+v", len(devs), devs)
	}
	tp, err := pointer.MatchInputDevice(devs, "ELAN06FA")
	if err != nil || tp.ID != "9" {
		t.Fatalf("expected touchpad id=9 (not hardcoded 13), got %+v err=%v", tp, err)
	}
	floating, err := pointer.MatchInputDevice(devs, "Disabled Touchpad")
	if err != nil || floating.ID != "14" || floating.Role != "slave" || floating.Kind != "floating" {
		t.Fatalf("expected floating slave id=14, got %+v err=%v", floating, err)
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

func TestXinputSetPropertyNormalizesSwitchModeOnly(t *testing.T) {
	listOut := `⎜   ↳ ELAN Touchpad          	id=9	[slave  pointer  (2)]`
	propsOut := `Device 'ELAN Touchpad':
	libinput Tapping Enabled (342):	0
	libinput Accel Speed (350):	0.000000
`
	cases := []struct {
		prop    string
		in      string
		wantVal string
	}{
		{"tapping", "on", "1"},
		{"tapping", "enable", "1"},
		{"tapping", "true", "1"},
		{"tapping", "off", "0"},
		{"tapping", "disabled", "0"},
		{"tapping", "false", "0"},
		{"accel speed", "0.5", "0.5"},
		{"accel speed", "-0.2", "-0.2"},
		{"accel speed", "custom", "custom"},
		{"accel speed", "on", "on"},
		{"accel speed", "off", "off"},
		{"accel speed", "enable", "enable"},
		{"accel speed", "disable", "disable"},
		{"accel speed", "true", "true"},
		{"accel speed", "false", "false"},
	}

	for _, tc := range cases {
		t.Run(tc.prop+"_"+tc.in, func(t *testing.T) {
			var setArgs []string
			r := &fakeRunner{
				bins: map[string]bool{"xinput": true},
				runFn: func(name string, args ...string) (string, error) {
					if name == "xinput" && len(args) == 1 && args[0] == "list" {
						return listOut, nil
					}
					if name == "xinput" && len(args) == 2 && args[0] == "list-props" {
						return propsOut, nil
					}
					if name == "xinput" && len(args) == 4 && args[0] == "set-prop" {
						setArgs = append([]string(nil), args...)
						return "", nil
					}
					return "", errors.New("unexpected command")
				},
			}
			b, err := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
			if err != nil {
				t.Fatalf("New(): %v", err)
			}
			_, _, gotVal, err := b.SetProperty("touchpad", tc.prop, tc.in)
			if err != nil {
				t.Fatalf("SetProperty(%q, %q): %v", tc.prop, tc.in, err)
			}
			if gotVal != tc.wantVal || len(setArgs) != 4 || setArgs[3] != tc.wantVal {
				t.Fatalf("SetProperty(%q, %q): gotVal=%q args=%v, want %q", tc.prop, tc.in, gotVal, setArgs, tc.wantVal)
			}
		})
	}
}

func TestXinputSetPropertyRejectsEmptyAndToggle(t *testing.T) {
	cases := []struct {
		name    string
		val     string
		wantErr string
	}{
		{name: "empty", val: "", wantErr: "property value must not be empty"},
		{name: "whitespace", val: "   ", wantErr: "property value must not be empty"},
		{name: "toggle", val: "toggle", wantErr: `use toggle subcommand instead of passing "toggle" to set`},
		{name: "toggle_case", val: " Toggle ", wantErr: `use toggle subcommand instead of passing "toggle" to set`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			r := &fakeRunner{
				bins: map[string]bool{"xinput": true},
				runFn: func(name string, args ...string) (string, error) {
					called = true
					return "", errors.New("unexpected command")
				},
			}
			b, err := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
			if err != nil {
				t.Fatalf("New(): %v", err)
			}
			_, _, _, err = b.SetProperty("touchpad", "tapping", tc.val)
			if err == nil {
				t.Fatalf("SetProperty(%q) expected error %q, got nil", tc.val, tc.wantErr)
			}
			if err.Error() != tc.wantErr {
				t.Fatalf("SetProperty(%q) error = %q, want %q", tc.val, err.Error(), tc.wantErr)
			}
			if called {
				t.Fatalf("SetProperty(%q) should fail before invoking xinput", tc.val)
			}
		})
	}
}

func TestXinputListProperties(t *testing.T) {
	listOut := `⎜   ↳ ELAN Touchpad          	id=9	[slave  pointer  (2)]`
	propsOut := `Device 'ELAN Touchpad':
	Device Enabled (181):	1
	libinput Tapping Enabled (342):	0
`
	r := &fakeRunner{
		bins: map[string]bool{"xinput": true},
		runFn: func(name string, args ...string) (string, error) {
			if name == "xinput" && len(args) == 1 && args[0] == "list" {
				return listOut, nil
			}
			if name == "xinput" && len(args) == 2 && args[0] == "list-props" && args[1] == "9" {
				return propsOut, nil
			}
			return "", errors.New("unexpected command")
		},
	}
	b, err := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	lister, ok := b.(domain.PointerPropertyLister)
	if !ok {
		t.Fatal("xinput backend does not implement domain.PointerPropertyLister")
	}

	dev, props, err := lister.ListProperties("touchpad")
	if err != nil {
		t.Fatalf("ListProperties(): %v", err)
	}
	if dev.ID != "9" || dev.Name != "ELAN Touchpad" {
		t.Fatalf("unexpected device: %+v", dev)
	}
	if len(props) != 2 {
		t.Fatalf("expected 2 props, got %d: %+v", len(props), props)
	}
	if props[0] != (domain.PointerProperty{ID: "181", Name: "Device Enabled", Value: "1"}) {
		t.Fatalf("unexpected props[0]: %+v", props[0])
	}
	if props[1] != (domain.PointerProperty{ID: "342", Name: "libinput Tapping Enabled", Value: "0"}) {
		t.Fatalf("unexpected props[1]: %+v", props[1])
	}

	if _, _, err := lister.ListProperties("missing-device"); err == nil {
		t.Fatal("expected error for unknown device")
	}
}
