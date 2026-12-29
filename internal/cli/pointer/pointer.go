package pointer

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

const propDeviceEnabled = "Device Enabled"

// New builds the pointer command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Pointer, string, error) {
		return env.Pointer.Detect(env.OverrideFor(domain.DomainPointer, override))
	}

	completeDevice := func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		prefix := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		seen := map[string]bool{}

		if env.Config != nil && env.Config.Aliases != nil {
			if aliases, ok := env.Config.Aliases[config.AliasInputDevices]; ok {
				keys := make([]string, 0, len(aliases))
				for k := range aliases {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					lk := strings.ToLower(k)
					if seen[lk] || (prefix != "" && !strings.HasPrefix(lk, prefix)) {
						continue
					}
					seen[lk] = true
					comps = append(comps, k+"\talias -> "+aliases[k])
				}
			}
		}

		b, _, err := detect()
		if err != nil {
			return comps, cobra.ShellCompDirectiveNoFileComp
		}
		devs, err := b.ListDevices()
		if err != nil {
			return comps, cobra.ShellCompDirectiveNoFileComp
		}
		for _, d := range devs {
			ld := strings.ToLower(d.Name)
			if seen[ld] || (prefix != "" && !strings.Contains(ld, prefix) && !strings.HasPrefix(d.ID, prefix)) {
				continue
			}
			seen[ld] = true
			comps = append(comps, fmt.Sprintf("%s\tid=%s %s", d.Name, d.ID, d.Kind))
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}

	completeOption := func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return completeDevice(cmd, args, toComplete)
		}
		if len(args) > 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		b, _, err := detect()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		lister, ok := b.(domain.PointerPropertyLister)
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		q := env.ResolveAlias(config.AliasInputDevices, args[0])
		_, props, err := lister.ListProperties(q)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		prefix := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, prop := range props {
			if prefix != "" && !strings.Contains(strings.ToLower(prop.Name), prefix) {
				continue
			}
			if prop.Value != "" {
				comps = append(comps, prop.Name+"\t"+prop.Value)
			} else {
				comps = append(comps, prop.Name)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List pointer devices",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := detect()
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
			b, _, err := detect()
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
			b, _, err := detect()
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

	printDeviceOption := func(dev domain.InputDevice, opt, val string) error {
		if env.JSONOutput {
			return env.EmitJSON(map[string]any{"device": dev, "option": opt, "value": val})
		}
		_, err := fmt.Fprintf(env.Stdout, "%s: %s = %s\n", dev.Name, opt, val)
		return err
	}

	optionListCmd := &cobra.Command{
		Use:               "list <query> [filter]",
		Short:             "List options on a pointer device",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeDevice,
		RunE: func(_ *cobra.Command, args []string) error {
			b, name, err := detect()
			if err != nil {
				return err
			}
			lister, ok := b.(domain.PointerPropertyLister)
			if !ok {
				return fmt.Errorf("pointer backend %q does not support listing options", name)
			}
			q := env.ResolveAlias(config.AliasInputDevices, args[0])
			dev, props, err := lister.ListProperties(q)
			if err != nil {
				return err
			}
			filter := ""
			if len(args) == 2 {
				filter = strings.ToLower(strings.TrimSpace(args[1]))
			}
			var filtered []domain.PointerProperty
			for _, prop := range props {
				if filter != "" &&
					!strings.Contains(strings.ToLower(prop.Name), filter) &&
					!strings.Contains(strings.ToLower(prop.ID), filter) {
					continue
				}
				filtered = append(filtered, prop)
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]any{
					"device":  dev,
					"options": cli.NonNilSlice(filtered),
				})
			}
			if len(filtered) == 0 {
				if filter != "" {
					_, err := fmt.Fprintln(env.Stdout, "no matching pointer options")
					return err
				}
				_, err := fmt.Fprintln(env.Stdout, "no pointer options found")
				return err
			}
			p := env.Palette(env.Stdout)
			rows := make([][]string, 0, len(filtered))
			for _, prop := range filtered {
				rows = append(rows, []string{prop.ID, prop.Name, prop.Value})
			}
			_, err = fmt.Fprintln(env.Stdout, p.Table([]string{"ID", "OPTION", "VALUE"}, rows, cli.TableOpts(env.Stdout, term.RightAlign(0))...))
			return err
		},
	}

	optionSetCmd := &cobra.Command{
		Use:               "set <query> <option> <value>",
		Short:             "Set an option on a pointer device",
		Args:              cobra.ExactArgs(3),
		ValidArgsFunction: completeOption,
		RunE: func(_ *cobra.Command, args []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			q := env.ResolveAlias(config.AliasInputDevices, args[0])
			dev, prop, val, err := b.SetProperty(q, args[1], args[2])
			if err != nil {
				return err
			}
			return printDeviceOption(dev, prop, val)
		},
	}
	cli.MarkMutating(optionSetCmd)
	cli.AllowNegativeArgs(optionSetCmd)

	optionCmd := &cobra.Command{
		Use:   "option",
		Short: "List, get, set, or toggle options on pointer devices",
	}
	optionCmd.AddCommand(
		optionListCmd,
		&cobra.Command{
			Use:               "get <query> <option>",
			Short:             "Get an option on a pointer device",
			Args:              cobra.ExactArgs(2),
			ValidArgsFunction: completeOption,
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := detect()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasInputDevices, args[0])
				dev, prop, val, err := b.GetProperty(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceOption(dev, prop, val)
			},
		},
		optionSetCmd,
		cli.MarkMutating(&cobra.Command{
			Use:               "toggle <query> <option>",
			Short:             "Toggle an on/off option on a pointer device",
			Args:              cobra.ExactArgs(2),
			ValidArgsFunction: completeOption,
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := detect()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasInputDevices, args[0])
				dev, prop, val, err := b.ToggleProperty(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceOption(dev, prop, val)
			},
		}),
	)

	cmd := &cobra.Command{
		Use:   domain.DomainPointer,
		Short: "List pointer devices, control touchpad, or adjust device options",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainPointer)
	cmd.AddCommand(
		listCmd,
		touchpadCmd,
		optionCmd,
	)
	return cmd
}
