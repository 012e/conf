//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/backends/battery"
	"conf/internal/domain"
	"conf/internal/registry"
)

func writeSysfsPowerSupply(t *testing.T, baseDir, name string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(baseDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBatterySysfsLifecycleAndErrors(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	sysfsBase := t.TempDir()
	writeSysfsPowerSupply(t, sysfsBase, "AC", map[string]string{
		"type":   "Mains",
		"online": "0",
	})
	writeSysfsPowerSupply(t, sysfsBase, "BAT0", map[string]string{
		"type":               "Battery",
		"scope":              "System",
		"present":            "1",
		"status":             "Discharging",
		"capacity":           "80",
		"energy_now":         "40000000",
		"energy_full":        "50000000",
		"energy_full_design": "60000000",
		"power_now":          "10000000",
		"cycle_count":        "55",
	})
	writeSysfsPowerSupply(t, sysfsBase, "BAT1", map[string]string{
		"type":        "Battery",
		"status":      "Unknown",
		"capacity":    "50",
		"energy_now":  "10000000",
		"energy_full": "20000000",
	})
	writeSysfsPowerSupply(t, sysfsBase, "hidpp_battery_0", map[string]string{
		"type":     "Battery",
		"scope":    "Device",
		"capacity": "10",
	})

	env := append(append([]envOption(nil), base...),
		withEnv(battery.EnvBatterySysfsDir, sysfsBase),
	)

	// Doctor selects sysfs (priority 100).
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)
	var selected string
	for _, dr := range doc.Domains {
		if dr.Domain == "battery" {
			selected = dr.Selected
		}
	}
	if selected != "sysfs" {
		t.Fatalf("doctor battery selected = %q, want sysfs", selected)
	}

	// Aggregate get (JSON and text).
	st := mustJSON[domain.BatteryStatus](t, mustRunConf(t, []string{"--json", "power", "battery", "get"}, env...).Stdout)
	if st.Backend != "sysfs" || st.PowerSource != domain.PowerSourceBattery || st.Percent != 71 || st.State != domain.BatteryDischarging {
		t.Fatalf("unexpected aggregate battery status: %+v", st)
	}
	if len(st.Batteries) != 2 {
		t.Fatalf("expected 2 system batteries (HID excluded), got %+v", st.Batteries)
	}
	txt := strings.TrimSpace(mustRunConf(t, []string{"--color=never", "power", "battery", "get"}, env...).Stdout)
	if !strings.Contains(txt, "71%") || !strings.Contains(txt, "discharging") || !strings.Contains(txt, "5h remaining") {
		t.Errorf("unexpected battery get text: %q", txt)
	}

	// Named battery get.
	bat1 := mustJSON[domain.BatteryInfo](t, mustRunConf(t, []string{"--json", "power", "battery", "get", "BAT1"}, env...).Stdout)
	if bat1.Name != "BAT1" || bat1.Percent != 50 {
		t.Fatalf("unexpected BAT1 json: %+v", bat1)
	}

	// Default battery via CONF_DEFAULTS_BATTERY.
	defEnv := append(append([]envOption(nil), env...), withEnv("CONF_DEFAULTS_BATTERY", "BAT0"))
	bat0 := mustJSON[domain.BatteryInfo](t, mustRunConf(t, []string{"--json", "power", "battery", "get"}, defEnv...).Stdout)
	if bat0.Name != "BAT0" || bat0.Percent != 80 {
		t.Fatalf("unexpected default BAT0 json: %+v", bat0)
	}

	// List excludes Device-scoped HID battery.
	list := mustJSON[[]domain.BatteryInfo](t, mustRunConf(t, []string{"--json", "power", "battery", "list"}, env...).Stdout)
	if len(list) != 2 || list[0].Name != "BAT0" || list[1].Name != "BAT1" {
		t.Fatalf("unexpected battery list json: %+v", list)
	}
	listTxt := mustRunConf(t, []string{"--color=never", "power", "battery", "list"}, env...).Stdout
	if !strings.Contains(listTxt, "BAT0") || !strings.Contains(listTxt, "BAT1") || strings.Contains(listTxt, "hidpp") {
		t.Errorf("unexpected battery list text:\n%s", listTxt)
	}

	// Unknown battery name fails cleanly in JSON mode.
	badName := runConf(t, []string{"--json", "power", "battery", "get", "BAT9"}, env...)
	assertCleanJSONError(t, badName, 1, "BAT9")

	// Empty sysfs directory fails cleanly.
	emptyEnv := append(append([]envOption(nil), base...),
		withEnv("PATH", t.TempDir()),
		withEnv(battery.EnvBatterySysfsDir, t.TempDir()),
	)
	emptyRes := runConf(t, []string{"--json", "power", "battery", "get"}, emptyEnv...)
	assertCleanJSONError(t, emptyRes, 1, "no system battery")
}

func TestBatteryUpowerLifecycleAndFallback(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	emptySysfs := t.TempDir()
	binDir := t.TempDir()

	writeShim(t, binDir, "upower", `#!/bin/sh
if [ "${UPOWER_FAIL:-0}" = "1" ]; then
  printf 'Failed to connect to upowerd\n' >&2
  exit 1
fi
case "${1:-}" in
  -e)
    printf '/org/freedesktop/UPower/devices/line_power_AC\n'
    printf '/org/freedesktop/UPower/devices/battery_BAT0\n'
    printf '/org/freedesktop/UPower/devices/DisplayDevice\n'
    ;;
  -i)
    case "${2:-}" in
      */battery_BAT0)
        printf '  native-path:          BAT0\n'
        printf '  power supply:         yes\n'
        printf '  present:              yes\n'
        printf '  state:                charging\n'
        printf '  energy:               20 Wh\n'
        printf '  energy-full:          40 Wh\n'
        printf '  energy-full-design:   50 Wh\n'
        printf '  energy-rate:          20 W\n'
        printf '  time to full:         60 minutes\n'
        printf '  percentage:           50%%\n'
        printf '  capacity:             80%%\n'
        printf '  charge-cycles:        100\n'
        ;;
      */line_power_AC)
        printf '  power supply:         yes\n'
        printf '  online:               yes\n'
        ;;
      */DisplayDevice)
        printf '  power supply:         yes\n'
        printf '  present:              yes\n'
        printf '  state:                charging\n'
        printf '  time to full:         58 minutes\n'
        printf '  percentage:           50%%\n'
        ;;
      *)
        exit 1
        ;;
    esac
    ;;
  *)
    exit 1
    ;;
esac
`)

	env := append(append([]envOption(nil), base...),
		withEnv("PATH", binDir),
		withEnv(battery.EnvBatterySysfsDir, emptySysfs),
	)

	// Doctor falls back to upower when sysfs has no battery.
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)
	var selected string
	for _, dr := range doc.Domains {
		if dr.Domain == "battery" {
			selected = dr.Selected
		}
	}
	if selected != "upower" {
		t.Fatalf("doctor battery selected = %q, want upower", selected)
	}

	st := mustJSON[domain.BatteryStatus](t, mustRunConf(t, []string{"--json", "power", "battery", "get"}, env...).Stdout)
	if st.Backend != "upower" || st.PowerSource != domain.PowerSourceAC || st.Percent != 50 || st.State != domain.BatteryCharging {
		t.Fatalf("unexpected upower status: %+v", st)
	}
	if st.TimeRemainingSec == nil || *st.TimeRemainingSec != 58*60 {
		t.Fatalf("expected smoothed DisplayDevice time 58m, got %v", st.TimeRemainingSec)
	}

	list := mustJSON[[]domain.BatteryInfo](t, mustRunConf(t, []string{"--json", "power", "battery", "list"}, env...).Stdout)
	if len(list) != 1 || list[0].Name != "BAT0" {
		t.Fatalf("unexpected upower list: %+v", list)
	}

	// Explicit --backend upower overrides sysfs when both are available.
	bothSysfs := t.TempDir()
	writeSysfsPowerSupply(t, bothSysfs, "BAT0", map[string]string{
		"type":     "Battery",
		"capacity": "77",
		"status":   "Discharging",
	})
	bothEnv := append(append([]envOption(nil), env...), withEnv(battery.EnvBatterySysfsDir, bothSysfs))
	forced := mustJSON[domain.BatteryStatus](t, mustRunConf(t, []string{"--json", "power", "battery", "--backend", "upower", "get"}, bothEnv...).Stdout)
	if forced.Backend != "upower" || forced.Percent != 50 {
		t.Fatalf("expected forced upower backend, got %+v", forced)
	}

	// Failing upower exits 1 cleanly in JSON mode.
	failEnv := append(append([]envOption(nil), env...), withEnv("UPOWER_FAIL", "1"))
	failRes := runConf(t, []string{"--json", "power", "battery", "--backend", "upower", "get"}, failEnv...)
	assertCleanJSONError(t, failRes, 1, "upower unavailable")
}
