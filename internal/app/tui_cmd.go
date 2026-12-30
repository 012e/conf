package app

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"conf/internal/term"
	"conf/internal/tui"
	bluetoothtab "conf/internal/tui/tabs/bluetooth"
	displaytab "conf/internal/tui/tabs/display"
	wifitab "conf/internal/tui/tabs/wifi"
)

func (a *App) buildTUITabs(p term.Palette) []tui.Tab {
	return []tui.Tab{
		displaytab.New(a.Env, p),
		bluetoothtab.New(a.Env, p),
		wifitab.New(a.Env, p),
	}
}

func (a *App) newTUICmd() *cobra.Command {
	var initialTab string

	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Open interactive desktop settings TUI",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.JSONOutput {
				return usageError{err: fmt.Errorf("--json is not supported by conf tui")}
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

	cmd.Flags().StringVar(&initialTab, "tab", "", "Open a specific tab by ID")
	_ = cmd.RegisterFlagCompletionFunc("tab", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		tabs := a.buildTUITabs(a.Palette(a.Stdout))
		ids := make([]string, 0, len(tabs))
		for _, t := range tabs {
			ids = append(ids, t.ID())
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	})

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
