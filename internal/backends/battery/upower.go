package battery

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const upowerBackendName = "upower"

var _ domain.Battery = (*upowerBackend)(nil)

// UpowerFactory returns the registry factory for UPower battery status.
func UpowerFactory(r execx.Runner) registry.Factory[domain.Battery] {
	if r == nil {
		r = execx.Default
	}
	return registry.Factory[domain.Battery]{
		Name:     upowerBackendName,
		Priority: 90,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, upowerBackendName); !ok {
				return registry.Fail("upower not found in PATH")
			}
			out, err := r.Run(upowerBackendName, "-e")
			if err != nil {
				return registry.Fail("upower unavailable: " + err.Error())
			}
			bats, _, _ := classifyUpowerPaths(out)
			if len(bats) == 0 {
				return registry.Fail("no system battery found via upower")
			}
			noun := "battery"
			if len(bats) > 1 {
				noun = "batteries"
			}
			return registry.OK(fmt.Sprintf("upower active (%d %s)", len(bats), noun))
		},
		New: func() (domain.Battery, error) {
			return &upowerBackend{r: r}, nil
		},
	}
}

type upowerBackend struct {
	r execx.Runner
}

func classifyUpowerPaths(out string) (batteryPaths, linePowerPaths []string, displayDevicePath string) {
	for _, raw := range strings.Split(out, "\n") {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		switch {
		case strings.HasSuffix(p, "/DisplayDevice"):
			displayDevicePath = p
		case strings.Contains(p, "/battery_"):
			batteryPaths = append(batteryPaths, p)
		case strings.Contains(p, "/line_power_"):
			linePowerPaths = append(linePowerPaths, p)
		}
	}
	return batteryPaths, linePowerPaths, displayDevicePath
}

func parseUpowerFields(out string) map[string]string {
	fields := map[string]string{}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if _, exists := fields[key]; !exists {
			fields[key] = val
		}
	}
	return fields
}

func parseUpowerNumber(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	s = strings.TrimSuffix(s, "%")
	parts := strings.Fields(s)
	if len(parts) == 0 {
		return 0, false
	}
	numStr := strings.ReplaceAll(parts[0], ",", ".")
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseUpowerDurationSec(raw string) (int, bool) {
	parts := strings.Fields(strings.TrimSpace(raw))
	if len(parts) < 2 {
		return 0, false
	}
	numStr := strings.ReplaceAll(parts[0], ",", ".")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0, false
	}
	unit := strings.ToLower(parts[1])
	switch {
	case strings.HasPrefix(unit, "hour"):
		return int(math.Round(val * 3600)), true
	case strings.HasPrefix(unit, "minute"):
		return int(math.Round(val * 60)), true
	case strings.HasPrefix(unit, "second"):
		return int(math.Round(val)), true
	default:
		return 0, false
	}
}

func parseUpowerBatteryName(path string, fields map[string]string) string {
	if np := strings.TrimSpace(fields["native-path"]); np != "" {
		return np
	}
	if _, after, ok := strings.Cut(path, "/battery_"); ok && after != "" {
		return after
	}
	return path
}

func parseUpowerBattery(path string, fields map[string]string) (domain.BatteryInfo, bool) {
	if strings.EqualFold(fields["power supply"], "no") {
		return domain.BatteryInfo{}, false
	}
	if strings.EqualFold(fields["present"], "no") {
		return domain.BatteryInfo{}, false
	}

	info := domain.BatteryInfo{
		Name:  parseUpowerBatteryName(path, fields),
		State: domain.NormalizeBatteryState(fields["state"]),
	}

	if v, ok := parseUpowerNumber(fields["percentage"]); ok {
		info.Percent = clampPercent(int(math.Round(v)))
	}

	switch info.State {
	case domain.BatteryDischarging:
		if sec, ok := parseUpowerDurationSec(fields["time to empty"]); ok {
			info.TimeRemainingSec = intPtr(sec)
		}
	case domain.BatteryCharging:
		if sec, ok := parseUpowerDurationSec(fields["time to full"]); ok {
			info.TimeRemainingSec = intPtr(sec)
		}
	}

	if v, ok := parseUpowerNumber(fields["energy-rate"]); ok && v >= 0 {
		info.PowerWatts = floatPtr(round2(v))
	}
	var eFull, eDesign float64
	var hasEFull, hasEDesign bool
	if v, ok := parseUpowerNumber(fields["energy"]); ok && v >= 0 {
		info.EnergyWh = floatPtr(round2(v))
	}
	if v, ok := parseUpowerNumber(fields["energy-full"]); ok && v >= 0 {
		eFull = v
		hasEFull = true
		info.EnergyFullWh = floatPtr(round2(v))
	}
	if v, ok := parseUpowerNumber(fields["energy-full-design"]); ok && v > 0 {
		eDesign = v
		hasEDesign = true
		info.EnergyDesignWh = floatPtr(round2(v))
	}

	if v, ok := parseUpowerNumber(fields["capacity"]); ok && v >= 0 {
		info.HealthPercent = intPtr(clampPercent(int(math.Round(v))))
	} else if hasEFull && hasEDesign && eDesign > 0 {
		info.HealthPercent = intPtr(clampPercent(int(math.Round((eFull / eDesign) * 100))))
	}

	if rawCycles := strings.TrimSpace(fields["charge-cycles"]); rawCycles != "" && !strings.EqualFold(rawCycles, "N/A") {
		if cycles, err := strconv.Atoi(rawCycles); err == nil && cycles >= 0 {
			info.CycleCount = intPtr(cycles)
		}
	}

	return info, true
}

func (b *upowerBackend) Status() (domain.BatteryStatus, error) {
	out, err := b.r.Run(upowerBackendName, "-e")
	if err != nil {
		return domain.BatteryStatus{}, fmt.Errorf("upower unavailable: %w", err)
	}
	batPaths, linePaths, displayPath := classifyUpowerPaths(out)
	if len(batPaths) == 0 {
		return domain.BatteryStatus{}, fmt.Errorf("no system battery found via upower")
	}

	var (
		batteries []domain.BatteryInfo
		warnings  []string
	)
	for _, p := range batPaths {
		infoOut, err := b.r.Run(upowerBackendName, "-i", p)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("failed to query %s: %v", p, err))
			continue
		}
		fields := parseUpowerFields(infoOut)
		if info, ok := parseUpowerBattery(p, fields); ok {
			batteries = append(batteries, info)
		}
	}
	if len(batteries) == 0 {
		return domain.BatteryStatus{}, fmt.Errorf("no system battery found via upower")
	}

	var (
		sawMains bool
		acOnline bool
	)
	for _, p := range linePaths {
		infoOut, err := b.r.Run(upowerBackendName, "-i", p)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("failed to query %s: %v", p, err))
			continue
		}
		fields := parseUpowerFields(infoOut)
		switch strings.ToLower(fields["online"]) {
		case "yes":
			sawMains = true
			acOnline = true
		case "no":
			sawMains = true
		}
	}

	pct, state, timeRem := aggregateBatteries(batteries)

	if displayPath != "" {
		if infoOut, err := b.r.Run(upowerBackendName, "-i", displayPath); err == nil {
			fields := parseUpowerFields(infoOut)
			if !strings.EqualFold(fields["present"], "no") {
				if v, ok := parseUpowerNumber(fields["percentage"]); ok {
					pct = clampPercent(int(math.Round(v)))
				}
				if s := domain.NormalizeBatteryState(fields["state"]); s != domain.BatteryUnknown {
					state = s
				}
				switch state {
				case domain.BatteryDischarging:
					if sec, ok := parseUpowerDurationSec(fields["time to empty"]); ok {
						timeRem = intPtr(sec)
					}
				case domain.BatteryCharging:
					if sec, ok := parseUpowerDurationSec(fields["time to full"]); ok {
						timeRem = intPtr(sec)
					}
				default:
					timeRem = nil
				}
			}
		} else {
			warnings = append(warnings, fmt.Sprintf("failed to query %s: %v", displayPath, err))
		}
	}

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
		Backend:          upowerBackendName,
		PowerSource:      src,
		Percent:          pct,
		State:            state,
		TimeRemainingSec: timeRem,
		Batteries:        batteries,
		Warnings:         warnings,
	}, nil
}
