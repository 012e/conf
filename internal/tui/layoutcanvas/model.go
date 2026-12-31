package layoutcanvas

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"conf/internal/domain"
	"conf/internal/term"
)

const (
	moveStep       = 80
	ConfirmSeconds = 10
)

type tuiMode int

const (
	modeEdit tuiMode = iota
	modeConfirm
)

type tickMsg struct{}

func tickSecond() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return tickMsg{}
	})
}

// Options configures a standalone or embedded monitor arranger Model.
type Options struct {
	IgnoreLid  bool
	Embedded   bool
	ShowHeader bool
	ShowHelp   bool
	OriginX    int
	OriginY    int
}

// AppliedMsg is emitted in embedded mode when the user confirms a layout change.
type AppliedMsg struct {
	Screens []domain.DisplayScreen
}

// ExitMsg is emitted in embedded mode when the user exits arrange mode.
type ExitMsg struct{}

// Model is a Bubble Tea model for arranging connected monitors interactively.
type Model struct {
	arranger domain.DisplayArranger
	opts     Options
	palette  term.Palette

	originX int
	originY int

	original  []domain.DisplayScreen
	screens   []domain.DisplayScreen
	selected  int
	mode      tuiMode
	countdown int
	status    string
	isErr     bool

	width  int
	height int
	proj   canvasProjection

	// Mouse drag state.
	dragging    bool
	dragIdx     int
	dragStartC  int
	dragStartR  int
	dragOriginX int
	dragOriginY int
	dragProj    canvasProjection

	// Hit zones for the "off" tray row.
	offTrayRow  int
	offTrayHits []trayHit

	applied bool
}

type trayHit struct {
	idx   int
	start int
	end   int
}

func (m Model) headerOffset() int {
	if m.opts.ShowHeader {
		return 1
	}
	return 0
}

func computeOffTray(screens []domain.DisplayScreen, projHeight, headerOffset int) (int, []trayHit) {
	row := headerOffset + 2 + projHeight
	var hits []trayHit
	col := len("off: ")
	for i, s := range screens {
		if s.Enabled {
			continue
		}
		label := fmt.Sprintf("[%s]", s.Name)
		hits = append(hits, trayHit{idx: i, start: col, end: col + len(label)})
		col += len(label) + 1
	}
	return row, hits
}

// New creates a new monitor arranger Model.
func New(arranger domain.DisplayArranger, screens []domain.DisplayScreen, palette term.Palette, opts Options) Model {
	orig := CloneScreens(screens)
	draft := CloneScreens(screens)
	sel := 0
	for i, s := range draft {
		if s.Enabled {
			sel = i
			break
		}
	}
	m := Model{
		arranger: arranger,
		opts:     opts,
		palette:  palette,
		originX:  opts.OriginX,
		originY:  opts.OriginY,
		original: orig,
		screens:  draft,
		selected: sel,
		width:    76,
		height:   20,
	}
	m.reproject()
	return m
}

// SetSize updates the available viewport dimensions and reprojects if not dragging.
func (m *Model) SetSize(width, height int) {
	m.width = width
	m.height = height
	if !m.dragging {
		m.reproject()
	}
}

// SetOrigin sets the terminal screen offset used for mouse hit-testing.
func (m *Model) SetOrigin(x, y int) {
	m.originX = x
	m.originY = y
}

// Applied reports whether the user confirmed applying a layout.
func (m Model) Applied() bool {
	return m.applied
}

// InConfirm reports whether the model is waiting for apply confirmation.
func (m Model) InConfirm() bool {
	return m.mode == modeConfirm
}

// IsDragging reports whether a monitor is currently being dragged with the mouse.
func (m Model) IsDragging() bool {
	return m.dragging
}

// Screens returns a copy of the current draft screens.
func (m Model) Screens() []domain.DisplayScreen {
	return CloneScreens(m.screens)
}

// HelpLine returns the key hint line appropriate for embedded or standalone mode.
func (m Model) HelpLine() string {
	if m.opts.Embedded {
		return "drag/hjkl move  tab select  r rotate  p primary  space on/off  enter apply  esc back"
	}
	return "drag/hjkl move  tab select  r rotate  p primary  space on/off  enter apply  q quit"
}

func (m *Model) canvasSize() (int, int) {
	cw := min(max(m.width-2, MinCanvasW), 110)
	// Reserve rows for optional header (1), canvas border (2), off tray (1), info (1), optional help (1), padding (2).
	reserve := 6
	if m.opts.ShowHeader {
		reserve++
	}
	if m.opts.ShowHelp {
		reserve++
	}
	ch := min(max(m.height-reserve, MinCanvasH), 24)
	return cw, ch
}

func (m *Model) reproject() {
	cw, ch := m.canvasSize()
	m.proj = projectScreens(m.screens, cw, ch)
	m.offTrayRow, m.offTrayHits = computeOffTray(m.screens, m.proj.height, m.headerOffset())
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		return m, nil

	case tickMsg:
		if m.mode != modeConfirm {
			return m, nil
		}
		m.countdown--
		if m.countdown <= 0 {
			m.revertLayout("timed out — reverted previous layout")
			return m, nil
		}
		return m, tickSecond()

	case tea.KeyPressMsg:
		if m.mode == modeConfirm {
			return m.handleConfirmKey(msg)
		}
		return m.handleEditKey(msg)

	case tea.MouseMsg:
		if m.mode != modeEdit {
			return m, nil
		}
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m Model) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		if m.opts.Embedded {
			m.original = CloneScreens(m.screens)
			m.applied = true
			m.mode = modeEdit
			m.countdown = 0
			m.status = "applied display layout"
			m.isErr = false
			screens := CloneScreens(m.screens)
			return m, func() tea.Msg { return AppliedMsg{Screens: screens} }
		}
		m.applied = true
		return m, tea.Quit
	case "n", "N", "esc", "q", "ctrl+c":
		m.revertLayout("reverted previous layout")
		return m, nil
	}
	return m, nil
}

func (m *Model) revertLayout(note string) {
	m.mode = modeEdit
	m.countdown = 0
	if err := m.arranger.ApplyLayout(m.original, m.opts.IgnoreLid); err != nil {
		m.status = fmt.Sprintf("revert failed: %v", err)
		m.isErr = true
		return
	}
	m.status = note
	m.isErr = false
}

func (m Model) handleEditKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc", "ctrl+c":
		if m.opts.Embedded {
			return m, func() tea.Msg { return ExitMsg{} }
		}
		return m, tea.Quit
	case "tab":
		if len(m.screens) > 0 {
			m.selected = (m.selected + 1) % len(m.screens)
		}
	case "shift+tab":
		if len(m.screens) > 0 {
			m.selected = (m.selected - 1 + len(m.screens)) % len(m.screens)
		}
	case "h", rotateLeft:
		m.nudge(-moveStep, 0)
	case "l", rotateRight:
		m.nudge(moveStep, 0)
	case "k", "up":
		m.nudge(0, -moveStep)
	case "j", "down":
		m.nudge(0, moveStep)
	case "r":
		m.rotateSelected()
	case "p":
		m.setPrimarySelected()
	case "space":
		m.toggleSelected()
	case "enter":
		if len(m.proj.overlap) > 0 {
			m.status = "screens overlap — move them apart before applying"
			m.isErr = true
			return m, nil
		}
		NormalizeOrigin(m.screens)
		m.reproject()
		if err := m.arranger.ApplyLayout(m.screens, m.opts.IgnoreLid); err != nil {
			m.status = fmt.Sprintf("apply failed: %v", err)
			m.isErr = true
			return m, nil
		}
		m.mode = modeConfirm
		m.countdown = ConfirmSeconds
		m.status = ""
		m.isErr = false
		return m, tickSecond()
	}
	return m, nil
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	headerOffset := m.headerOffset()
	offRow := m.originY + headerOffset + 2 + m.proj.height

	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		col := msg.X - m.originX - 1
		row := msg.Y - m.originY - headerOffset - 1
		// Click inside the "off" tray row selects a disabled screen.
		if msg.Y == offRow {
			relX := msg.X - m.originX
			for _, h := range m.offTrayHits {
				if relX >= h.start && relX < h.end {
					m.selected = h.idx
					m.status = ""
					m.isErr = false
					return m, nil
				}
			}
		}
		if col < 0 || row < 0 || col >= m.proj.width || row >= m.proj.height {
			return m, nil
		}
		idx := m.proj.screenAt(col, row)
		if idx < 0 {
			return m, nil
		}
		m.selected = idx
		m.dragging = true
		m.dragIdx = idx
		m.dragStartC = col
		m.dragStartR = row
		m.dragOriginX = m.screens[idx].X
		m.dragOriginY = m.screens[idx].Y
		m.dragProj = m.proj
		m.status = ""
		m.isErr = false

	case tea.MouseMotionMsg:
		if !m.dragging {
			return m, nil
		}
		col := msg.X - m.originX - 1
		row := msg.Y - m.originY - headerOffset - 1
		dx, dy := m.dragProj.deltaPixels(col-m.dragStartC, row-m.dragStartR)
		m.screens[m.dragIdx].X = m.dragOriginX + dx
		m.screens[m.dragIdx].Y = m.dragOriginY + dy
		SnapScreen(m.screens, m.dragIdx, DefaultSnap)
		m.reproject()

	case tea.MouseReleaseMsg:
		if !m.dragging {
			return m, nil
		}
		m.dragging = false
		NormalizeOrigin(m.screens)
		m.reproject()
	}
	return m, nil
}

func (m *Model) nudge(dx, dy int) {
	if m.selected < 0 || m.selected >= len(m.screens) {
		return
	}
	if !m.screens[m.selected].Enabled {
		m.status = "screen is off — press space to enable"
		m.isErr = true
		return
	}
	m.screens[m.selected].X += dx
	m.screens[m.selected].Y += dy
	NormalizeOrigin(m.screens)
	m.reproject()
	m.status = ""
	m.isErr = false
}

func (m *Model) rotateSelected() {
	if m.selected < 0 || m.selected >= len(m.screens) {
		return
	}
	order := []string{"normal", rotateRight, "inverted", rotateLeft}
	cur := m.screens[m.selected].Rotate
	next := rotateRight
	for i, v := range order {
		if v == cur {
			next = order[(i+1)%len(order)]
			break
		}
	}
	m.screens[m.selected].Rotate = next
	m.reproject()
	m.status = ""
	m.isErr = false
}

func (m *Model) setPrimarySelected() {
	if m.selected < 0 || m.selected >= len(m.screens) {
		return
	}
	if !m.screens[m.selected].Enabled {
		m.status = "screen is off — press space to enable"
		m.isErr = true
		return
	}
	for i := range m.screens {
		m.screens[i].Primary = i == m.selected
	}
	m.status = ""
	m.isErr = false
}

func (m *Model) toggleSelected() {
	if m.selected < 0 || m.selected >= len(m.screens) {
		return
	}
	s := &m.screens[m.selected]
	if s.Enabled {
		enabled := 0
		for _, o := range m.screens {
			if o.Enabled {
				enabled++
			}
		}
		if enabled <= 1 {
			m.status = "cannot turn off the last screen"
			m.isErr = true
			return
		}
		s.Enabled = false
		s.Primary = false
		NormalizeOrigin(m.screens)
		m.reproject()
		m.status = ""
		m.isErr = false
		return
	}
	// Enable placed flush to the right of all currently enabled screens.
	_, minY, maxX, _, ok := EnabledBounds(m.screens)
	s.Enabled = true
	if ok {
		s.X = maxX
		s.Y = minY
	} else {
		s.X = 0
		s.Y = 0
	}
	if s.Rotate == "" {
		s.Rotate = "normal"
	}
	NormalizeOrigin(m.screens)
	m.reproject()
	m.status = ""
	m.isErr = false
}

// View implements tea.Model.
func (m Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// Render returns the rendered layout canvas as a string.
func (m Model) Render() string {
	p := m.palette
	cw := m.proj.width
	canvas := renderCanvas(m.screens, m.proj, m.selected, p)

	var b strings.Builder

	if m.opts.ShowHeader {
		title := p.Header("display arrange")
		_, _, maxX, maxY, ok := EnabledBounds(m.screens)
		meta := ""
		if ok {
			meta = fmt.Sprintf("%dx%d", maxX, maxY)
		}
		if len(m.proj.overlap) > 0 {
			meta = p.ErrBold("OVERLAP") + "  " + meta
		}
		b.WriteString(title)
		if meta != "" {
			b.WriteString("  ")
			b.WriteString(meta)
		}
		b.WriteByte('\n')
	}

	// Canvas frame.
	b.WriteRune('┌')
	b.WriteString(strings.Repeat("─", cw))
	b.WriteRune('┐')
	b.WriteByte('\n')
	for line := range strings.SplitSeq(canvas, "\n") {
		b.WriteRune('│')
		b.WriteString(line)
		b.WriteRune('│')
		b.WriteByte('\n')
	}
	b.WriteRune('└')
	b.WriteString(strings.Repeat("─", cw))
	b.WriteRune('┘')
	b.WriteByte('\n')

	// Off tray row.
	var offParts []string
	for i, s := range m.screens {
		if s.Enabled {
			continue
		}
		label := fmt.Sprintf("[%s]", s.Name)
		if i == m.selected {
			offParts = append(offParts, p.AccentBold(label))
		} else {
			offParts = append(offParts, p.Dim(label))
		}
	}
	if len(offParts) > 0 {
		b.WriteString("off: ")
		b.WriteString(strings.Join(offParts, " "))
	}
	b.WriteByte('\n')

	// Selected screen summary.
	if m.selected >= 0 && m.selected < len(m.screens) {
		s := m.screens[m.selected]
		ew, eh := s.EffectiveSize()
		state := p.OK("on")
		if !s.Enabled {
			state = p.Dim("off")
		}
		info := fmt.Sprintf("%s (%s) %dx%d +%d+%d", p.AccentBold(s.Name), state, ew, eh, s.X, s.Y)
		if rot := rotateLabel(s.Rotate); rot != "" {
			info += " " + rot
		}
		if s.Primary {
			info += " " + p.OK("primary")
		}
		b.WriteString(info)
	}
	b.WriteByte('\n')

	// Confirm prompt or status + optional key hints.
	if m.mode == modeConfirm {
		b.WriteString(p.Warn(fmt.Sprintf("Keep this layout? [y] keep  [n] revert (%ds)", m.countdown)))
		b.WriteByte('\n')
		return b.String()
	}

	if m.status != "" {
		if m.isErr {
			b.WriteString(p.Err(m.status))
		} else {
			b.WriteString(p.OK(m.status))
		}
		b.WriteByte('\n')
	}
	if m.opts.ShowHelp {
		b.WriteString(term.RenderKeyHints(m.HelpLine(), p))
		b.WriteByte('\n')
	}
	return b.String()
}
