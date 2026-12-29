package domain

import "strings"

// BatteryState is the normalized charging state of a battery.
type BatteryState string

const (
	BatteryCharging    BatteryState = "charging"
	BatteryDischarging BatteryState = "discharging"
	BatteryFull        BatteryState = "full"
	BatteryNotCharging BatteryState = "not-charging"
	BatteryUnknown     BatteryState = "unknown"
)

// PowerSource describes the active system power source.
type PowerSource string

const (
	PowerSourceAC      PowerSource = "ac"
	PowerSourceBattery PowerSource = "battery"
	PowerSourceUnknown PowerSource = "unknown"
)

// BatteryInfo describes a single system battery.
type BatteryInfo struct {
	Name             string       `json:"name"`
	Percent          int          `json:"percent"`
	State            BatteryState `json:"state"`
	TimeRemainingSec *int         `json:"time_remaining_sec,omitempty"`
	PowerWatts       *float64     `json:"power_watts,omitempty"`
	EnergyWh         *float64     `json:"energy_wh,omitempty"`
	EnergyFullWh     *float64     `json:"energy_full_wh,omitempty"`
	EnergyDesignWh   *float64     `json:"energy_design_wh,omitempty"`
	HealthPercent    *int         `json:"health_percent,omitempty"`
	CycleCount       *int         `json:"cycle_count,omitempty"`
}

// BatteryStatus summarizes aggregate and per-battery charge status.
type BatteryStatus struct {
	Backend          string        `json:"backend"`
	PowerSource      PowerSource   `json:"power_source"`
	Percent          int           `json:"percent"`
	State            BatteryState  `json:"state"`
	TimeRemainingSec *int          `json:"time_remaining_sec,omitempty"`
	Batteries        []BatteryInfo `json:"batteries"`
	Warnings         []string      `json:"warnings,omitempty"`
}

// Battery reports system battery charge and power-source status.
type Battery interface {
	Status() (BatteryStatus, error)
}

// NormalizeBatteryState maps raw sysfs/upower state strings to a canonical BatteryState.
func NormalizeBatteryState(raw string) BatteryState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "charging":
		return BatteryCharging
	case "discharging", "pending-discharge", "empty":
		return BatteryDischarging
	case "full", "fully-charged":
		return BatteryFull
	case "not charging", "not-charging", "pending-charge":
		return BatteryNotCharging
	default:
		return BatteryUnknown
	}
}
