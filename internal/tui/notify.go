package tui

import tea "github.com/charmbracelet/bubbletea"

// NotificationKind classifies a footer notification banner.
type NotificationKind int

const (
	// NotificationSuccess indicates a completed action that succeeded.
	NotificationSuccess NotificationKind = iota
	// NotificationInfo conveys a non-error informational notice.
	NotificationInfo
	// NotificationError reports a failed action or validation error.
	NotificationError
)

// Notification represents a single-line notice shown in the shell footer bar.
// The notification bar is intended for completed actions, informational notices,
// and errors — not in-progress/loading state.
type Notification struct {
	Text string
	Kind NotificationKind
}

// NotificationMsg requests that the shell display (or, when Text is empty, clear)
// a notification in the footer bar.
type NotificationMsg struct {
	Notification Notification
}

// Notify returns a command that displays a notification of the given kind.
func Notify(kind NotificationKind, text string) tea.Cmd {
	return func() tea.Msg {
		return NotificationMsg{Notification: Notification{Text: text, Kind: kind}}
	}
}

// NotifySuccess returns a command that displays a success notification.
func NotifySuccess(text string) tea.Cmd {
	return Notify(NotificationSuccess, text)
}

// NotifyInfo returns a command that displays an informational notification.
func NotifyInfo(text string) tea.Cmd {
	return Notify(NotificationInfo, text)
}

// NotifyError returns a command that displays an error notification.
func NotifyError(text string) tea.Cmd {
	return Notify(NotificationError, text)
}

// ClearNotification returns a command that clears the footer notification bar.
func ClearNotification() tea.Cmd {
	return func() tea.Msg {
		return NotificationMsg{}
	}
}
