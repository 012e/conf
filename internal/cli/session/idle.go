package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// idleAction describes one idle timer command and the domain that owns it.
type idleAction struct {
	domain string
	short  string
	does   string
	detect func(override string) (domain.IdleTimer, string, error)
}

func (a idleAction) status(env *cli.Env) (domain.IdleTimeouts, error) {
	b, _, err := a.detect(env.OverrideFor(a.domain, ""))
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return b.Status()
}

// idleOverview reports both idle timers; a nil timer could not be read.
type idleOverview struct {
	ScreenOff *domain.IdleTimeouts `json:"screen_off"`
	Sleep     *domain.IdleTimeouts `json:"sleep"`
	Warnings  []string             `json:"warnings,omitempty"`
}

func newIdleCmd(env *cli.Env) *cobra.Command {
	// env registries are read lazily because they may be replaced after the command is built.
	screenOff := idleAction{
		domain: domain.DomainScreenOff,
		short:  "Manage when the screen turns off",
		does:   "its screen turns off",
		detect: func(o string) (domain.IdleTimer, string, error) { return env.ScreenOff.Detect(o) },
	}
	sleep := idleAction{
		domain: domain.DomainSleep,
		short:  "Manage when the computer goes to sleep",
		does:   "it goes to sleep",
		detect: func(o string) (domain.IdleTimer, string, error) { return env.Sleep.Detect(o) },
	}

	cmd := &cobra.Command{
		Use:   "idle",
		Short: "Manage when an idle computer turns its screen off and goes to sleep",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Show screen-off and sleep timeouts",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return printIdleOverview(env, screenOff, sleep)
			},
		},
		newIdleActionCmd(env, screenOff),
		newIdleActionCmd(env, sleep),
	)
	return cmd
}

// printIdleOverview shows whichever timers are available and fails only when neither is.
func printIdleOverview(env *cli.Env, screenOff, sleep idleAction) error {
	var out idleOverview
	p := env.Palette(env.Stdout)
	var text strings.Builder
	var errs []error
	for _, item := range []struct {
		action idleAction
		dst    **domain.IdleTimeouts
	}{{screenOff, &out.ScreenOff}, {sleep, &out.Sleep}} {
		st, err := item.action.status(env)
		if err != nil {
			errs = append(errs, err)
			out.Warnings = append(out.Warnings, err.Error())
			fmt.Fprintf(&text, "%s: %s\n", item.action.domain, p.Warn("unavailable"))
			continue
		}
		*item.dst = &st
		for _, w := range st.Warnings {
			if !slices.Contains(out.Warnings, w) {
				out.Warnings = append(out.Warnings, w)
			}
		}
		fmt.Fprintf(&text, "%s: %s\n", item.action.domain, formatIdleTimeouts(st, p))
	}
	if len(errs) == 2 {
		return errors.Join(errs...)
	}
	if env.JSONOutput {
		return env.EmitJSON(out)
	}
	if _, err := fmt.Fprint(env.Stdout, text.String()); err != nil {
		return err
	}
	env.PrintWarnings(out.Warnings)
	return nil
}

func newIdleActionCmd(env *cli.Env, action idleAction) *cobra.Command {
	var override string
	cmd := &cobra.Command{
		Use:   action.domain,
		Short: action.short,
	}
	cli.AddBackendFlag(cmd, &override, action.domain)

	run := func(op func(domain.IdleTimer) (domain.IdleTimeouts, error)) error {
		b, _, err := action.detect(env.OverrideFor(action.domain, override))
		if err != nil {
			return err
		}
		st, err := op(b)
		if err != nil {
			return err
		}
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		if _, err := fmt.Fprintf(env.Stdout, "%s: %s\n", action.domain, formatIdleTimeouts(st, env.Palette(env.Stdout))); err != nil {
			return err
		}
		env.PrintWarnings(st.Warnings)
		return nil
	}

	var acRaw, batteryRaw string
	setCmd := &cobra.Command{
		Use:   "set [duration]",
		Short: "Set the timeout (e.g. 10m or never, or --ac 30m --battery 10m)",
		Long: "Set how long the computer is idle before " + action.does + ".\n\n" +
			"A duration applies both plugged in and on battery. Use --ac and/or --battery to set them " +
			"separately; the one you leave out keeps its value. Use never, off, or 0 to disable.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			update, err := parseIdleUpdate(c, args, acRaw, batteryRaw)
			if err != nil {
				return err
			}
			return run(func(b domain.IdleTimer) (domain.IdleTimeouts, error) { return b.SetTimeouts(update) })
		},
	}
	setCmd.Flags().StringVar(&acRaw, "ac", "", "Timeout when plugged in (e.g. 30m or never)")
	setCmd.Flags().StringVar(&batteryRaw, "battery", "", "Timeout on battery (e.g. 10m or never)")

	cmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Show the timeout",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return run(domain.IdleTimer.Status)
			},
		},
		cli.MarkMutating(setCmd),
	)
	return cmd
}

func parseIdleUpdate(c *cobra.Command, args []string, acRaw, batteryRaw string) (domain.IdleTimeoutUpdate, error) {
	var update domain.IdleTimeoutUpdate
	acChanged, batteryChanged := c.Flags().Changed("ac"), c.Flags().Changed("battery")
	if len(args) == 1 {
		if acChanged || batteryChanged {
			return update, errors.New("invalid argument: cannot combine a duration with --ac or --battery")
		}
		sec, err := parseTimeoutSec(args[0])
		if err != nil {
			return update, err
		}
		return domain.IdleTimeoutUpdate{ACSec: &sec, BatterySec: &sec}, nil
	}
	if !acChanged && !batteryChanged {
		return update, errors.New("requires at least one of a duration, --ac, or --battery")
	}
	if acChanged {
		sec, err := parseTimeoutSec(acRaw)
		if err != nil {
			return update, err
		}
		update.ACSec = &sec
	}
	if batteryChanged {
		sec, err := parseTimeoutSec(batteryRaw)
		if err != nil {
			return update, err
		}
		update.BatterySec = &sec
	}
	return update, nil
}
