package app

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/domain"
	"conf/internal/term"
)

func (a *App) newInputCmd() *cobra.Command {
	listRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Input.Detect(a.overrideFor("input"))
		if err != nil {
			return err
		}
		devs, err := b.ListDevices()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(devs)
		}
		p := a.palette(a.Stdout)
		rows := make([][]string, 0, len(devs))
		for _, d := range devs {
			role := d.Role
			switch d.Role {
			case "master":
				role = "group"
			case "slave":
				role = "device"
			}
			rows = append(rows, []string{d.ID, role, d.Kind, d.Name})
		}
		fmt.Fprintln(a.Stdout, p.Table([]string{"ID", "ROLE", "TYPE", "DEVICE"}, rows, tableOpts(a.Stdout, term.RightAlign(0))...))
		return nil
	}

	printTouchpad := func(dev domain.InputDevice, prop, val string) error {
		enabled := val == "1"
		if a.jsonOutput {
			return a.emitJSON(map[string]any{"device": dev, "property": prop, "enabled": enabled})
		}
		p := a.palette(a.Stdout)
		if enabled {
			fmt.Fprintf(a.Stdout, "touchpad: %s (%s)\n", p.OK("enabled"), dev.Name)
		} else {
			fmt.Fprintf(a.Stdout, "touchpad: %s (%s)\n", p.Warn("disabled"), dev.Name)
		}
		return nil
	}

	touchpadTarget := func() string {
		return a.Config.ResolveAlias("input_devices", a.Config.GetDefault("touchpad", "touchpad"))
	}

	touchpadCmd := newBoolSwitchCmd(boolSwitchSpec{
		use:     "touchpad",
		short:   "Check or turn the touchpad on or off",
		getDesc: "Show whether the touchpad is enabled",
		onDesc:  "Enable the touchpad",
		offDesc: "Disable the touchpad",
		togDesc: "Toggle the touchpad",
		get: func() error {
			b, _, err := a.Input.Detect(a.overrideFor("input"))
			if err != nil {
				return err
			}
			dev, prop, val, err := b.GetProperty(touchpadTarget(), "Device Enabled")
			if err != nil {
				return err
			}
			return printTouchpad(dev, prop, val)
		},
		set: func(mode string) error {
			b, _, err := a.Input.Detect(a.overrideFor("input"))
			if err != nil {
				return err
			}
			var (
				dev  domain.InputDevice
				prop string
				val  string
			)
			if mode == "toggle" {
				dev, prop, val, err = b.ToggleProperty(touchpadTarget(), "Device Enabled")
			} else {
				dev, prop, val, err = b.SetProperty(touchpadTarget(), "Device Enabled", mode)
			}
			if err != nil {
				return err
			}
			return printTouchpad(dev, prop, val)
		},
	})

	printDeviceProp := func(dev domain.InputDevice, prop, val string) error {
		if a.jsonOutput {
			return a.emitJSON(map[string]any{"device": dev, "property": prop, "value": val})
		}
		fmt.Fprintf(a.Stdout, "%s: %s = %s\n", dev.Name, prop, val)
		return nil
	}

	deviceCmd := &cobra.Command{
		Use:   "device",
		Short: "List, get, set, or toggle settings on input devices",
	}
	deviceCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List input devices",
			Args:  cobra.NoArgs,
			RunE:  listRun,
		},
		&cobra.Command{
			Use:   "get <query> <property>",
			Short: "Get a setting on an input device",
			Args:  cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Input.Detect(a.overrideFor("input"))
				if err != nil {
					return err
				}
				q := a.Config.ResolveAlias("input_devices", args[0])
				dev, prop, val, err := b.GetProperty(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceProp(dev, prop, val)
			},
		},
		&cobra.Command{
			Use:   "set <query> <property> <value>",
			Short: "Set a setting on an input device",
			Args:  cobra.ExactArgs(3),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Input.Detect(a.overrideFor("input"))
				if err != nil {
					return err
				}
				q := a.Config.ResolveAlias("input_devices", args[0])
				dev, prop, val, err := b.SetProperty(q, args[1], args[2])
				if err != nil {
					return err
				}
				return printDeviceProp(dev, prop, val)
			},
		},
		&cobra.Command{
			Use:   "toggle <query> <property>",
			Short: "Toggle an on/off setting on an input device",
			Args:  cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Input.Detect(a.overrideFor("input"))
				if err != nil {
					return err
				}
				q := a.Config.ResolveAlias("input_devices", args[0])
				dev, prop, val, err := b.ToggleProperty(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceProp(dev, prop, val)
			},
		},
	)

	printKB := func(st domain.KeyboardState) error {
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		fmt.Fprintf(a.Stdout, "layout=%s", st.Layout)
		if st.Variant != "" {
			fmt.Fprintf(a.Stdout, " variant=%s", st.Variant)
		}
		if st.Options != "" {
			fmt.Fprintf(a.Stdout, " options=%s", st.Options)
		}
		fmt.Fprintln(a.Stdout)
		return nil
	}

	kbStatus := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Keyboard.Detect(a.overrideFor("keyboard"))
		if err != nil {
			return err
		}
		st, err := b.GetKeyboard()
		if err != nil {
			return err
		}
		return printKB(st)
	}

	layoutCmd := &cobra.Command{
		Use:   "layout",
		Short: "Get or set keyboard layout (e.g. us, fr, de)",
	}
	layoutCmd.AddCommand(
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Get active keyboard layout and variant",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Keyboard.Detect(a.overrideFor("keyboard"))
				if err != nil {
					return err
				}
				st, err := b.GetKeyboard()
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]string{"layout": st.Layout, "variant": st.Variant})
				}
				fmt.Fprintf(a.Stdout, "layout=%s", st.Layout)
				if st.Variant != "" {
					fmt.Fprintf(a.Stdout, " variant=%s", st.Variant)
				}
				fmt.Fprintln(a.Stdout)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <layout> [variant]",
			Short: "Set keyboard layout (e.g. us, fr, de)",
			Args:  cobra.RangeArgs(1, 2),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Keyboard.Detect(a.overrideFor("keyboard"))
				if err != nil {
					return err
				}
				variant := ""
				if len(args) == 2 {
					variant = args[1]
				}
				st, err := b.SetKeyboardLayout(args[0], variant)
				if err != nil {
					return err
				}
				return printKB(st)
			},
		},
	)

	optionsCmd := &cobra.Command{
		Use:   "options",
		Short: "Get or set keyboard options (e.g. ctrl:nocaps)",
	}
	optionsCmd.AddCommand(
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Get active keyboard options",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Keyboard.Detect(a.overrideFor("keyboard"))
				if err != nil {
					return err
				}
				st, err := b.GetKeyboard()
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]string{"options": st.Options})
				}
				fmt.Fprintln(a.Stdout, st.Options)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <opts>",
			Short: "Set keyboard options (e.g. ctrl:nocaps)",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Keyboard.Detect(a.overrideFor("keyboard"))
				if err != nil {
					return err
				}
				st, err := b.SetKeyboardOptions(args[0])
				if err != nil {
					return err
				}
				return printKB(st)
			},
		},
	)

	kbCmd := &cobra.Command{
		Use:   "keyboard",
		Short: "Check or change keyboard layout and options",
	}
	kbCmd.AddCommand(
		&cobra.Command{Use: "status", Aliases: []string{"get"}, Short: "Show active keyboard layout and options", RunE: kbStatus},
		layoutCmd,
		optionsCmd,
	)

	cmd := &cobra.Command{
		Use:   "input",
		Short: "Manage touchpad, mice, and keyboard settings",
	}
	cmd.AddCommand(
		touchpadCmd,
		deviceCmd,
		kbCmd,
		&cobra.Command{
			Use:        "list",
			Short:      "List input devices",
			Deprecated: "use `conf input device list` instead",
			Hidden:     true,
			Args:       cobra.NoArgs,
			RunE:       listRun,
		},
	)
	return cmd
}
