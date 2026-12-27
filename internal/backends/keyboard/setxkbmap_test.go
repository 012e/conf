package keyboard_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/keyboard"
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

func TestParseSetxkbmap(t *testing.T) {
	sample := `rules:      evdev
model:      pc105
layout:     us
options:    caps:swapescape
`
	st := keyboard.ParseSetxkbmap(sample)
	if st.Layout != "us" || st.Options != "caps:swapescape" {
		t.Fatalf("unexpected keyboard state: %+v", st)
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
			f := keyboard.SetxkbmapFactoryWithEnv(&fakeRunner{bins: tc.bins}, envMap(tc.env))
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
		// Leave bins empty to verify methods do not perform redundant LookPath checks.
		runFn: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if len(args) == 1 && args[0] == "-query" {
				return "rules: evdev\nmodel: pc105\nlayout: us\nvariant: intl\noptions: ctrl:nocaps\n", nil
			}
			return "", nil
		},
	}
	f := keyboard.SetxkbmapFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"}))
	kb, err := f.New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	st, err := kb.SetKeyboardLayout("us", "intl")
	if err != nil {
		t.Fatalf("SetKeyboardLayout(): %v", err)
	}
	if st.Backend != "setxkbmap" || st.Layout != "us" || st.Variant != "intl" || st.Rules != "evdev" || st.Model != "pc105" {
		t.Fatalf("unexpected state: %+v", st)
	}
	st, err = kb.SetKeyboardOptions("ctrl:nocaps")
	if err != nil {
		t.Fatalf("SetKeyboardOptions(): %v", err)
	}
	if st.Backend != "setxkbmap" || st.Options != "ctrl:nocaps" {
		t.Fatalf("unexpected options: %+v", st)
	}
	_, err = kb.SetKeyboardOptions("")
	if err != nil {
		t.Fatalf("SetKeyboardOptions(\"\"): %v", err)
	}
	if len(calls) != 6 || calls[0] != "setxkbmap -layout us -variant intl" || calls[2] != "setxkbmap -option  -option ctrl:nocaps" || calls[4] != "setxkbmap -option " {
		t.Fatalf("unexpected calls: %v", calls)
	}
}
