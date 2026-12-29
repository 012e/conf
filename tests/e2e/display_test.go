//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestDisplayMonitorLayoutAndProfiles(t *testing.T) {
	t.Parallel()
	lockExclusive(t, &xvfbDisplayMu)
	requireEnv(t, "DISPLAY")
	requireTool(t, "xrandr")
	_, env := isolatedConfigOpts(t)

	// Monitor list (JSON and text)
	res := mustRunConf(t, []string{"--json", "display", "monitor", "list"}, env...)
	outs := mustJSON[[]domain.DisplayOutput](t, res.Stdout)
	if len(outs) == 0 {
		t.Fatal("expected at least one display output from xrandr")
	}
	hasConnected := false
	for _, o := range outs {
		if o.Connected {
			hasConnected = true
			if o.Name == "" {
				t.Errorf("connected output has empty name: %+v", o)
			}
		}
	}
	if !hasConnected {
		t.Fatalf("expected at least one connected monitor, got: %+v", outs)
	}

	textList := mustRunConf(t, []string{"display", "monitor", "list"}, env...)
	if !strings.Contains(textList.Stdout, "MONITOR") || !strings.Contains(textList.Stdout, outs[0].Name) {
		t.Errorf("unexpected monitor list text output:\n%s", textList.Stdout)
	}

	// Arrange (JSON and static --no-tui text)
	layoutRes := mustRunConf(t, []string{"--json", "display", "arrange"}, env...)
	screens := mustJSON[[]domain.DisplayScreen](t, layoutRes.Stdout)
	if len(screens) == 0 {
		t.Fatalf("expected at least one screen from display arrange, got empty")
	}
	if screens[0].Width <= 0 || screens[0].Height <= 0 {
		t.Errorf("unexpected screen dimensions: %+v", screens[0])
	}
	staticLayout := mustRunConf(t, []string{"display", "arrange", "--no-tui"}, env...)
	if !strings.Contains(staticLayout.Stdout, screens[0].Name) {
		t.Errorf("static arrange missing output name %q:\n%s", screens[0].Name, staticLayout.Stdout)
	}

	// Profiles start empty
	emptyProfs := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list"}, env...).Stdout)
	if len(emptyProfs) != 0 {
		t.Fatalf("expected empty profile list, got %v", emptyProfs)
	}

	// Save profile
	saveRes := mustRunConf(t, []string{"--json", "display", "profile", "save", "e2e-desk"}, env...)
	saved := mustJSON[map[string]string](t, saveRes.Stdout)
	if saved["saved"] != "e2e-desk" {
		t.Errorf("save JSON = %v, want saved=e2e-desk", saved)
	}

	// Duplicate save without --force fails
	if dup := runConf(t, []string{"display", "profile", "save", "e2e-desk"}, env...); dup.Code != 1 {
		t.Errorf("duplicate save without --force exited %d, want 1 (stderr: %s)", dup.Code, dup.Stderr)
	}

	// Overwrite with --force succeeds
	mustRunConf(t, []string{"display", "profile", "save", "--force", "e2e-desk"}, env...)

	// Invalid profile name rejected
	if bad := runConf(t, []string{"display", "profile", "save", "../escape"}, env...); bad.Code != 1 {
		t.Errorf("path traversal profile save exited %d, want 1", bad.Code)
	}

	// List profiles (all and --detected)
	profs := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list"}, env...).Stdout)
	if len(profs) != 1 || profs[0] != "e2e-desk" {
		t.Fatalf("profile list = %v, want [e2e-desk]", profs)
	}
	detected := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list", "--detected"}, env...).Stdout)
	if len(detected) != 1 || detected[0] != "e2e-desk" {
		t.Fatalf("profile list --detected = %v, want [e2e-desk]", detected)
	}

	// Active profile get
	active := mustJSON[struct {
		Profile string `json:"profile"`
	}](t, mustRunConf(t, []string{"--json", "display", "profile", "get"}, env...).Stdout)
	if active.Profile != "e2e-desk" {
		t.Errorf("profile get = %q, want e2e-desk", active.Profile)
	}

	// Apply --dry-run and apply
	dryRes := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "apply", "--dry-run", "e2e-desk"}, env...).Stdout)
	if dryRes.Profile != "e2e-desk" || !dryRes.DryRun {
		t.Errorf("unexpected dry-run apply result: %+v", dryRes)
	}
	applyRes := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "apply", "e2e-desk"}, env...).Stdout)
	if applyRes.Profile != "e2e-desk" || !applyRes.Changed {
		t.Errorf("unexpected apply result: %+v", applyRes)
	}

	// Auto (already active => changed: false; --force => changed: true)
	autoNoop := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "auto"}, env...).Stdout)
	if autoNoop.Profile != "e2e-desk" || autoNoop.Changed {
		t.Errorf("unexpected auto no-op result: %+v", autoNoop)
	}
	autoForce := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "auto", "--force", "--dry-run"}, env...).Stdout)
	if autoForce.Profile != "e2e-desk" || !autoForce.Changed || !autoForce.DryRun {
		t.Errorf("unexpected auto --force --dry-run result: %+v", autoForce)
	}

	// Missing profile fails
	if miss := runConf(t, []string{"display", "profile", "apply", "does-not-exist"}, env...); miss.Code != 1 {
		t.Errorf("missing profile apply exited %d, want 1", miss.Code)
	}

	// Remove profile
	remRes := mustJSON[map[string]string](t, mustRunConf(t, []string{"--json", "display", "profile", "remove", "e2e-desk"}, env...).Stdout)
	if remRes["removed"] != "e2e-desk" {
		t.Errorf("remove JSON = %v, want removed=e2e-desk", remRes)
	}
	afterRem := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list"}, env...).Stdout)
	if len(afterRem) != 0 {
		t.Fatalf("expected empty profile list after remove, got %v", afterRem)
	}

	// Remove profile via `rm` alias
	mustRunConf(t, []string{"display", "profile", "save", "e2e-rm"}, env...)
	rmRes := mustJSON[map[string]string](t, mustRunConf(t, []string{"--json", "display", "profile", "rm", "e2e-rm"}, env...).Stdout)
	if rmRes["removed"] != "e2e-rm" {
		t.Errorf("rm alias JSON = %v, want removed=e2e-rm", rmRes)
	}
	afterRm := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list"}, env...).Stdout)
	if len(afterRm) != 0 {
		t.Fatalf("expected empty profile list after rm alias, got %v", afterRm)
	}

	// Backlight fallback to xrandr in container (no /sys/class/backlight devices expected).
	entries, err := os.ReadDir("/sys/class/backlight")
	if err != nil || len(entries) == 0 {
		brGet := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "get"}, env...).Stdout)
		if brGet.Backend != "xrandr" || brGet.Device != screens[0].Name || brGet.Max != 100 {
			t.Errorf("unexpected fallback brightness get state: %+v (want backend=xrandr device=%q max=100)", brGet, screens[0].Name)
		}

		// Explicit --backend xrandr set/up/down succeed on Xvfb (do not assert exact Percent readback since Xvfb does not persist CRTC gamma ramps).
		for _, args := range [][]string{
			{"--json", "display", "brightness", "--backend", "xrandr", "set", "50%"},
			{"--json", "display", "brightness", "--backend", "xrandr", "up", "10%"},
			{"--json", "display", "brightness", "--backend", "xrandr", "down", "10%"},
		} {
			st := mustJSON[domain.BrightnessState](t, mustRunConf(t, args, env...).Stdout)
			if st.Backend != "xrandr" || st.Device != screens[0].Name || st.Max != 100 {
				t.Errorf("conf %v returned unexpected state: %+v", args, st)
			}
		}

		// Explicit sysfs backend and headless DISPLAY="" still fail cleanly without /sys/class/backlight.
		if r := runConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "get"}, env...); r.Code != 1 {
			t.Errorf("brightness --backend sysfs get without sysfs backlight exited %d, want 1 (stdout=%q stderr=%q)", r.Code, r.Stdout, r.Stderr)
		}
		noDispEnv := append(append([]envOption(nil), env...), withEnv("DISPLAY", ""))
		if r := runConf(t, []string{"--json", "display", "brightness", "get"}, noDispEnv...); r.Code != 1 {
			t.Errorf("brightness get with DISPLAY=\"\" and no sysfs backlight exited %d, want 1 (stdout=%q stderr=%q)", r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestDisplayProfileFilesWrittenOnDisk(t *testing.T) {
	t.Parallel()
	lockShared(t, &xvfbDisplayMu)
	requireEnv(t, "DISPLAY")
	requireTool(t, "xrandr")
	_, env := isolatedConfigOpts(t)
	profileDir := filepath.Join(t.TempDir(), "profiles")
	env = append(env, withEnv("AUTORANDR_PROFILE_FOLDER", profileDir))

	mustRunConf(t, []string{"display", "profile", "save", "disk-check"}, env...)
	for _, fname := range []string{"config", "setup"} {
		data, err := os.ReadFile(filepath.Join(profileDir, "disk-check", fname))
		if err != nil {
			t.Fatalf("expected profile file %s: %v", fname, err)
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			t.Errorf("profile file %s is empty", fname)
		}
	}
}

func TestDisplayProfileAutoNoMatchFallbackAndBrightnessDefaults(t *testing.T) {
	t.Parallel()
	lockShared(t, &xvfbDisplayMu)
	requireEnv(t, "DISPLAY")
	requireTool(t, "xrandr")
	_, env := isolatedConfigOpts(t)
	profileDir := filepath.Join(t.TempDir(), "profiles")
	env = append(env, withEnv("AUTORANDR_PROFILE_FOLDER", profileDir))

	// Empty profile dir => auto returns empty profile, changed=false.
	autoEmpty := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "auto"}, env...).Stdout)
	if autoEmpty.Profile != "" || autoEmpty.Changed {
		t.Fatalf("expected empty auto result, got %+v", autoEmpty)
	}
	if txt := mustRunConf(t, []string{"display", "profile", "auto"}, env...).Stdout; !strings.Contains(txt, "no matching monitor profile") {
		t.Errorf("unexpected empty auto text: %q", txt)
	}

	// Save a profile and replace its setup EDID with a non-matching EDID so it acts as a fallback-only profile.
	screens := mustJSON[[]domain.DisplayScreen](t, mustRunConf(t, []string{"--json", "display", "arrange"}, env...).Stdout)
	if len(screens) == 0 {
		t.Fatal("expected at least one screen from display arrange")
	}
	mustRunConf(t, []string{"display", "profile", "save", "fallback-prof"}, env...)
	setupPath := filepath.Join(profileDir, "fallback-prof", "setup")
	if err := os.WriteFile(setupPath, []byte(screens[0].Name+" 0000000000000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	noMatch := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "auto"}, env...).Stdout)
	if noMatch.Profile != "" || noMatch.Changed {
		t.Fatalf("expected no match for HDMI-FAKE setup, got %+v", noMatch)
	}

	fb := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "auto", "--default", "fallback-prof", "--force", "--dry-run"}, env...).Stdout)
	if fb.Profile != "fallback-prof" || !fb.Fallback || !fb.DryRun || !fb.Changed {
		t.Fatalf("unexpected fallback auto result: %+v", fb)
	}

	if missFB := runConf(t, []string{"--json", "display", "profile", "auto", "--default", "nonexistent"}, env...); missFB.Code != 1 {
		t.Errorf("missing --default profile exited %d, want 1", missFB.Code)
	}

	// Save a matching profile and verify --skip-options --dry-run and missing remove.
	mustRunConf(t, []string{"display", "profile", "save", "skip-test"}, env...)
	skipRes := mustJSON[domain.DisplayApplyResult](t, mustRunConf(t, []string{"--json", "display", "profile", "apply", "--skip-options", "mode,rate", "--dry-run", "skip-test"}, env...).Stdout)
	if !skipRes.DryRun || skipRes.Profile != "skip-test" {
		t.Fatalf("unexpected --skip-options dry-run result: %+v", skipRes)
	}
	if badRem := runConf(t, []string{"display", "profile", "remove", "nonexistent"}, env...); badRem.Code != 1 {
		t.Errorf("remove nonexistent profile exited %d, want 1", badRem.Code)
	}

	// Non-TTY `display arrange` (without --no-tui) falls back to static layout.
	pipeLayout := mustRunConf(t, []string{"display", "arrange"}, env...).Stdout
	if !strings.Contains(pipeLayout, screens[0].Name) {
		t.Errorf("non-TTY display arrange missing output %q:\n%s", screens[0].Name, pipeLayout)
	}

	// CONF_DEFAULTS_BACKLIGHT=nonexistent_bl surfaces device-not-found error cleanly in JSON mode.
	blEnv := append(append([]envOption(nil), env...), withEnv("CONF_DEFAULTS_BACKLIGHT", "nonexistent_bl"))
	blRes := runConf(t, []string{"--json", "display", "brightness", "get"}, blEnv...)
	assertCleanJSONError(t, blRes, 1, "nonexistent_bl")

	// Brightness argument validation rejects relative set and invalid steps cleanly before backend detection.
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--json", "display", "brightness", "set", "+10%"}, 1, "relative adjustments are not supported"},
		{[]string{"--json", "display", "brightness", "set", "-10%"}, 2, "unknown shorthand flag"},
		{[]string{"--json", "display", "brightness", "set", "--", "-10%"}, 1, "relative adjustments are not supported"},
		{[]string{"--json", "display", "brightness", "set", "0%"}, 1, "below min 1%"},
		{[]string{"--json", "display", "brightness", "up", "+10%"}, 1, "unsigned percentage"},
		{[]string{"--json", "display", "brightness", "down", "-10%"}, 2, "unknown shorthand flag"},
		{[]string{"--json", "display", "brightness", "up", "0"}, 1, "greater than 0"},
	} {
		r := runConf(t, tc.args, env...)
		assertCleanJSONError(t, r, tc.code, tc.want)
	}
}
