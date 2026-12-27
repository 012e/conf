package input_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/input"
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
			f := input.XinputFactoryWithEnv(&fakeRunner{bins: tc.bins}, envMap(tc.env))
			res := f.Probe()
			if res.OK != tc.wantOK {
				t.Fatalf("Probe() = %+v, want OK=%v", res, tc.wantOK)
			}
		})
	}
}

func TestSetxkbmapFactoryWithEnvProbe(t *testing.T) {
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
			name:   "only xinput present",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]bool{"xinput": true},
			wantOK: false,
		},
		{
			name:   "only setxkbmap present",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]bool{"setxkbmap": true},
			wantOK: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := input.SetxkbmapFactoryWithEnv(&fakeRunner{bins: tc.bins}, envMap(tc.env))
			if f.Priority != 80 {
				t.Fatalf("expected Priority 80, got %d", f.Priority)
			}
			res := f.Probe()
			if res.OK != tc.wantOK {
				t.Fatalf("Probe() = %+v, want OK=%v", res, tc.wantOK)
			}
		})
	}
}

func TestSetxkbmapOperations(t *testing.T) {
	var calls []string
	r := &fakeRunner{
		bins: map[string]bool{"setxkbmap": true},
		runFn: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if len(args) == 1 && args[0] == "-query" {
				return "rules: evdev\nmodel: pc105\nlayout: us\nvariant: intl\noptions: ctrl:nocaps\n", nil
			}
			return "", nil
		},
	}
	f := input.SetxkbmapFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"}))
	kb, err := f.New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	st, err := kb.SetKeyboardLayout("us", "intl")
	if err != nil {
		t.Fatalf("SetKeyboardLayout(): %v", err)
	}
	if st.Layout != "us" || st.Variant != "intl" || st.Rules != "evdev" || st.Model != "pc105" {
		t.Fatalf("unexpected state: %+v", st)
	}
	st, err = kb.SetKeyboardOptions("ctrl:nocaps")
	if err != nil {
		t.Fatalf("SetKeyboardOptions(): %v", err)
	}
	if st.Options != "ctrl:nocaps" {
		t.Fatalf("unexpected options: %+v", st)
	}
	if len(calls) != 4 || calls[0] != "setxkbmap -layout us -variant intl" || calls[2] != "setxkbmap -option  -option ctrl:nocaps" {
		t.Fatalf("unexpected calls: %v", calls)
	}
}
