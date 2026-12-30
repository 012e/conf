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

const deviceKey = "device"

// New builds the pointer command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Pointer, string, error) {
		return env.Pointer.Detect(env.OverrideFor(domain.DomainPointer, override))
	}

	resolveDevice := func(flagDevice, defaultKey, aliasName string) string {
		if v := strings.TrimSpace(flagDevice); v != "" {
			return env.ResolveAlias(config.AliasInputDevices, v)
		}
		if def := strings.TrimSpace(env.Config.GetDefault(defaultKey, "")); def != "" {
			return env.ResolveAlias(config.AliasInputDevices, def)
		}
		if resolved := env.ResolveAlias(config.AliasInputDevices, aliasName); resolved != aliasName {
			return resolved
		}
		return ""
	}

	deviceCompletions := func(toComplete string) []string {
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
			return comps
		}
		lister, ok := b.(domain.PointerDeviceLister)
		if !ok {
			return comps
		}
		devs, err := lister.ListDevices()
		if err != nil {
			return comps
		}
		for _, d := range devs {
			ld := strings.ToLower(d.Name)
			if seen[ld] || (prefix != "" && !strings.Contains(ld, prefix) && !strings.HasPrefix(d.ID, prefix)) {
				continue
			}
			seen[ld] = true
			if d.Kind != "" {
				comps = append(comps, fmt.Sprintf("%s\tid=%s %s", d.Name, d.ID, d.Kind))
			} else {
				comps = append(comps, fmt.Sprintf("%s\tid=%s", d.Name, d.ID))
			}
		}
		return comps
	}

	completeDevice := func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return deviceCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
	}

	completeDeviceFlag := func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return deviceCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
	}

	completeOption := func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return deviceCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		if len(args) > 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		b, _, err := detect()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		optBackend, ok := b.(domain.PointerOptions)
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		q := env.ResolveAlias(config.AliasInputDevices, args[0])
		_, props, err := optBackend.ListOptions(q)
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

	addDeviceFlag := func(cmd *cobra.Command, target *string) {
		cmd.PersistentFlags().StringVar(target, deviceKey, "", "Target pointer device (name, ID, or alias)")
		_ = cmd.RegisterFlagCompletionFunc(deviceKey, completeDeviceFlag)
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List pointer devices",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, name, err := detect()
			if err != nil {
				return err
			}
			lister, ok := b.(domain.PointerDeviceLister)
			if !ok {
				return fmt.Errorf("pointer backend %q does not support listing devices", name)
			}
			devs, err := lister.ListDevices()
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(devs))
			}
			hasRole := false
			for _, d := range devs {
				if d.Role != "" {
					hasRole = true
					break
				}
			}
			p := env.Palette(env.Stdout)
			rows := make([][]string, 0, len(devs))
			for _, d := range devs {
				kind := d.Kind
				if kind == "" {
					kind = "-"
				}
				if hasRole {
					role := d.Role
					switch d.Role {
					case "master":
						role = "group"
					case "slave":
						role = deviceKey
					case "":
						role = "-"
					}
					rows = append(rows, []string{d.ID, role, kind, d.Name})
				} else {
					rows = append(rows, []string{d.ID, kind, d.Name})
				}
			}
			headers := []string{"ID", "TYPE", "DEVICE"}
			if hasRole {
				headers = []string{"ID", "ROLE", "TYPE", "DEVICE"}
			}
			_, err = fmt.Fprintln(env.Stdout, p.Table(headers, rows, cli.TableOpts(env.Stdout, term.RightAlign(0))...))
			return err
		},
	}

	printSpeed := func(st domain.PointerSpeedState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		if st.Device != nil && st.Device.Name != "" {
			_, err := fmt.Fprintf(env.Stdout, "%d%% (%s)\n", st.Percent, st.Device.Name)
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "%d%%\n", st.Percent)
		return err
	}

	var speedDevice string
	speedCmd := &cobra.Command{
		Use:   "speed",
		Short: "Get, set, or adjust pointer speed (0-100%)",
	}
	addDeviceFlag(speedCmd, &speedDevice)
	speedCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Get current pointer speed",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.GetPointerSpeed(resolveDevice(speedDevice, config.DefaultPointer, config.DefaultPointer))
				if err != nil {
					return err
				}
				return printSpeed(st)
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:   "set <value>",
			Short: "Set pointer speed",
			Long:  "Set pointer speed to an absolute level (0-100%, e.g. 50, 50%, or 0.5 for 0.0-1.0 ratio).",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				pct, err := domain.ParsePointerSpeed(args[0])
				if err != nil {
					return err
				}
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.SetPointerSpeed(resolveDevice(speedDevice, config.DefaultPointer, config.DefaultPointer), pct)
				if err != nil {
					return err
				}
				return printSpeed(st)
			},
		}),
		cli.MarkMutating(&cobra.Command{
			Use:   "up <amount>",
			Short: "Increase pointer speed",
			Long:  "Increase pointer speed by a percentage step (e.g. 10 or 10%, clamped to 0-100%).",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				step, err := domain.ParsePointerSpeedStep(args[0])
				if err != nil {
					return err
				}
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.AdjustPointerSpeed(resolveDevice(speedDevice, config.DefaultPointer, config.DefaultPointer), step)
				if err != nil {
					return err
				}
				return printSpeed(st)
			},
		}),
		cli.MarkMutating(&cobra.Command{
			Use:   "down <amount>",
			Short: "Decrease pointer speed",
			Long:  "Decrease pointer speed by a percentage step (e.g. 10 or 10%, clamped to 0-100%).",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				step, err := domain.ParsePointerSpeedStep(args[0])
				if err != nil {
					return err
				}
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.AdjustPointerSpeed(resolveDevice(speedDevice, config.DefaultPointer, config.DefaultPointer), -step)
				if err != nil {
					return err
				}
				return printSpeed(st)
			},
		}),
	)

	printBool := func(st domain.PointerBoolState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		p := env.Palette(env.Stdout)
		status := p.Warn("disabled")
		if st.Enabled {
			status = p.OK("enabled")
		}
		if st.Device != nil && st.Device.Name != "" {
			_, err := fmt.Fprintf(env.Stdout, "%s: %s (%s)\n", st.Setting, status, st.Device.Name)
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "%s: %s\n", st.Setting, status)
		return err
	}

	newBoolSettingCmd := func(setting domain.PointerSetting, short, getDesc, onDesc, offDesc, togDesc, defaultKey, aliasName string) *cobra.Command {
		var targetDevice string
		target := func() string {
			return resolveDevice(targetDevice, defaultKey, aliasName)
		}
		cmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
			Use:     string(setting),
			Short:   short,
			GetDesc: getDesc,
			OnDesc:  onDesc,
			OffDesc: offDesc,
			TogDesc: togDesc,
			Get: func() error {
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.GetPointerBool(target(), setting)
				if err != nil {
					return err
				}
				return printBool(st)
			},
			Set: func(mode string) error {
				sw, err := domain.ParseSwitchMode(mode, string(setting))
				if err != nil {
					return err
				}
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.SetPointerBool(target(), setting, sw)
				if err != nil {
					return err
				}
				return printBool(st)
			},
		})
		addDeviceFlag(cmd, &targetDevice)
		return cmd
	}

	accelCmd := newBoolSettingCmd(
		domain.PointerSettingAccel,
		"Check or toggle pointer acceleration",
		"Show whether pointer acceleration is enabled",
		"Enable pointer acceleration",
		"Disable pointer acceleration",
		"Toggle pointer acceleration",
		config.DefaultPointer,
		config.DefaultPointer,
	)
	naturalScrollCmd := newBoolSettingCmd(
		domain.PointerSettingNaturalScroll,
		"Check or toggle natural scrolling",
		"Show whether natural scrolling is enabled",
		"Enable natural scrolling",
		"Disable natural scrolling",
		"Toggle natural scrolling",
		config.DefaultPointer,
		config.DefaultPointer,
	)
	leftHandedCmd := newBoolSettingCmd(
		domain.PointerSettingLeftHanded,
		"Check or toggle left-handed button layout",
		"Show whether left-handed mode is enabled",
		"Enable left-handed mode",
		"Disable left-handed mode",
		"Toggle left-handed mode",
		config.DefaultPointer,
		config.DefaultPointer,
	)
	touchpadCmd := newBoolSettingCmd(
		domain.PointerSettingTouchpad,
		"Check or turn the touchpad on or off",
		"Show whether the touchpad is enabled",
		"Enable the touchpad",
		"Disable the touchpad",
		"Toggle the touchpad",
		config.DefaultTouchpad,
		config.DefaultTouchpad,
	)
	tapCmd := newBoolSettingCmd(
		domain.PointerSettingTap,
		"Check or toggle tap-to-click on the touchpad",
		"Show whether tap-to-click is enabled",
		"Enable tap-to-click",
		"Disable tap-to-click",
		"Toggle tap-to-click",
		config.DefaultTouchpad,
		config.DefaultTouchpad,
	)

	printDeviceOption := func(dev domain.PointerDevice, opt domain.PointerOption) error {
		if env.JSONOutput {
			return env.EmitJSON(map[string]any{deviceKey: dev, "option": opt.Name, "value": opt.Value})
		}
		_, err := fmt.Fprintf(env.Stdout, "%s: %s = %s\n", dev.Name, opt.Name, opt.Value)
		return err
	}

	detectOptions := func() (domain.PointerOptions, error) {
		b, name, err := detect()
		if err != nil {
			return nil, err
		}
		optBackend, ok := b.(domain.PointerOptions)
		if !ok {
			return nil, fmt.Errorf("pointer backend %q does not support low-level options", name)
		}
		return optBackend, nil
	}

	optionListCmd := &cobra.Command{
		Use:               "list <device> [filter]",
		Short:             "List low-level options on a pointer device",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeDevice,
		RunE: func(_ *cobra.Command, args []string) error {
			optBackend, err := detectOptions()
			if err != nil {
				return err
			}
			q := env.ResolveAlias(config.AliasInputDevices, args[0])
			dev, props, err := optBackend.ListOptions(q)
			if err != nil {
				return err
			}
			filter := ""
			if len(args) == 2 {
				filter = strings.ToLower(strings.TrimSpace(args[1]))
			}
			var filtered []domain.PointerOption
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
					deviceKey: dev,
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
			hasID := false
			for _, prop := range filtered {
				if prop.ID != "" {
					hasID = true
					break
				}
			}
			p := env.Palette(env.Stdout)
			rows := make([][]string, 0, len(filtered))
			for _, prop := range filtered {
				if hasID {
					rows = append(rows, []string{prop.ID, prop.Name, prop.Value})
				} else {
					rows = append(rows, []string{prop.Name, prop.Value})
				}
			}
			headers := []string{"OPTION", "VALUE"}
			opts := cli.TableOpts(env.Stdout)
			if hasID {
				headers = []string{"ID", "OPTION", "VALUE"}
				opts = cli.TableOpts(env.Stdout, term.RightAlign(0))
			}
			_, err = fmt.Fprintln(env.Stdout, p.Table(headers, rows, opts...))
			return err
		},
	}

	optionSetCmd := &cobra.Command{
		Use:               "set <device> <option> <value>",
		Short:             "Set a low-level option on a pointer device",
		Args:              cobra.ExactArgs(3),
		ValidArgsFunction: completeOption,
		RunE: func(_ *cobra.Command, args []string) error {
			optBackend, err := detectOptions()
			if err != nil {
				return err
			}
			q := env.ResolveAlias(config.AliasInputDevices, args[0])
			dev, opt, err := optBackend.SetOption(q, args[1], args[2])
			if err != nil {
				return err
			}
			return printDeviceOption(dev, opt)
		},
	}
	cli.MarkMutating(optionSetCmd)
	cli.AllowNegativeArgs(optionSetCmd)

	optionCmd := &cobra.Command{
		Use:   "option",
		Short: "List, get, set, or toggle low-level device options",
	}
	optionCmd.AddCommand(
		optionListCmd,
		&cobra.Command{
			Use:               "get <device> <option>",
			Short:             "Get a low-level option on a pointer device",
			Args:              cobra.ExactArgs(2),
			ValidArgsFunction: completeOption,
			RunE: func(_ *cobra.Command, args []string) error {
				optBackend, err := detectOptions()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasInputDevices, args[0])
				dev, opt, err := optBackend.GetOption(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceOption(dev, opt)
			},
		},
		optionSetCmd,
		cli.MarkMutating(&cobra.Command{
			Use:               "toggle <device> <option>",
			Short:             "Toggle an on/off low-level option on a pointer device",
			Args:              cobra.ExactArgs(2),
			ValidArgsFunction: completeOption,
			RunE: func(_ *cobra.Command, args []string) error {
				optBackend, err := detectOptions()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasInputDevices, args[0])
				dev, opt, err := optBackend.ToggleOption(q, args[1])
				if err != nil {
					return err
				}
				return printDeviceOption(dev, opt)
			},
		}),
	)

	cmd := &cobra.Command{
		Use:   domain.DomainPointer,
		Short: "Adjust pointer speed, scrolling, touchpad, and device options",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainPointer)
	cmd.AddCommand(
		listCmd,
		speedCmd,
		accelCmd,
		naturalScrollCmd,
		leftHandedCmd,
		touchpadCmd,
		tapCmd,
		optionCmd,
	)
	return cmd
}
