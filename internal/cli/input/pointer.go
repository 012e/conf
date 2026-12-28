package input

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

const propDeviceEnabled = "Device Enabled"

func newPointerCmd(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Pointer, error) {
		b, _, err := env.Pointer.Detect(env.OverrideFor(domain.DomainPointer, override))
		return b, err
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List pointer devices",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			devs, err := b.ListDevices()
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(devs))
			}
			p := env.Palette(env.Stdout)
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
			_, err = fmt.Fprintln(env.Stdout, p.Table([]string{"ID", "ROLE", "TYPE", "DEVICE"}, rows, cli.TableOpts(env.Stdout, term.RightAlign(0))...))
			return err
		},
	}

	printTouchpad := func(dev domain.InputDevice, prop, val string) error {
		enabled := val == "1"
		if env.JSONOutput {
			return env.EmitJSON(map[string]any{"device": dev, "property": prop, "enabled": enabled})
		}
		p := env.Palette(env.Stdout)
		if enabled {
			_, err := fmt.Fprintf(env.Stdout, "touchpad: %s (%s)\n", p.OK("enabled"), dev.Name)
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "touchpad: %s (%s)\n", p.Warn("disabled"), dev.Name)
		return err
	}

	touchpadTarget := func() string {
		return env.ResolveAlias(config.AliasInputDevices, env.Config.GetDefault(config.DefaultTouchpad, config.DefaultTouchpad))
	}

	touchpadCmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "touchpad",
		Short:   "Check or turn the touchpad on or off",
		GetDesc: "Show whether the touchpad is enabled",
		OnDesc:  "Enable the touchpad",
		OffDesc: "Disable the touchpad",
		TogDesc: "Toggle the touchpad",
		Get: func() error {
			b, err := detect()
			if err != nil {
				return err
			}
			dev, prop, val, err := b.GetProperty(touchpadTarget(), propDeviceEnabled)
			if err != nil {
				return err
			}
			return printTouchpad(dev, prop, val)
		},
		Set: func(mode string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			var (
				dev  domain.InputDevice
				prop string
				val  string
			)
			if mode == string(domain.SwitchToggle) {
				dev, prop, val, err = b.ToggleProperty(touchpadTarget(), propDeviceEnabled)
			} else {
				dev, prop, val, err = b.SetProperty(touchpadTarget(), propDeviceEnabled, mode)
			}
			if err != nil {
				return err
			}
			return printTouchpad(dev, prop, val)
		},
	})

	printDeviceProp := func(dev domain.InputDevice, prop, val string) error {
		if env.JSONOutput {
			return env.EmitJSON(map[string]any{"device": dev, "property": prop, "value": val})
		}
		_, err := fmt.Fprintf(env.Stdout, "%s: %s = %s\n", dev.Name, prop, val)
		return err
	}

	propSetCmd := &cobra.Command{
		Use:   "set <query> <property> <value>",
		Short: "Set a setting on a pointer device",
		Args:  cobra.ExactArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			q := env.ResolveAlias(config.AliasInputDevices, args[0])
			dev, prop, val, err := b.SetProperty(q, args[1], args[2])
			if err != nil {
				return err
			}
			return printDeviceProp(dev, prop, val)
		},
	}
	cli.MarkMutating(propSetCmd)
	cli.AllowNegativeArgs(propSetCmd)

	propCmd := &cobra.Command{
		Use:   "prop",
		Short: "Get, set, or toggle settings on pointer devices",
	}
	propCmd.AddCommand(
		&cobra.Command{
			Use:   "get <query> <property>",
			Short: "Get a setting on a pointer device",
			Args:  cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasInputDevices, args[0])
				dev, prop, val, err := b.GetProperty(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceProp(dev, prop, val)
			},
		},
		propSetCmd,
		cli.MarkMutating(&cobra.Command{
			Use:   "toggle <query> <property>",
			Short: "Toggle an on/off setting on a pointer device",
			Args:  cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasInputDevices, args[0])
				dev, prop, val, err := b.ToggleProperty(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceProp(dev, prop, val)
			},
		}),
	)

	pointerCmd := &cobra.Command{
		Use:   domain.DomainPointer,
		Short: "List devices, control touchpad, or adjust pointer settings",
	}
	cli.AddBackendFlag(pointerCmd, &override, domain.DomainPointer)
	pointerCmd.AddCommand(
		listCmd,
		touchpadCmd,
		propCmd,
	)
	return pointerCmd
}
