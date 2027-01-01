//go:build e2e

package e2e

import (
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestTUIDisplayRealXvfbSmoke(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockShared(t, &xvfbDisplayMu)
	requireX11Session(t)
	requireTool(t, "xrandr")
	_, env := testkit.IsolatedConfigOpts(t)

	screens := testkit.MustJSON[[]domain.DisplayScreen](t, testkit.MustRunConf(t, []string{"--json", "display", "arrange"}, env...).Stdout)
	if len(screens) == 0 {
		t.Fatal("expected at least one screen from display arrange")
	}

	arrange := testkit.StartTUI(t, []string{"display", "arrange"}, testkit.WithTUIEnv(env...))
	arrange.WaitForAll(testkit.DefaultTUITimeout, "display arrange", screens[0].Name)
	arrange.SendText("q")
	arrange.MustExitZero(testkit.DefaultTUITimeout)

	shell := testkit.StartTUI(t, []string{"tui", "display"}, testkit.WithTUIEnv(env...))
	shell.WaitFor("Monitors & Layout", testkit.DefaultTUITimeout)
	shell.SendText("q")
	shell.MustExitZero(testkit.DefaultTUITimeout)
}
