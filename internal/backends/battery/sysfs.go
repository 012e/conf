package battery

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/registry"
)

const sysfsBackendName = "sysfs"

var _ domain.Battery = (*sysfsBackend)(nil)

var errNoSystemBattery = errors.New("no system battery found")

// SysfsFactory returns the registry factory for Linux sysfs battery status.
func SysfsFactory() registry.Factory[domain.Battery] {
	return SysfsFactoryWithBase(useDefaultPowerSupplyBase)
}

// SysfsFactoryWithBase returns the sysfs battery factory reading from baseDir.
func SysfsFactoryWithBase(baseDir string) registry.Factory[domain.Battery] {
	resolveBase := func() string {
		if baseDir != useDefaultPowerSupplyBase {
			return baseDir
		}
		return resolveDefaultPowerSupplyBase()
	}
	return registry.Factory[domain.Battery]{
		Name:     sysfsBackendName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			base := resolveBase()
			names, err := discoverSysfsBatteries(base)
			if err != nil {
				if errors.Is(err, errNoSystemBattery) || errors.Is(err, fs.ErrNotExist) {
					return registry.NotApplicable(err.Error())
				}
				return registry.Fail(err.Error())
			}
			return registry.OK("sysfs battery " + strings.Join(names, ", "))
		},
		New: func() (domain.Battery, error) {
			return &sysfsBackend{baseDir: resolveBase()}, nil
		},
	}
}

type sysfsBackend struct {
	baseDir string
}

func readOptionalTrim(dir, file string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}

func readOptionalFloat(dir, file string) (float64, bool) {
	s, ok := readOptionalTrim(dir, file)
	if !ok || s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func readOptionalInt(dir, file string) (int, bool) {
	s, ok := readOptionalTrim(dir, file)
	if !ok || s == "" {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return v, true
}

func isSystemBatteryDir(dir string) bool {
	typ, ok := readOptionalTrim(dir, "type")
	if !ok || !strings.EqualFold(typ, "Battery") {
		return false
	}
	if scope, ok := readOptionalTrim(dir, "scope"); ok && strings.EqualFold(scope, "Device") {
		return false
	}
	if present, ok := readOptionalTrim(dir, "present"); ok && present == "0" {
		return false
	}
	return true
}

func discoverSysfsBatteries(baseDir string) ([]string, error) {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return nil, fmt.Errorf("no power supply sysfs available: %w", err)
	}
	var names []string
	for _, entry := range entries {
		dir := filepath.Join(baseDir, entry.Name())
		if isSystemBatteryDir(dir) {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%w under %s", errNoSystemBattery, baseDir)
	}
	return names, nil
}

func readSysfsBatteryInfo(dir, name string) domain.BatteryInfo {
	statusRaw, _ := readOptionalTrim(dir, "status")
	info := domain.BatteryInfo{
		Name:  name,
		State: domain.NormalizeBatteryState(statusRaw),
	}

	var voltageUV float64
	if v, ok := readOptionalFloat(dir, "voltage_now"); ok && v > 0 {
		voltageUV = v
	} else if v, ok := readOptionalFloat(dir, "voltage_min_design"); ok && v > 0 {
		voltageUV = v
	}

	var energyWh, energyFullWh float64
	hasEnergy := false
	energyNow, hasENow := readOptionalFloat(dir, "energy_now")
	energyFull, hasEFull := readOptionalFloat(dir, "energy_full")
	energyDesign, hasEDesign := readOptionalFloat(dir, "energy_full_design")

	chargeNow, hasCNow := readOptionalFloat(dir, "charge_now")
	chargeFull, hasCFull := readOptionalFloat(dir, "charge_full")
	chargeDesign, hasCDesign := readOptionalFloat(dir, "charge_full_design")

	if hasENow && hasEFull {
		energyWh = energyNow / 1e6
		energyFullWh = energyFull / 1e6
		hasEnergy = true
		info.EnergyWh = new(round2(energyWh))
		info.EnergyFullWh = new(round2(energyFullWh))
		if hasEDesign && energyDesign > 0 {
			info.EnergyDesignWh = new(round2(energyDesign / 1e6))
		}
	} else if hasCNow && hasCFull && voltageUV > 0 {
		energyWh = (chargeNow * voltageUV) / 1e12
		energyFullWh = (chargeFull * voltageUV) / 1e12
		hasEnergy = true
		info.EnergyWh = new(round2(energyWh))
		info.EnergyFullWh = new(round2(energyFullWh))
		if hasCDesign && chargeDesign > 0 {
			info.EnergyDesignWh = new(round2((chargeDesign * voltageUV) / 1e12))
		}
	}

	var powerW float64
	currentNow, hasCurrentNow := readOptionalFloat(dir, "current_now")
	currentNow = math.Abs(currentNow)
	if powerNow, ok := readOptionalFloat(dir, "power_now"); ok {
		powerW = math.Abs(powerNow) / 1e6
		info.PowerWatts = new(round2(powerW))
	} else if hasCurrentNow && voltageUV > 0 {
		powerW = (currentNow * voltageUV) / 1e12
		info.PowerWatts = new(round2(powerW))
	}

	if capPct, ok := readOptionalInt(dir, "capacity"); ok {
		info.Percent = clampPercent(capPct)
	} else if hasEnergy && energyFullWh > 0 {
		info.Percent = clampPercent(int(math.Round(energyWh / energyFullWh * 100)))
	} else if hasCNow && hasCFull && chargeFull > 0 {
		info.Percent = clampPercent(int(math.Round(chargeNow / chargeFull * 100)))
	}

	if hasEnergy && energyFullWh > 0 && info.EnergyDesignWh != nil && *info.EnergyDesignWh > 0 {
		rawFull := energyFullWh
		rawDesign := *info.EnergyDesignWh
		if hasEDesign && energyDesign > 0 {
			rawDesign = energyDesign / 1e6
		} else if hasCDesign && chargeDesign > 0 && voltageUV > 0 {
			rawDesign = (chargeDesign * voltageUV) / 1e12
		}
		info.HealthPercent = new(clampPercent(int(math.Round(rawFull / rawDesign * 100))))
	} else if hasCFull && chargeFull > 0 && hasCDesign && chargeDesign > 0 {
		info.HealthPercent = new(clampPercent(int(math.Round(chargeFull / chargeDesign * 100))))
	}

	if cycles, ok := readOptionalInt(dir, "cycle_count"); ok && cycles >= 0 {
		info.CycleCount = new(cycles)
	}

	switch info.State {
	case domain.BatteryDischarging:
		if hasEnergy && energyWh > 0 && powerW > 0 {
			info.TimeRemainingSec = new(int(math.Round((energyWh / powerW) * 3600)))
		} else if hasCNow && chargeNow > 0 && hasCurrentNow && currentNow > 0 {
			info.TimeRemainingSec = new(int(math.Round((chargeNow / currentNow) * 3600)))
		}
	case domain.BatteryCharging:
		if hasEnergy && energyFullWh > energyWh && powerW > 0 {
			info.TimeRemainingSec = new(int(math.Round(((energyFullWh - energyWh) / powerW) * 3600)))
		} else if hasCNow && hasCFull && chargeFull > chargeNow && hasCurrentNow && currentNow > 0 {
			info.TimeRemainingSec = new(int(math.Round(((chargeFull - chargeNow) / currentNow) * 3600)))
		}
	}

	return info
}

func (b *sysfsBackend) Status() (domain.BatteryStatus, error) {
	entries, err := os.ReadDir(b.baseDir)
	if err != nil {
		return domain.BatteryStatus{}, fmt.Errorf("no power supply sysfs available: %w", err)
	}

	var (
		sawMains  bool
		acOnline  bool
		batteries []domain.BatteryInfo
	)
	for _, entry := range entries {
		dir := filepath.Join(b.baseDir, entry.Name())
		typ, ok := readOptionalTrim(dir, "type")
		if !ok {
			continue
		}
		if strings.EqualFold(typ, "Mains") {
			if online, ok := readOptionalTrim(dir, "online"); ok {
				switch online {
				case "1":
					sawMains = true
					acOnline = true
				case "0":
					sawMains = true
				}
			}
			continue
		}
		if isSystemBatteryDir(dir) {
			batteries = append(batteries, readSysfsBatteryInfo(dir, entry.Name()))
		}
	}

	if len(batteries) == 0 {
		return domain.BatteryStatus{}, fmt.Errorf("no system battery found under %s", b.baseDir)
	}

	pct, state, timeRem := aggregateBatteries(batteries)
	var src domain.PowerSource
	switch {
	case acOnline:
		src = domain.PowerSourceAC
	case sawMains:
		src = domain.PowerSourceBattery
	default:
		src = inferPowerSource(state)
	}

	return domain.BatteryStatus{
		Backend:          sysfsBackendName,
		PowerSource:      src,
		Percent:          pct,
		State:            state,
		TimeRemainingSec: timeRem,
		Batteries:        batteries,
	}, nil
}
