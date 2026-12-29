//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/backends/backlight"
	"conf/internal/domain"
	"conf/internal/registry"
)

func writeSysfsBacklightDevice(t *testing.T, baseDir, name, cur, maxVal string) string {
	t.Helper()
	devDir := filepath.Join(baseDir, name)
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "brightness"), []byte(cur+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "max_brightness"), []byte(maxVal+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return devDir
}

func TestBacklightSysfsLifecycleAndErrors(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	sysfsBase := t.TempDir()
	writeSysfsBacklightDevice(t, sysfsBase, "acpi_video0", "50", "100")
	intelDir := writeSysfsBacklightDevice(t, sysfsBase, "intel_backlight", "500", "1000")

	// Use an empty PATH so busctl is absent and auto-detection selects sysfs over xrandr.
	env := append(append([]envOption(nil), base...),
		withEnv("PATH", t.TempDir()),
		withEnv(backlight.EnvBacklightSysfsDir, sysfsBase),
	)

	// Doctor selects sysfs as ACTIVE.
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)
	var selected string
	for _, dr := range doc.Domains {
		if dr.Domain == "backlight" {
			selected = dr.Selected
		}
	}
	if selected != "sysfs" {
		t.Fatalf("doctor backlight selected = %q, want sysfs", selected)
	}

	// Auto-detect get (first sorted entry: acpi_video0).
	initial := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "get"}, env...).Stdout)
	if initial.Backend != "sysfs" || initial.Device != "acpi_video0" || initial.Percent != 50 || initial.Raw != 50 || initial.Max != 100 {
		t.Fatalf("unexpected initial sysfs state: %+v", initial)
	}

	// Default device selection via CONF_DEFAULTS_BACKLIGHT.
	intelEnv := append(append([]envOption(nil), env...), withEnv("CONF_DEFAULTS_BACKLIGHT", "intel_backlight"))
	intelGet := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "get"}, intelEnv...).Stdout)
	if intelGet.Backend != "sysfs" || intelGet.Device != "intel_backlight" || intelGet.Percent != 50 || intelGet.Raw != 500 || intelGet.Max != 1000 {
		t.Fatalf("unexpected intel_backlight get state: %+v", intelGet)
	}
	getText := mustRunConf(t, []string{"--color=never", "display", "brightness", "get"}, intelEnv...).Stdout
	if !strings.Contains(getText, "50%") {
		t.Errorf("unexpected brightness get text: %q", getText)
	}

	// Set, up, down, and persistence on disk.
	set75 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "set", "75%"}, intelEnv...).Stdout)
	if set75.Percent != 75 || set75.Raw != 750 {
		t.Fatalf("sysfs set 75%% = %+v, want percent=75 raw=750", set75)
	}
	up10 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "up", "10%"}, intelEnv...).Stdout)
	if up10.Percent != 85 || up10.Raw != 850 {
		t.Fatalf("sysfs up 10%% = %+v, want percent=85 raw=850", up10)
	}
	down20 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "down", "20%"}, intelEnv...).Stdout)
	if down20.Percent != 65 || down20.Raw != 650 {
		t.Fatalf("sysfs down 20%% = %+v, want percent=65 raw=650", down20)
	}
	rawBytes, err := os.ReadFile(filepath.Join(intelDir, "brightness"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(rawBytes)) != "650" {
		t.Fatalf("brightness file = %q, want 650", strings.TrimSpace(string(rawBytes)))
	}

	// Relative adjustments clamp to [1%, 100%].
	upClamp := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "up", "80%"}, intelEnv...).Stdout)
	if upClamp.Percent != 100 || upClamp.Raw != 1000 {
		t.Fatalf("sysfs up clamp = %+v, want percent=100 raw=1000", upClamp)
	}
	downClamp := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "down", "100%"}, intelEnv...).Stdout)
	if downClamp.Percent != 1 || downClamp.Raw != 10 {
		t.Fatalf("sysfs down clamp = %+v, want percent=1 raw=10", downClamp)
	}

	// Missing configured device fails cleanly in JSON mode.
	missingEnv := append(append([]envOption(nil), env...), withEnv("CONF_DEFAULTS_BACKLIGHT", "no_such_bl"))
	missingRes := runConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "get"}, missingEnv...)
	assertCleanJSONError(t, missingRes, 1, "no_such_bl")

	// Unwritable brightness file surfaces guidance mentioning logind.
	brPath := filepath.Join(intelDir, "brightness")
	if err := os.Chmod(brPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(brPath, 0o644) })
	if os.Geteuid() != 0 {
		roRes := runConf(t, []string{"--json", "display", "brightness", "--backend", "sysfs", "set", "40%"}, intelEnv...)
		assertCleanJSONError(t, roRes, 1, "logind")
	}
}

func TestBacklightLogindLifecycleAndFallback(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	sysfsBase := t.TempDir()
	intelDir := writeSysfsBacklightDevice(t, sysfsBase, "intel_backlight", "400", "1000")
	binDir := t.TempDir()

	writeShim(t, binDir, "busctl", `#!/bin/sh
sysfs_base="${CONF_BACKLIGHT_SYSFS_DIR:?}"
case "${1:-}" in
  get-property)
    if [ "${LOGIND_FAIL_PROBE:-0}" = "1" ]; then
      printf 'Failed to get property: org.freedesktop.DBus.Error.ServiceUnknown\n' >&2
      exit 1
    fi
    active="${LOGIND_ACTIVE:-true}"
    seat="${LOGIND_SEAT-seat0}"
    printf 'b %s\n' "$active"
    printf '(so) "%s" "/org/freedesktop/login1/seat/%s"\n' "$seat" "$seat"
    ;;
  call)
    if [ "${LOGIND_FAIL_CALL:-0}" = "1" ]; then
      printf 'Access denied\n' >&2
      exit 1
    fi
    if [ "${5:-}" != "SetBrightness" ] || [ "${7:-}" != "backlight" ]; then
      printf 'unexpected busctl call: %s\n' "$*" >&2
      exit 1
    fi
    dev="${8:-}"
    val="${9:-}"
    printf '%s\n' "$val" > "${sysfs_base}/${dev}/brightness"
    ;;
  *)
    printf 'unexpected busctl command: %s\n' "${1:-}" >&2
    exit 1
    ;;
esac
`)

	env := append(append([]envOption(nil), base...),
		withEnv("PATH", binDir),
		withEnv(backlight.EnvBacklightSysfsDir, sysfsBase),
		withEnv("CONF_DEFAULTS_BACKLIGHT", "intel_backlight"),
	)

	// Doctor selects logind (priority 90) over sysfs (priority 80).
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)
	var selected string
	for _, dr := range doc.Domains {
		if dr.Domain == "backlight" {
			selected = dr.Selected
		}
	}
	if selected != "logind" {
		t.Fatalf("doctor backlight selected = %q, want logind", selected)
	}

	// Get, set, up, down, and clamping via busctl shim.
	st0 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "get"}, env...).Stdout)
	if st0.Backend != "logind" || st0.Device != "intel_backlight" || st0.Percent != 40 || st0.Raw != 400 || st0.Max != 1000 {
		t.Fatalf("unexpected logind initial state: %+v", st0)
	}
	st60 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "set", "60%"}, env...).Stdout)
	if st60.Backend != "logind" || st60.Percent != 60 || st60.Raw != 600 {
		t.Fatalf("logind set 60%% = %+v, want percent=60 raw=600", st60)
	}
	st75 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "up", "15%"}, env...).Stdout)
	if st75.Percent != 75 || st75.Raw != 750 {
		t.Fatalf("logind up 15%% = %+v, want percent=75 raw=750", st75)
	}
	st50 := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "down", "25%"}, env...).Stdout)
	if st50.Percent != 50 || st50.Raw != 500 {
		t.Fatalf("logind down 25%% = %+v, want percent=50 raw=500", st50)
	}
	rawBytes, err := os.ReadFile(filepath.Join(intelDir, "brightness"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(rawBytes)) != "500" {
		t.Fatalf("brightness file = %q, want 500", strings.TrimSpace(string(rawBytes)))
	}

	// SetBrightness failure fails cleanly in JSON mode.
	failCallEnv := append(append([]envOption(nil), env...), withEnv("LOGIND_FAIL_CALL", "1"))
	callErr := runConf(t, []string{"--json", "display", "brightness", "--backend", "logind", "set", "30%"}, failCallEnv...)
	assertCleanJSONError(t, callErr, 1, "SetBrightness failed")

	// Inactive session, missing seat, and probe error all fail logind probe and fall back to sysfs.
	for _, tc := range []struct {
		name      string
		extra     []envOption
		wantReas  string
	}{
		{"inactive session", []envOption{withEnv("LOGIND_ACTIVE", "false")}, "not active"},
		{"no seat", []envOption{withEnv("LOGIND_SEAT", "")}, "no seat"},
		{"probe error", []envOption{withEnv("LOGIND_FAIL_PROBE", "1")}, "session unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tcEnv := append(append([]envOption(nil), env...), tc.extra...)
			rep := mustJSON[struct {
				Domains []registry.DomainReport `json:"domains"`
			}](t, mustRunConf(t, []string{"--json", "doctor"}, tcEnv...).Stdout)
			for _, dr := range rep.Domains {
				if dr.Domain != "backlight" {
					continue
				}
				if dr.Selected != "sysfs" {
					t.Errorf("selected = %q, want fallback sysfs", dr.Selected)
				}
				for _, br := range dr.Backends {
					if br.Name == "logind" {
						if br.OK || !strings.Contains(br.Reason, tc.wantReas) {
							t.Errorf("logind backend report = %+v, want OK=false containing %q", br, tc.wantReas)
						}
					}
				}
			}
			// Auto-detect still succeeds via sysfs fallback.
			fb := mustJSON[domain.BrightnessState](t, mustRunConf(t, []string{"--json", "display", "brightness", "get"}, tcEnv...).Stdout)
			if fb.Backend != "sysfs" || fb.Percent != 50 {
				t.Errorf("fallback get = %+v, want backend=sysfs percent=50", fb)
			}
			// Explicit --backend logind fails cleanly with probe reason.
			expl := runConf(t, []string{"--json", "display", "brightness", "--backend", "logind", "get"}, tcEnv...)
			assertCleanJSONError(t, expl, 1, tc.wantReas)
		})
	}
}
