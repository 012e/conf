package battery_test

import (
	"os"
	"path/filepath"
	"testing"

	"conf/internal/backends/battery"
	"conf/internal/domain"
	"conf/internal/registry"
)

func writeSupplyFiles(t *testing.T, base, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSysfsProbeFailures(t *testing.T) {
	t.Parallel()
	t.Run("missing dir", func(t *testing.T) {
		t.Parallel()
		f := battery.SysfsFactoryWithBase(filepath.Join(t.TempDir(), "does-not-exist"))
		if res := f.Probe(); res.OK {
			t.Fatalf("expected Probe to fail on missing dir, got OK: %s", res.Reason)
		}
		if res := f.Probe(); res.Kind != registry.KindNotApplicable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("empty dir", func(t *testing.T) {
		t.Parallel()
		f := battery.SysfsFactoryWithBase(t.TempDir())
		if res := f.Probe(); res.OK {
			t.Fatalf("expected Probe to fail on empty dir, got OK: %s", res.Reason)
		}
		if res := f.Probe(); res.Kind != registry.KindNotApplicable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("device-only and absent batteries", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		writeSupplyFiles(t, base, "hidpp_battery_0", map[string]string{
			"type":     "Battery",
			"scope":    "Device",
			"capacity": "90",
		})
		writeSupplyFiles(t, base, "BAT0", map[string]string{
			"type":    "Battery",
			"present": "0",
		})
		writeSupplyFiles(t, base, "AC", map[string]string{
			"type":   "Mains",
			"online": "1",
		})
		f := battery.SysfsFactoryWithBase(base)
		if res := f.Probe(); res.OK {
			t.Fatalf("expected Probe to fail when only Device-scoped or absent batteries exist, got OK: %s", res.Reason)
		}
	})
}

func TestSysfsSingleEnergyBattery(t *testing.T) {
	t.Parallel()
	t.Run("discharging", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		writeSupplyFiles(t, base, "AC", map[string]string{
			"type":   "Mains",
			"online": "0",
		})
		writeSupplyFiles(t, base, "BAT0", map[string]string{
			"type":               "Battery",
			"scope":              "System",
			"present":            "1",
			"status":             "Discharging",
			"capacity":           "80",
			"energy_now":         "40000000",
			"energy_full":        "50000000",
			"energy_full_design": "60000000",
			"power_now":          "10000000",
			"cycle_count":        "42",
		})
		writeSupplyFiles(t, base, "hid_mouse", map[string]string{
			"type":     "Battery",
			"scope":    "Device",
			"capacity": "15",
		})

		f := battery.SysfsFactoryWithBase(base)
		res := f.Probe()
		if !res.OK {
			t.Fatalf("Probe failed: %s", res.Reason)
		}
		b, err := f.New()
		if err != nil {
			t.Fatal(err)
		}
		st, err := b.Status()
		if err != nil {
			t.Fatal(err)
		}
		if st.Backend != "sysfs" || st.PowerSource != domain.PowerSourceBattery || st.Percent != 80 || st.State != domain.BatteryDischarging {
			t.Fatalf("unexpected status: %+v", st)
		}
		if st.TimeRemainingSec == nil || *st.TimeRemainingSec != 4*3600 {
			t.Fatalf("TimeRemainingSec = %v, want %d", st.TimeRemainingSec, 4*3600)
		}
		if len(st.Batteries) != 1 || st.Batteries[0].Name != "BAT0" {
			t.Fatalf("Batteries = %+v, want [BAT0]", st.Batteries)
		}
		bat := st.Batteries[0]
		if bat.PowerWatts == nil || *bat.PowerWatts != 10 {
			t.Errorf("PowerWatts = %v, want 10", bat.PowerWatts)
		}
		if bat.EnergyWh == nil || *bat.EnergyWh != 40 {
			t.Errorf("EnergyWh = %v, want 40", bat.EnergyWh)
		}
		if bat.HealthPercent == nil || *bat.HealthPercent != 83 {
			t.Errorf("HealthPercent = %v, want 83", bat.HealthPercent)
		}
		if bat.CycleCount == nil || *bat.CycleCount != 42 {
			t.Errorf("CycleCount = %v, want 42", bat.CycleCount)
		}
	})

	t.Run("charging", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		writeSupplyFiles(t, base, "AC", map[string]string{
			"type":   "Mains",
			"online": "1",
		})
		writeSupplyFiles(t, base, "BAT0", map[string]string{
			"type":        "Battery",
			"status":      "Charging",
			"capacity":    "50",
			"energy_now":  "25000000",
			"energy_full": "50000000",
			"power_now":   "25000000",
		})
		b, _ := battery.SysfsFactoryWithBase(base).New()
		st, err := b.Status()
		if err != nil {
			t.Fatal(err)
		}
		if st.PowerSource != domain.PowerSourceAC || st.State != domain.BatteryCharging {
			t.Fatalf("unexpected status: %+v", st)
		}
		if st.TimeRemainingSec == nil || *st.TimeRemainingSec != 3600 {
			t.Fatalf("TimeRemainingSec = %v, want 3600", st.TimeRemainingSec)
		}
	})
}

func TestSysfsChargeVoltageAndCapacityOnly(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	writeSupplyFiles(t, base, "BAT0", map[string]string{
		"type":               "Battery",
		"status":             "Discharging",
		"charge_now":         "2000000",
		"charge_full":        "4000000",
		"charge_full_design": "5000000",
		"current_now":        "-1000000",
		"voltage_now":        "12000000",
	})

	b, _ := battery.SysfsFactoryWithBase(base).New()
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.PowerSource != domain.PowerSourceBattery {
		t.Errorf("inferred PowerSource = %q, want battery", st.PowerSource)
	}
	if st.Percent != 50 {
		t.Errorf("Percent = %d, want 50", st.Percent)
	}
	bat := st.Batteries[0]
	if bat.EnergyWh == nil || *bat.EnergyWh != 24 {
		t.Errorf("EnergyWh = %v, want 24", bat.EnergyWh)
	}
	if bat.EnergyFullWh == nil || *bat.EnergyFullWh != 48 {
		t.Errorf("EnergyFullWh = %v, want 48", bat.EnergyFullWh)
	}
	if bat.PowerWatts == nil || *bat.PowerWatts != 12 {
		t.Errorf("PowerWatts = %v, want 12", bat.PowerWatts)
	}
	if bat.HealthPercent == nil || *bat.HealthPercent != 80 {
		t.Errorf("HealthPercent = %v, want 80", bat.HealthPercent)
	}
	if bat.TimeRemainingSec == nil || *bat.TimeRemainingSec != 7200 {
		t.Errorf("TimeRemainingSec = %v, want 7200", bat.TimeRemainingSec)
	}

	// Capacity-only battery with Not charging state.
	base2 := t.TempDir()
	writeSupplyFiles(t, base2, "AC", map[string]string{
		"type":   "Mains",
		"online": "1",
	})
	writeSupplyFiles(t, base2, "BAT0", map[string]string{
		"type":     "Battery",
		"status":   "Not charging",
		"capacity": "80",
	})
	b2, _ := battery.SysfsFactoryWithBase(base2).New()
	st2, err := b2.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st2.State != domain.BatteryNotCharging || st2.PowerSource != domain.PowerSourceAC || st2.Percent != 80 {
		t.Fatalf("unexpected not-charging status: %+v", st2)
	}
	if st2.TimeRemainingSec != nil {
		t.Errorf("expected nil TimeRemainingSec for not-charging, got %v", *st2.TimeRemainingSec)
	}
}

func TestSysfsMultiBatteryAggregationAndEnvOverride(t *testing.T) {
	base := t.TempDir()
	writeSupplyFiles(t, base, "AC", map[string]string{
		"type":   "Mains",
		"online": "0",
	})
	writeSupplyFiles(t, base, "BAT0", map[string]string{
		"type":        "Battery",
		"status":      "Discharging",
		"capacity":    "50",
		"energy_now":  "10000000",
		"energy_full": "20000000",
		"power_now":   "10000000",
	})
	writeSupplyFiles(t, base, "BAT1", map[string]string{
		"type":        "Battery",
		"status":      "Unknown",
		"capacity":    "100",
		"energy_now":  "80000000",
		"energy_full": "80000000",
	})

	t.Setenv(battery.EnvBatterySysfsDir, base)
	f := battery.SysfsFactory()
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe failed with env override: %s", res.Reason)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	// Weighted: (10 + 80) / (20 + 80) = 90%.
	if st.Percent != 90 {
		t.Errorf("Percent = %d, want 90", st.Percent)
	}
	if st.State != domain.BatteryDischarging {
		t.Errorf("State = %q, want discharging", st.State)
	}
	// Total energy = 90 Wh, discharging power = 10 W => 9h.
	if st.TimeRemainingSec == nil || *st.TimeRemainingSec != 9*3600 {
		t.Errorf("TimeRemainingSec = %v, want %d", st.TimeRemainingSec, 9*3600)
	}
	if len(st.Batteries) != 2 {
		t.Fatalf("expected 2 batteries, got %d", len(st.Batteries))
	}
}
