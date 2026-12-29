package pointer_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/pointer"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakePointer struct {
	speed   int
	dev     *domain.PointerDevice
	bools   map[domain.PointerSetting]bool
	lastDev string
	lastSet domain.PointerSetting
	lastVal string
}

func (f *fakePointer) GetPointerSpeed(device string) (domain.PointerSpeedState, error) {
	f.lastDev = device
	return domain.PointerSpeedState{Backend: "fake-pointer", Device: f.dev, Percent: f.speed}, nil
}

func (f *fakePointer) SetPointerSpeed(device string, percent int) (domain.PointerSpeedState, error) {
	f.lastDev = device
	f.speed = percent
	return domain.PointerSpeedState{Backend: "fake-pointer", Device: f.dev, Percent: f.speed}, nil
}

func (f *fakePointer) AdjustPointerSpeed(device string, delta int) (domain.PointerSpeedState, error) {
	f.lastDev = device
	f.speed = domain.ClampPointerSpeed(f.speed + delta)
	return domain.PointerSpeedState{Backend: "fake-pointer", Device: f.dev, Percent: f.speed}, nil
}

func (f *fakePointer) GetPointerBool(device string, setting domain.PointerSetting) (domain.PointerBoolState, error) {
	f.lastDev = device
	f.lastSet = setting
	return domain.PointerBoolState{Backend: "fake-pointer", Device: f.dev, Setting: setting, Enabled: f.bools[setting]}, nil
}

func (f *fakePointer) SetPointerBool(device string, setting domain.PointerSetting, mode domain.SwitchMode) (domain.PointerBoolState, error) {
	f.lastDev = device
	f.lastSet = setting
	if f.bools == nil {
		f.bools = map[domain.PointerSetting]bool{}
	}
	switch mode {
	case domain.SwitchOn:
		f.bools[setting] = true
	case domain.SwitchOff:
		f.bools[setting] = false
	case domain.SwitchToggle:
		f.bools[setting] = !f.bools[setting]
	}
	return domain.PointerBoolState{Backend: "fake-pointer", Device: f.dev, Setting: setting, Enabled: f.bools[setting]}, nil
}

type fakePointerFull struct {
	*fakePointer
	devices []domain.PointerDevice
	props   []domain.PointerOption
}

func (f *fakePointerFull) ListDevices() ([]domain.PointerDevice, error) {
	return f.devices, nil
}

func (f *fakePointerFull) ListOptions(_ string) (domain.PointerDevice, []domain.PointerOption, error) {
	var d domain.PointerDevice
	if f.dev != nil {
		d = *f.dev
	}
	return d, f.props, nil
}

func (f *fakePointerFull) GetOption(device, name string) (domain.PointerDevice, domain.PointerOption, error) {
	f.lastDev = device
	var d domain.PointerDevice
	if f.dev != nil {
		d = *f.dev
	}
	return d, domain.PointerOption{Name: name, Value: f.lastVal}, nil
}

func (f *fakePointerFull) SetOption(device, name, value string) (domain.PointerDevice, domain.PointerOption, error) {
	f.lastDev = device
	f.lastVal = value
	var d domain.PointerDevice
	if f.dev != nil {
		d = *f.dev
	}
	return d, domain.PointerOption{Name: name, Value: value}, nil
}

func (f *fakePointerFull) ToggleOption(device, name string) (domain.PointerDevice, domain.PointerOption, error) {
	f.lastDev = device
	var d domain.PointerDevice
	if f.dev != nil {
		d = *f.dev
	}
	return d, domain.PointerOption{Name: name, Value: f.lastVal}, nil
}

func newPointerEnv(fp domain.Pointer, cfg *config.Config, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	if cfg == nil {
		cfg = config.Default()
	}
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Pointer]("pointer")
	if fp != nil {
		reg.Register(registry.Factory[domain.Pointer]{
			Name: "fake-pointer",
			New:  func() (domain.Pointer, error) { return fp, nil },
		})
	}
	return &cli.Env{
		Config:     cfg,
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Pointer:    reg,
	}, &stdout, &stderr
}

func TestPointerListJSONAndTableAndUnsupported(t *testing.T) {
	t.Parallel()
	// Empty JSON array
	fp := &fakePointerFull{fakePointer: &fakePointer{}, devices: nil}
	env, stdout, _ := newPointerEnv(fp, nil, true)
	cmd := pointer.New(env)
	cmd.SetArgs([]string{"list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("stdout = %q, want %q", got, "[]")
	}

	// Table omits ROLE when no device has Role.
	fp.devices = []domain.PointerDevice{{ID: "1", Kind: "mouse", Name: "Apple Mouse"}}
	env, stdout, _ = newPointerEnv(fp, nil, false)
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("list without role failed: %v", err)
	}
	if strings.Contains(stdout.String(), "ROLE") {
		t.Errorf("expected ROLE column omitted when empty:\n%s", stdout.String())
	}

	// Table includes ROLE when present.
	fp.devices = []domain.PointerDevice{{ID: "9", Role: "slave", Kind: "touchpad", Name: "ELAN Touchpad"}}
	env, stdout, _ = newPointerEnv(fp, nil, false)
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("list with role failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "ROLE") || !strings.Contains(stdout.String(), "device") {
		t.Errorf("expected ROLE column and mapped label:\n%s", stdout.String())
	}

	// Unsupported backend returns clear error.
	env, _, _ = newPointerEnv(&fakePointer{}, nil, false)
	cmd = pointer.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"list"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "does not support listing devices") {
		t.Fatalf("expected unsupported error, got %v", err)
	}
}

func TestPointerSpeedCommands(t *testing.T) {
	t.Parallel()
	dev := domain.PointerDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "touchpad"}
	cfg := config.Default()
	cfg.Defaults[config.DefaultPointer] = "main-mouse"
	cfg.Aliases[config.AliasInputDevices] = map[string]string{"main-mouse": "ELAN Touchpad"}

	fp := &fakePointer{speed: 50, dev: &dev}
	env, stdout, _ := newPointerEnv(fp, cfg, false)

	cmd := pointer.New(env)
	cmd.SetArgs([]string{"speed", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("speed get: %v", err)
	}
	if fp.lastDev != "ELAN Touchpad" || strings.TrimSpace(stdout.String()) != "50% (ELAN Touchpad)" {
		t.Fatalf("speed get = dev=%q out=%q", fp.lastDev, stdout.String())
	}

	stdout.Reset()
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"speed", "set", "70%", "--device", "9"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("speed set: %v", err)
	}
	if fp.lastDev != "9" || fp.speed != 70 {
		t.Fatalf("speed set = dev=%q speed=%d", fp.lastDev, fp.speed)
	}

	cmd = pointer.New(env)
	cmd.SetArgs([]string{"speed", "up", "15%"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("speed up: %v", err)
	}
	if fp.speed != 85 {
		t.Fatalf("speed after up = %d, want 85", fp.speed)
	}

	cmd = pointer.New(env)
	cmd.SetArgs([]string{"speed", "down", "25"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("speed down: %v", err)
	}
	if fp.speed != 60 {
		t.Fatalf("speed after down = %d, want 60", fp.speed)
	}

	// JSON without Device omits device field cleanly.
	env, stdout, _ = newPointerEnv(&fakePointer{speed: 40}, nil, true)
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"speed", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("speed get json: %v", err)
	}
	if strings.Contains(stdout.String(), `"device"`) || !strings.Contains(stdout.String(), `"percent": 40`) {
		t.Fatalf("unexpected json: %s", stdout.String())
	}
}

func TestPointerBoolSettings(t *testing.T) {
	t.Parallel()
	dev := domain.PointerDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "touchpad"}
	cfg := config.Default()
	cfg.Defaults[config.DefaultTouchpad] = "tp"
	cfg.Aliases[config.AliasInputDevices] = map[string]string{"tp": "ELAN Touchpad"}

	for _, tc := range []struct {
		cmdName string
		setting domain.PointerSetting
		wantDev string
	}{
		{"accel", domain.PointerSettingAccel, ""},
		{"natural-scroll", domain.PointerSettingNaturalScroll, ""},
		{"left-handed", domain.PointerSettingLeftHanded, ""},
		{"touchpad", domain.PointerSettingTouchpad, "ELAN Touchpad"},
		{"tap", domain.PointerSettingTap, "ELAN Touchpad"},
	} {
		t.Run(tc.cmdName, func(t *testing.T) {
			t.Parallel()
			fp := &fakePointer{dev: &dev, bools: map[domain.PointerSetting]bool{}}
			env, stdout, _ := newPointerEnv(fp, cfg, false)
			cmd := pointer.New(env)
			cmd.SetArgs([]string{tc.cmdName, "on"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("%s on failed: %v", tc.cmdName, err)
			}
			if fp.lastDev != tc.wantDev || fp.lastSet != tc.setting || !fp.bools[tc.setting] {
				t.Fatalf("%s on: dev=%q set=%q enabled=%v", tc.cmdName, fp.lastDev, fp.lastSet, fp.bools[tc.setting])
			}
			if !strings.Contains(stdout.String(), tc.cmdName+": enabled") {
				t.Fatalf("unexpected output: %q", stdout.String())
			}

			env, stdout, _ = newPointerEnv(fp, cfg, true)
			cmd = pointer.New(env)
			cmd.SetArgs([]string{tc.cmdName, "toggle", "--device", "tp"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("%s toggle failed: %v", tc.cmdName, err)
			}
			var st domain.PointerBoolState
			if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
				t.Fatalf("decode json: %v", err)
			}
			if fp.lastDev != "ELAN Touchpad" || st.Setting != tc.setting || st.Enabled {
				t.Fatalf("unexpected toggle json: %+v dev=%q", st, fp.lastDev)
			}
		})
	}
}

func TestPointerOptionSetNegativeArg(t *testing.T) {
	t.Parallel()
	dev := domain.PointerDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "touchpad"}
	fp := &fakePointerFull{fakePointer: &fakePointer{dev: &dev}}
	env, stdout, _ := newPointerEnv(fp, nil, false)

	cmd := pointer.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"option", "set", "touchpad", "Tapping Enabled", "-1"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fp.lastDev != "touchpad" || fp.lastVal != "-1" {
		t.Fatalf("SetOption called with dev=%q val=%q", fp.lastDev, fp.lastVal)
	}
	if got := strings.TrimSpace(stdout.String()); got != "ELAN Touchpad: Tapping Enabled = -1" {
		t.Fatalf("stdout = %q, want %q", got, "ELAN Touchpad: Tapping Enabled = -1")
	}
}

func TestPointerOptionListTextJSONFilterAndUnsupported(t *testing.T) {
	t.Parallel()
	dev := domain.PointerDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "touchpad"}
	props := []domain.PointerOption{
		{ID: "181", Name: "Device Enabled", Value: "1"},
		{ID: "342", Name: "libinput Tapping Enabled", Value: "0"},
	}
	fp := &fakePointerFull{
		fakePointer: &fakePointer{dev: &dev},
		devices:     []domain.PointerDevice{dev},
		props:       props,
	}

	// Text table
	env, stdout, _ := newPointerEnv(fp, nil, false)
	cmd := pointer.New(env)
	cmd.SetArgs([]string{"option", "list", "touchpad"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("option list text failed: %v", err)
	}
	for _, want := range []string{"ID", "OPTION", "VALUE", "181", "Device Enabled", "342", "libinput Tapping Enabled"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("option list output missing %q:\n%s", want, stdout.String())
		}
	}

	// Filtered JSON
	env, stdout, _ = newPointerEnv(fp, nil, true)
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"option", "list", "touchpad", "tapping"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("option list json failed: %v", err)
	}
	var payload struct {
		Device  domain.PointerDevice   `json:"device"`
		Options []domain.PointerOption `json:"options"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("decode option list json: %v\n%s", err, stdout.String())
	}
	if payload.Device.ID != "9" || len(payload.Options) != 1 || payload.Options[0].Name != "libinput Tapping Enabled" {
		t.Fatalf("unexpected option list payload: %+v", payload)
	}

	// Empty filter returns [] in JSON and clear text message.
	env, stdout, _ = newPointerEnv(fp, nil, true)
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"option", "list", "touchpad", "nonexistent"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("option list empty json failed: %v", err)
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("decode empty option list json: %v", err)
	}
	if payload.Options == nil || len(payload.Options) != 0 {
		t.Fatalf("expected non-nil empty options array, got %#v", payload.Options)
	}

	env, stdout, _ = newPointerEnv(fp, nil, false)
	cmd = pointer.New(env)
	cmd.SetArgs([]string{"option", "list", "touchpad", "nonexistent"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("option list empty text failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "no matching pointer options") {
		t.Errorf("unexpected empty text: %q", stdout.String())
	}

	// Unsupported backend returns clear error.
	env, _, _ = newPointerEnv(&fakePointer{dev: &dev}, nil, false)
	cmd = pointer.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"option", "list", "touchpad"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "does not support low-level options") {
		t.Fatalf("expected unsupported error, got: %v", err)
	}
}

func TestPointerOptionCompletions(t *testing.T) {
	t.Parallel()
	dev := domain.PointerDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "touchpad"}
	fp := &fakePointerFull{
		fakePointer: &fakePointer{dev: &dev},
		devices:     []domain.PointerDevice{dev},
		props: []domain.PointerOption{
			{ID: "181", Name: "Device Enabled", Value: "1"},
			{ID: "342", Name: "libinput Tapping Enabled", Value: "0"},
		},
	}
	cfg := config.Default()
	cfg.Aliases[config.AliasInputDevices] = map[string]string{"tp": "ELAN Touchpad"}

	env, stdout, _ := newPointerEnv(fp, cfg, false)
	cmd := pointer.New(env)
	cmd.SetOut(stdout)
	cmd.SetArgs([]string{"__complete", "option", "get", ""})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("__complete device failed: %v", err)
	}
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	vals := make([]string, 0, len(lines))
	for _, l := range lines[:len(lines)-1] {
		v, _, _ := strings.Cut(l, "\t")
		vals = append(vals, v)
	}
	if !slices.Contains(vals, "tp") || !slices.Contains(vals, "ELAN Touchpad") {
		t.Fatalf("expected alias and device name in completions, got %v", vals)
	}

	stdout.Reset()
	cmd = pointer.New(env)
	cmd.SetOut(stdout)
	cmd.SetArgs([]string{"__complete", "option", "get", "tp", "Tap"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("__complete option failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "libinput Tapping Enabled") {
		t.Fatalf("expected Tapping option in completions, got %q", stdout.String())
	}
}
