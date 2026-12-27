package app

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/domain"
	"conf/internal/term"
)

func (a *App) newPowerCmd() *cobra.Command {
	formatProfile := func(p term.Palette, prof string) string {
		switch prof {
		case "performance":
			return p.Warn(prof)
		case "power-saver":
			return p.OK(prof)
		default:
			return prof
		}
	}

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Power.Detect(a.overrideFor("power"))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		a.printWarnings(st.Warnings)
		p := a.palette(a.Stdout)
		fmt.Fprintf(a.Stdout, "%s  (available: %s)\n", formatProfile(p, st.Profile), strings.Join(st.Profiles, ", "))
		return nil
	}

	profileCmd := &cobra.Command{
		Use:   "profile",
		Short: "List, get, or set the power profile",
	}
	profileCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List available power profiles",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Power.Detect(a.overrideFor("power"))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(st.Profiles)
				}
				a.printWarnings(st.Warnings)
				p := a.palette(a.Stdout)
				for _, prof := range st.Profiles {
					if prof == st.Profile {
						fmt.Fprintf(a.Stdout, "%s %s\n", p.OKBold("*"), formatProfile(p, prof))
					} else {
						fmt.Fprintf(a.Stdout, "  %s\n", formatProfile(p, prof))
					}
				}
				return nil
			},
		},
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Get active power profile",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Power.Detect(a.overrideFor("power"))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]string{"profile": st.Profile})
				}
				a.printWarnings(st.Warnings)
				fmt.Fprintln(a.Stdout, formatProfile(a.palette(a.Stdout), st.Profile))
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <name>",
			Short: "Set active power profile",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Power.Detect(a.overrideFor("power"))
				if err != nil {
					return err
				}
				cur, err := b.SetProfile(args[0])
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]string{"profile": cur})
				}
				fmt.Fprintln(a.Stdout, formatProfile(a.palette(a.Stdout), cur))
				return nil
			},
		},
	)

	cmd := &cobra.Command{
		Use:   "power",
		Short: "Switch between power profiles",
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show active and available power profiles", RunE: statusRun},
		profileCmd,
	)
	return cmd
}

func (a *App) newNetCmd() *cobra.Command {
	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Net.Detect(a.overrideFor("net"))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		p := a.palette(a.Stdout)
		rows := make([][]string, 0, len(st.Active))
		for _, c := range st.Active {
			rows = append(rows, []string{c.Name, c.Type, c.Device})
		}
		fmt.Fprintln(a.Stdout, p.Table([]string{"NAME", "TYPE", "DEVICE"}, rows, tableOpts(a.Stdout)...))
		return nil
	}

	cmd := &cobra.Command{
		Use:     "net",
		Aliases: []string{"network"},
		Short:   "Show active network connections",
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Aliases: []string{"active"}, Short: "Show active connections", RunE: statusRun},
	)
	return cmd
}

func (a *App) newBTCmd() *cobra.Command {
	printBT := func(st domain.BluetoothStatus) error {
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		p := a.palette(a.Stdout)
		state := p.Warn("off")
		if st.Powered {
			state = p.OK("on")
		}
		fmt.Fprintf(a.Stdout, "bluetooth: %s  (%s %s)\n", state, st.Name, st.Controller)
		return nil
	}

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.BT.Detect(a.overrideFor("bt"))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		return printBT(st)
	}

	powerCmd := newBoolSwitchCmd(boolSwitchSpec{
		use:     "power",
		short:   "Turn Bluetooth on, off, or check its power state",
		getDesc: "Show whether Bluetooth is powered on",
		onDesc:  "Turn Bluetooth on",
		offDesc: "Turn Bluetooth off",
		togDesc: "Toggle Bluetooth power",
		get: func() error {
			b, _, err := a.BT.Detect(a.overrideFor("bt"))
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printBT(st)
		},
		set: func(mode string) error {
			b, _, err := a.BT.Detect(a.overrideFor("bt"))
			if err != nil {
				return err
			}
			st, err := b.SetPower(mode)
			if err != nil {
				return err
			}
			return printBT(st)
		},
	})

	cmd := &cobra.Command{
		Use:     "bluetooth",
		Aliases: []string{"bt"},
		Short:   "Turn Bluetooth on/off and check its status",
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show whether Bluetooth is on or off", RunE: statusRun},
		powerCmd,
	)
	return cmd
}

func (a *App) newNotifyCmd() *cobra.Command {
	printState := func(paused bool) error {
		p := a.palette(a.Stdout)
		if paused {
			fmt.Fprintln(a.Stdout, p.Warn("paused"))
		} else {
			fmt.Fprintln(a.Stdout, p.OK("active"))
		}
		return nil
	}

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Notify.Detect(a.overrideFor("notify"))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		return printState(st.Paused)
	}

	pauseCmd := newBoolSwitchCmd(boolSwitchSpec{
		use:     "pause",
		aliases: []string{"paused", "dnd"},
		short:   "Pause, resume, or check notification pause state",
		getDesc: "Show whether notifications are paused",
		onDesc:  "Pause notifications",
		offDesc: "Resume notifications",
		togDesc: "Toggle notification pause state",
		get: func() error {
			b, _, err := a.Notify.Detect(a.overrideFor("notify"))
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			if a.jsonOutput {
				return a.emitJSON(map[string]bool{"paused": st.Paused})
			}
			return printState(st.Paused)
		},
		set: func(mode string) error {
			b, _, err := a.Notify.Detect(a.overrideFor("notify"))
			if err != nil {
				return err
			}
			paused, err := b.SetPaused(mode)
			if err != nil {
				return err
			}
			if a.jsonOutput {
				return a.emitJSON(map[string]bool{"paused": paused})
			}
			return printState(paused)
		},
	})

	closeCmd := &cobra.Command{
		Use:   "close",
		Short: "Close all active notifications",
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := a.Notify.Detect(a.overrideFor("notify"))
			if err != nil {
				return err
			}
			if err := b.CloseAll(); err != nil {
				return err
			}
			if a.jsonOutput {
				return a.emitJSON(map[string]bool{"closed_all": true})
			}
			fmt.Fprintln(a.Stdout, "closed all notifications")
			return nil
		},
	}

	cmd := &cobra.Command{
		Use:     "notify",
		Aliases: []string{"notifications"},
		Short:   "Pause, resume, or clear notifications",
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show whether notifications are paused", RunE: statusRun},
		pauseCmd,
		closeCmd,
	)
	return cmd
}
