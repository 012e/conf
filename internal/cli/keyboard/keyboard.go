package keyboard

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// New builds the keyboard command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Keyboard, error) {
		b, _, err := env.Keyboard.Detect(env.OverrideFor(domain.DomainKeyboard, override))
		return b, err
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

	printKB := func(st domain.KeyboardState) error {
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
		if st.Options != "" {
			if _, err := fmt.Fprintf(env.Stdout, " options=%s", st.Options); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintln(env.Stdout)
		return err
	}

	printActiveOptions := func(st domain.KeyboardState, byName map[string]domain.KeyboardOption) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		active := splitKeyboardOptions([]string{st.Options})
		return printKeyboardOptionsTable(env, enrichKeyboardOptions(active, byName), false)
	}

	completeOptions := func(onlyActive, excludeActive bool) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			b, err := detect()
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			catalog, byName := loadCatalog(b)
			st, err := b.GetKeyboard()
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			prefix := strings.ToLower(toComplete)
			var comps []string
			if onlyActive {
				for _, opt := range enrichKeyboardOptions(splitKeyboardOptions([]string{st.Options}), byName) {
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
		b, err := detect()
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
		b, err := detect()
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

	var listLayoutFilter string
	var listVariants bool
	layoutListCmd := &cobra.Command{
		Use:   "list [query]",
		Short: "List available keyboard layouts and variants",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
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
				b, err := detect()
				if err != nil {
					return err
				}
				st, err := b.GetKeyboard()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{"layout": st.Layout, "variant": st.Variant})
				}
				if _, err := fmt.Fprintf(env.Stdout, "layout=%s", st.Layout); err != nil {
					return err
				}
				if st.Variant != "" {
					if _, err := fmt.Fprintf(env.Stdout, " variant=%s", st.Variant); err != nil {
						return err
					}
				}
				_, err = fmt.Fprintln(env.Stdout)
				return err
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:               "set <layout> [variant]",
			Short:             "Set keyboard layout (e.g. us, fr, de)",
			Args:              cobra.RangeArgs(1, 2),
			ValidArgsFunction: completeLayoutSet,
			RunE: func(_ *cobra.Command, args []string) error {
				b, err := detect()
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
		}),
	)

	var listCategory string
	var listEnabled bool
	optionAvailableCmd := &cobra.Command{
		Use:   "available [query]",
		Short: "Browse or search available keyboard options",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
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
		b, err := detect()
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
			b, err := detect()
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
			st, err := b.GetKeyboard()
			if err != nil {
				return err
			}
			next, replaced := mergeKeyboardOptions(splitKeyboardOptions([]string{st.Options}), requested, byName)
			updated, err := b.SetKeyboardOptions(strings.Join(next, ","))
			if err != nil {
				return err
			}
			printReplacementNotes(env, replaced)
			return printActiveOptions(updated, byName)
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
			b, err := detect()
			if err != nil {
				return err
			}
			catalog, byName := loadCatalog(b)
			requested := splitKeyboardOptions(args)
			if len(requested) == 0 {
				return fmt.Errorf("specify at least one keyboard option")
			}
			st, err := b.GetKeyboard()
			if err != nil {
				return err
			}
			next, missing, err := removeKeyboardOptions(splitKeyboardOptions([]string{st.Options}), requested, byName, catalog, removeForce)
			if err != nil {
				return err
			}
			updated, err := b.SetKeyboardOptions(strings.Join(next, ","))
			if err != nil {
				return err
			}
			if !env.JSONOutput && len(missing) > 0 {
				p := env.Palette(env.Stderr)
				for _, m := range missing {
					_, _ = fmt.Fprintf(env.Stderr, "%s option not enabled: %s\n", p.Warn("note:"), m)
				}
			}
			return printActiveOptions(updated, byName)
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
			b, err := detect()
			if err != nil {
				return err
			}
			catalog, byName := loadCatalog(b)
			target := strings.TrimSpace(args[0])
			if target == "" || strings.Contains(target, ",") {
				return fmt.Errorf("specify a single keyboard option")
			}
			st, err := b.GetKeyboard()
			if err != nil {
				return err
			}
			cur := splitKeyboardOptions([]string{st.Options})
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
			updated, err := b.SetKeyboardOptions(strings.Join(next, ","))
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(updated)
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
			b, err := detect()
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
			updated, err := b.SetKeyboardOptions(strings.Join(requested, ","))
			if err != nil {
				return err
			}
			return printActiveOptions(updated, byName)
		},
	}
	cli.MarkMutating(optionSetCmd)
	optionSetCmd.Flags().BoolVar(&setForce, "force", false, "Bypass option validation")

	optionCmd := &cobra.Command{
		Use:   "option",
		Short: "List, browse, add, remove, or change keyboard options",
	}
	optionCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List enabled keyboard options",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				_, byName := loadCatalog(b)
				st, err := b.GetKeyboard()
				if err != nil {
					return err
				}
				items := enrichKeyboardOptions(splitKeyboardOptions([]string{st.Options}), byName)
				if env.JSONOutput {
					return env.EmitJSON(struct {
						Options string                  `json:"options"`
						Items   []domain.KeyboardOption `json:"items"`
					}{
						Options: st.Options,
						Items:   cli.NonNilSlice(items),
					})
				}
				return printKeyboardOptionsTable(env, items, false)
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
				b, err := detect()
				if err != nil {
					return err
				}
				updated, err := b.SetKeyboardOptions("")
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(updated)
				}
				_, err = fmt.Fprintln(env.Stdout, "no keyboard options enabled")
				return err
			},
		}),
	)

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
		b, err := detect()
		if err != nil {
			return nil, err
		}
		rep, ok := b.(domain.KeyboardRepeat)
		if !ok {
			return nil, fmt.Errorf("keyboard repeat rate is unavailable with this backend")
		}
		return rep, nil
	}

	repeatSetCmd := &cobra.Command{
		Use:   "set <delay_ms> <rate_hz>",
		Short: "Set keyboard auto-repeat delay (ms) and rate (Hz)",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			delay, err := strconv.Atoi(args[0])
			if err != nil || delay <= 0 {
				return fmt.Errorf("invalid repeat delay %q: must be a positive integer (ms)", args[0])
			}
			rate, err := strconv.Atoi(args[1])
			if err != nil || rate <= 0 {
				return fmt.Errorf("invalid repeat rate %q: must be a positive integer (Hz)", args[1])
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
		},
	}
	cli.MarkMutating(repeatSetCmd)
	cli.AllowNegativeArgs(repeatSetCmd)

	repeatCmd := &cobra.Command{
		Use:   "repeat",
		Short: "Get or set keyboard auto-repeat delay and rate",
	}
	repeatCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Get current keyboard auto-repeat delay and rate",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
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
		},
		repeatSetCmd,
	)

	kbCmd := &cobra.Command{
		Use:   domain.DomainKeyboard,
		Short: "Check or change keyboard layout, options, and repeat rate",
	}
	cli.AddBackendFlag(kbCmd, &override, domain.DomainKeyboard)
	kbCmd.AddCommand(
		layoutCmd,
		optionCmd,
		repeatCmd,
	)
	return kbCmd
}
