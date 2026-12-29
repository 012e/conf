package tui

import tea "github.com/charmbracelet/bubbletea"

// Focus identifies which pane currently receives keyboard input.
type Focus int

const (
	FocusSidebar Focus = iota
	FocusContent
)

// Tab is the minimal contract for a pane hosted inside the TUI shell.
type Tab interface {
	ID() string
	Title() string
	ShortHelp() string
	Init() tea.Cmd
	Update(msg tea.Msg) (Tab, tea.Cmd)
	View(width, height int) string
}

// FocusableTab is implemented by tabs that want to react when focus moves
// between the sidebar and the content pane.
type FocusableTab interface {
	SetFocused(focused bool)
}

// ModalTab is implemented by tabs that temporarily capture all keyboard input
// (for example, inline editors or confirmation dialogs).
type ModalTab interface {
	CapturesKeys() bool
}

// RefreshableTab is implemented by tabs that support an explicit reload via R.
type RefreshableTab interface {
	Refresh() tea.Cmd
}

// MouseOriginAware is implemented by tabs that translate terminal mouse
// coordinates into content-relative coordinates.
type MouseOriginAware interface {
	SetContentOrigin(x, y int)
}

// CloserTab is implemented by tabs that hold background resources (such as
// D-Bus connections or discovery sessions) that should be released on exit.
type CloserTab interface {
	Close() error
}

// MutatedMsg notifies the shell that a tab mutated persistent system state.
type MutatedMsg struct {
	Domain string
	Action string
}

// StatusMsg updates the optional status line in the shell footer.
type StatusMsg struct {
	Text  string
	IsErr bool
}

// RequestSidebarFocusMsg asks the shell to return focus to the sidebar.
type RequestSidebarFocusMsg struct{}
