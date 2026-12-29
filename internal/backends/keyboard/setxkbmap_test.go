package keyboard_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"conf/internal/backends/keyboard"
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

func TestParseSetxkbmap(t *testing.T) {
	t.Parallel()
	sample := `rules:      evdev
model:      pc105
layout:     us
options:    caps:swapescape, altwin:swap_lalt_lwin, caps:swapescape
`
	st := keyboard.ParseSetxkbmap(sample)
	if st.Layout != "us" || st.Options != "caps:swapescape,altwin:swap_lalt_lwin" {
		t.Fatalf("unexpected keyboard state: %+v", st)
	}
}

func TestSetxkbmapFactoryWithEnvProbe(t *testing.T) {
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
	var calls []string
	rawOptions := "ctrl:nocaps"
	r := &fakeRunner{
		// Leave bins empty to verify methods do not perform redundant LookPath checks.
		runFn: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "xkbcomp" {
				return "", errors.New("xkbcomp unavailable")
			}
			if len(args) == 1 && args[0] == "-query" {
				return "rules: evdev\nmodel: pc105\nlayout: us\nvariant: intl\noptions: " + rawOptions + "\n", nil
			}
			return "", nil
		},
	}
	f := keyboard.SetxkbmapFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"}))
	kb, err := f.New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	st, err := kb.SetLayout("us", "intl")
	if err != nil {
		t.Fatalf("SetLayout(): %v", err)
	}
	if st.Backend != "setxkbmap" || st.Layout != "us" || st.Variant != "intl" {
		t.Fatalf("unexpected state: %+v", st)
	}
	optsIface := kb.(domain.KeyboardOptions)
	opts, err := optsIface.SetKeyboardOptions([]string{"ctrl:nocaps", "compose:ralt"})
	if err != nil {
		t.Fatalf("SetKeyboardOptions(): %v", err)
	}
	if !reflect.DeepEqual(opts, []string{"ctrl:nocaps"}) {
		t.Fatalf("unexpected options: %+v", opts)
	}
	_, err = optsIface.SetKeyboardOptions(nil)
	if err != nil {
		t.Fatalf("SetKeyboardOptions(nil): %v", err)
	}

	// CapsLock get/set preserves unrelated options.
	caps := kb.(domain.KeyboardCapsLock)
	rawOptions = "compose:ralt,ctrl:nocaps"
	gotCaps, err := caps.GetCapsLock()
	if err != nil || gotCaps.Mode != domain.CapsLockCtrl {
		t.Fatalf("GetCapsLock() = (%+v, %v), want ctrl", gotCaps, err)
	}
	_, err = caps.SetCapsLock(domain.CapsLockSwapEscape)
	if err != nil {
		t.Fatalf("SetCapsLock(swap-escape): %v", err)
	}
	_, err = caps.SetCapsLock(domain.CapsLockDefault)
	if err != nil {
		t.Fatalf("SetCapsLock(default): %v", err)
	}

	var setCalls []string
	for _, c := range calls {
		if strings.HasPrefix(c, "setxkbmap ") && c != "setxkbmap -query" {
			setCalls = append(setCalls, c)
		}
	}
	want := []string{
		"setxkbmap -layout us -variant intl -option  -option ctrl:nocaps",
		"setxkbmap -option  -option ctrl:nocaps -option compose:ralt",
		"setxkbmap -option ",
		"setxkbmap -option  -option compose:ralt -option caps:swapescape",
		"setxkbmap -option  -option compose:ralt",
	}
	if !reflect.DeepEqual(setCalls, want) {
		t.Fatalf("set calls = %#v, want %#v", setCalls, want)
	}
}

func TestParseOptionCatalogXML(t *testing.T) {
	t.Parallel()
	xmlData := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<xkbConfigRegistry version="1.1">
  <optionList>
    <group allowMultipleSelection="false">
      <configItem>
        <name>caps</name>
        <description>Caps Lock behavior</description>
      </configItem>
      <option>
        <configItem>
          <name>caps:swapescape</name>
          <description>Swap Esc and Caps Lock</description>
        </configItem>
      </option>
    </group>
    <group allowMultipleSelection="true">
      <configItem>
        <name>Compose key</name>
        <description>Position of Compose key</description>
      </configItem>
      <option>
        <configItem>
          <name>compose:ralt</name>
          <description>Right Alt</description>
        </configItem>
      </option>
    </group>
  </optionList>
</xkbConfigRegistry>`)

	opts, err := keyboard.ParseOptionCatalogXML(xmlData)
	if err != nil {
		t.Fatalf("ParseOptionCatalogXML: %v", err)
	}
	if len(opts) != 2 {
		t.Fatalf("got %d options, want 2: %+v", len(opts), opts)
	}
	if opts[0].Name != "caps:swapescape" || opts[0].Group != "caps" || opts[0].Category != "Caps Lock behavior" || !opts[0].Exclusive {
		t.Fatalf("unexpected opts[0]: %+v", opts[0])
	}
	if opts[1].Name != "compose:ralt" || opts[1].Group != "Compose key" || opts[1].Category != "Position of Compose key" || opts[1].Exclusive {
		t.Fatalf("unexpected opts[1]: %+v", opts[1])
	}
}

func TestParseOptionCatalogLST(t *testing.T) {
	t.Parallel()
	lst := `! layout
  us  English (US)

! option
  caps                 Caps Lock behavior
  caps:swapescape      Swap Esc and Caps Lock
  ctrl                 Ctrl position
  ctrl:nocaps          Caps Lock as Ctrl

! variant
  intl us: English (US, intl.)
`
	opts := keyboard.ParseOptionCatalogLST(lst)
	if len(opts) != 2 {
		t.Fatalf("got %d options, want 2: %+v", len(opts), opts)
	}
	if opts[0].Name != "caps:swapescape" || opts[0].Category != "Caps Lock behavior" || opts[0].Description != "Swap Esc and Caps Lock" {
		t.Fatalf("unexpected opts[0]: %+v", opts[0])
	}
	if opts[1].Name != "ctrl:nocaps" || opts[1].Category != "Ctrl position" {
		t.Fatalf("unexpected opts[1]: %+v", opts[1])
	}
}

func TestParseOptionRulesAndActiveSymbols(t *testing.T) {
	t.Parallel()
	rules := `! option                         = symbols
  // deprecated alias appears first
  grp:shift_caps_switch          = +group(caps_select)
  grp:caps_select                = +group(caps_select)
  ctrl:swapcaps_and_switch_layout = +ctrl(swapcaps)+group(lctrl_toggle)
  altwin:swap_lalt_lwin          = +altwin(swap_lalt_lwin)
  caps:swapescape                = +capslock(swapescape)
! option                         = compat
  caps:shiftlock                 = +caps(shiftlock)
! model
  pc105 = evdev
`
	preferred := map[string]bool{
		"grp:caps_select":                true,
		"ctrl:swapcaps_and_switch_layout": true,
		"altwin:swap_lalt_lwin":          true,
		"caps:swapescape":                true,
	}
	symMap := keyboard.ParseOptionRules(rules, preferred)
	if got := symMap["group(caps_select)"]; got != "grp:caps_select" {
		t.Fatalf("group(caps_select) = %q, want grp:caps_select", got)
	}

	xkbOut := `xkb_keymap {
	xkb_symbols "pc+us+inet(evdev)+altwin(swap_lalt_lwin)+capslock(swapescape)+ctrl(swapcaps)+group(lctrl_toggle)+group(caps_select)" {
	};
};`
	active := keyboard.ParseActiveSymbols(xkbOut, symMap)
	want := []string{
		"altwin:swap_lalt_lwin",
		"caps:swapescape",
		"ctrl:swapcaps_and_switch_layout",
		"grp:caps_select",
	}
	if !reflect.DeepEqual(active, want) {
		t.Fatalf("ParseActiveSymbols = %#v, want %#v", active, want)
	}
}

func TestLoadOptionCatalogAndSymbolMapFallback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lst := `! option
  caps                 Caps Lock behavior
  caps:swapescape      Swap Esc and Caps Lock
`
	rules := `! option
  caps:swapescape = +capslock(swapescape)
`
	if err := os.WriteFile(filepath.Join(dir, "evdev.lst"), []byte(lst), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "evdev"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := keyboard.LoadOptionCatalog(dir, "missing")
	if err != nil {
		t.Fatalf("LoadOptionCatalog: %v", err)
	}
	if len(catalog) != 1 || catalog[0].Name != "caps:swapescape" {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}
	symMap, err := keyboard.LoadSymbolMap(dir, "missing", catalog)
	if err != nil {
		t.Fatalf("LoadSymbolMap: %v", err)
	}
	if symMap["capslock(swapescape)"] != "caps:swapescape" {
		t.Fatalf("unexpected symMap: %+v", symMap)
	}
}

func TestParseXsetRepeat(t *testing.T) {
	t.Parallel()
	sample := `Keyboard Control:
  auto repeat:  on    key click percent:  0    LED mask:  00000002
  XKB indicators:
    00: Caps Lock:   off    01: Num Lock:    on     02: Scroll Lock: off
  auto repeat delay:  150    repeat rate:  40
`
	st, err := keyboard.ParseXsetRepeat(sample)
	if err != nil {
		t.Fatalf("ParseXsetRepeat: %v", err)
	}
	if !st.Enabled || st.DelayMs != 150 || st.RateHz != 40 {
		t.Fatalf("unexpected repeat state: %+v", st)
	}

	offSample := `Keyboard Control:
  auto repeat:  off    key click percent:  0    LED mask:  00000000
  auto repeat delay:  660    repeat rate:  25
`
	st, err = keyboard.ParseXsetRepeat(offSample)
	if err != nil {
		t.Fatalf("ParseXsetRepeat(off): %v", err)
	}
	if st.Enabled || st.DelayMs != 660 || st.RateHz != 25 {
		t.Fatalf("unexpected off repeat state: %+v", st)
	}

	if _, err := keyboard.ParseXsetRepeat("Keyboard Control:\n  no repeat info here\n"); err == nil {
		t.Fatal("expected error when auto repeat delay/rate line is missing")
	}
}

func TestSetxkbmapRepeatOperations(t *testing.T) {
	t.Parallel()
	delay, rate := "150", "40"
	enabled := "on"
	var calls []string
	r := &fakeRunner{
		runFn: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "xset" && len(args) == 4 && args[0] == "r" && args[1] == "rate" {
				delay, rate = args[2], args[3]
				return "", nil
			}
			if name == "xset" && len(args) == 2 && args[0] == "r" && (args[1] == "on" || args[1] == "off") {
				enabled = args[1]
				return "", nil
			}
			if name == "xset" && len(args) == 1 && args[0] == "q" {
				return "  auto repeat:  " + enabled + "    key click percent:  0    LED mask:  00000002\n  auto repeat delay:  " + delay + "    repeat rate:  " + rate + "\n", nil
			}
			return "", errors.New("unexpected command")
		},
	}
	f := keyboard.SetxkbmapFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"}))
	kb, err := f.New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	rep, ok := kb.(domain.KeyboardRepeat)
	if !ok {
		t.Fatalf("setxkbmap backend does not implement domain.KeyboardRepeat")
	}
	st, err := rep.GetKeyboardRepeat()
	if err != nil {
		t.Fatalf("GetKeyboardRepeat(): %v", err)
	}
	if st.Backend != "xset" || !st.Enabled || st.DelayMs != 150 || st.RateHz != 40 {
		t.Fatalf("unexpected initial repeat state: %+v", st)
	}
	st, err = rep.SetKeyboardRepeat(200, 30)
	if err != nil {
		t.Fatalf("SetKeyboardRepeat(): %v", err)
	}
	if st.Backend != "xset" || !st.Enabled || st.DelayMs != 200 || st.RateHz != 30 {
		t.Fatalf("unexpected updated repeat state: %+v", st)
	}
	st, err = rep.SetKeyboardRepeatEnabled(domain.SwitchOff)
	if err != nil || st.Enabled {
		t.Fatalf("SetKeyboardRepeatEnabled(off) = (%+v, %v)", st, err)
	}
	st, err = rep.SetKeyboardRepeatEnabled(domain.SwitchToggle)
	if err != nil || !st.Enabled {
		t.Fatalf("SetKeyboardRepeatEnabled(toggle) = (%+v, %v)", st, err)
	}
	if _, err := rep.SetKeyboardRepeat(0, 30); err == nil {
		t.Fatal("expected error for non-positive delay")
	}
	if _, err := rep.SetKeyboardRepeat(200, -5); err == nil {
		t.Fatal("expected error for non-positive rate")
	}
	wantCalls := []string{
		"xset q",
		"xset r rate 200 30",
		"xset q",
		"xset r off",
		"xset q",
		"xset q",
		"xset r on",
		"xset q",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestParseLayoutCatalogXML(t *testing.T) {
	t.Parallel()
	xmlData := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<xkbConfigRegistry version="1.1">
  <layoutList>
    <layout>
      <configItem>
        <name>us</name>
        <description>English (US)</description>
      </configItem>
      <variantList>
        <variant>
          <configItem>
            <name>intl</name>
            <description>English (US, intl., with dead keys)</description>
          </configItem>
        </variant>
        <variant>
          <configItem>
            <name>colemak</name>
            <description>English (Colemak)</description>
          </configItem>
        </variant>
      </variantList>
    </layout>
    <layout>
      <configItem>
        <name>de</name>
        <description>German</description>
      </configItem>
    </layout>
  </layoutList>
</xkbConfigRegistry>`)

	layouts, err := keyboard.ParseLayoutCatalogXML(xmlData)
	if err != nil {
		t.Fatalf("ParseLayoutCatalogXML: %v", err)
	}
	if len(layouts) != 2 {
		t.Fatalf("got %d layouts, want 2: %+v", len(layouts), layouts)
	}
	if layouts[0].Name != "us" || layouts[0].Description != "English (US)" || len(layouts[0].Variants) != 2 {
		t.Fatalf("unexpected layouts[0]: %+v", layouts[0])
	}
	if layouts[0].Variants[1].Name != "colemak" || layouts[0].Variants[1].Description != "English (Colemak)" {
		t.Fatalf("unexpected colemak variant: %+v", layouts[0].Variants[1])
	}
	if layouts[1].Name != "de" || len(layouts[1].Variants) != 0 {
		t.Fatalf("unexpected layouts[1]: %+v", layouts[1])
	}
}

func TestParseLayoutCatalogLSTAndLoadFallback(t *testing.T) {
	t.Parallel()
	lst := `! layout
  us              English (US)
  de              German

! variant
  intl            us: English (US, intl., with dead keys)
  nodeadkeys      de: German (no dead keys)
  orphan          zz: Ignored orphan layout

! option
  caps            Caps Lock behavior
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "evdev.lst"), []byte(lst), 0o600); err != nil {
		t.Fatal(err)
	}

	layouts, err := keyboard.LoadLayoutCatalog(dir, "missing")
	if err != nil {
		t.Fatalf("LoadLayoutCatalog: %v", err)
	}
	if len(layouts) != 2 {
		t.Fatalf("got %d layouts, want 2: %+v", len(layouts), layouts)
	}
	if layouts[0].Name != "us" || len(layouts[0].Variants) != 1 || layouts[0].Variants[0].Name != "intl" {
		t.Fatalf("unexpected layouts[0]: %+v", layouts[0])
	}
	if layouts[1].Name != "de" || len(layouts[1].Variants) != 1 || layouts[1].Variants[0].Name != "nodeadkeys" {
		t.Fatalf("unexpected layouts[1]: %+v", layouts[1])
	}
}

func TestSetxkbmapListKeyboardLayoutsActiveMarking(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/usr/share/X11/xkb/rules/evdev.xml"); err != nil {
		if _, err2 := os.Stat("/usr/share/X11/xkb/rules/evdev.lst"); err2 != nil {
			t.Skip("system XKB rules catalog not installed")
		}
	}
	r := &fakeRunner{
		runFn: func(name string, args ...string) (string, error) {
			if name == "xkbcomp" {
				return "", errors.New("xkbcomp unavailable")
			}
			if name == "setxkbmap" && len(args) == 1 && args[0] == "-query" {
				return "rules: evdev\nmodel: pc105\nlayout: us,de\nvariant: intl,\n", nil
			}
			return "", errors.New("unexpected command")
		},
	}
	kb, err := keyboard.SetxkbmapFactoryWithEnv(r, envMap(map[string]string{"DISPLAY": ":0"})).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	cat, ok := kb.(domain.KeyboardLayoutCatalog)
	if !ok {
		t.Fatal("setxkbmap backend does not implement domain.KeyboardLayoutCatalog")
	}
	layouts, err := cat.ListKeyboardLayouts()
	if err != nil {
		t.Fatalf("ListKeyboardLayouts(): %v", err)
	}
	var sawUS, sawUSIntl, sawDE bool
	for _, l := range layouts {
		if l.Name == "us" && l.Active {
			sawUS = true
			for _, v := range l.Variants {
				if v.Name == "intl" && v.Active {
					sawUSIntl = true
				}
			}
		}
		if l.Name == "de" && l.Active {
			sawDE = true
		}
	}
	if !sawUS || !sawUSIntl || !sawDE {
		t.Fatalf("expected us (intl) and de active: sawUS=%v sawUSIntl=%v sawDE=%v", sawUS, sawUSIntl, sawDE)
	}
}
