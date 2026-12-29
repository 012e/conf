package power

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

func newBatteryCmd(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Battery, error) {
		b, _, err := env.Battery.Detect(env.OverrideFor(domain.DomainBattery, override))
		return b, err
	}

	batteryCmd := &cobra.Command{
		Use:   "battery",
		Short: "Inspect battery charge and status",
	}
	cli.AddBackendFlag(batteryCmd, &override, domain.DomainBattery)

	batteryGetCmd := &cobra.Command{
		Use:   "get [name]",
		Short: "Get current battery level and status",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}

			selected := ""
			if len(args) == 1 {
				selected = strings.TrimSpace(args[0])
			} else if def := env.Config.GetDefault(config.DefaultBattery, ""); def != "" {
				selected = def
			}

			if selected != "" {
				bat, err := findBattery(st.Batteries, selected)
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(bat)
				}
				env.PrintWarnings(st.Warnings)
				p := env.Palette(env.Stdout)
				_, err = fmt.Fprintln(env.Stdout, formatBatterySummary(p, bat.Percent, bat.State, bat.TimeRemainingSec, domain.PowerSourceUnknown))
				return err
			}

			if env.JSONOutput {
				st.Batteries = cli.NonNilSlice(st.Batteries)
				return env.EmitJSON(st)
			}
			env.PrintWarnings(st.Warnings)
			p := env.Palette(env.Stdout)
			_, err = fmt.Fprintln(env.Stdout, formatBatterySummary(p, st.Percent, st.State, st.TimeRemainingSec, st.PowerSource))
			return err
		},
	}

	batteryListCmd := &cobra.Command{
		Use:   "list",
		Short: "List detected batteries",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(st.Batteries))
			}
			env.PrintWarnings(st.Warnings)
			p := env.Palette(env.Stdout)
			rows := make([][]string, 0, len(st.Batteries))
			for _, bat := range st.Batteries {
				powerStr := "-"
				if bat.PowerWatts != nil {
					powerStr = fmt.Sprintf("%.1fW", *bat.PowerWatts)
				}
				timeStr := "-"
				if bat.TimeRemainingSec != nil && *bat.TimeRemainingSec > 0 {
					timeStr = formatBatteryDuration(*bat.TimeRemainingSec)
				}
				healthStr := "-"
				if bat.HealthPercent != nil {
					healthStr = fmt.Sprintf("%d%%", *bat.HealthPercent)
				}
				rows = append(rows, []string{
					bat.Name,
					formatBatteryPercent(p, bat.Percent, bat.State),
					formatBatteryStateLabel(bat.State),
					powerStr,
					timeStr,
					healthStr,
				})
			}
			_, err = fmt.Fprintln(env.Stdout, p.Table(
				[]string{"NAME", "PERCENT", "STATE", "POWER", "TIME", "HEALTH"},
				rows,
				cli.TableOpts(env.Stdout, term.RightAlign(1, 3, 5), term.NoWrap(0, 1, 2, 3, 4, 5))...,
			))
			return err
		},
	}

	batteryCmd.AddCommand(batteryGetCmd, batteryListCmd)
	return batteryCmd
}

func findBattery(batteries []domain.BatteryInfo, name string) (domain.BatteryInfo, error) {
	avail := make([]string, 0, len(batteries))
	for _, b := range batteries {
		if strings.EqualFold(b.Name, name) {
			return b, nil
		}
		avail = append(avail, b.Name)
	}
	if len(avail) == 0 {
		return domain.BatteryInfo{}, fmt.Errorf("battery %q not found", name)
	}
	return domain.BatteryInfo{}, fmt.Errorf("battery %q not found (available: %s)", name, strings.Join(avail, ", "))
}

func formatBatteryPercent(p term.Palette, pct int, state domain.BatteryState) string {
	s := fmt.Sprintf("%d%%", pct)
	switch {
	case state == domain.BatteryCharging || state == domain.BatteryFull:
		return p.OK(s)
	case pct <= 10:
		return p.ErrBold(s)
	case pct <= 20:
		return p.Warn(s)
	default:
		return s
	}
}

func formatBatteryStateLabel(state domain.BatteryState) string {
	if state == domain.BatteryNotCharging {
		return "not charging"
	}
	return string(state)
}

func formatBatteryDuration(sec int) string {
	h := sec / 3600
	m := (sec % 3600) / 60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	default:
		return "<1m"
	}
}

func formatBatterySummary(p term.Palette, pct int, state domain.BatteryState, timeRemSec *int, src domain.PowerSource) string {
	details := []string{formatBatteryStateLabel(state)}
	if timeRemSec != nil && *timeRemSec > 0 {
		switch state {
		case domain.BatteryDischarging:
			details = append(details, formatBatteryDuration(*timeRemSec)+" remaining")
		case domain.BatteryCharging:
			details = append(details, formatBatteryDuration(*timeRemSec)+" to full")
		}
	} else if src == domain.PowerSourceAC && (state == domain.BatteryFull || state == domain.BatteryNotCharging || state == domain.BatteryUnknown) {
		details = append(details, "AC")
	}
	return fmt.Sprintf("%s (%s)", formatBatteryPercent(p, pct, state), strings.Join(details, ", "))
}
