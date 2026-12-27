package app

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/domain"
)

func (a *App) newDisplayCmd() *cobra.Command {
	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Display.Detect(a.overrideFor("display"))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		if st.DPMS == nil && a.DPMS != nil {
			if db, _, err := a.DPMS.Detect(a.overrideFor("dpms")); err == nil {
				if d, err := db.GetDPMS(); err == nil {
					st.DPMS = &d
				}
			}
		}
		if st.Brightness == nil && a.Backlight != nil {
			if bb, _, err := a.Backlight.Detect(a.overrideFor("backlight")); err == nil {
				if br, err := bb.GetBrightness(); err == nil {
					st.Brightness = &br
				}
			}
		}
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		a.printWarnings(st.Warnings)
		p := a.palette(a.Stdout)
		var rows [][]string
		for _, o := range st.Outputs {
			if !o.Connected {
				continue
			}
			prim := ""
			if o.Primary {
				prim = p.OK("primary")
			}
			rows = append(rows, []string{o.Name, o.Resolution, o.Refresh, prim})
		}
		if len(rows) > 0 {
			fmt.Fprintln(a.Stdout, p.Table([]string{"MONITOR", "RESOLUTION", "REFRESH", "ROLE"}, rows, tableOpts(a.Stdout)...))
		}
		if st.ActiveProfile != "" {
			fmt.Fprintf(a.Stdout, "profile: %s\n", st.ActiveProfile)
		}
		if st.DPMS != nil {
			dpmsStr := p.Warn("off")
			if st.DPMS.Enabled {
				dpmsStr = p.OK("on")
			}
			ssStr := p.Warn("off")
			if st.DPMS.ScreenSaver {
				ssStr = p.OK("on")
			}
			fmt.Fprintf(a.Stdout, "screen sleep: %s (off=%ds)  screensaver: %s\n", dpmsStr, st.DPMS.OffSec, ssStr)
		}
		if st.Brightness != nil {
			fmt.Fprintf(a.Stdout, "brightness: %d%% (%s)\n", st.Brightness.Percent, st.Brightness.Device)
		}
		return nil
	}

	listMonitorsRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Display.Detect(a.overrideFor("display"))
		if err != nil {
			return err
		}
		outs, err := b.ListOutputs()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(outs)
		}
		p := a.palette(a.Stdout)
		rows := make([][]string, 0, len(outs))
		for _, o := range outs {
			state := "disconnected"
			res := "-"
			ref := "-"
			if o.Connected {
				state = p.OK("connected")
				if o.Resolution != "" {
					res = o.Resolution
				}
				if o.Refresh != "" {
					ref = o.Refresh
				}
			}
			rows = append(rows, []string{o.Name, state, res, ref})
		}
		fmt.Fprintln(a.Stdout, p.Table([]string{"MONITOR", "STATUS", "RESOLUTION", "REFRESH"}, rows, tableOpts(a.Stdout)...))
		return nil
	}

	monitorCmd := &cobra.Command{
		Use:     "monitor",
		Aliases: []string{"output"},
		Short:   "Inspect connected and disconnected monitors",
	}
	monitorCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List connected and disconnected monitors",
			Args:  cobra.NoArgs,
			RunE:  listMonitorsRun,
		},
	)

	monitorsLegacyCmd := &cobra.Command{
		Use:        "monitors",
		Aliases:    []string{"outputs"},
		Short:      "List connected and disconnected monitors",
		Deprecated: "use `conf display monitor list` instead",
		Hidden:     true,
		Args:       cobra.NoArgs,
		RunE:       listMonitorsRun,
	}

	newProfileListCmd := func(use, deprecated string, hidden bool) *cobra.Command {
		var detectedOnly bool
		var detectedIgnoreLid bool
		c := &cobra.Command{
			Use:        use,
			Short:      "List saved monitor profiles",
			Deprecated: deprecated,
			Hidden:     hidden,
			Args:       cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Display.Detect(a.overrideFor("display"))
				if err != nil {
					return err
				}
				var profiles []string
				if detectedOnly {
					profiles, err = b.DetectedProfiles(detectedIgnoreLid)
				} else {
					profiles, err = b.ListProfiles()
				}
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(profiles)
				}
				for _, prof := range profiles {
					fmt.Fprintln(a.Stdout, prof)
				}
				return nil
			},
		}
		c.Flags().BoolVar(&detectedOnly, "detected", false, "Only list profiles matching connected monitors")
		c.Flags().BoolVar(&detectedIgnoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
		return c
	}

	newProfileApplyCmd := func(deprecated string, hidden bool) *cobra.Command {
		var applyOpts domain.DisplayApplyOptions
		var applySkip string
		c := &cobra.Command{
			Use:        "apply <profile>",
			Short:      "Apply a saved monitor profile",
			Deprecated: deprecated,
			Hidden:     hidden,
			Args:       cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Display.Detect(a.overrideFor("display"))
				if err != nil {
					return err
				}
				opts := applyOpts
				if applySkip != "" {
					opts.Skip = strings.Split(applySkip, ",")
				}
				res, err := b.ApplyProfile(args[0], opts)
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(res)
				}
				if opts.DryRun {
					for _, action := range res.Actions {
						fmt.Fprintln(a.Stdout, action)
					}
					return nil
				}
				fmt.Fprintf(a.Stdout, "applied display profile: %s\n", res.Profile)
				return nil
			},
		}
		c.Flags().BoolVar(&applyOpts.DryRun, "dry-run", false, "Preview planned display changes without applying them")
		c.Flags().BoolVar(&applyOpts.IgnoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
		c.Flags().StringVar(&applySkip, "skip-options", "", "Comma-separated display attributes to skip when applying")
		return c
	}

	newProfileAutoCmd := func(deprecated string, hidden bool) *cobra.Command {
		var autoOpts domain.DisplayApplyOptions
		var autoSkip string
		c := &cobra.Command{
			Use:        "auto",
			Aliases:    []string{"change"},
			Short:      "Automatically select and apply the matching monitor profile",
			Deprecated: deprecated,
			Hidden:     hidden,
			Args:       cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Display.Detect(a.overrideFor("display"))
				if err != nil {
					return err
				}
				opts := autoOpts
				if autoSkip != "" {
					opts.Skip = strings.Split(autoSkip, ",")
				}
				res, err := b.AutoProfile(opts)
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(res)
				}
				if opts.DryRun && res.Changed {
					for _, action := range res.Actions {
						fmt.Fprintln(a.Stdout, action)
					}
					return nil
				}
				switch {
				case res.Profile == "":
					fmt.Fprintln(a.Stdout, "no matching monitor profile")
				case res.Changed:
					label := "applied display profile:"
					if res.Fallback {
						label = "applied fallback profile:"
					}
					fmt.Fprintf(a.Stdout, "%s %s\n", label, res.Profile)
				default:
					fmt.Fprintf(a.Stdout, "display profile already active: %s\n", res.Profile)
				}
				return nil
			},
		}
		c.Flags().StringVarP(&autoOpts.DefaultProfile, "default", "d", "", "Fallback profile when no connected layout matches")
		c.Flags().BoolVar(&autoOpts.Force, "force", false, "Re-apply even if the matching profile is already active")
		c.Flags().BoolVar(&autoOpts.DryRun, "dry-run", false, "Preview planned display changes without applying them")
		c.Flags().BoolVar(&autoOpts.IgnoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
		c.Flags().StringVar(&autoSkip, "skip-options", "", "Comma-separated display attributes to skip when applying")
		return c
	}

	newProfileSaveCmd := func(deprecated string, hidden bool) *cobra.Command {
		var saveForce bool
		var saveIgnoreLid bool
		c := &cobra.Command{
			Use:        "save <profile>",
			Short:      "Save the current monitor layout as a profile",
			Deprecated: deprecated,
			Hidden:     hidden,
			Args:       cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Display.Detect(a.overrideFor("display"))
				if err != nil {
					return err
				}
				if err := b.SaveProfile(args[0], saveForce, saveIgnoreLid); err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]string{"saved": args[0]})
				}
				fmt.Fprintf(a.Stdout, "saved display profile: %s\n", args[0])
				return nil
			},
		}
		c.Flags().BoolVar(&saveForce, "force", false, "Overwrite an existing profile")
		c.Flags().BoolVar(&saveIgnoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
		return c
	}

	newProfileRemoveCmd := func(deprecated string, hidden bool) *cobra.Command {
		return &cobra.Command{
			Use:        "remove <profile>",
			Aliases:    []string{"rm", "delete"},
			Short:      "Remove a saved monitor profile",
			Deprecated: deprecated,
			Hidden:     hidden,
			Args:       cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Display.Detect(a.overrideFor("display"))
				if err != nil {
					return err
				}
				if err := b.RemoveProfile(args[0]); err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]string{"removed": args[0]})
				}
				fmt.Fprintf(a.Stdout, "removed display profile: %s\n", args[0])
				return nil
			},
		}
	}

	profileCmd := &cobra.Command{
		Use:   "profile",
		Short: "List, save, apply, or remove monitor profiles",
	}
	profileCmd.AddCommand(
		newProfileListCmd("list", "", false),
		newProfileApplyCmd("", false),
		newProfileAutoCmd("", false),
		newProfileSaveCmd("", false),
		newProfileRemoveCmd("", false),
	)

	printSleep := func(st domain.DPMSState) error {
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		p := a.palette(a.Stdout)
		if st.Enabled {
			fmt.Fprintf(a.Stdout, "screen sleep: %s (standby=%ds suspend=%ds off=%ds)\n", p.OK("on"), st.StandbySec, st.SuspendSec, st.OffSec)
		} else {
			fmt.Fprintf(a.Stdout, "screen sleep: %s\n", p.Warn("off"))
		}
		return nil
	}

	sleepCmd := newBoolSwitchCmd(boolSwitchSpec{
		use:     "sleep",
		aliases: []string{"dpms", "screen-sleep"},
		short:   "Turn automatic screen sleep on or off",
		getDesc: "Show whether automatic screen sleep is enabled",
		onDesc:  "Turn automatic screen sleep on",
		offDesc: "Turn automatic screen sleep off",
		togDesc: "Toggle automatic screen sleep",
		get: func() error {
			b, _, err := a.DPMS.Detect(a.overrideFor("dpms"))
			if err != nil {
				return err
			}
			st, err := b.GetDPMS()
			if err != nil {
				return err
			}
			return printSleep(st)
		},
		set: func(mode string) error {
			b, _, err := a.DPMS.Detect(a.overrideFor("dpms"))
			if err != nil {
				return err
			}
			st, err := b.SetDPMS(mode)
			if err != nil {
				return err
			}
			return printSleep(st)
		},
	})

	printSS := func(st domain.DPMSState) error {
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		p := a.palette(a.Stdout)
		if st.ScreenSaver {
			fmt.Fprintf(a.Stdout, "screensaver: %s\n", p.OK("on"))
		} else {
			fmt.Fprintf(a.Stdout, "screensaver: %s\n", p.Warn("off"))
		}
		return nil
	}

	ssCmd := newBoolSwitchCmd(boolSwitchSpec{
		use:     "screensaver",
		short:   "Turn the screensaver on or off",
		getDesc: "Show whether the screensaver is enabled",
		onDesc:  "Turn the screensaver on",
		offDesc: "Turn the screensaver off",
		togDesc: "Toggle the screensaver",
		get: func() error {
			b, _, err := a.DPMS.Detect(a.overrideFor("dpms"))
			if err != nil {
				return err
			}
			st, err := b.GetDPMS()
			if err != nil {
				return err
			}
			return printSS(st)
		},
		set: func(mode string) error {
			b, _, err := a.DPMS.Detect(a.overrideFor("dpms"))
			if err != nil {
				return err
			}
			st, err := b.SetScreenSaver(mode)
			if err != nil {
				return err
			}
			return printSS(st)
		},
	})

	printBrightness := func(br domain.BrightnessState) error {
		if a.jsonOutput {
			return a.emitJSON(br)
		}
		fmt.Fprintf(a.Stdout, "%d%% (%d/%d %s)\n", br.Percent, br.Raw, br.Max, br.Device)
		return nil
	}

	brightnessCmd := &cobra.Command{
		Use:   "brightness",
		Short: "Get or set screen brightness",
	}
	brightnessCmd.AddCommand(
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Get current screen brightness",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Backlight.Detect(a.overrideFor("backlight"))
				if err != nil {
					return err
				}
				br, err := b.GetBrightness()
				if err != nil {
					return err
				}
				return printBrightness(br)
			},
		},
		&cobra.Command{
			Use:   "set <value|+N%|-N%>",
			Short: "Set or adjust screen brightness",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Backlight.Detect(a.overrideFor("backlight"))
				if err != nil {
					return err
				}
				br, err := b.SetBrightness(args[0])
				if err != nil {
					return err
				}
				return printBrightness(br)
			},
		},
	)

	cmd := &cobra.Command{
		Use:   "display",
		Short: "Manage monitors, profiles, screen sleep, screensaver, and brightness",
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show monitors, profile, screen sleep, and brightness", RunE: statusRun},
		monitorCmd,
		profileCmd,
		sleepCmd,
		ssCmd,
		brightnessCmd,
		monitorsLegacyCmd,
		newProfileListCmd("profiles", "use `conf display profile list` instead", true),
		newProfileApplyCmd("use `conf display profile apply` instead", true),
		newProfileAutoCmd("use `conf display profile auto` instead", true),
		newProfileSaveCmd("use `conf display profile save` instead", true),
		newProfileRemoveCmd("use `conf display profile remove` instead", true),
	)
	return cmd
}
