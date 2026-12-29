package display

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui/layoutcanvas"
)

func newLayoutCmd(env *cli.Env) *cobra.Command {
	var override string
	var ignoreLid bool
	var noTUI bool

	cmd := &cobra.Command{
		Use:   "arrange",
		Short: "Visually arrange connected monitors",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := env.Display.Detect(env.OverrideFor(domain.DomainDisplay, override))
			if err != nil {
				return err
			}
			arr, ok := b.(domain.DisplayArranger)
			if !ok {
				return fmt.Errorf("display backend does not support arranging monitors")
			}
			screens, err := arr.GetLayout(ignoreLid)
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(screens))
			}
			p := env.Palette(env.Stdout)
			if noTUI || !isInteractiveFile(env.Stdout) || !isInteractiveFile(os.Stdin) {
				_, err := fmt.Fprint(env.Stdout, layoutcanvas.RenderStatic(screens, term.TerminalWidth(env.Stdout), p))
				return err
			}
			if len(screens) == 0 {
				_, err := fmt.Fprintln(env.Stdout, "no connected monitors")
				return err
			}

			m := layoutcanvas.New(arr, screens, p, layoutcanvas.Options{
				IgnoreLid:  ignoreLid,
				ShowHeader: true,
				ShowHelp:   true,
			})
			prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithOutput(env.Stdout))
			finalModel, err := prog.Run()
			if err != nil {
				return err
			}
			if fm, ok := finalModel.(layoutcanvas.Model); ok && fm.Applied() {
				env.MarkMutated()
				_, err := fmt.Fprintln(env.Stdout, "applied display layout")
				return err
			}
			return nil
		},
	}
	cli.AddLocalBackendFlag(cmd, &override, domain.DomainDisplay)
	cmd.Flags().BoolVar(&ignoreLid, "ignore-lid", false, "Treat laptop lid panel as connected even when closed")
	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "Disable interactive TUI and print static layout")
	return cmd
}

func isInteractiveFile(w any) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
