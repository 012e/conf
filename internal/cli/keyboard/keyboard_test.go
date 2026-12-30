package keyboard_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/keyboard"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeKeyboardBase struct {
	layout  domain.KeyboardLayoutState
	layouts []domain.KeyboardLayout

	lastLayout  string
	lastVariant string
}

func (f *fakeKeyboardBase) GetLayout() (domain.KeyboardLayoutState, error) {
	return f.layout, nil
}

func (f *fakeKeyboardBase) SetLayout(layout, variant string) (domain.KeyboardLayoutState, error) {
	f.lastLayout = layout
	f.lastVariant = variant
	f.layout.Layout = layout
	f.layout.Variant = variant
	return f.layout, nil
}

func (f *fakeKeyboardBase) ListKeyboardLayouts() ([]domain.KeyboardLayout, error) {
	return f.layouts, nil
}

type fakeKeyboard struct {
	*fakeKeyboardBase
	options    []string
	catalog    []domain.KeyboardOption
	optionsSet bool
	lastOpts   []string

	caps     domain.CapsLockMode
	capsSet  bool
	lastCaps domain.CapsLockMode

	repeat      domain.KeyboardRepeatState
	lastDelayMs int
	lastRateHz  int
	repeatSet   bool
}

func (f *fakeKeyboard) GetKeyboardOptions() ([]string, error) {
	out := make([]string, len(f.options))
	copy(out, f.options)
	return out, nil
}

func (f *fakeKeyboard) SetKeyboardOptions(opts []string) ([]string, error) {
	f.optionsSet = true
	f.lastOpts = append([]string(nil), opts...)
	f.options = append([]string(nil), opts...)
	return f.GetKeyboardOptions()
}

func (f *fakeKeyboard) ListKeyboardOptions() ([]domain.KeyboardOption, error) {
	active := map[string]bool{}
	for _, opt := range f.options {
		active[opt] = true
	}
	out := make([]domain.KeyboardOption, len(f.catalog))
	for i, opt := range f.catalog {
		opt.Active = active[opt.Name]
		out[i] = opt
	}
	return out, nil
}

func (f *fakeKeyboard) GetCapsLock() (domain.KeyboardCapsLockState, error) {
	return domain.KeyboardCapsLockState{Backend: "fake-kb", Mode: f.caps}, nil
}

func (f *fakeKeyboard) SetCapsLock(mode domain.CapsLockMode) (domain.KeyboardCapsLockState, error) {
	f.capsSet = true
	f.lastCaps = mode
	f.caps = mode
	return domain.KeyboardCapsLockState{Backend: "fake-kb", Mode: mode}, nil
}

func (f *fakeKeyboard) GetKeyboardRepeat() (domain.KeyboardRepeatState, error) {
	return f.repeat, nil
}

func (f *fakeKeyboard) SetKeyboardRepeat(delayMs, rateHz int) (domain.KeyboardRepeatState, error) {
	f.repeatSet = true
	f.lastDelayMs = delayMs
	f.lastRateHz = rateHz
	f.repeat.DelayMs = delayMs
	f.repeat.RateHz = rateHz
	return f.repeat, nil
}

func (f *fakeKeyboard) SetKeyboardRepeatEnabled(mode domain.SwitchMode) (domain.KeyboardRepeatState, error) {
	switch mode {
	case domain.SwitchOn:
		f.repeat.Enabled = true
	case domain.SwitchOff:
		f.repeat.Enabled = false
	case domain.SwitchToggle:
		f.repeat.Enabled = !f.repeat.Enabled
	}
	return f.repeat, nil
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

func sampleLayouts() []domain.KeyboardLayout {
	return []domain.KeyboardLayout{
		{
			Name:        "us",
			Description: "English (US)",
			Active:      true,
			Variants: []domain.KeyboardVariant{
				{Name: "intl", Description: "English (US, intl.)", Active: true},
				{Name: "colemak", Description: "English (Colemak)"},
			},
		},
		{
			Name:        "de",
			Description: "German",
			Variants: []domain.KeyboardVariant{
				{Name: "nodeadkeys", Description: "German (no dead keys)"},
			},
		},
	}
}

func newKBEnv(fk domain.Keyboard, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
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
		Keyboard:   kbReg,
	}, &stdout, &stderr
}

func TestKeyboardLayoutListAndCompletions(t *testing.T) {
	t.Parallel()
	fk := &fakeKeyboardBase{
		layout:  domain.KeyboardLayoutState{Backend: "fake-kb", Layout: "us", Variant: "intl"},
		layouts: sampleLayouts(),
	}

	// Default table output includes VARIANTS when layouts have variants.
	env, stdout, _ := newKBEnv(fk, false)
	cmd := keyboard.New(env)
	cmd.SetArgs([]string{"layout", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout list failed: %v", err)
	}
	for _, want := range []string{"STATUS", "LAYOUT", "DESCRIPTION", "VARIANTS", "active", "us", "English (US)", "de", "German"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("layout list output missing %q:\n%s", want, stdout.String())
		}
	}

	// Table omits VARIANTS when no layout has variants (e.g. macOS/Windows backends).
	fkNoVar := &fakeKeyboardBase{
		layouts: []domain.KeyboardLayout{{Name: "us", Description: "U.S.", Active: true}},
	}
	env, stdout, _ = newKBEnv(fkNoVar, false)
	cmd = keyboard.New(env)
	cmd.SetArgs([]string{"layout", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout list no variants failed: %v", err)
	}
	if strings.Contains(stdout.String(), "VARIANTS") {
		t.Errorf("expected VARIANTS column omitted:\n%s", stdout.String())
	}

	// --layout filter shows variants.
	env, stdout, _ = newKBEnv(fk, false)
	cmd = keyboard.New(env)
	cmd.SetArgs([]string{"layout", "list", "--layout", "us"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout list --layout us failed: %v", err)
	}
	for _, want := range []string{"VARIANT", "intl", "colemak"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("layout list --layout us output missing %q:\n%s", want, stdout.String())
		}
	}

	// Query matching only a variant returns that layout with the matching variant in JSON.
	env, stdout, _ = newKBEnv(fk, true)
	cmd = keyboard.New(env)
	cmd.SetArgs([]string{"layout", "list", "colemak"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout list colemak failed: %v", err)
	}
	var got []domain.KeyboardLayout
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("decode layout list json: %v", err)
	}
	if len(got) != 1 || got[0].Name != "us" || len(got[0].Variants) != 1 || got[0].Variants[0].Name != "colemak" {
		t.Fatalf("unexpected variant query result: %+v", got)
	}

	// Empty result returns [] in JSON.
	env, stdout, _ = newKBEnv(fk, true)
	cmd = keyboard.New(env)
	cmd.SetArgs([]string{"layout", "list", "zzznomatch"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout list empty json failed: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != "[]" {
		t.Fatalf("expected [], got %q", stdout.String())
	}

	// Shell completions for layout set.
	env, stdout, _ = newKBEnv(fk, false)
	cmd = keyboard.New(env)
	cmd.SetOut(stdout)
	cmd.SetArgs([]string{"__complete", "layout", "set", ""})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("__complete layout set failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "us\t") || !strings.Contains(stdout.String(), "de\t") {
		t.Errorf("unexpected layout completions: %q", stdout.String())
	}

	stdout.Reset()
	cmd = keyboard.New(env)
	cmd.SetOut(stdout)
	cmd.SetArgs([]string{"__complete", "layout", "set", "us", ""})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("__complete layout set us failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "intl\t") || !strings.Contains(stdout.String(), "colemak\t") {
		t.Errorf("unexpected variant completions: %q", stdout.String())
	}
}

func TestKeyboardLayoutGetAndSet(t *testing.T) {
	t.Parallel()
	fk := &fakeKeyboardBase{
		layout: domain.KeyboardLayoutState{Backend: "fake-kb", Layout: "us", Variant: "intl"},
	}

	env, stdout, _ := newKBEnv(fk, false)
	cmd := keyboard.New(env)
	cmd.SetArgs([]string{"layout", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout get: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "layout=us variant=intl" {
		t.Fatalf("stdout = %q, want %q", got, "layout=us variant=intl")
	}

	env, stdout, _ = newKBEnv(fk, true)
	cmd = keyboard.New(env)
	cmd.SetArgs([]string{"layout", "set", "fr", "oss"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("layout set: %v", err)
	}
	raw := stdout.String()
	if strings.Contains(raw, `"rules"`) || strings.Contains(raw, `"model"`) || strings.Contains(raw, `"options"`) {
		t.Fatalf("layout JSON should not include XKB-specific fields: %s", raw)
	}
	var st domain.KeyboardLayoutState
	if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if st.Layout != "fr" || st.Variant != "oss" {
		t.Fatalf("unexpected state: %+v", st)
	}
}

func TestKeyboardRepeatCommands(t *testing.T) {
	t.Parallel()
	newFK := func() *fakeKeyboard {
		return &fakeKeyboard{
			fakeKeyboardBase: &fakeKeyboardBase{},
			repeat:           domain.KeyboardRepeatState{Backend: "xset", Enabled: true, DelayMs: 150, RateHz: 40},
		}
	}

	t.Run("get_on_off_toggle", func(t *testing.T) {
		t.Parallel()
		fk := newFK()
		env, stdout, _ := newKBEnv(fk, false)
		cmd := keyboard.New(env)
		cmd.SetArgs([]string{"repeat", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("repeat get: %v", err)
		}
		if got := strings.TrimSpace(stdout.String()); got != "delay=150ms rate=40Hz" {
			t.Fatalf("stdout = %q", got)
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"repeat", "off"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("repeat off: %v", err)
		}
		if fk.repeat.Enabled || !strings.Contains(stdout.String(), "enabled=off") {
			t.Fatalf("repeat off = enabled=%v out=%q", fk.repeat.Enabled, stdout.String())
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"repeat", "toggle"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("repeat toggle: %v", err)
		}
		if !fk.repeat.Enabled {
			t.Fatalf("repeat toggle expected enabled=true")
		}
	})

	t.Run("set_positional_and_flags_and_units", func(t *testing.T) {
		t.Parallel()
		fk := newFK()
		env, stdout, _ := newKBEnv(fk, false)

		cmd := keyboard.New(env)
		cmd.SetArgs([]string{"repeat", "set", "200ms", "30Hz"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("repeat set units: %v", err)
		}
		if fk.lastDelayMs != 200 || fk.lastRateHz != 30 {
			t.Fatalf("got delay=%d rate=%d, want 200/30", fk.lastDelayMs, fk.lastRateHz)
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"repeat", "set", "--delay", "250"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("repeat set --delay: %v", err)
		}
		if fk.lastDelayMs != 250 || fk.lastRateHz != 30 {
			t.Fatalf("got delay=%d rate=%d, want 250/30", fk.lastDelayMs, fk.lastRateHz)
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"repeat", "set", "--rate", "45Hz"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("repeat set --rate: %v", err)
		}
		if fk.lastDelayMs != 250 || fk.lastRateHz != 45 {
			t.Fatalf("got delay=%d rate=%d, want 250/45", fk.lastDelayMs, fk.lastRateHz)
		}
	})

	t.Run("set_rejects_invalid_args", func(t *testing.T) {
		t.Parallel()
		cases := [][]string{
			{"repeat", "set"},
			{"repeat", "set", "200"},
			{"repeat", "set", "200", "30", "--delay", "100"},
			{"repeat", "set", "0", "30"},
			{"repeat", "set", "-10", "30"},
			{"repeat", "set", "200", "0"},
			{"repeat", "set", "200", "-5"},
			{"repeat", "set", "abc", "30"},
			{"repeat", "set", "200", "xyz"},
		}
		for _, args := range cases {
			fk := newFK()
			env, _, _ := newKBEnv(fk, false)
			cmd := keyboard.New(env)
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
		t.Parallel()
		env, _, _ := newKBEnv(&fakeKeyboardBase{}, false)
		cmd := keyboard.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"repeat", "get"})
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("expected unavailable error, got %v", err)
		}
	})
}

func TestKeyboardCapsLockCommands(t *testing.T) {
	t.Parallel()
	fk := &fakeKeyboard{fakeKeyboardBase: &fakeKeyboardBase{}, caps: domain.CapsLockDefault}
	env, stdout, _ := newKBEnv(fk, false)

	cmd := keyboard.New(env)
	cmd.SetArgs([]string{"capslock", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("capslock get: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != "capslock=default" {
		t.Fatalf("stdout = %q", stdout.String())
	}

	env, stdout, _ = newKBEnv(fk, true)
	cmd = keyboard.New(env)
	cmd.SetArgs([]string{"capslock", "set", "esc"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("capslock set esc: %v", err)
	}
	var st domain.KeyboardCapsLockState
	if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if st.Mode != domain.CapsLockEscape || fk.lastCaps != domain.CapsLockEscape {
		t.Fatalf("unexpected capslock state: %+v", st)
	}

	// Completion lists canonical modes.
	env, stdout, _ = newKBEnv(fk, false)
	cmd = keyboard.New(env)
	cmd.SetOut(stdout)
	cmd.SetArgs([]string{"__complete", "capslock", "set", ""})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("__complete capslock set: %v", err)
	}
	for _, want := range []string{"default", "escape", "swap-escape", "ctrl", "swap-ctrl", "disabled"} {
		if !strings.Contains(stdout.String(), want+"\t") {
			t.Errorf("capslock completion missing %q:\n%s", want, stdout.String())
		}
	}

	// Unsupported backend returns clear error.
	env, _, _ = newKBEnv(&fakeKeyboardBase{}, false)
	cmd = keyboard.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"capslock", "get"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected unavailable error, got %v", err)
	}
}

func TestKeyboardOptionCommandsAndUnsupported(t *testing.T) {
	t.Parallel()
	t.Run("list_clear_json", func(t *testing.T) {
		t.Parallel()
		fk := &fakeKeyboard{
			fakeKeyboardBase: &fakeKeyboardBase{},
			options:          []string{"ctrl:nocaps"},
			catalog:          sampleCatalog(),
		}
		env, stdout, _ := newKBEnv(fk, true)

		cmd := keyboard.New(env)
		cmd.SetArgs([]string{"option", "list"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("option list: %v", err)
		}
		var st domain.KeyboardOptionsState
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("decode json: %v", err)
		}
		if !reflect.DeepEqual(st.Options, []string{"ctrl:nocaps"}) || len(st.Items) != 1 {
			t.Fatalf("unexpected option list state: %+v", st)
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"option", "clear"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("option clear: %v", err)
		}
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("decode clear json: %v", err)
		}
		if st.Options == nil || len(st.Options) != 0 || st.Items == nil || len(st.Items) != 0 {
			t.Fatalf("expected empty non-nil arrays after clear: %+v", st)
		}
	})

	t.Run("add_replace_remove_toggle_set", func(t *testing.T) {
		t.Parallel()
		fk := &fakeKeyboard{
			fakeKeyboardBase: &fakeKeyboardBase{},
			options:          []string{"caps:escape", "compose:ralt"},
			catalog:          sampleCatalog(),
		}
		env, stdout, stderr := newKBEnv(fk, false)

		cmd := keyboard.New(env)
		cmd.SetArgs([]string{"option", "add", "caps:swapescape", "ctrl:nocaps"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("option add: %v", err)
		}
		if !reflect.DeepEqual(fk.lastOpts, []string{"compose:ralt", "caps:swapescape", "ctrl:nocaps"}) {
			t.Fatalf("lastOpts = %v", fk.lastOpts)
		}
		if !strings.Contains(stderr.String(), "replaced caps:escape with caps:swapescape") {
			t.Fatalf("expected replacement note on stderr, got %q", stderr.String())
		}

		stdout.Reset()
		stderr.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"option", "rm", "caps:swapescape", "altwin:swap_lalt_lwin"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("option rm: %v", err)
		}
		if !reflect.DeepEqual(fk.lastOpts, []string{"compose:ralt", "ctrl:nocaps"}) {
			t.Fatalf("after rm lastOpts = %v", fk.lastOpts)
		}
		if !strings.Contains(stderr.String(), "option not enabled: altwin:swap_lalt_lwin") {
			t.Fatalf("expected inactive note, got %q", stderr.String())
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"option", "toggle", "compose:ralt"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("option toggle off: %v", err)
		}
		if !reflect.DeepEqual(fk.lastOpts, []string{"ctrl:nocaps"}) {
			t.Fatalf("after toggle off lastOpts = %v", fk.lastOpts)
		}

		stdout.Reset()
		cmd = keyboard.New(env)
		cmd.SetArgs([]string{"option", "set", "caps:swapescape", "altwin:swap_lalt_lwin"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("option set: %v", err)
		}
		if !reflect.DeepEqual(fk.lastOpts, []string{"caps:swapescape", "altwin:swap_lalt_lwin"}) {
			t.Fatalf("after set lastOpts = %v", fk.lastOpts)
		}
	})

	t.Run("unsupported_backend", func(t *testing.T) {
		t.Parallel()
		env, _, _ := newKBEnv(&fakeKeyboardBase{}, false)
		cmd := keyboard.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"option", "list"})
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "does not support low-level options") {
			t.Fatalf("expected unsupported error, got %v", err)
		}
	})
}
