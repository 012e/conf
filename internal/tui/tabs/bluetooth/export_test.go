package bluetooth

import (
	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
)

// NewForTest constructs a Bluetooth tab with background refresh and spinner
// timers disabled and rfkill reads pointed at rfkillDir.
func NewForTest(env *cli.Env, p term.Palette, rfkillDir string) tui.Tab {
	return newTabWithOptions(env, p, tabOptions{
		rfkillDir:       rfkillDir,
		refreshInterval: -1,
		spinnerInterval: -1,
	})
}

// AuthRequestMsg wraps a BluetoothAuthRequest as the tab's internal message
// so black-box tests can drive auth modal workflows deterministically without
// spawning a blocking listener goroutine.
func AuthRequestMsg(req domain.BluetoothAuthRequest) tea.Msg {
	return authRequestMsg{req: req}
}

// SpinnerTickMsg returns the tab's internal spinner tick message so black-box
// tests can advance loading animations deterministically.
func SpinnerTickMsg() tea.Msg {
	return spinnerTickMsg{}
}
