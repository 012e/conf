package tui

import (
	"fmt"
	"io"
	"strings"

	"conf/internal/term"

	tea "charm.land/bubbletea/v2"
)

const (
	defaultWidth   = 80
	defaultHeight  = 24
	wideSidebarW   = 20
	narrowSidebarW = 14
	narrowCutoff   = 64
)

// Config configures a reusable left-sidebar TUI shell.
type Config struct {
	Palette    term.Palette
	Tabs       []Tab
	InitialTab string
	OnMutate   func(MutatedMsg)
}

// Model is the Bubble Tea model for the left-sidebar TUI shell.
type Model struct {
	styles      styles
	tabs        []Tab
	initialized []bool
	active      int
	focus       Focus
	width       int
	height      int
	notification Notification
	mutated      bool
	onMutate    func(MutatedMsg)
}

// New validates cfg and constructs a shell Model.
func New(cfg Config) (Model, error) {
	if len(cfg.Tabs) == 0 {
		return Model{}, fmt.Errorf("tui: at least one tab is required")
	}

	tabs := make([]Tab, len(cfg.Tabs))
	ids := make([]string, len(cfg.Tabs))
	seen := make(map[string]struct{}, len(cfg.Tabs))
	initialIdx := -1

	for i, tab := range cfg.Tabs {
		if tab == nil {
			return Model{}, fmt.Errorf("tui: tab at index %d is nil", i)
		}
		id := tab.ID()
		if id == "" {
			return Model{}, fmt.Errorf("tui: tab at index %d has empty ID", i)
		}
		if _, dup := seen[id]; dup {
			return Model{}, fmt.Errorf("tui: duplicate tab ID %q", id)
		}
		seen[id] = struct{}{}
		tabs[i] = tab
		ids[i] = id
		if cfg.InitialTab != "" && id == cfg.InitialTab {
			initialIdx = i
		}
	}

	if cfg.InitialTab != "" && initialIdx < 0 {
		return Model{}, fmt.Errorf("unknown tab %q (available: %s)", cfg.InitialTab, strings.Join(ids, ", "))
	}
	if initialIdx < 0 {
		initialIdx = 0
	}

	focus := FocusSidebar
	if len(tabs) == 1 || cfg.InitialTab != "" {
		focus = FocusContent
	}

	m := Model{
		styles:      newStyles(cfg.Palette),
		tabs:        tabs,
		initialized: make([]bool, len(tabs)),
		active:      initialIdx,
		focus:       focus,
		width:       defaultWidth,
		height:      defaultHeight,
		onMutate:    cfg.OnMutate,
	}

	m.syncFocus()
	m.syncMouseOrigins()

	return m, nil
}

// Run constructs the shell model and executes it in an alt-screen Bubble Tea program.
// It returns whether any tab emitted a MutatedMsg.
func Run(cfg Config, output io.Writer) (bool, error) {
	m, err := New(cfg)
	if err != nil {
		return false, err
	}

	var opts []tea.ProgramOption
	if output != nil {
		opts = append(opts, tea.WithOutput(output))
	}

	p := tea.NewProgram(m, opts...)
	final, err := p.Run()
	if fm, ok := final.(Model); ok {
		fm.Close()
		return fm.Mutated(), err
	}
	m.Close()
	return false, err
}

// Close releases resources held by initialized tabs implementing CloserTab.
func (m Model) Close() {
	for i, tab := range m.tabs {
		if !m.initialized[i] {
			continue
		}
		if ct, ok := tab.(CloserTab); ok {
			_ = ct.Close()
		}
	}
}

// ActiveTab returns the currently selected tab.
func (m Model) ActiveTab() Tab {
	return m.tabs[m.active]
}

// ActiveIndex returns the zero-based index of the currently selected tab.
func (m Model) ActiveIndex() int {
	return m.active
}

// FocusArea returns whether the sidebar or content pane currently has focus.
func (m Model) FocusArea() Focus {
	return m.focus
}

// Mutated reports whether any tab emitted a MutatedMsg during the session.
func (m Model) Mutated() bool {
	return m.mutated
}

// Init implements tea.Model, lazily initializing only the active tab.
func (m Model) Init() tea.Cmd {
	if !m.initialized[m.active] {
		m.initialized[m.active] = true
		return m.tabs[m.active].Init()
	}
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(1, msg.Width)
		m.height = max(1, msg.Height)
		m.syncMouseOrigins()
		_, contentW, contentH := m.contentRect()
		return m, m.broadcastWindowSize(contentW, contentH)

	case MutatedMsg:
		m.mutated = true
		if m.onMutate != nil {
			m.onMutate(msg)
		}
		return m, nil

	case NotificationMsg:
		had := m.notification.Text != ""
		m.notification = msg.Notification
		if had != (m.notification.Text != "") {
			m.syncMouseOrigins()
			_, contentW, contentH := m.contentRect()
			return m, m.broadcastWindowSize(contentW, contentH)
		}
		return m, nil

	case RequestSidebarFocusMsg:
		m.setFocus(FocusSidebar)
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	default:
		// Dispatch async results to all initialized tabs so background commands
		// complete even after the user switches to a different tab.
		return m, m.broadcastInitialized(msg)
	}
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.activeIsModal() {
		updated, cmd := m.tabs[m.active].Update(msg)
		m.tabs[m.active] = updated
		return m, cmd
	}

	key := msg.String()

	if m.focus == FocusSidebar {
		switch key {
		case "j", "down":
			return m, m.selectTab((m.active + 1) % len(m.tabs))
		case "k", "up":
			return m, m.selectTab((m.active - 1 + len(m.tabs)) % len(m.tabs))
		case "enter", "l", "right", "tab":
			m.setFocus(FocusContent)
			return m, nil
		case "R":
			return m, m.refreshActive()
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		}
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			idx := int(key[0] - '1')
			if idx < len(m.tabs) {
				return m, m.selectTab(idx)
			}
			return m, nil
		}
		return m, nil
	}

	// FocusContent
	switch key {
	case "esc":
		m.setFocus(FocusSidebar)
		return m, nil
	case "R":
		return m, m.refreshActive()
	case "q", "ctrl+c":
		return m, tea.Quit
	default:
		updated, cmd := m.tabs[m.active].Update(msg)
		m.tabs[m.active] = updated
		return m, cmd
	}
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	sidebarW := m.sidebarWidth()
	originX, _, contentH := m.contentRect()

	if click, ok := msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
		// Click inside sidebar.
		if click.X >= 0 && click.X < sidebarW && click.Y >= 0 && click.Y < contentH {
			idx := click.Y
			if idx >= 0 && idx < len(m.tabs) {
				if idx == m.active {
					m.setFocus(FocusContent)
					return m, nil
				}
				m.setFocus(FocusSidebar)
				return m, m.selectTab(idx)
			}
			return m, nil
		}

		// Click inside content pane.
		if click.X >= originX && click.Y >= 0 && click.Y < contentH {
			if !m.activeIsModal() {
				m.setFocus(FocusContent)
			}
			updated, cmd := m.tabs[m.active].Update(msg)
			m.tabs[m.active] = updated
			return m, cmd
		}

		return m, nil
	}

	// Forward motion, release, wheel, and non-left clicks to the active tab.
	updated, cmd := m.tabs[m.active].Update(msg)
	m.tabs[m.active] = updated
	return m, cmd
}

func (m *Model) selectTab(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.tabs) || idx == m.active {
		return nil
	}
	if ft, ok := m.tabs[m.active].(FocusableTab); ok {
		ft.SetFocused(false)
	}
	m.active = idx
	if ft, ok := m.tabs[m.active].(FocusableTab); ok {
		ft.SetFocused(m.focus == FocusContent)
	}
	if !m.initialized[idx] {
		m.initialized[idx] = true
		return m.tabs[idx].Init()
	}
	return nil
}

func (m *Model) setFocus(f Focus) {
	m.focus = f
	m.syncFocus()
}

func (m *Model) syncFocus() {
	for i, tab := range m.tabs {
		if ft, ok := tab.(FocusableTab); ok {
			ft.SetFocused(i == m.active && m.focus == FocusContent)
		}
	}
}

func (m *Model) syncMouseOrigins() {
	originX, _, _ := m.contentRect()
	for _, tab := range m.tabs {
		if mo, ok := tab.(MouseOriginAware); ok {
			mo.SetContentOrigin(originX, 0)
		}
	}
}

func (m *Model) refreshActive() tea.Cmd {
	if rt, ok := m.tabs[m.active].(RefreshableTab); ok {
		return rt.Refresh()
	}
	return nil
}

func (m Model) activeIsModal() bool {
	mt, ok := m.tabs[m.active].(ModalTab)
	return ok && mt.CapturesKeys()
}

func (m Model) broadcastWindowSize(contentW, contentH int) tea.Cmd {
	sizeMsg := tea.WindowSizeMsg{Width: contentW, Height: contentH}
	var cmds []tea.Cmd
	for i, tab := range m.tabs {
		updated, cmd := tab.Update(sizeMsg)
		m.tabs[i] = updated
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

func (m Model) broadcastInitialized(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	for i, tab := range m.tabs {
		if !m.initialized[i] {
			continue
		}
		updated, cmd := tab.Update(msg)
		m.tabs[i] = updated
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

func (m Model) sidebarWidth() int {
	if m.width < narrowCutoff {
		return narrowSidebarW
	}
	return wideSidebarW
}

func (m Model) footerRows() int {
	if m.notification.Text != "" {
		return 3
	}
	return 2
}

func (m Model) contentRect() (originX, width, height int) {
	sidebarW := m.sidebarWidth()
	originX = sidebarW + 2
	width = max(1, m.width-sidebarW-2)
	height = max(1, m.height-m.footerRows())
	return originX, width, height
}

// View implements tea.Model.
func (m Model) View() tea.View {
	sidebarW := m.sidebarWidth()
	_, contentW, contentH := m.contentRect()

	lines := make([]string, 0, m.height)

	// Body: sidebar | space + content.
	contentView := m.tabs[m.active].View(contentW, contentH)
	contentLines := strings.Split(contentView, "\n")
	vdiv := m.styles.verticalDivider()

	for row := range contentH {
		var side string
		if row < len(m.tabs) {
			side = m.styles.sidebarItem(m.tabs[row].Title(), row == m.active, m.focus == FocusSidebar, sidebarW)
		} else {
			side = strings.Repeat(" ", sidebarW)
		}

		var content string
		if row < len(contentLines) {
			content = PadRight(Truncate(contentLines[row], contentW), contentW)
		} else {
			content = strings.Repeat(" ", contentW)
		}

		line := side + vdiv + " " + content
		lines = append(lines, Truncate(line, m.width))
	}

	// Footer: optional notification line, divider, help line.
	if m.notification.Text != "" {
		lines = append(lines, m.styles.notificationLine(m.notification, m.width))
	}
	lines = append(lines, m.styles.divider(m.width))
	if hints := m.helpText(); hints != "" {
		lines = append(lines, m.styles.helpLine(hints, m.width))
	} else {
		lines = append(lines, m.styles.dimLine("modal active", m.width))
	}

	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) helpText() string {
	if m.activeIsModal() {
		if h := m.tabs[m.active].ShortHelp(); h != "" {
			return h
		}
		return ""
	}

	if m.focus == FocusSidebar {
		hints := fmt.Sprintf("j/k move · enter/tab focus · 1-%d jump", min(len(m.tabs), 9))
		if _, ok := m.tabs[m.active].(RefreshableTab); ok {
			hints += " · R refresh"
		}
		return hints + " · q quit"
	}

	parts := []string{"esc sidebar"}
	if h := m.tabs[m.active].ShortHelp(); h != "" {
		parts = append(parts, h)
	}
	if _, ok := m.tabs[m.active].(RefreshableTab); ok {
		parts = append(parts, "R refresh")
	}
	parts = append(parts, "q quit")
	return strings.Join(parts, " · ")
}
