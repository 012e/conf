package keyboard

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// New builds the keyboard command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Keyboard, string, error) {
		return env.Keyboard.Detect(env.OverrideFor(domain.DomainKeyboard, override))
	}

	loadCatalog := func(b domain.Keyboard) ([]domain.KeyboardOption, map[string]domain.KeyboardOption) {
		cat, ok := b.(domain.KeyboardOptionCatalog)
		if !ok {
			return nil, nil
		}
		opts, err := cat.ListKeyboardOptions()
		if err != nil {
			return nil, nil
		}
		return opts, indexCatalog(opts)
	}

	loadLayouts := func(b domain.Keyboard) ([]domain.KeyboardLayout, error) {
		cat, ok := b.(domain.KeyboardLayoutCatalog)
		if !ok {
			return nil, fmt.Errorf("keyboard layout list is unavailable with this backend")
		}
		return cat.ListKeyboardLayouts()
	}

	printLayout := func(st domain.KeyboardLayoutState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		if _, err := fmt.Fprintf(env.Stdout, "layout=%s", st.Layout); err != nil {
			return err
		}
		if st.Variant != "" {
			if _, err := fmt.Fprintf(env.Stdout, " variant=%s", st.Variant); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintln(env.Stdout)
		return err
	}

	detectOptions := func() (domain.Keyboard, domain.KeyboardOptions, string, error) {
		b, name, err := detect()
		if err != nil {
			return nil, nil, "", err
		}
		opts, ok := b.(domain.KeyboardOptions)
		if !ok {
			return nil, nil, "", fmt.Errorf("keyboard backend %q does not support low-level options", name)
		}
		return b, opts, name, nil
	}

	printActiveOptions := func(backendName string, active []string, byName map[string]domain.KeyboardOption) error {
		items := enrichKeyboardOptions(active, byName)
		if env.JSONOutput {
			return env.EmitJSON(domain.KeyboardOptionsState{
				Backend: backendName,
				Options: cli.NonNilSlice(active),
				Items:   cli.NonNilSlice(items),
			})
		}
		return printKeyboardOptionsTable(env, items, false)
	}

	completeOptions := func(onlyActive, excludeActive bool) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			b, optBackend, _, err := detectOptions()
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			catalog, byName := loadCatalog(b)
			active, err := optBackend.GetKeyboardOptions()
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			prefix := strings.ToLower(toComplete)
			var comps []string
			if onlyActive {
				for _, opt := range enrichKeyboardOptions(active, byName) {
					if prefix != "" && !strings.HasPrefix(strings.ToLower(opt.Name), prefix) {
						continue
					}
					if opt.Description != "" {
						comps = append(comps, opt.Name+"\t"+opt.Description)
					} else {
						comps = append(comps, opt.Name)
					}
				}
				return comps, cobra.ShellCompDirectiveNoFileComp
			}
			for _, opt := range catalog {
				if excludeActive && opt.Active {
					continue
				}
				if prefix != "" && !strings.HasPrefix(strings.ToLower(opt.Name), prefix) {
					continue
				}
				desc := opt.Description
				if opt.Active && desc != "" {
					desc = "[enabled] " + desc
				} else if opt.Active {
					desc = "[enabled]"
				}
				if desc != "" {
					comps = append(comps, opt.Name+"\t"+desc)
				} else {
					comps = append(comps, opt.Name)
				}
			}
			return comps, cobra.ShellCompDirectiveNoFileComp
		}
	}

	completeLayoutNames := func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		b, _, err := detect()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		layouts, err := loadLayouts(b)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		prefix := strings.ToLower(toComplete)
		var comps []string
		for _, l := range layouts {
			if prefix != "" && !strings.HasPrefix(strings.ToLower(l.Name), prefix) {
				continue
			}
			if l.Description != "" {
				comps = append(comps, l.Name+"\t"+l.Description)
			} else {
				comps = append(comps, l.Name)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}

	completeLayoutSet := func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return completeLayoutNames(cmd, args, toComplete)
		}
		if len(args) > 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		b, _, err := detect()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		layouts, err := loadLayouts(b)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		target := strings.ToLower(strings.TrimSpace(args[0]))
		prefix := strings.ToLower(toComplete)
		var comps []string
		for _, l := range layouts {
			if strings.ToLower(l.Name) != target {
				continue
			}
			for _, v := range l.Variants {
				if prefix != "" && !strings.HasPrefix(strings.ToLower(v.Name), prefix) {
					continue
				}
				if v.Description != "" {
					comps = append(comps, v.Name+"\t"+v.Description)
				} else {
					comps = append(comps, v.Name)
				}
			}
			break
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}

	// --- layout ---
	var listLayoutFilter string
	var listVariants bool
	layoutListCmd := &cobra.Command{
		Use:   "list [query]",
		Short: "List available keyboard layouts and variants",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			layouts, err := loadLayouts(b)
			if err != nil {
				return err
			}
			query := ""
			if len(args) == 1 {
				query = args[0]
			}
			filtered := filterKeyboardLayouts(layouts, listLayoutFilter, query)
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(filtered))
			}
			return printKeyboardLayoutsTable(env, filtered, listVariants || strings.TrimSpace(listLayoutFilter) != "")
		},
	}
	layoutListCmd.Flags().StringVar(&listLayoutFilter, "layout", "", "Filter to a specific layout and show its variants")
	layoutListCmd.Flags().BoolVar(&listVariants, "variants", false, "Show layout variants in table output")
	_ = layoutListCmd.RegisterFlagCompletionFunc("layout", completeLayoutNames)

	layoutCmd := &cobra.Command{
		Use:   "layout",
		Short: "List, get, or set keyboard layout (e.g. us, fr, de)",
	}
	layoutCmd.AddCommand(
		layoutListCmd,
		&cobra.Command{
			Use:   "get",
			Short: "Get active keyboard layout and variant",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := detect()
				if err != nil {
					return err
				}
				st, err := b.GetLayout()
				if err != nil {
					return err
				}
				return printLayout(st)
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:               "set <layout> [variant]",
			Short:             "Set keyboard layout (e.g. us, fr, de)",
			Args:              cobra.RangeArgs(1, 2),
			ValidArgsFunction: completeLayoutSet,
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := detect()
				if err != nil {
					return err
				}
				variant := ""
				if len(args) == 2 {
					variant = args[1]
				}
				st, err := b.SetLayout(args[0], variant)
				if err != nil {
					return err
				}
				return printLayout(st)
			},
		}),
	)

	// --- repeat ---
	printRepeat := func(st domain.KeyboardRepeatState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		if st.Enabled {
			_, err := fmt.Fprintf(env.Stdout, "delay=%dms rate=%dHz\n", st.DelayMs, st.RateHz)
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "enabled=off delay=%dms rate=%dHz\n", st.DelayMs, st.RateHz)
		return err
	}

	detectRepeat := func() (domain.KeyboardRepeat, error) {
		b, name, err := detect()
		if err != nil {
			return nil, err
		}
		rep, ok := b.(domain.KeyboardRepeat)
		if !ok {
			return nil, fmt.Errorf("keyboard repeat rate is unavailable with backend %q", name)
		}
		return rep, nil
	}

	repeatCmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "repeat",
		Short:   "Check, toggle, or set keyboard auto-repeat delay and rate",
		GetDesc: "Get current keyboard auto-repeat state, delay, and rate",
		OnDesc:  "Enable keyboard auto-repeat",
		OffDesc: "Disable keyboard auto-repeat",
		TogDesc: "Toggle keyboard auto-repeat",
		Get: func() error {
			rep, err := detectRepeat()
			if err != nil {
				return err
			}
			st, err := rep.GetKeyboardRepeat()
			if err != nil {
				return err
			}
			return printRepeat(st)
		},
		Set: func(mode string) error {
			sw, err := domain.ParseSwitchMode(mode, "repeat")
			if err != nil {
				return err
			}
			rep, err := detectRepeat()
			if err != nil {
				return err
			}
			st, err := rep.SetKeyboardRepeatEnabled(sw)
			if err != nil {
				return err
			}
			return printRepeat(st)
		},
	})

	var (
		delayFlag string
		rateFlag  string
	)
	repeatSetCmd := &cobra.Command{
		Use:   "set [delay_ms] [rate_hz]",
		Short: "Set keyboard auto-repeat delay (ms) and rate (Hz)",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			delayChanged := cmd.Flags().Changed("delay")
			rateChanged := cmd.Flags().Changed("rate")
			anyFlag := delayChanged || rateChanged

			if len(args) > 0 && anyFlag {
				return fmt.Errorf("invalid argument: cannot combine positional delay/rate with --delay or --rate")
			}
			if len(args) == 0 && !anyFlag {
				return fmt.Errorf("invalid argument: specify both delay and rate, or pass --delay and/or --rate")
			}
			if len(args) == 1 {
				return fmt.Errorf("invalid argument: specify both <delay_ms> and <rate_hz> (or use --delay / --rate)")
			}

			var (
				delay int
				rate  int
				err   error
			)
			if len(args) == 2 {
				delay, err = domain.ParseRepeatDelayMs(args[0])
				if err != nil {
					return err
				}
				rate, err = domain.ParseRepeatRateHz(args[1])
				if err != nil {
					return err
				}
				rep, err := detectRepeat()
				if err != nil {
					return err
				}
				st, err := rep.SetKeyboardRepeat(delay, rate)
				if err != nil {
					return err
				}
				return printRepeat(st)
			}

			if delayChanged {
				delay, err = domain.ParseRepeatDelayMs(delayFlag)
				if err != nil {
					return err
				}
			}
			if rateChanged {
				rate, err = domain.ParseRepeatRateHz(rateFlag)
				if err != nil {
					return err
				}
			}
			rep, err := detectRepeat()
			if err != nil {
				return err
			}
			if !delayChanged || !rateChanged {
				cur, err := rep.GetKeyboardRepeat()
				if err != nil {
					return err
				}
				if !delayChanged {
					delay = cur.DelayMs
				}
				if !rateChanged {
					rate = cur.RateHz
				}
			}
			st, err := rep.SetKeyboardRepeat(delay, rate)
			if err != nil {
				return err
			}
			return printRepeat(st)
		},
	}
	repeatSetCmd.Flags().StringVar(&delayFlag, "delay", "", "Initial auto-repeat delay in ms (e.g. 200 or 200ms)")
	repeatSetCmd.Flags().StringVar(&rateFlag, "rate", "", "Auto-repeat rate in Hz (e.g. 30 or 30Hz)")
	cli.MarkMutating(repeatSetCmd)
	cli.AllowNegativeArgs(repeatSetCmd)
	repeatCmd.AddCommand(repeatSetCmd)

	// --- capslock ---
	detectCapsLock := func() (domain.KeyboardCapsLock, error) {
		b, name, err := detect()
		if err != nil {
			return nil, err
		}
		caps, ok := b.(domain.KeyboardCapsLock)
		if !ok {
			return nil, fmt.Errorf("capslock remapping is unavailable with backend %q", name)
		}
		return caps, nil
	}

	printCapsLock := func(st domain.KeyboardCapsLockState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		_, err := fmt.Fprintf(env.Stdout, "capslock=%s\n", st.Mode)
		return err
	}

	capsDescriptions := map[domain.CapsLockMode]string{
		domain.CapsLockDefault:    "Standard Caps Lock behavior",
		domain.CapsLockEscape:     "Map Caps Lock to Escape",
		domain.CapsLockSwapEscape: "Swap Caps Lock and Escape",
		domain.CapsLockCtrl:       "Map Caps Lock to Control",
		domain.CapsLockSwapCtrl:   "Swap Caps Lock and Control",
		domain.CapsLockDisabled:   "Disable Caps Lock",
	}

	capsLockCmd := &cobra.Command{
		Use:   "capslock",
		Short: "Get or remap Caps Lock key behavior",
	}
	capsLockCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Show current Caps Lock remapping mode",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				caps, err := detectCapsLock()
				if err != nil {
					return err
				}
				st, err := caps.GetCapsLock()
				if err != nil {
					return err
				}
				return printCapsLock(st)
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:   "set <mode>",
			Short: "Remap Caps Lock (default|escape|swap-escape|ctrl|swap-ctrl|disabled)",
			Args:  cobra.ExactArgs(1),
			ValidArgsFunction: func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
				if len(args) > 0 {
					return nil, cobra.ShellCompDirectiveNoFileComp
				}
				prefix := strings.ToLower(strings.TrimSpace(toComplete))
				var comps []string
				for _, m := range domain.ValidCapsLockModes() {
					ms := string(m)
					if prefix != "" && !strings.HasPrefix(ms, prefix) {
						continue
					}
					comps = append(comps, ms+"\t"+capsDescriptions[m])
				}
				return comps, cobra.ShellCompDirectiveNoFileComp
			},
			RunE: func(_ *cobra.Command, args []string) error {
				mode, err := domain.ParseCapsLockMode(args[0])
				if err != nil {
					return err
				}
				caps, err := detectCapsLock()
				if err != nil {
					return err
				}
				st, err := caps.SetCapsLock(mode)
				if err != nil {
					return err
				}
				return printCapsLock(st)
			},
		}),
	)

	// --- option ---
	var listCategory string
	var listEnabled bool
	optionAvailableCmd := &cobra.Command{
		Use:   "available [query]",
		Short: "Browse or search available keyboard options",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, _, _, err := detectOptions()
			if err != nil {
				return err
			}
			catalog, _ := loadCatalog(b)
			if len(catalog) == 0 {
				return fmt.Errorf("keyboard option list is unavailable on this system")
			}
			query := ""
			if len(args) == 1 {
				query = args[0]
			}
			filtered := filterKeyboardOptions(catalog, query, listCategory, listEnabled)
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(filtered))
			}
			return printKeyboardOptionsTable(env, filtered, true)
		},
	}
	optionAvailableCmd.Flags().StringVar(&listCategory, "category", "", "Filter by category name or short prefix")
	optionAvailableCmd.Flags().BoolVar(&listEnabled, "enabled", false, "Only show currently enabled options")
	_ = optionAvailableCmd.RegisterFlagCompletionFunc("category", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		b, _, err := detect()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		catalog, _ := loadCatalog(b)
		seen := map[string]bool{}
		prefix := strings.ToLower(toComplete)
		var comps []string
		for _, opt := range catalog {
			if opt.Group == "" || seen[opt.Group] {
				continue
			}
			seen[opt.Group] = true
			if prefix != "" && !strings.HasPrefix(strings.ToLower(opt.Group), prefix) && !strings.HasPrefix(strings.ToLower(opt.Category), prefix) {
				continue
			}
			if opt.Category != "" && opt.Category != opt.Group {
				comps = append(comps, opt.Group+"\t"+opt.Category)
			} else {
				comps = append(comps, opt.Group)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	})

	var addForce bool
	optionAddCmd := &cobra.Command{
		Use:               "add <option>...",
		Short:             "Enable one or more keyboard options without clearing others",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeOptions(false, true),
		RunE: func(_ *cobra.Command, args []string) error {
			b, optBackend, name, err := detectOptions()
			if err != nil {
				return err
			}
			catalog, byName := loadCatalog(b)
			requested := splitKeyboardOptions(args)
			if len(requested) == 0 {
				return fmt.Errorf("specify at least one keyboard option")
			}
			if err := validateKeyboardOptions(requested, byName, catalog, addForce); err != nil {
				return err
			}
			cur, err := optBackend.GetKeyboardOptions()
			if err != nil {
				return err
			}
			next, replaced := mergeKeyboardOptions(cur, requested, byName)
			updated, err := optBackend.SetKeyboardOptions(next)
			if err != nil {
				return err
			}
			printReplacementNotes(env, replaced)
			return printActiveOptions(name, updated, byName)
		},
	}
	cli.MarkMutating(optionAddCmd)
	optionAddCmd.Flags().BoolVar(&addForce, "force", false, "Bypass option validation")

	var removeForce bool
	optionRemoveCmd := &cobra.Command{
		Use:               "remove <option>...",
		Aliases:           []string{"rm"},
		Short:             "Disable one or more keyboard options while keeping others",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeOptions(true, false),
		RunE: func(_ *cobra.Command, args []string) error {
			b, optBackend, name, err := detectOptions()
			if err != nil {
				return err
			}
			catalog, byName := loadCatalog(b)
			requested := splitKeyboardOptions(args)
			if len(requested) == 0 {
				return fmt.Errorf("specify at least one keyboard option")
			}
			cur, err := optBackend.GetKeyboardOptions()
			if err != nil {
				return err
			}
			next, missing, err := removeKeyboardOptions(cur, requested, byName, catalog, removeForce)
			if err != nil {
				return err
			}
			updated, err := optBackend.SetKeyboardOptions(next)
			if err != nil {
				return err
			}
			if !env.JSONOutput && len(missing) > 0 {
				p := env.Palette(env.Stderr)
				for _, m := range missing {
					_, _ = fmt.Fprintf(env.Stderr, "%s option not enabled: %s\n", p.Warn("note:"), m)
				}
			}
			return printActiveOptions(name, updated, byName)
		},
	}
	cli.MarkMutating(optionRemoveCmd)
	optionRemoveCmd.Flags().BoolVar(&removeForce, "force", false, "Bypass option validation")

	var toggleForce bool
	optionToggleCmd := &cobra.Command{
		Use:               "toggle <option>",
		Short:             "Turn a keyboard option on or off",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeOptions(false, false),
		RunE: func(_ *cobra.Command, args []string) error {
			b, optBackend, name, err := detectOptions()
			if err != nil {
				return err
			}
			catalog, byName := loadCatalog(b)
			target := strings.TrimSpace(args[0])
			if target == "" || strings.Contains(target, ",") {
				return fmt.Errorf("specify a single keyboard option")
			}
			cur, err := optBackend.GetKeyboardOptions()
			if err != nil {
				return err
			}
			isActive := false
			for _, opt := range cur {
				if opt == target {
					isActive = true
					break
				}
			}
			var (
				next     []string
				replaced []optionReplacement
			)
			if isActive {
				next, _, err = removeKeyboardOptions(cur, []string{target}, byName, catalog, true)
				if err != nil {
					return err
				}
			} else {
				if err := validateKeyboardOptions([]string{target}, byName, catalog, toggleForce); err != nil {
					return err
				}
				next, replaced = mergeKeyboardOptions(cur, []string{target}, byName)
			}
			updated, err := optBackend.SetKeyboardOptions(next)
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(domain.KeyboardOptionsState{
					Backend: name,
					Options: cli.NonNilSlice(updated),
					Items:   cli.NonNilSlice(enrichKeyboardOptions(updated, byName)),
				})
			}
			printReplacementNotes(env, replaced)
			meta := domain.KeyboardOption{Name: target}
			if m, ok := byName[target]; ok {
				meta = m
			}
			p := env.Palette(env.Stdout)
			if isActive {
				_, err := fmt.Fprintf(env.Stdout, "%s: %s\n", p.Warn("disabled"), formatOptionLabel(meta))
				return err
			}
			_, err = fmt.Fprintf(env.Stdout, "%s: %s\n", p.OK("enabled"), formatOptionLabel(meta))
			return err
		},
	}
	cli.MarkMutating(optionToggleCmd)
	optionToggleCmd.Flags().BoolVar(&toggleForce, "force", false, "Bypass option validation")

	var setForce bool
	optionSetCmd := &cobra.Command{
		Use:               "set <option>...",
		Short:             "Replace all active keyboard options",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeOptions(false, false),
		RunE: func(_ *cobra.Command, args []string) error {
			b, optBackend, name, err := detectOptions()
			if err != nil {
				return err
			}
			catalog, byName := loadCatalog(b)
			requested := splitKeyboardOptions(args)
			if len(requested) == 0 {
				return fmt.Errorf("specify at least one keyboard option")
			}
			if err := validateKeyboardOptions(requested, byName, catalog, setForce); err != nil {
				return err
			}
			updated, err := optBackend.SetKeyboardOptions(requested)
			if err != nil {
				return err
			}
			return printActiveOptions(name, updated, byName)
		},
	}
	cli.MarkMutating(optionSetCmd)
	optionSetCmd.Flags().BoolVar(&setForce, "force", false, "Bypass option validation")

	optionCmd := &cobra.Command{
		Use:   "option",
		Short: "List, browse, add, remove, or change backend-specific keyboard options",
	}
	optionCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List enabled keyboard options",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, optBackend, name, err := detectOptions()
				if err != nil {
					return err
				}
				_, byName := loadCatalog(b)
				active, err := optBackend.GetKeyboardOptions()
				if err != nil {
					return err
				}
				return printActiveOptions(name, active, byName)
			},
		},
		optionAvailableCmd,
		optionAddCmd,
		optionRemoveCmd,
		optionToggleCmd,
		optionSetCmd,
		cli.MarkMutating(&cobra.Command{
			Use:   "clear",
			Short: "Clear all enabled keyboard options",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				_, optBackend, name, err := detectOptions()
				if err != nil {
					return err
				}
				updated, err := optBackend.SetKeyboardOptions(nil)
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(domain.KeyboardOptionsState{
						Backend: name,
						Options: cli.NonNilSlice(updated),
						Items:   []domain.KeyboardOption{},
					})
				}
				_, err = fmt.Fprintln(env.Stdout, "no keyboard options enabled")
				return err
			},
		}),
	)

	kbCmd := &cobra.Command{
		Use:   domain.DomainKeyboard,
		Short: "Check or change keyboard layout, repeat rate, Caps Lock, and options",
	}
	cli.AddBackendFlag(kbCmd, &override, domain.DomainKeyboard)
	kbCmd.AddCommand(
		layoutCmd,
		repeatCmd,
		capsLockCmd,
		optionCmd,
	)
	return kbCmd
}
