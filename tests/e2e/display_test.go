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

	// Layout (JSON and static --no-tui text)
	layoutRes := mustRunConf(t, []string{"--json", "display", "layout"}, env...)
	screens := mustJSON[[]domain.DisplayScreen](t, layoutRes.Stdout)
	if len(screens) == 0 {
		t.Fatalf("expected at least one screen from display layout, got empty")
	}
	if screens[0].Width <= 0 || screens[0].Height <= 0 {
		t.Errorf("unexpected screen dimensions: %+v", screens[0])
	}
	staticLayout := mustRunConf(t, []string{"display", "layout", "--no-tui"}, env...)
	if !strings.Contains(staticLayout.Stdout, screens[0].Name) {
		t.Errorf("static layout missing output name %q:\n%s", screens[0].Name, staticLayout.Stdout)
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

	// Backlight error path in container (no /sys/class/backlight devices expected).
	entries, err := os.ReadDir("/sys/class/backlight")
	if err != nil || len(entries) == 0 {
		r := runConf(t, []string{"display", "brightness", "get"}, env...)
		if r.Code != 1 {
			t.Errorf("brightness get without sysfs backlight exited %d, want 1 (stdout=%q stderr=%q)", r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestDisplayProfileFilesWrittenOnDisk(t *testing.T) {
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
