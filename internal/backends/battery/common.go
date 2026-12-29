package battery

import (
	"math"
	"os"
	"strings"

	"conf/internal/domain"
)

const (
	// DefaultPowerSupplyBase is the default Linux sysfs directory for power supply devices.
	DefaultPowerSupplyBase = "/sys/class/power_supply"
	// EnvBatterySysfsDir overrides DefaultPowerSupplyBase when set.
	EnvBatterySysfsDir = "CONF_BATTERY_SYSFS_DIR"
	// useDefaultPowerSupplyBase tells factories to resolve baseDir via resolveDefaultPowerSupplyBase().
	useDefaultPowerSupplyBase = ""
)

func resolveDefaultPowerSupplyBase() string {
	if v := strings.TrimSpace(os.Getenv(EnvBatterySysfsDir)); v != "" {
		return v
	}
	return DefaultPowerSupplyBase
}

func clampPercent(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func intPtr(v int) *int {
	return &v
}

func floatPtr(v float64) *float64 {
	return &v
}

func inferPowerSource(state domain.BatteryState) domain.PowerSource {
	switch state {
	case domain.BatteryCharging, domain.BatteryFull, domain.BatteryNotCharging:
		return domain.PowerSourceAC
	case domain.BatteryDischarging:
		return domain.PowerSourceBattery
	default:
		return domain.PowerSourceUnknown
	}
}

func aggregateBatteries(batteries []domain.BatteryInfo) (percent int, state domain.BatteryState, timeRemainingSec *int) {
	if len(batteries) == 0 {
		return 0, domain.BatteryUnknown, nil
	}
	if len(batteries) == 1 {
		b := batteries[0]
		var t *int
		if b.TimeRemainingSec != nil {
			v := *b.TimeRemainingSec
			t = &v
		}
		return b.Percent, b.State, t
	}

	// Weighted energy percent when every battery reports EnergyWh and EnergyFullWh > 0.
	allHaveEnergy := true
	var sumEnergy, sumFull float64
	sumPct := 0
	for _, b := range batteries {
		sumPct += b.Percent
		if b.EnergyWh == nil || b.EnergyFullWh == nil || *b.EnergyFullWh <= 0 {
			allHaveEnergy = false
			continue
		}
		sumEnergy += *b.EnergyWh
		sumFull += *b.EnergyFullWh
	}
	if allHaveEnergy && sumFull > 0 {
		percent = clampPercent(int(math.Round(sumEnergy / sumFull * 100)))
	} else {
		percent = clampPercent(int(math.Round(float64(sumPct) / float64(len(batteries)))))
	}

	// Aggregate state precedence.
	hasCharging := false
	hasDischarging := false
	hasNotCharging := false
	hasFull := false
	allFull := true
	for _, b := range batteries {
		switch b.State {
		case domain.BatteryCharging:
			hasCharging = true
			allFull = false
		case domain.BatteryDischarging:
			hasDischarging = true
			allFull = false
		case domain.BatteryNotCharging:
			hasNotCharging = true
			allFull = false
		case domain.BatteryFull:
			hasFull = true
		default:
			allFull = false
		}
	}
	switch {
	case hasCharging:
		state = domain.BatteryCharging
	case hasDischarging:
		state = domain.BatteryDischarging
	case allFull:
		state = domain.BatteryFull
	case hasNotCharging:
		state = domain.BatteryNotCharging
	case hasFull:
		state = domain.BatteryFull
	default:
		state = domain.BatteryUnknown
	}

	// Aggregate time remaining.
	switch state {
	case domain.BatteryDischarging:
		allHaveEnergyNow := true
		var totalEnergyWh, totalPowerW float64
		for _, b := range batteries {
			if b.EnergyWh == nil {
				allHaveEnergyNow = false
			} else {
				totalEnergyWh += *b.EnergyWh
			}
			if b.State == domain.BatteryDischarging && b.PowerWatts != nil && *b.PowerWatts > 0 {
				totalPowerW += *b.PowerWatts
			}
		}
		if allHaveEnergyNow && totalEnergyWh > 0 && totalPowerW > 0 {
			sec := int(math.Round((totalEnergyWh / totalPowerW) * 3600))
			timeRemainingSec = &sec
		}
	case domain.BatteryCharging:
		var remainingWh, totalPowerW float64
		for _, b := range batteries {
			if b.State == domain.BatteryCharging {
				if b.EnergyFullWh != nil && b.EnergyWh != nil && *b.EnergyFullWh > *b.EnergyWh {
					remainingWh += *b.EnergyFullWh - *b.EnergyWh
				}
				if b.PowerWatts != nil && *b.PowerWatts > 0 {
					totalPowerW += *b.PowerWatts
				}
			}
		}
		if remainingWh > 0 && totalPowerW > 0 {
			sec := int(math.Round((remainingWh / totalPowerW) * 3600))
			timeRemainingSec = &sec
		}
	}

	return percent, state, timeRemainingSec
}
