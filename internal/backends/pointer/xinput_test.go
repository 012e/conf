package pointer_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"conf/internal/backends/pointer"
	"conf/internal/domain"
	"conf/internal/registry"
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

func TestParseListFiltersKeyboardsAndMatchesDevices(t *testing.T) {
	t.Parallel()
	sample := `⎡ Virtual core pointer                    	id=2	[master pointer  (3)]
⎜   ↳ Virtual core XTEST pointer              	id=4	[slave  pointer  (2)]
⎜   ↳ ELAN06FA:00 04F3:31BE Touchpad          	id=9	[slave  pointer  (2)]
⎣ Virtual core keyboard                   	id=3	[master keyboard (2)]
    ↳ AT Translated Set 2 keyboard            	id=13	[slave  keyboard (3)]
∼ Disabled Touchpad                           	id=14	[floating slave]
`
	devs := pointer.ParseXinputList(sample)
	if len(devs) != 6 {
		t.Fatalf("expected 6 raw devices, got %d: %+v", len(devs), devs)
	}
	tp, err := pointer.MatchPointerDevice(devs, "ELAN06FA")
	if err != nil || tp.ID != "9" || tp.Kind != "touchpad" {
		t.Fatalf("expected touchpad id=9 kind=touchpad, got %+v err=%v", tp, err)
	}
	floating, err := pointer.MatchPointerDevice(devs, "Disabled Touchpad")
	if err != nil || floating.ID != "14" || floating.Role != "slave" || floating.Kind != "floating" {
		t.Fatalf("expected floating slave id=14, got %+v err=%v", floating, err)
	}

	r := &fakeRunner{
		bins: map[string]bool{"xinput": true},
		runFn: func(name string, args ...string) (string, error) {
			if name == "xinput" && len(args) == 1 && args[0] == "list" {
				return sample, nil
			}
			return "", errors.New("unexpected command")
		},
	}
	b, err := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	lister := b.(domain.PointerDeviceLister)
	listed, err := lister.ListDevices()
	if err != nil {
		t.Fatalf("ListDevices(): %v", err)
	}
	if len(listed) != 4 {
		t.Fatalf("expected 4 non-keyboard devices, got %d: %+v", len(listed), listed)
	}
	for _, d := range listed {
		if d.Kind == "keyboard" {
			t.Errorf("ListDevices should filter out keyboard entry %+v", d)
		}
	}
}

func TestParseXinputProps(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	cases := []struct {
		name   string
		env    map[string]string
		bins   map[string]bool
		wantOK bool
		kind   registry.FailKind
		tool   string
	}{
		{
			name:   "display unset",
			env:    map[string]string{},
			bins:   map[string]bool{"xinput": true, "setxkbmap": true},
			wantOK: false,
			kind:   registry.KindNotApplicable,
		},
		{
			name:   "only setxkbmap present",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]bool{"setxkbmap": true},
			wantOK: false,
			kind:   registry.KindMissing,
			tool:   "xinput",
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
			t.Parallel()
			f := pointer.XinputFactoryWithEnv(&fakeRunner{bins: tc.bins}, envMap(tc.env))
			res := f.Probe()
			if res.OK != tc.wantOK || res.Kind != tc.kind || res.Tool != tc.tool {
				t.Fatalf("Probe() = %+v, want OK=%v", res, tc.wantOK)
			}
		})
	}
}

func TestXinputDefaultDeviceResolution(t *testing.T) {
	t.Parallel()
	singleList := `⎡ Virtual core pointer	id=2	[master pointer (3)]
⎜   ↳ Virtual core XTEST pointer	id=4	[slave pointer (2)]
⎜   ↳ ELAN Touchpad	id=9	[slave pointer (2)]
`
	multiList := `⎡ Virtual core pointer	id=2	[master pointer (3)]
⎜   ↳ Virtual core XTEST pointer	id=4	[slave pointer (2)]
⎜   ↳ ELAN Touchpad	id=9	[slave pointer (2)]
⎜   ↳ Logitech Mouse	id=10	[slave pointer (2)]
`
	propsOut := `Device 'dev':
	Device Enabled (181):	1
	libinput Accel Speed (350):	0.000000
`

	// Single slave pointer resolves for both pointer and touchpad settings.
	r := &fakeRunner{
		bins: map[string]bool{"xinput": true},
		runFn: func(_ string, args ...string) (string, error) {
			if args[0] == "list" {
				return singleList, nil
			}
			return propsOut, nil
		},
	}
	b, _ := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
	st, err := b.GetPointerSpeed("")
	if err != nil || st.Device.ID != "9" || st.Percent != 50 {
		t.Fatalf("single pointer speed = (%+v, %v), want id=9 50%%", st, err)
	}

	// Multiple slave pointers: general pointer setting errors cleanly; touchpad setting auto-picks the single touchpad.
	rMulti := &fakeRunner{
		bins: map[string]bool{"xinput": true},
		runFn: func(_ string, args ...string) (string, error) {
			if args[0] == "list" {
				return multiList, nil
			}
			return propsOut, nil
		},
	}
	bMulti, _ := pointer.XinputFactoryWithEnv(rMulti, envMap(map[string]string{"DISPLAY": ":0"})).New()
	if _, err := bMulti.GetPointerSpeed(""); err == nil || !strings.Contains(err.Error(), "multiple pointer devices") {
		t.Fatalf("expected ambiguous pointer error, got %v", err)
	}
	tpSt, err := bMulti.GetPointerBool("", domain.PointerSettingTouchpad)
	if err != nil || tpSt.Device.ID != "9" || !tpSt.Enabled {
		t.Fatalf("touchpad auto-resolve = (%+v, %v), want id=9 enabled=true", tpSt, err)
	}
}

func TestXinputPointerSpeedGetSetAdjust(t *testing.T) {
	t.Parallel()
	listOut := `⎜   ↳ ELAN Touchpad	id=9	[slave pointer (2)]`
	accelVal := "0.000000"
	var lastArgs []string
	r := &fakeRunner{
		bins: map[string]bool{"xinput": true},
		runFn: func(_ string, args ...string) (string, error) {
			if args[0] == "list" {
				return listOut, nil
			}
			if args[0] == "list-props" {
				return "Device 'ELAN Touchpad':\n\tlibinput Accel Speed (350):\t" + accelVal + "\n", nil
			}
			if args[0] == "set-prop" {
				lastArgs = append([]string(nil), args...)
				accelVal = args[3]
				return "", nil
			}
			return "", errors.New("unexpected command")
		},
	}
	b, _ := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()

	st, err := b.GetPointerSpeed("")
	if err != nil || st.Percent != 50 || st.Backend != "xinput" {
		t.Fatalf("GetPointerSpeed() = (%+v, %v), want 50%%", st, err)
	}

	st, err = b.SetPointerSpeed("", 75)
	if err != nil || st.Percent != 75 {
		t.Fatalf("SetPointerSpeed(75) = (%+v, %v)", st, err)
	}
	if !reflect.DeepEqual(lastArgs, []string{"set-prop", "9", "libinput Accel Speed", "0.50"}) {
		t.Fatalf("set-prop args = %v", lastArgs)
	}

	// Adjust clamps to 100.
	st, err = b.AdjustPointerSpeed("", 40)
	if err != nil || st.Percent != 100 {
		t.Fatalf("AdjustPointerSpeed(+40) = (%+v, %v), want 100%%", st, err)
	}
	if !reflect.DeepEqual(lastArgs, []string{"set-prop", "9", "libinput Accel Speed", "1.00"}) {
		t.Fatalf("set-prop args = %v", lastArgs)
	}

	// Adjust clamps to 0.
	st, err = b.AdjustPointerSpeed("", -150)
	if err != nil || st.Percent != 0 {
		t.Fatalf("AdjustPointerSpeed(-150) = (%+v, %v), want 0%%", st, err)
	}
	if !reflect.DeepEqual(lastArgs, []string{"set-prop", "9", "libinput Accel Speed", "-1.00"}) {
		t.Fatalf("set-prop args = %v", lastArgs)
	}
}

func TestXinputPointerBoolSettingsAndAccelTuples(t *testing.T) {
	t.Parallel()
	listOut := `⎜   ↳ ELAN Touchpad	id=9	[slave pointer (2)]`

	t.Run("accel_2_tuple_and_3_tuple", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			initial string
			wantOn  []string
			wantOff []string
		}{
			{
				name:    "2_tuple",
				initial: "0, 1",
				wantOn:  []string{"set-prop", "9", "libinput Accel Profile Enabled", "1", "0"},
				wantOff: []string{"set-prop", "9", "libinput Accel Profile Enabled", "0", "1"},
			},
			{
				name:    "3_tuple",
				initial: "1, 0, 0",
				wantOn:  []string{"set-prop", "9", "libinput Accel Profile Enabled", "1", "0", "0"},
				wantOff: []string{"set-prop", "9", "libinput Accel Profile Enabled", "0", "1", "0"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				cur := tc.initial
				var lastArgs []string
				r := &fakeRunner{
					bins: map[string]bool{"xinput": true},
					runFn: func(_ string, args ...string) (string, error) {
						if args[0] == "list" {
							return listOut, nil
						}
						if args[0] == "list-props" {
							return "Device 'ELAN Touchpad':\n\tlibinput Accel Profile Enabled (351):\t" + cur + "\n", nil
						}
						if args[0] == "set-prop" {
							lastArgs = append([]string(nil), args...)
							cur = strings.Join(args[3:], ", ")
							return "", nil
						}
						return "", errors.New("unexpected command")
					},
				}
				b, _ := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
				onSt, err := b.SetPointerBool("", domain.PointerSettingAccel, domain.SwitchOn)
				if err != nil || !onSt.Enabled {
					t.Fatalf("accel on = (%+v, %v)", onSt, err)
				}
				if !reflect.DeepEqual(lastArgs, tc.wantOn) {
					t.Fatalf("on args = %v, want %v", lastArgs, tc.wantOn)
				}
				offSt, err := b.SetPointerBool("", domain.PointerSettingAccel, domain.SwitchToggle)
				if err != nil || offSt.Enabled {
					t.Fatalf("accel toggle = (%+v, %v)", offSt, err)
				}
				if !reflect.DeepEqual(lastArgs, tc.wantOff) {
					t.Fatalf("off args = %v, want %v", lastArgs, tc.wantOff)
				}
			})
		}
	})

	t.Run("standard_bool_settings", func(t *testing.T) {
		t.Parallel()
		state := map[string]string{
			"Device Enabled":                     "1",
			"libinput Tapping Enabled":           "0",
			"libinput Natural Scrolling Enabled": "0",
			"libinput Left Handed Enabled":       "0",
		}
		renderProps := func() string {
			var sb strings.Builder
			sb.WriteString("Device 'ELAN Touchpad':\n")
			id := 100
			for k, v := range state {
				sb.WriteString("\t" + k + " (")
				sb.WriteString(strings.Repeat("1", 0))
				sb.WriteRune(rune('0' + id%10))
				sb.WriteString("):\t" + v + "\n")
				id++
			}
			return sb.String()
		}
		r := &fakeRunner{
			bins: map[string]bool{"xinput": true},
			runFn: func(_ string, args ...string) (string, error) {
				if args[0] == "list" {
					return listOut, nil
				}
				if args[0] == "list-props" {
					return renderProps(), nil
				}
				if args[0] == "set-prop" {
					state[args[2]] = args[3]
					return "", nil
				}
				return "", errors.New("unexpected command")
			},
		}
		b, _ := pointer.XinputFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
		for _, setting := range []domain.PointerSetting{
			domain.PointerSettingTouchpad,
			domain.PointerSettingTap,
			domain.PointerSettingNaturalScroll,
			domain.PointerSettingLeftHanded,
		} {
			st, err := b.SetPointerBool("", setting, domain.SwitchOn)
			if err != nil || !st.Enabled || st.Setting != setting {
				t.Fatalf("SetPointerBool(%s, on) = (%+v, %v)", setting, st, err)
			}
			got, err := b.GetPointerBool("", setting)
			if err != nil || !got.Enabled {
				t.Fatalf("GetPointerBool(%s) = (%+v, %v)", setting, got, err)
			}
			tog, err := b.SetPointerBool("", setting, domain.SwitchToggle)
			if err != nil || tog.Enabled {
				t.Fatalf("SetPointerBool(%s, toggle) = (%+v, %v)", setting, tog, err)
			}
		}
	})
}

func TestXinputOptionsInterface(t *testing.T) {
	t.Parallel()
	listOut := `⎜   ↳ ELAN Touchpad          	id=9	[slave  pointer  (2)]`
	propsOut := `Device 'ELAN Touchpad':
	Device Enabled (181):	1
	libinput Tapping Enabled (342):	0
	libinput Accel Speed (350):	0.000000
`
	var setArgs []string
	r := &fakeRunner{
		bins: map[string]bool{"xinput": true},
		runFn: func(name string, args ...string) (string, error) {
			if name == "xinput" && len(args) == 1 && args[0] == "list" {
				return listOut, nil
			}
			if name == "xinput" && len(args) == 2 && args[0] == "list-props" && args[1] == "9" {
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
	opts, ok := b.(domain.PointerOptions)
	if !ok {
		t.Fatal("xinput backend does not implement domain.PointerOptions")
	}

	dev, props, err := opts.ListOptions("touchpad")
	if err != nil || dev.ID != "9" || len(props) != 3 {
		t.Fatalf("ListOptions() = (%+v, %+v, %v)", dev, props, err)
	}

	_, got, err := opts.GetOption("touchpad", "Device Enabled")
	if err != nil || got.Name != "Device Enabled" || got.Value != "1" {
		t.Fatalf("GetOption() = (%+v, %v)", got, err)
	}

	// Switch-mode normalization on 0/1 option.
	_, setOpt, err := opts.SetOption("touchpad", "tapping", "on")
	if err != nil || setOpt.Value != "1" || !reflect.DeepEqual(setArgs, []string{"set-prop", "9", "libinput Tapping Enabled", "1"}) {
		t.Fatalf("SetOption(tapping, on) = (%+v, %v, %v)", setOpt, err, setArgs)
	}

	// No switch-mode normalization on non-boolean option.
	_, setOpt, err = opts.SetOption("touchpad", "accel speed", "on")
	if err != nil || setOpt.Value != "on" {
		t.Fatalf("SetOption(accel speed, on) = (%+v, %v)", setOpt, err)
	}

	// Reject empty and "toggle".
	for _, bad := range []string{"", "   ", "toggle", " Toggle "} {
		if _, _, err := opts.SetOption("touchpad", "tapping", bad); err == nil {
			t.Fatalf("expected error for SetOption(%q)", bad)
		}
	}

	// Toggle flips 0 -> 1 and rejects non-boolean.
	_, togOpt, err := opts.ToggleOption("touchpad", "tapping")
	if err != nil || togOpt.Value != "1" {
		t.Fatalf("ToggleOption(tapping) = (%+v, %v)", togOpt, err)
	}
	if _, _, err := opts.ToggleOption("touchpad", "accel speed"); err == nil {
		t.Fatal("expected error toggling non-boolean option")
	}

	if _, _, err := opts.ListOptions("missing-device"); err == nil {
		t.Fatal("expected error for unknown device")
	}
}
