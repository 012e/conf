package app

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"conf/internal/term"
	"conf/internal/tui"
	bluetoothtab "conf/internal/tui/tabs/bluetooth"
	brightnesstab "conf/internal/tui/tabs/brightness"
	wifitab "conf/internal/tui/tabs/wifi"
)

func (a *App) buildTUITabs(p term.Palette) []tui.Tab {
	return []tui.Tab{
		bluetoothtab.New(a.Env, p),
		wifitab.New(a.Env, p),
		brightnesstab.New(a.Env, p),
	}
}

func (a *App) newTUICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tui [tab]",
		Short: "Open interactive system settings TUI",
		Args:  cobra.MaximumNArgs(1),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			tabs := a.buildTUITabs(a.Palette(a.Stdout))
			ids := make([]string, 0, len(tabs))
			for _, t := range tabs {
				ids = append(ids, t.ID())
			}
			return ids, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(_ *cobra.Command, args []string) error {
			if a.JSONOutput {
				return usageError{err: fmt.Errorf("--json is not supported by conf tui")}
			}

			var initialTab string
			if len(args) == 1 {
				initialTab = args[0]
			}

			p := a.Palette(a.Stdout)
			cfg := tui.Config{
				Palette:    p,
				Tabs:       a.buildTUITabs(p),
				InitialTab: initialTab,
			}

			if _, err := tui.New(cfg); err != nil {
				return usageError{err: err}
			}

			if !isInteractiveFile(a.Stdout) || !isInteractiveFile(os.Stdin) {
				return fmt.Errorf("conf tui requires an interactive terminal")
			}

			mutated, err := tui.Run(cfg, a.Stdout)
			if mutated {
				a.MarkMutated()
			}
			return err
		},
	}

	return cmd
}

func isInteractiveFile(w any) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
