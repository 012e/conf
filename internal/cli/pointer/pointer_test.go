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
	devices []domain.InputDevice
	dev     domain.InputDevice
	val     string

	lastSetQuery string
	lastSetProp  string
	lastSetVal   string
}

func (f *fakePointer) ListDevices() ([]domain.InputDevice, error) {
	return f.devices, nil
}

func (f *fakePointer) GetProperty(_, prop string) (domain.InputDevice, string, string, error) {
	return f.dev, prop, f.val, nil
}

func (f *fakePointer) SetProperty(query, prop, val string) (domain.InputDevice, string, string, error) {
	f.lastSetQuery = query
	f.lastSetProp = prop
	f.lastSetVal = val
	return f.dev, prop, val, nil
}

func (f *fakePointer) ToggleProperty(_, prop string) (domain.InputDevice, string, string, error) {
	return f.dev, prop, f.val, nil
}

type fakePointerWithList struct {
	*fakePointer
	props []domain.PointerProperty
}

func (f *fakePointerWithList) ListProperties(_ string) (domain.InputDevice, []domain.PointerProperty, error) {
	return f.dev, f.props, nil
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

func TestPointerListJSONEmptyIsArray(t *testing.T) {
	fp := &fakePointer{devices: nil}
	env, stdout, _ := newPointerEnv(fp, nil, true)

	cmd := pointer.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("stdout = %q, want %q", got, "[]")
	}
}

func TestPointerOptionSetNegativeArg(t *testing.T) {
	fp := &fakePointer{
		dev: domain.InputDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "pointer"},
	}
	env, stdout, _ := newPointerEnv(fp, nil, false)

	cmd := pointer.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"option", "set", "touchpad", "Tapping Enabled", "-1"})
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

func TestPointerOptionListTextJSONFilterAndUnsupported(t *testing.T) {
	dev := domain.InputDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "pointer"}
	props := []domain.PointerProperty{
		{ID: "181", Name: "Device Enabled", Value: "1"},
		{ID: "342", Name: "libinput Tapping Enabled", Value: "0"},
	}
	fp := &fakePointerWithList{
		fakePointer: &fakePointer{dev: dev, devices: []domain.InputDevice{dev}},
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
		Device  domain.InputDevice       `json:"device"`
		Options []domain.PointerProperty `json:"options"`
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
	env, _, _ = newPointerEnv(&fakePointer{dev: dev}, nil, false)
	cmd = pointer.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"option", "list", "touchpad"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "does not support listing options") {
		t.Fatalf("expected unsupported error, got: %v", err)
	}
}

func TestPointerOptionCompletions(t *testing.T) {
	dev := domain.InputDevice{ID: "9", Name: "ELAN Touchpad", Role: "slave", Kind: "pointer"}
	fp := &fakePointerWithList{
		fakePointer: &fakePointer{dev: dev, devices: []domain.InputDevice{dev}},
		props: []domain.PointerProperty{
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
