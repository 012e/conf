// Package brightness is the TUI tab for screen brightness.
package brightness

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
)

const (
	smallStep = 5
	largeStep = 10
)

var (
	_ tui.Tab            = (*Tab)(nil)
	_ tui.FocusableTab   = (*Tab)(nil)
	_ tui.RefreshableTab = (*Tab)(nil)
)

// Tab is the Bubble Tea tab for reading and adjusting screen brightness.
type Tab struct {
	env     *cli.Env
	palette term.Palette
	focused bool

	loading bool
	err     error
	backend domain.Backlight // nil until a read has succeeded
	state   domain.BrightnessState
}

// New constructs a Brightness tab wired to env and palette.
func New(env *cli.Env, p term.Palette) tui.Tab {
	if p.IsZero() {
		p = term.Plain()
	}
	return &Tab{env: env, palette: p}
}

// ID implements tui.Tab.
func (t *Tab) ID() string { return "brightness" }

// Title implements tui.Tab.
func (t *Tab) Title() string { return "Brightness" }

// SetFocused implements tui.FocusableTab.
func (t *Tab) SetFocused(focused bool) { t.focused = focused }

// ShortHelp implements tui.Tab.
func (t *Tab) ShortHelp() string {
	if t.backend == nil {
		return ""
	}
	return "h/l -/+5%  H/L -/+10%"
}

// Init implements tui.Tab.
func (t *Tab) Init() tea.Cmd { return t.Refresh() }

// Refresh implements tui.RefreshableTab.
func (t *Tab) Refresh() tea.Cmd {
	t.loading = true
	return t.loadCmd()
}

// Update implements tui.Tab.
func (t *Tab) Update(msg tea.Msg) (tui.Tab, tea.Cmd) {
	switch msg := msg.(type) {
	case loadedMsg:
		t.loading = false
		t.err = msg.err
		if msg.err == nil {
			t.backend = msg.backend
			t.state = msg.state
		}

	case adjustedMsg:
		t.err = msg.err
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		t.state = msg.state
		return t, tea.Batch(
			func() tea.Msg { return tui.MutatedMsg{Domain: domain.DomainBacklight, Action: "brightness"} },
			tui.NotifySuccess(fmt.Sprintf("brightness: %d%%", msg.state.Percent)),
		)

	case tea.KeyPressMsg:
		if delta := step(msg.String()); delta != 0 && t.backend != nil {
			return t, t.adjustCmd(delta)
		}
	}
	return t, nil
}

// step is the brightness change in percent for key, or 0 when key is unbound.
func step(key string) int {
	switch key {
	case "h", "left", "-":
		return -smallStep
	case "l", "right", "+", "=":
		return smallStep
	case "H", "[":
		return -largeStep
	case "L", "]":
		return largeStep
	}
	return 0
}

// View implements tui.Tab.
func (t *Tab) View(width, _ int) string {
	if width <= 0 {
		return ""
	}
	p := t.palette
	lines := []string{tui.RenderSectionHeader("Brightness", true, t.focused, p)}

	switch {
	case t.backend != nil:
		barWidth := min(max(width-24, 10), 32)
		pct := fmt.Sprintf("%3d%%", t.state.Percent)
		lines = append(lines, fmt.Sprintf("  %s  %s", tui.RenderProgressBar(t.state.Percent, barWidth, p), p.AccentBold(pct)))
		if t.err != nil {
			lines = append(lines, p.Err(wrap(t.err.Error(), width)))
		}
	case t.loading:
		lines = append(lines, p.Dim("  loading…"))
	case t.err != nil:
		lines = append(lines,
			p.Warn("  No usable backlight."),
			p.Dim(wrap(t.err.Error(), width)),
			p.Dim(wrap("Run 'conf doctor -v' for details.", width)),
		)
	}
	return strings.Join(lines, "\n")
}

// wrap indents text by two cells and wraps it to width.
func wrap(text string, width int) string {
	return lipgloss.NewStyle().PaddingLeft(2).Width(width).Render(text)
}

type loadedMsg struct {
	backend domain.Backlight
	state   domain.BrightnessState
	err     error
}

type adjustedMsg struct {
	state domain.BrightnessState
	err   error
}

func (t *Tab) loadCmd() tea.Cmd {
	env := t.env
	return func() tea.Msg {
		b, _, err := env.Backlight.Detect(env.OverrideFor(domain.DomainBacklight, ""))
		if err != nil {
			return loadedMsg{err: err}
		}
		state, err := b.GetBrightness()
		return loadedMsg{backend: b, state: state, err: err}
	}
}

func (t *Tab) adjustCmd(delta int) tea.Cmd {
	b := t.backend
	return func() tea.Msg {
		state, err := b.AdjustBrightness(delta)
		return adjustedMsg{state: state, err: err}
	}
}
