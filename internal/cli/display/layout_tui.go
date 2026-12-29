package display

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/domain"
	"conf/internal/term"
)

const (
	moveStep       = 80
	confirmSeconds = 10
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

type layoutModel struct {
	arranger  domain.DisplayArranger
	ignoreLid bool
	palette   term.Palette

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

func computeOffTray(screens []domain.DisplayScreen, projHeight int) (int, []trayHit) {
	row := 3 + projHeight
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

func newLayoutModel(arranger domain.DisplayArranger, screens []domain.DisplayScreen, ignoreLid bool, palette term.Palette) layoutModel {
	orig := cloneScreens(screens)
	draft := cloneScreens(screens)
	sel := 0
	for i, s := range draft {
		if s.Enabled {
			sel = i
			break
		}
	}
	m := layoutModel{
		arranger:  arranger,
		ignoreLid: ignoreLid,
		palette:   palette,
		original:  orig,
		screens:   draft,
		selected:  sel,
		width:     76,
		height:    20,
	}
	m.reproject()
	return m
}

func (m *layoutModel) canvasSize() (int, int) {
	cw := m.width - 2
	if cw < minCanvasW {
		cw = minCanvasW
	}
	if cw > 110 {
		cw = 110
	}
	// Reserve rows for header (1), canvas border (2), off tray (1), info (1), help (1), padding (1).
	ch := m.height - 8
	if ch < minCanvasH {
		ch = minCanvasH
	}
	if ch > 24 {
		ch = 24
	}
	return cw, ch
}

func (m *layoutModel) reproject() {
	cw, ch := m.canvasSize()
	m.proj = projectScreens(m.screens, cw, ch)
	m.offTrayRow, m.offTrayHits = computeOffTray(m.screens, m.proj.height)
}

func (m layoutModel) Init() tea.Cmd {
	return nil
}

func (m layoutModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if !m.dragging {
			m.reproject()
		}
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

	case tea.KeyMsg:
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

func (m layoutModel) handleConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		m.applied = true
		return m, tea.Quit
	case "n", "N", "esc", "q", "ctrl+c":
		m.revertLayout("reverted previous layout")
		return m, nil
	}
	return m, nil
}

func (m *layoutModel) revertLayout(note string) {
	m.mode = modeEdit
	m.countdown = 0
	if err := m.arranger.ApplyLayout(m.original, m.ignoreLid); err != nil {
		m.status = fmt.Sprintf("revert failed: %v", err)
		m.isErr = true
		return
	}
	m.status = note
	m.isErr = false
}

func (m layoutModel) handleEditKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	case "tab":
		if len(m.screens) > 0 {
			m.selected = (m.selected + 1) % len(m.screens)
		}
	case "shift+tab":
		if len(m.screens) > 0 {
			m.selected = (m.selected - 1 + len(m.screens)) % len(m.screens)
		}
	case "h", "left":
		m.nudge(-moveStep, 0)
	case "l", "right":
		m.nudge(moveStep, 0)
	case "k", "up":
		m.nudge(0, -moveStep)
	case "j", "down":
		m.nudge(0, moveStep)
	case "r":
		m.rotateSelected()
	case "p":
		m.setPrimarySelected()
	case " ":
		m.toggleSelected()
	case "enter":
		if len(m.proj.overlap) > 0 {
			m.status = "screens overlap — move them apart before applying"
			m.isErr = true
			return m, nil
		}
		normalizeOrigin(m.screens)
		m.reproject()
		if err := m.arranger.ApplyLayout(m.screens, m.ignoreLid); err != nil {
			m.status = fmt.Sprintf("apply failed: %v", err)
			m.isErr = true
			return m, nil
		}
		m.mode = modeConfirm
		m.countdown = confirmSeconds
		m.status = ""
		m.isErr = false
		return m, tickSecond()
	}
	return m, nil
}

func (m layoutModel) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Canvas interior starts at col 1, row 2 (header = row 0, top border = row 1, left border = col 0).
	col := msg.X - 1
	row := msg.Y - 2

	switch msg.Action {
	case tea.MouseActionPress:
		if msg.Button != tea.MouseButtonLeft {
			return m, nil
		}
		// Click inside the "off" tray row selects a disabled screen.
		if msg.Y == m.offTrayRow {
			for _, h := range m.offTrayHits {
				if msg.X >= h.start && msg.X < h.end {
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

	case tea.MouseActionMotion:
		if !m.dragging {
			return m, nil
		}
		dx, dy := m.dragProj.deltaPixels(col-m.dragStartC, row-m.dragStartR)
		m.screens[m.dragIdx].X = m.dragOriginX + dx
		m.screens[m.dragIdx].Y = m.dragOriginY + dy
		snapScreen(m.screens, m.dragIdx, defaultSnap)
		m.reproject()

	case tea.MouseActionRelease:
		if !m.dragging {
			return m, nil
		}
		m.dragging = false
		normalizeOrigin(m.screens)
		m.reproject()
	}
	return m, nil
}

func (m *layoutModel) nudge(dx, dy int) {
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
	snapScreen(m.screens, m.selected, defaultSnap)
	normalizeOrigin(m.screens)
	m.reproject()
	m.status = ""
	m.isErr = false
}

func (m *layoutModel) rotateSelected() {
	if m.selected < 0 || m.selected >= len(m.screens) {
		return
	}
	order := []string{"normal", "right", "inverted", "left"}
	cur := m.screens[m.selected].Rotate
	next := "right"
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

func (m *layoutModel) setPrimarySelected() {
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

func (m *layoutModel) toggleSelected() {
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
		normalizeOrigin(m.screens)
		m.reproject()
		m.status = ""
		m.isErr = false
		return
	}
	// Enable placed flush to the right of all currently enabled screens.
	_, minY, maxX, _, ok := enabledBounds(m.screens)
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
	normalizeOrigin(m.screens)
	m.reproject()
	m.status = ""
	m.isErr = false
}

func (m layoutModel) View() string {
	p := m.palette
	cw := m.proj.width
	canvas := renderCanvas(m.screens, m.proj, m.selected, p)

	var b strings.Builder

	// Header row (line 0).
	title := p.Header("display arrange")
	_, _, maxX, maxY, ok := enabledBounds(m.screens)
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

	// Canvas frame (rows 1 .. proj.height+2).
	b.WriteRune('┌')
	b.WriteString(strings.Repeat("─", cw))
	b.WriteRune('┐')
	b.WriteByte('\n')
	for _, line := range strings.Split(canvas, "\n") {
		b.WriteRune('│')
		b.WriteString(line)
		b.WriteRune('│')
		b.WriteByte('\n')
	}
	b.WriteRune('└')
	b.WriteString(strings.Repeat("─", cw))
	b.WriteRune('┘')
	b.WriteByte('\n')

	// Off tray row (line proj.height+3).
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

	// Confirm prompt or status + key hints.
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
	b.WriteString(p.Dim("drag/hjkl move  tab select  r rotate  p primary  space on/off  enter apply  q quit"))
	b.WriteByte('\n')
	return b.String()
}
