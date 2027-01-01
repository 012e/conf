package battery_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/battery"
	"conf/internal/domain"
	"conf/internal/registry"
)

type mockRunner struct {
	bins map[string]string
	run  func(name string, args ...string) (string, error)
}

func (m mockRunner) LookPath(file string) (string, error) {
	if p, ok := m.bins[file]; ok {
		return p, nil
	}
	return "", errors.New("not found")
}

func (m mockRunner) Run(name string, args ...string) (string, error) {
	return m.run(name, args...)
}

func TestUpowerProbe(t *testing.T) {
	t.Parallel()
	t.Run("missing binary", func(t *testing.T) {
		t.Parallel()
		f := battery.UpowerFactory(mockRunner{bins: map[string]string{}})
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "not found in PATH") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindMissing || res.Tool != "upower" {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("upower error", func(t *testing.T) {
		t.Parallel()
		f := battery.UpowerFactory(mockRunner{
			bins: map[string]string{"upower": "/usr/bin/upower"},
			run: func(string, ...string) (string, error) {
				return "", errors.New("bus error")
			},
		})
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "upower unavailable") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindUnreachable || res.Tool != "upower" {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("no system battery", func(t *testing.T) {
		t.Parallel()
		f := battery.UpowerFactory(mockRunner{
			bins: map[string]string{"upower": "/usr/bin/upower"},
			run: func(string, ...string) (string, error) {
				return "/org/freedesktop/UPower/devices/line_power_AC\n/org/freedesktop/UPower/devices/DisplayDevice\n", nil
			},
		})
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "no system battery") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindNotApplicable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("ok", func(t *testing.T) {
		t.Parallel()
		f := battery.UpowerFactory(mockRunner{
			bins: map[string]string{"upower": "/usr/bin/upower"},
			run: func(string, ...string) (string, error) {
				return "/org/freedesktop/UPower/devices/battery_BAT0\n/org/freedesktop/UPower/devices/battery_BAT1\n", nil
			},
		})
		res := f.Probe()
		if !res.OK || !strings.Contains(res.Reason, "2 batteries") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})
}

func TestUpowerStatusWithDisplayDevice(t *testing.T) {
	t.Parallel()
	r := mockRunner{
		bins: map[string]string{"upower": "/usr/bin/upower"},
		run: func(_ string, args ...string) (string, error) {
			if len(args) == 1 && args[0] == "-e" {
				return strings.Join([]string{
					"/org/freedesktop/UPower/devices/line_power_AC",
					"/org/freedesktop/UPower/devices/battery_BAT0",
					"/org/freedesktop/UPower/devices/battery_mouse",
					"/org/freedesktop/UPower/devices/DisplayDevice",
				}, "\n"), nil
			}
			if len(args) == 2 && args[0] == "-i" {
				switch args[1] {
				case "/org/freedesktop/UPower/devices/battery_BAT0":
					return `
  native-path:          BAT0
  power supply:         yes
  present:              yes
  state:                discharging
  energy:               36.5 Wh
  energy-full:          45.0 Wh
  energy-full-design:   50.0 Wh
  energy-rate:          10.2 W
  time to empty:        3.5 hours
  percentage:           81%
  capacity:             90%
  charge-cycles:        120
`, nil
				case "/org/freedesktop/UPower/devices/battery_mouse":
					return `
  native-path:          hidpp_battery_0
  power supply:         no
  present:              yes
  percentage:           40%
`, nil
				case "/org/freedesktop/UPower/devices/line_power_AC":
					return `
  power supply:         yes
  online:               no
`, nil
				case "/org/freedesktop/UPower/devices/DisplayDevice":
					return `
  power supply:         yes
  present:              yes
  state:                discharging
  time to empty:        42 minutes
  percentage:           80%
`, nil
				}
			}
			return "", errors.New("unexpected call")
		},
	}

	b, err := battery.UpowerFactory(r).New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Backend != "upower" || st.PowerSource != domain.PowerSourceBattery {
		t.Fatalf("unexpected status: %+v", st)
	}
	// DisplayDevice overrides aggregate values.
	if st.Percent != 80 || st.State != domain.BatteryDischarging {
		t.Fatalf("aggregate mismatch: %+v", st)
	}
	if st.TimeRemainingSec == nil || *st.TimeRemainingSec != 42*60 {
		t.Fatalf("TimeRemainingSec = %v, want %d", st.TimeRemainingSec, 42*60)
	}
	if len(st.Batteries) != 1 || st.Batteries[0].Name != "BAT0" {
		t.Fatalf("Batteries = %+v, want [BAT0]", st.Batteries)
	}
	bat := st.Batteries[0]
	if bat.TimeRemainingSec == nil || *bat.TimeRemainingSec != 12600 {
		t.Errorf("BAT0 TimeRemainingSec = %v, want 12600", bat.TimeRemainingSec)
	}
	if bat.PowerWatts == nil || *bat.PowerWatts != 10.2 {
		t.Errorf("BAT0 PowerWatts = %v, want 10.2", bat.PowerWatts)
	}
	if bat.HealthPercent == nil || *bat.HealthPercent != 90 {
		t.Errorf("BAT0 HealthPercent = %v, want 90", bat.HealthPercent)
	}
	if bat.CycleCount == nil || *bat.CycleCount != 120 {
		t.Errorf("BAT0 CycleCount = %v, want 120", bat.CycleCount)
	}
}

func TestUpowerMultiBatteryWithoutDisplayDevice(t *testing.T) {
	t.Parallel()
	r := mockRunner{
		bins: map[string]string{"upower": "/usr/bin/upower"},
		run: func(_ string, args ...string) (string, error) {
			if len(args) == 1 && args[0] == "-e" {
				return "/org/freedesktop/UPower/devices/battery_BAT0\n/org/freedesktop/UPower/devices/battery_BAT1\n", nil
			}
			switch args[1] {
			case "/org/freedesktop/UPower/devices/battery_BAT0":
				return `
  power supply:         yes
  state:                charging
  energy:               10 Wh
  energy-full:          20 Wh
  energy-rate:          20 W
  time to full:         30 minutes
  percentage:           50%
  charge-cycles:        N/A
`, nil
			case "/org/freedesktop/UPower/devices/battery_BAT1":
				return `
  power supply:         yes
  state:                fully-charged
  energy:               40 Wh
  energy-full:          40 Wh
  energy-full-design:   50 Wh
  percentage:           100%
`, nil
			}
			return "", errors.New("unexpected call")
		},
	}

	b, _ := battery.UpowerFactory(r).New()
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.PowerSource != domain.PowerSourceAC || st.State != domain.BatteryCharging {
		t.Fatalf("unexpected status: %+v", st)
	}
	// Weighted: (10+40)/(20+40) = 83%.
	if st.Percent != 83 {
		t.Errorf("Percent = %d, want 83", st.Percent)
	}
	if st.TimeRemainingSec == nil || *st.TimeRemainingSec != 1800 {
		t.Errorf("TimeRemainingSec = %v, want 1800", st.TimeRemainingSec)
	}
	if st.Batteries[0].CycleCount != nil {
		t.Errorf("expected nil CycleCount for N/A, got %v", *st.Batteries[0].CycleCount)
	}
	if st.Batteries[1].HealthPercent == nil || *st.Batteries[1].HealthPercent != 80 {
		t.Errorf("expected BAT1 HealthPercent=80 fallback from energy-full/design, got %v", st.Batteries[1].HealthPercent)
	}
}
