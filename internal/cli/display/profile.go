package display

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newProfileCmd(env *cli.Env) *cobra.Command {
	var profileOverride string
	profileCmd := &cobra.Command{
		Use:   "profile",
		Short: "List, save, apply, or remove monitor profiles",
	}
	cli.AddBackendFlag(profileCmd, &profileOverride, "display")

	detect := func() (domain.Display, error) {
		b, _, err := env.Display.Detect(env.OverrideFor("display", profileOverride))
		if err != nil {
			return nil, err
		}
		return b, nil
	}

	profileCmd.AddCommand(
		newProfileListCmd(env, detect),
		newProfileGetCmd(env, detect),
		newProfileApplyCmd(env, detect),
		newProfileAutoCmd(env, detect),
		newProfileSaveCmd(env, detect),
		newProfileRemoveCmd(env, detect),
	)
	return profileCmd
}

func newProfileListCmd(env *cli.Env, detect func() (domain.Display, error)) *cobra.Command {
	var detectedOnly bool
	var ignoreLid bool
	c := &cobra.Command{
		Use:   "list",
		Short: "List saved monitor profiles",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			var profiles []string
			if detectedOnly {
				profiles, err = b.DetectedProfiles(ignoreLid)
			} else {
				profiles, err = b.ListProfiles()
			}
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(profiles))
			}
			for _, prof := range profiles {
				fmt.Fprintln(env.Stdout, prof)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&detectedOnly, "detected", false, "Only list profiles matching connected monitors")
	c.Flags().BoolVar(&ignoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
	return c
}

func newProfileGetCmd(env *cli.Env, detect func() (domain.Display, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "Get the active monitor profile",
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
				return env.EmitJSON(struct {
					Profile  string   `json:"profile"`
					Warnings []string `json:"warnings,omitempty"`
				}{
					Profile:  st.ActiveProfile,
					Warnings: st.Warnings,
				})
			}
			env.PrintWarnings(st.Warnings)
			if st.ActiveProfile != "" {
				fmt.Fprintln(env.Stdout, st.ActiveProfile)
			}
			return nil
		},
	}
}

func newProfileApplyCmd(env *cli.Env, detect func() (domain.Display, error)) *cobra.Command {
	var opts domain.DisplayApplyOptions
	var skip string
	c := &cobra.Command{
		Use:   "apply <profile>",
		Short: "Apply a saved monitor profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			applyOpts := opts
			applyOpts.Skip = parseSkipOptions(skip)
			res, err := b.ApplyProfile(args[0], applyOpts)
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(res)
			}
			if applyOpts.DryRun {
				if len(res.Actions) == 0 {
					fmt.Fprintln(env.Stdout, "no display changes needed")
					return nil
				}
				for _, action := range res.Actions {
					fmt.Fprintln(env.Stdout, action)
				}
				return nil
			}
			fmt.Fprintf(env.Stdout, "applied display profile: %s\n", res.Profile)
			return nil
		},
	}
	c.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Preview planned display changes without applying them")
	c.Flags().BoolVar(&opts.IgnoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
	c.Flags().StringVar(&skip, "skip-options", "", "Comma-separated display attributes to skip when applying")
	return c
}

func newProfileAutoCmd(env *cli.Env, detect func() (domain.Display, error)) *cobra.Command {
	var opts domain.DisplayApplyOptions
	var skip string
	c := &cobra.Command{
		Use:   "auto",
		Short: "Automatically select and apply the matching monitor profile",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			autoOpts := opts
			autoOpts.Skip = parseSkipOptions(skip)
			res, err := b.AutoProfile(autoOpts)
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(res)
			}
			if autoOpts.DryRun && res.Changed {
				for _, action := range res.Actions {
					fmt.Fprintln(env.Stdout, action)
				}
				return nil
			}
			switch {
			case res.Profile == "":
				fmt.Fprintln(env.Stdout, "no matching monitor profile")
			case res.Changed:
				label := "applied display profile:"
				if res.Fallback {
					label = "applied fallback profile:"
				}
				fmt.Fprintf(env.Stdout, "%s %s\n", label, res.Profile)
			default:
				fmt.Fprintf(env.Stdout, "display profile already active: %s\n", res.Profile)
			}
			return nil
		},
	}
	c.Flags().StringVarP(&opts.DefaultProfile, "default", "d", "", "Fallback profile when no connected layout matches")
	c.Flags().BoolVar(&opts.Force, "force", false, "Re-apply even if the matching profile is already active")
	c.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Preview planned display changes without applying them")
	c.Flags().BoolVar(&opts.IgnoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
	c.Flags().StringVar(&skip, "skip-options", "", "Comma-separated display attributes to skip when applying")
	return c
}

func parseSkipOptions(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func newProfileSaveCmd(env *cli.Env, detect func() (domain.Display, error)) *cobra.Command {
	var force bool
	var ignoreLid bool
	c := &cobra.Command{
		Use:   "save <profile>",
		Short: "Save the current monitor layout as a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			if err := b.SaveProfile(args[0], force, ignoreLid); err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]string{"saved": args[0]})
			}
			fmt.Fprintf(env.Stdout, "saved display profile: %s\n", args[0])
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "Overwrite an existing profile")
	c.Flags().BoolVar(&ignoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
	return c
}

func newProfileRemoveCmd(env *cli.Env, detect func() (domain.Display, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <profile>",
		Short: "Remove a saved monitor profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			if err := b.RemoveProfile(args[0]); err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]string{"removed": args[0]})
			}
			fmt.Fprintf(env.Stdout, "removed display profile: %s\n", args[0])
			return nil
		},
	}
}
