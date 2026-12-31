package wifi

import (
	"os"

	"conf/internal/cli"
	"conf/internal/term"
	"conf/internal/tui"
)

// NewForTest constructs a Wi-Fi tab with background refresh and spinner timers
// disabled so black-box tests in package wifi_test remain deterministic.
func NewForTest(env *cli.Env, p term.Palette, rfkillDir string, statFn func(string) (os.FileInfo, error)) tui.Tab {
	return newTabWithOptions(env, p, tabOptions{
		rfkillDir:       rfkillDir,
		refreshInterval: -1,
		spinnerInterval: -1,
		statFn:          statFn,
	})
}
