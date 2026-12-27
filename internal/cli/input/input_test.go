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
	state domain.KeyboardState

	lastLayout  string
	lastVariant string
	lastOptions string
	optionsSet  bool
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
		if got := strings.TrimSpace(stdout.String()); got != "layout=us" {
			t.Fatalf("stdout = %q, want %q", got, "layout=us")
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
