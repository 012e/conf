package input_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/input"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakePointer struct {
	devices []domain.InputDevice
	dev     domain.InputDevice
	prop    string
	val     string

	lastSetQuery string
	lastSetProp  string
	lastSetVal   string
}

func (f *fakePointer) ListDevices() ([]domain.InputDevice, error) {
	return f.devices, nil
}

func (f *fakePointer) GetProperty(query, prop string) (domain.InputDevice, string, string, error) {
	return f.dev, prop, f.val, nil
}

func (f *fakePointer) SetProperty(query, prop, val string) (domain.InputDevice, string, string, error) {
	f.lastSetQuery = query
	f.lastSetProp = prop
	f.lastSetVal = val
	return f.dev, prop, val, nil
}

func (f *fakePointer) ToggleProperty(query, prop string) (domain.InputDevice, string, string, error) {
	return f.dev, prop, f.val, nil
}

type fakeKeyboard struct {
	state   domain.KeyboardState
	catalog []domain.KeyboardOption

	lastLayout  string
	lastVariant string
	lastOptions string
	optionsSet  bool
}

type fakeRepeatKeyboard struct {
	*fakeKeyboard
	repeat      domain.KeyboardRepeatState
	lastDelayMs int
	lastRateHz  int
	repeatSet   bool
}

func (f *fakeRepeatKeyboard) GetKeyboardRepeat() (domain.KeyboardRepeatState, error) {
	return f.repeat, nil
}

func (f *fakeRepeatKeyboard) SetKeyboardRepeat(delayMs, rateHz int) (domain.KeyboardRepeatState, error) {
	f.repeatSet = true
	f.lastDelayMs = delayMs
	f.lastRateHz = rateHz
	f.repeat.DelayMs = delayMs
	f.repeat.RateHz = rateHz
	return f.repeat, nil
}

func (f *fakeKeyboard) GetKeyboard() (domain.KeyboardState, error) {
	return f.state, nil
}

func (f *fakeKeyboard) SetKeyboardLayout(layout, variant string) (domain.KeyboardState, error) {
	f.lastLayout = layout
	f.lastVariant = variant
	f.state.Layout = layout
	f.state.Variant = variant
	return f.state, nil
}

func (f *fakeKeyboard) SetKeyboardOptions(opts string) (domain.KeyboardState, error) {
	f.optionsSet = true
	f.lastOptions = opts
	f.state.Options = opts
	return f.state, nil
}

func (f *fakeKeyboard) ListKeyboardOptions() ([]domain.KeyboardOption, error) {
	active := map[string]bool{}
	for _, part := range strings.Split(f.state.Options, ",") {
		if p := strings.TrimSpace(part); p != "" {
			active[p] = true
		}
	}
	out := make([]domain.KeyboardOption, len(f.catalog))
	for i, opt := range f.catalog {
		opt.Active = active[opt.Name]
		out[i] = opt
	}
	return out, nil
}

func sampleCatalog() []domain.KeyboardOption {
	return []domain.KeyboardOption{
		{Name: "caps:swapescape", Group: "caps", Category: "Caps Lock behavior", Description: "Swap Esc and Caps Lock", Exclusive: true},
		{Name: "caps:escape", Group: "caps", Category: "Caps Lock behavior", Description: "Make Caps Lock an additional Esc", Exclusive: true},
		{Name: "altwin:swap_lalt_lwin", Group: "altwin", Category: "Alt and Win behavior", Description: "Left Alt is swapped with Left Win", Exclusive: true},
		{Name: "ctrl:nocaps", Group: "ctrl", Category: "Ctrl position", Description: "Caps Lock as Ctrl", Exclusive: false},
		{Name: "compose:ralt", Group: "Compose key", Category: "Position of Compose key", Description: "Right Alt", Exclusive: false},
	}
}

func newInputEnv(fp *fakePointer, fk *fakeKeyboard, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	ptrReg := registry.New[domain.Pointer]("pointer")
	if fp != nil {
		ptrReg.Register(registry.Factory[domain.Pointer]{
			Name: "fake-pointer",
			New:  func() (domain.Pointer, error) { return fp, nil },
		})
	}
	kbReg := registry.New[domain.Keyboard]("keyboard")
	if fk != nil {
		kbReg.Register(registry.Factory[domain.Keyboard]{
			Name: "fake-kb",
			New:  func() (domain.Keyboard, error) { return fk, nil },
		})
	}
	return &cli.Env{
		Config:     config.Default(),
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Pointer:    ptrReg,
		Keyboard:   kbReg,
	}, &stdout, &stderr
}

func TestPointerListJSONEmptyIsArray(t *testing.T) {
	fp := &fakePointer{devices: nil}
	env, stdout, _ := newInputEnv(fp, nil, true)

	cmd := input.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"pointer", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("stdout = %q, want %q", got, "[]")
	}
}

func TestPointerPropSetNegativeArg(t *testing.T) {
	fp := &fakePointer{
		dev: domain.InputDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "pointer"},
	}
	env, stdout, _ := newInputEnv(fp, nil, false)

	cmd := input.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"pointer", "prop", "set", "touchpad", "Tapping Enabled", "-1"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fp.lastSetQuery != "touchpad" || fp.lastSetProp != "Tapping Enabled" || fp.lastSetVal != "-1" {
		t.Fatalf("SetProperty called with (%q, %q, %q), want (touchpad, Tapping Enabled, -1)", fp.lastSetQuery, fp.lastSetProp, fp.lastSetVal)
	}
	if got := strings.TrimSpace(stdout.String()); got != "ELAN Touchpad: Tapping Enabled = -1" {
		t.Fatalf("stdout = %q, want %q", got, "ELAN Touchpad: Tapping Enabled = -1")
	}
}

func TestKeyboardOptionsClear(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		fk := &fakeKeyboard{
			state: domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "ctrl:nocaps"},
		}
		env, stdout, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "clear"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !fk.optionsSet || fk.lastOptions != "" {
			t.Fatalf("expected SetKeyboardOptions(\"\"), got called=%v opts=%q", fk.optionsSet, fk.lastOptions)
		}
		if got := strings.TrimSpace(stdout.String()); got != "no keyboard options enabled" {
			t.Fatalf("stdout = %q, want %q", got, "no keyboard options enabled")
		}
	})

	t.Run("json", func(t *testing.T) {
		fk := &fakeKeyboard{
			state: domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "ctrl:nocaps"},
		}
		env, stdout, _ := newInputEnv(nil, fk, true)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "clear"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var st domain.KeyboardState
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if st.Options != "" || st.Layout != "us" {
			t.Fatalf("unexpected state: %+v", st)
		}
	})

	t.Run("rejects_args", func(t *testing.T) {
		fk := &fakeKeyboard{}
		env, _, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "clear", "extra"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected keyboard options clear to reject args")
		}
	})
}

func TestKeyboardLayoutGetAndSet(t *testing.T) {
	t.Run("get_text", func(t *testing.T) {
		fk := &fakeKeyboard{
			state: domain.KeyboardState{Backend: "fake-kb", Layout: "us", Variant: "intl"},
		}
		env, stdout, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "layout", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := strings.TrimSpace(stdout.String()); got != "layout=us variant=intl" {
			t.Fatalf("stdout = %q, want %q", got, "layout=us variant=intl")
		}
	})

	t.Run("get_json", func(t *testing.T) {
		fk := &fakeKeyboard{
			state: domain.KeyboardState{Backend: "fake-kb", Layout: "de", Variant: "nodeadkeys"},
		}
		env, stdout, _ := newInputEnv(nil, fk, true)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "layout", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var got map[string]string
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if got["layout"] != "de" || got["variant"] != "nodeadkeys" {
			t.Fatalf("got = %v, want layout=de variant=nodeadkeys", got)
		}
	})

	t.Run("set_text", func(t *testing.T) {
		fk := &fakeKeyboard{
			state: domain.KeyboardState{Backend: "fake-kb", Layout: "us"},
		}
		env, stdout, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "layout", "set", "fr", "oss"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fk.lastLayout != "fr" || fk.lastVariant != "oss" {
			t.Fatalf("SetKeyboardLayout(%q, %q), want (fr, oss)", fk.lastLayout, fk.lastVariant)
		}
		if got := strings.TrimSpace(stdout.String()); got != "layout=fr variant=oss" {
			t.Fatalf("stdout = %q, want %q", got, "layout=fr variant=oss")
		}
	})

	t.Run("set_json", func(t *testing.T) {
		fk := &fakeKeyboard{
			state: domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "ctrl:nocaps"},
		}
		env, stdout, _ := newInputEnv(nil, fk, true)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "layout", "set", "us"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var st domain.KeyboardState
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if st.Layout != "us" || st.Variant != "" || st.Options != "ctrl:nocaps" {
			t.Fatalf("unexpected state: %+v", st)
		}
	})
}

func TestKeyboardOptionsGetAndList(t *testing.T) {
	t.Run("get_text_readable", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:swapescape,altwin:swap_lalt_lwin"},
			catalog: sampleCatalog(),
		}
		env, stdout, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := stdout.String()
		for _, want := range []string{"OPTION", "CATEGORY", "EFFECT", "caps:swapescape", "Swap Esc and Caps Lock", "Left Alt is swapped with Left Win"} {
			if !strings.Contains(out, want) {
				t.Fatalf("output missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("get_json_empty_items_array", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us"},
			catalog: sampleCatalog(),
		}
		env, stdout, _ := newInputEnv(nil, fk, true)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var got struct {
			Options string                  `json:"options"`
			Items   []domain.KeyboardOption `json:"items"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if got.Options != "" || got.Items == nil || len(got.Items) != 0 {
			t.Fatalf("unexpected json payload: %+v (%s)", got, stdout.String())
		}
	})

	t.Run("list_filter_query_and_enabled", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:swapescape"},
			catalog: sampleCatalog(),
		}
		env, stdout, _ := newInputEnv(nil, fk, true)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "list", "swap", "--enabled"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var got []domain.KeyboardOption
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if len(got) != 1 || got[0].Name != "caps:swapescape" || !got[0].Active {
			t.Fatalf("unexpected list result: %+v", got)
		}
	})
}

func TestKeyboardOptionsAddRemoveToggleSet(t *testing.T) {
	t.Run("add_preserves_existing_and_replaces_exclusive_group", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:escape,compose:ralt"},
			catalog: sampleCatalog(),
		}
		env, stdout, stderr := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "add", "caps:swapescape", "ctrl:nocaps"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fk.lastOptions != "compose:ralt,caps:swapescape,ctrl:nocaps" {
			t.Fatalf("lastOptions = %q, want compose:ralt,caps:swapescape,ctrl:nocaps", fk.lastOptions)
		}
		if !strings.Contains(stderr.String(), "replaced caps:escape with caps:swapescape") {
			t.Fatalf("expected replacement note on stderr, got %q", stderr.String())
		}
		if !strings.Contains(stdout.String(), "Swap Esc and Caps Lock") {
			t.Fatalf("expected readable description in stdout, got %q", stdout.String())
		}
	})

	t.Run("add_rejects_typo_with_suggestion_without_wiping", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:swapescape"},
			catalog: sampleCatalog(),
		}
		env, _, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "add", "ctrl:nocapss"})
		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected error for unknown option")
		}
		if !strings.Contains(err.Error(), "ctrl:nocaps") {
			t.Fatalf("expected suggestion ctrl:nocaps in error, got %q", err.Error())
		}
		if fk.optionsSet {
			t.Fatal("SetKeyboardOptions must not be called when validation fails")
		}
	})

	t.Run("add_force_allows_custom_option", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:swapescape"},
			catalog: sampleCatalog(),
		}
		env, _, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "add", "--force", "custom:mine"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fk.lastOptions != "caps:swapescape,custom:mine" {
			t.Fatalf("lastOptions = %q, want caps:swapescape,custom:mine", fk.lastOptions)
		}
	})

	t.Run("set_rejects_conflicting_exclusive_args", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "compose:ralt"},
			catalog: sampleCatalog(),
		}
		env, _, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "set", "caps:escape", "caps:swapescape"})
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "conflicting options") {
			t.Fatalf("expected conflicting options error, got %v", err)
		}
		if fk.optionsSet {
			t.Fatal("SetKeyboardOptions must not be called on conflict")
		}
	})

	t.Run("remove_keeps_other_options_and_notes_inactive", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:swapescape,compose:ralt"},
			catalog: sampleCatalog(),
		}
		env, _, stderr := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "rm", "caps:swapescape", "ctrl:nocaps"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fk.lastOptions != "compose:ralt" {
			t.Fatalf("lastOptions = %q, want compose:ralt", fk.lastOptions)
		}
		if !strings.Contains(stderr.String(), "option not enabled: ctrl:nocaps") {
			t.Fatalf("expected inactive note on stderr, got %q", stderr.String())
		}
	})

	t.Run("toggle_flips_on_and_off", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "caps:swapescape"},
			catalog: sampleCatalog(),
		}
		env, stdout, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "toggle", "compose:ralt"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("toggle on error: %v", err)
		}
		if fk.lastOptions != "caps:swapescape,compose:ralt" {
			t.Fatalf("after toggle on: %q", fk.lastOptions)
		}
		if !strings.Contains(stdout.String(), "enabled: compose:ralt — Right Alt") {
			t.Fatalf("unexpected stdout: %q", stdout.String())
		}

		stdout.Reset()
		cmd = input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "toggle", "compose:ralt"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("toggle off error: %v", err)
		}
		if fk.lastOptions != "caps:swapescape" {
			t.Fatalf("after toggle off: %q", fk.lastOptions)
		}
		if !strings.Contains(stdout.String(), "disabled: compose:ralt — Right Alt") {
			t.Fatalf("unexpected stdout: %q", stdout.String())
		}
	})

	t.Run("set_accepts_multiple_args", func(t *testing.T) {
		fk := &fakeKeyboard{
			state:   domain.KeyboardState{Backend: "fake-kb", Layout: "us", Options: "ctrl:nocaps"},
			catalog: sampleCatalog(),
		}
		env, stdout, _ := newInputEnv(nil, fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "options", "set", "caps:swapescape", "altwin:swap_lalt_lwin"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fk.lastOptions != "caps:swapescape,altwin:swap_lalt_lwin" {
			t.Fatalf("lastOptions = %q", fk.lastOptions)
		}
		if !strings.Contains(stdout.String(), "Swap Esc and Caps Lock") {
			t.Fatalf("expected readable output, got %q", stdout.String())
		}
	})
}

func TestKeyboardRepeatGetAndSet(t *testing.T) {
	newRepeatEnv := func(kb domain.Keyboard, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
		var stdout, stderr bytes.Buffer
		kbReg := registry.New[domain.Keyboard]("keyboard")
		kbReg.Register(registry.Factory[domain.Keyboard]{
			Name: "fake-kb",
			New:  func() (domain.Keyboard, error) { return kb, nil },
		})
		return &cli.Env{
			Config:     config.Default(),
			Stdout:     &stdout,
			Stderr:     &stderr,
			ColorMode:  "never",
			JSONOutput: jsonOut,
			Keyboard:   kbReg,
		}, &stdout, &stderr
	}

	t.Run("get_text_enabled", func(t *testing.T) {
		fk := &fakeRepeatKeyboard{
			fakeKeyboard: &fakeKeyboard{},
			repeat:       domain.KeyboardRepeatState{Backend: "xset", Enabled: true, DelayMs: 150, RateHz: 40},
		}
		env, stdout, _ := newRepeatEnv(fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "repeat", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := strings.TrimSpace(stdout.String()); got != "delay=150ms rate=40Hz" {
			t.Fatalf("stdout = %q, want %q", got, "delay=150ms rate=40Hz")
		}
	})

	t.Run("get_text_disabled", func(t *testing.T) {
		fk := &fakeRepeatKeyboard{
			fakeKeyboard: &fakeKeyboard{},
			repeat:       domain.KeyboardRepeatState{Backend: "xset", Enabled: false, DelayMs: 660, RateHz: 25},
		}
		env, stdout, _ := newRepeatEnv(fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "repeat", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := strings.TrimSpace(stdout.String()); got != "enabled=off delay=660ms rate=25Hz" {
			t.Fatalf("stdout = %q, want %q", got, "enabled=off delay=660ms rate=25Hz")
		}
	})

	t.Run("get_json", func(t *testing.T) {
		fk := &fakeRepeatKeyboard{
			fakeKeyboard: &fakeKeyboard{},
			repeat:       domain.KeyboardRepeatState{Backend: "xset", Enabled: true, DelayMs: 150, RateHz: 40},
		}
		env, stdout, _ := newRepeatEnv(fk, true)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "repeat", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var st domain.KeyboardRepeatState
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if st.Backend != "xset" || !st.Enabled || st.DelayMs != 150 || st.RateHz != 40 {
			t.Fatalf("unexpected repeat state: %+v", st)
		}
	})

	t.Run("set_text_and_json", func(t *testing.T) {
		fk := &fakeRepeatKeyboard{
			fakeKeyboard: &fakeKeyboard{},
			repeat:       domain.KeyboardRepeatState{Backend: "xset", Enabled: true, DelayMs: 150, RateHz: 40},
		}
		env, stdout, _ := newRepeatEnv(fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "repeat", "set", "200", "30"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !fk.repeatSet || fk.lastDelayMs != 200 || fk.lastRateHz != 30 {
			t.Fatalf("SetKeyboardRepeat called=%v delay=%d rate=%d, want (true, 200, 30)", fk.repeatSet, fk.lastDelayMs, fk.lastRateHz)
		}
		if got := strings.TrimSpace(stdout.String()); got != "delay=200ms rate=30Hz" {
			t.Fatalf("stdout = %q, want %q", got, "delay=200ms rate=30Hz")
		}

		env, stdout, _ = newRepeatEnv(fk, true)
		cmd = input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "repeat", "set", "180", "50"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected json error: %v", err)
		}
		var st domain.KeyboardRepeatState
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if st.DelayMs != 180 || st.RateHz != 50 {
			t.Fatalf("unexpected json state: %+v", st)
		}
	})

	t.Run("set_rejects_invalid_args", func(t *testing.T) {
		cases := [][]string{
			{"keyboard", "repeat", "set", "0", "30"},
			{"keyboard", "repeat", "set", "-10", "30"},
			{"keyboard", "repeat", "set", "200", "0"},
			{"keyboard", "repeat", "set", "200", "-5"},
			{"keyboard", "repeat", "set", "abc", "30"},
			{"keyboard", "repeat", "set", "200", "xyz"},
		}
		for _, args := range cases {
			fk := &fakeRepeatKeyboard{fakeKeyboard: &fakeKeyboard{}}
			env, _, _ := newRepeatEnv(fk, false)

			cmd := input.New(env)
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetArgs(args)
			if err := cmd.Execute(); err == nil {
				t.Fatalf("expected error for args %v", args)
			}
			if fk.repeatSet {
				t.Fatalf("SetKeyboardRepeat must not be called for invalid args %v", args)
			}
		}
	})

	t.Run("unsupported_backend", func(t *testing.T) {
		fk := &fakeKeyboard{}
		env, _, _ := newRepeatEnv(fk, false)

		cmd := input.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"keyboard", "repeat", "get"})
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("expected unavailable error, got %v", err)
		}
	})
}
