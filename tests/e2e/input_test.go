//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestInputPointerListAndProps(t *testing.T) {
	requireEnv(t, "DISPLAY")
	requireTool(t, "xinput")
	_, env := isolatedConfigOpts(t)

	res := mustRunConf(t, []string{"--json", "pointer", "list"}, env...)
	devs := mustJSON[[]domain.InputDevice](t, res.Stdout)
	if len(devs) == 0 {
		t.Fatal("expected at least one input device from xinput list")
	}

	text := mustRunConf(t, []string{"pointer", "list"}, env...)
	if !strings.Contains(text.Stdout, "DEVICE") || !strings.Contains(text.Stdout, devs[0].Name) {
		t.Errorf("unexpected pointer list text:\n%s", text.Stdout)
	}

	// Find a non-XTEST slave pointer device with writable "Device Enabled" option (Xvfb exposes "Xvfb mouse").
	target := ""
	for _, d := range devs {
		if d.Role == "slave" && d.Kind == "pointer" && !strings.Contains(strings.ToLower(d.Name), "xtest") {
			target = d.Name
			break
		}
	}
	if target == "" {
		t.Skip("no non-XTEST slave pointer device available in xinput list")
	}

	// List options (JSON and text) with optional filter.
	optListRes := mustRunConf(t, []string{"--json", "pointer", "option", "list", target}, env...)
	optList := mustJSON[struct {
		Device  domain.InputDevice       `json:"device"`
		Options []domain.PointerProperty `json:"options"`
	}](t, optListRes.Stdout)
	if optList.Device.Name != target || len(optList.Options) == 0 {
		t.Fatalf("unexpected pointer option list JSON: %+v", optList)
	}
	optListText := mustRunConf(t, []string{"pointer", "option", "list", target}, env...).Stdout
	for _, col := range []string{"ID", "OPTION", "VALUE", "Device Enabled"} {
		if !strings.Contains(optListText, col) {
			t.Errorf("pointer option list text missing %q:\n%s", col, optListText)
		}
	}
	optFiltered := mustJSON[struct {
		Options []domain.PointerProperty `json:"options"`
	}](t, mustRunConf(t, []string{"--json", "pointer", "option", "list", target, "Enabled"}, env...).Stdout)
	if len(optFiltered.Options) == 0 || !strings.Contains(strings.ToLower(optFiltered.Options[0].Name), "enabled") {
		t.Fatalf("unexpected filtered pointer option list: %+v", optFiltered)
	}

	origRes := mustRunConf(t, []string{"--json", "pointer", "option", "get", target, "Device Enabled"}, env...)
	orig := mustJSON[struct {
		Device domain.InputDevice `json:"device"`
		Option string             `json:"option"`
		Value  string             `json:"value"`
	}](t, origRes.Stdout)
	if orig.Option != "Device Enabled" {
		t.Fatalf("unexpected option name: %q", orig.Option)
	}
	t.Cleanup(func() {
		_ = runConf(t, []string{"pointer", "option", "set", target, "Device Enabled", orig.Value}, env...)
	})

	// Toggle off/on via real xinput set-prop and verify via option get.
	tog := mustJSON[struct {
		Option string `json:"option"`
		Value  string `json:"value"`
	}](t, mustRunConf(t, []string{"--json", "pointer", "option", "toggle", target, "Device Enabled"}, env...).Stdout)
	wantAfterTog := "0"
	if orig.Value == "0" {
		wantAfterTog = "1"
	}
	if tog.Option != "Device Enabled" || tog.Value != wantAfterTog {
		t.Fatalf("option toggle = %+v, want option='Device Enabled' value=%q", tog, wantAfterTog)
	}

	verify := mustJSON[struct {
		Option string `json:"option"`
		Value  string `json:"value"`
	}](t, mustRunConf(t, []string{"--json", "pointer", "option", "get", target, "Device Enabled"}, env...).Stdout)
	if verify.Option != "Device Enabled" || verify.Value != wantAfterTog {
		t.Fatalf("option get after toggle = %+v, want option='Device Enabled' value=%q", verify, wantAfterTog)
	}

	// Set with friendly on/off alias.
	mustRunConf(t, []string{"pointer", "option", "set", target, "Device Enabled", "on"}, env...)
	afterOn := mustJSON[struct {
		Option string `json:"option"`
		Value  string `json:"value"`
	}](t, mustRunConf(t, []string{"--json", "pointer", "option", "get", target, "Device Enabled"}, env...).Stdout)
	if afterOn.Option != "Device Enabled" || afterOn.Value != "1" {
		t.Fatalf("option get after set on = %+v, want value=1", afterOn)
	}

	// Passing "toggle" to option set is rejected.
	if bad := runConf(t, []string{"pointer", "option", "set", target, "Device Enabled", "toggle"}, env...); bad.Code != 1 {
		t.Errorf("option set toggle exited %d, want 1", bad.Code)
	}
	// Unknown device fails.
	if bad := runConf(t, []string{"pointer", "option", "get", "no-such-device-xyz", "Device Enabled"}, env...); bad.Code != 1 {
		t.Errorf("unknown device option get exited %d, want 1", bad.Code)
	}

	// Touchpad switch commands using defaults.touchpad configured to the live slave pointer device.
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[defaults]\ntouchpad = \""+target+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tpOff := mustJSON[struct {
		Enabled bool `json:"enabled"`
	}](t, mustRunConf(t, []string{"--config", cfgPath, "--json", "pointer", "touchpad", "off"}, env...).Stdout)
	if tpOff.Enabled {
		t.Fatalf("expected touchpad disabled after off")
	}
	tpTog := mustJSON[struct {
		Enabled bool `json:"enabled"`
	}](t, mustRunConf(t, []string{"--config", cfgPath, "--json", "pointer", "touchpad", "toggle"}, env...).Stdout)
	if !tpTog.Enabled {
		t.Fatalf("expected touchpad enabled after toggle")
	}
	tpGet := mustJSON[struct {
		Enabled bool `json:"enabled"`
	}](t, mustRunConf(t, []string{"--config", cfgPath, "--json", "pointer", "touchpad", "get"}, env...).Stdout)
	if !tpGet.Enabled {
		t.Fatalf("expected touchpad enabled from get")
	}

	// [aliases.input_devices] config alias resolution for option get/set.
	aliasCfg := filepath.Join(t.TempDir(), "alias-config.toml")
	if err := os.WriteFile(aliasCfg, []byte("[aliases.input_devices]\nmymouse = \""+target+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	aliasProp := mustJSON[struct {
		Device domain.InputDevice `json:"device"`
		Option string             `json:"option"`
		Value  string             `json:"value"`
	}](t, mustRunConf(t, []string{"--config", aliasCfg, "--json", "pointer", "option", "get", "mymouse", "Device Enabled"}, env...).Stdout)
	if aliasProp.Device.Name != target || aliasProp.Option != "Device Enabled" {
		t.Fatalf("alias option get resolved %+v, want device=%q option='Device Enabled'", aliasProp, target)
	}

	// Non-boolean option toggle fails cleanly in JSON mode.
	nonBool := runConf(t, []string{"--json", "pointer", "option", "toggle", target, "Coordinate Transformation Matrix"}, env...)
	assertCleanJSONError(t, nonBool, 1, "not boolean")
}

func TestInputKeyboardLayoutOptionsAndRepeat(t *testing.T) {
	requireEnv(t, "DISPLAY")
	requireTool(t, "setxkbmap")
	requireTool(t, "xset")
	_, env := isolatedConfigOpts(t)

	// Capture original state for cleanup.
	origKB := mustJSON[domain.KeyboardState](t, mustRunConf(t, []string{"--json", "keyboard", "option", "list"}, env...).Stdout)
	origLayout := mustJSON[map[string]string](t, mustRunConf(t, []string{"--json", "keyboard", "layout", "get"}, env...).Stdout)
	origRep := mustJSON[domain.KeyboardRepeatState](t, mustRunConf(t, []string{"--json", "keyboard", "repeat", "get"}, env...).Stdout)
	t.Cleanup(func() {
		layout := origLayout["layout"]
		if layout == "" {
			layout = "us"
		}
		args := []string{"keyboard", "layout", "set", layout}
		if v := origLayout["variant"]; v != "" {
			args = append(args, v)
		}
		_ = runConf(t, args, env...)
		if origKB.Options == "" {
			_ = runConf(t, []string{"keyboard", "option", "clear"}, env...)
		} else {
			_ = runConf(t, []string{"keyboard", "option", "set", origKB.Options}, env...)
		}
		if origRep.DelayMs > 0 && origRep.RateHz > 0 {
			_ = runConf(t, []string{"keyboard", "repeat", "set", intStr(origRep.DelayMs), intStr(origRep.RateHz)}, env...)
		}
	})

	// Clear options to start clean.
	mustRunConf(t, []string{"keyboard", "option", "clear"}, env...)

	// Layout catalog list from real /usr/share/X11/xkb/rules/evdev.{xml,lst}.
	layouts := mustJSON[[]domain.KeyboardLayout](t, mustRunConf(t, []string{"--json", "keyboard", "layout", "list"}, env...).Stdout)
	if len(layouts) < 20 {
		t.Fatalf("expected substantial XKB layout catalog, got %d items", len(layouts))
	}
	usLayouts := mustJSON[[]domain.KeyboardLayout](t, mustRunConf(t, []string{"--json", "keyboard", "layout", "list", "--layout", "us"}, env...).Stdout)
	if len(usLayouts) != 1 || usLayouts[0].Name != "us" {
		t.Fatalf("expected single 'us' layout from --layout us filter, got %+v", usLayouts)
	}

	// Option catalog list from real /usr/share/X11/xkb/rules/evdev.{xml,lst}.
	catalog := mustJSON[[]domain.KeyboardOption](t, mustRunConf(t, []string{"--json", "keyboard", "option", "available"}, env...).Stdout)
	if len(catalog) < 50 {
		t.Fatalf("expected substantial XKB option catalog, got %d items", len(catalog))
	}
	swap := mustJSON[[]domain.KeyboardOption](t, mustRunConf(t, []string{"--json", "keyboard", "option", "available", "swap"}, env...).Stdout)
	foundSwapEsc := false
	for _, opt := range swap {
		if opt.Name == "caps:swapescape" {
			foundSwapEsc = true
		}
	}
	if !foundSwapEsc {
		t.Fatalf("expected caps:swapescape in option available 'swap', got %d entries", len(swap))
	}

	// Unknown option returns suggestion error.
	badOpt := runConf(t, []string{"keyboard", "option", "add", "caps:swapescap"}, env...)
	if badOpt.Code != 1 || !strings.Contains(badOpt.Stderr, "caps:swapescape") {
		t.Errorf("typo option add: code=%d stderr=%q", badOpt.Code, badOpt.Stderr)
	}

	// Add, verify, toggle second option, verify --enabled list.
	mustRunConf(t, []string{"keyboard", "option", "add", "caps:swapescape"}, env...)
	optsAfterAdd := mustJSON[struct {
		Options string                  `json:"options"`
		Items   []domain.KeyboardOption `json:"items"`
	}](t, mustRunConf(t, []string{"--json", "keyboard", "option", "list"}, env...).Stdout)
	if !strings.Contains(optsAfterAdd.Options, "caps:swapescape") {
		t.Fatalf("expected caps:swapescape active after add, got %q", optsAfterAdd.Options)
	}

	mustRunConf(t, []string{"keyboard", "option", "toggle", "compose:ralt"}, env...)
	enabledList := mustJSON[[]domain.KeyboardOption](t, mustRunConf(t, []string{"--json", "keyboard", "option", "available", "--enabled"}, env...).Stdout)
	enabledNames := map[string]bool{}
	for _, opt := range enabledList {
		enabledNames[opt.Name] = true
	}
	if !enabledNames["caps:swapescape"] || !enabledNames["compose:ralt"] {
		t.Fatalf("expected both caps:swapescape and compose:ralt enabled, got %v", enabledNames)
	}

	// Layout switch preserves active options (exercises live setxkbmap + xkbcomp reconciliation).
	st := mustJSON[domain.KeyboardState](t, mustRunConf(t, []string{"--json", "keyboard", "layout", "set", "de"}, env...).Stdout)
	if st.Layout != "de" {
		t.Fatalf("layout = %q, want de", st.Layout)
	}
	if !strings.Contains(st.Options, "caps:swapescape") {
		t.Errorf("layout change dropped caps:swapescape option: got %q", st.Options)
	}

	// Set layout with variant.
	stVar := mustJSON[domain.KeyboardState](t, mustRunConf(t, []string{"--json", "keyboard", "layout", "set", "us", "intl"}, env...).Stdout)
	if stVar.Layout != "us" || stVar.Variant != "intl" {
		t.Fatalf("layout/variant = %q/%q, want us/intl", stVar.Layout, stVar.Variant)
	}

	// Remove one option while keeping the other.
	mustRunConf(t, []string{"keyboard", "option", "remove", "caps:swapescape"}, env...)
	afterRem := mustJSON[struct {
		Options string `json:"options"`
	}](t, mustRunConf(t, []string{"--json", "keyboard", "option", "list"}, env...).Stdout)
	if strings.Contains(afterRem.Options, "caps:swapescape") || !strings.Contains(afterRem.Options, "compose:ralt") {
		t.Errorf("unexpected options after remove: %q", afterRem.Options)
	}

	// Replace all options with set, then clear.
	mustRunConf(t, []string{"keyboard", "option", "set", "ctrl:nocaps"}, env...)
	afterSet := mustJSON[struct {
		Options string `json:"options"`
	}](t, mustRunConf(t, []string{"--json", "keyboard", "option", "list"}, env...).Stdout)
	if strings.TrimSpace(afterSet.Options) != "ctrl:nocaps" {
		t.Errorf("options after set = %q, want ctrl:nocaps", afterSet.Options)
	}
	mustRunConf(t, []string{"keyboard", "option", "clear"}, env...)
	afterClear := mustJSON[struct {
		Options string `json:"options"`
	}](t, mustRunConf(t, []string{"--json", "keyboard", "option", "list"}, env...).Stdout)
	if afterClear.Options != "" {
		t.Errorf("options after clear = %q, want empty", afterClear.Options)
	}

	// Auto-repeat get & set round-trip via real `xset r rate`.
	repSet := mustJSON[domain.KeyboardRepeatState](t, mustRunConf(t, []string{"--json", "keyboard", "repeat", "set", "250", "35"}, env...).Stdout)
	if repSet.DelayMs != 250 || repSet.RateHz != 35 {
		t.Fatalf("repeat set = %+v, want delay=250 rate=35", repSet)
	}
	repGet := mustJSON[domain.KeyboardRepeatState](t, mustRunConf(t, []string{"--json", "keyboard", "repeat", "get"}, env...).Stdout)
	if repGet.DelayMs != 250 || repGet.RateHz != 35 {
		t.Fatalf("repeat get = %+v, want delay=250 rate=35", repGet)
	}
	repText := mustRunConf(t, []string{"keyboard", "repeat", "get"}, env...)
	if !strings.Contains(repText.Stdout, "delay=250ms") || !strings.Contains(repText.Stdout, "rate=35Hz") {
		t.Errorf("unexpected repeat text: %q", repText.Stdout)
	}

	// Exclusive group conflict rejection in option set.
	conflict := runConf(t, []string{"--json", "keyboard", "option", "set", "caps:swapescape", "caps:escape"}, env...)
	assertCleanJSONError(t, conflict, 1, "conflicting options")

	// Exclusive group replacement in option add (caps:swapescape -> caps:escape).
	mustRunConf(t, []string{"keyboard", "option", "set", "caps:swapescape"}, env...)
	repAdd := mustRunConf(t, []string{"keyboard", "option", "add", "caps:escape"}, env...)
	if !strings.Contains(repAdd.Stderr, "replaced") {
		t.Errorf("expected 'replaced' note on stderr when replacing exclusive option, got %q", repAdd.Stderr)
	}
	afterReplace := mustJSON[struct {
		Options string `json:"options"`
	}](t, mustRunConf(t, []string{"--json", "keyboard", "option", "list"}, env...).Stdout)
	if strings.Contains(afterReplace.Options, "caps:swapescape") || !strings.Contains(afterReplace.Options, "caps:escape") {
		t.Errorf("unexpected options after exclusive replacement: %q", afterReplace.Options)
	}

	// --category filter in option available.
	catList := mustJSON[[]domain.KeyboardOption](t, mustRunConf(t, []string{"--json", "keyboard", "option", "available", "--category", "caps"}, env...).Stdout)
	if len(catList) == 0 {
		t.Fatalf("expected non-empty --category caps list")
	}
	for _, opt := range catList {
		if opt.Group != "caps" {
			t.Errorf("unexpected group %q in --category caps output", opt.Group)
		}
	}

	// Removing an option that is not currently enabled exits 0 and warns on stderr.
	notEnabledRem := mustRunConf(t, []string{"keyboard", "option", "remove", "compose:ralt"}, env...)
	if !strings.Contains(notEnabledRem.Stderr, "option not enabled") {
		t.Errorf("expected 'option not enabled' on stderr, got %q", notEnabledRem.Stderr)
	}

	// Shell completions for layout set and option add/remove.
	compLayout := mustRunConf(t, []string{"__complete", "keyboard", "layout", "set", ""}, env...).Stdout
	if !strings.Contains(compLayout, "us") {
		t.Errorf("expected us in keyboard layout set completion:\n%s", compLayout)
	}
	compAdd := mustRunConf(t, []string{"__complete", "keyboard", "option", "add", ""}, env...).Stdout
	if !strings.Contains(compAdd, "compose:ralt") {
		t.Errorf("expected compose:ralt in option add completion:\n%s", compAdd)
	}
	compRem := mustRunConf(t, []string{"__complete", "keyboard", "option", "remove", ""}, env...).Stdout
	if !strings.Contains(compRem, "caps:escape") {
		t.Errorf("expected caps:escape in option remove completion:\n%s", compRem)
	}
}

func intStr(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
