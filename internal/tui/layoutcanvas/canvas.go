package layoutcanvas

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"conf/internal/domain"
	"conf/internal/term"
)

const (
	cellAspect  = 2.0 // terminal cells are roughly 2x taller than wide
	DefaultSnap = 120 // magnetic edge-snap threshold in pixels
	MinCanvasW  = 44
	MinCanvasH  = 10
	canvasPadX  = 2
	canvasPadY  = 1
)

type boxRect struct {
	idx int
	x   int
	y   int
	w   int
	h   int
}

type canvasProjection struct {
	width   int
	height  int
	minX    float64
	minY    float64
	scaleX  float64
	scaleY  float64
	boxes   []boxRect
	overlap map[int]bool
}

// CloneScreens returns a shallow copy of the screens slice.
func CloneScreens(screens []domain.DisplayScreen) []domain.DisplayScreen {
	cp := make([]domain.DisplayScreen, len(screens))
	copy(cp, screens)
	return cp
}

// NormalizeOrigin shifts all enabled screens so the minimum X and Y are 0.
func NormalizeOrigin(screens []domain.DisplayScreen) {
	first := true
	minX, minY := 0, 0
	for _, s := range screens {
		if !s.Enabled {
			continue
		}
		if first {
			minX, minY = s.X, s.Y
			first = false
			continue
		}
		if s.X < minX {
			minX = s.X
		}
		if s.Y < minY {
			minY = s.Y
		}
	}
	if first || (minX == 0 && minY == 0) {
		return
	}
	for i := range screens {
		if screens[i].Enabled {
			screens[i].X -= minX
			screens[i].Y -= minY
		}
	}
}

// EnabledBounds computes the bounding box of all enabled screens with positive effective size.
func EnabledBounds(screens []domain.DisplayScreen) (minX, minY, maxX, maxY int, ok bool) {
	for _, s := range screens {
		if !s.Enabled {
			continue
		}
		w, h := s.EffectiveSize()
		if w <= 0 || h <= 0 {
			continue
		}
		if !ok {
			minX, minY = s.X, s.Y
			maxX, maxY = s.X+w, s.Y+h
			ok = true
			continue
		}
		if s.X < minX {
			minX = s.X
		}
		if s.Y < minY {
			minY = s.Y
		}
		if s.X+w > maxX {
			maxX = s.X + w
		}
		if s.Y+h > maxY {
			maxY = s.Y + h
		}
	}
	return minX, minY, maxX, maxY, ok
}

// DetectOverlaps returns a set of screen indices that overlap with at least one other enabled screen.
func DetectOverlaps(screens []domain.DisplayScreen) map[int]bool {
	overlaps := make(map[int]bool)
	for i := range screens {
		if !screens[i].Enabled {
			continue
		}
		wi, hi := screens[i].EffectiveSize()
		for j := i + 1; j < len(screens); j++ {
			if !screens[j].Enabled {
				continue
			}
			wj, hj := screens[j].EffectiveSize()
			if screens[i].X < screens[j].X+wj &&
				screens[i].X+wi > screens[j].X &&
				screens[i].Y < screens[j].Y+hj &&
				screens[i].Y+hi > screens[j].Y {
				overlaps[i] = true
				overlaps[j] = true
			}
		}
	}
	return overlaps
}

// SnapScreen snaps screen idx's edges flush to sibling edges when within threshold pixels.
func SnapScreen(screens []domain.DisplayScreen, idx, threshold int) {
	if idx < 0 || idx >= len(screens) || !screens[idx].Enabled || threshold <= 0 {
		return
	}
	cur := &screens[idx]
	cw, ch := cur.EffectiveSize()

	bestDX := threshold + 1
	snapX := cur.X
	bestDY := threshold + 1
	snapY := cur.Y

	for i, other := range screens {
		if i == idx || !other.Enabled {
			continue
		}
		ow, oh := other.EffectiveSize()

		xCandidates := []struct{ src, dst int }{
			{cur.X, other.X},
			{cur.X, other.X + ow},
			{cur.X + cw, other.X},
			{cur.X + cw, other.X + ow},
		}
		for _, c := range xCandidates {
			if d := c.dst - c.src; absInt(d) < absInt(bestDX) {
				bestDX = d
				snapX = cur.X + d
			}
		}

		yCandidates := []struct{ src, dst int }{
			{cur.Y, other.Y},
			{cur.Y, other.Y + oh},
			{cur.Y + ch, other.Y},
			{cur.Y + ch, other.Y + oh},
		}
		for _, c := range yCandidates {
			if d := c.dst - c.src; absInt(d) < absInt(bestDY) {
				bestDY = d
				snapY = cur.Y + d
			}
		}
	}

	if absInt(bestDX) <= threshold {
		cur.X = snapX
	}
	if absInt(bestDY) <= threshold {
		cur.Y = snapY
	}
}

func projectScreens(screens []domain.DisplayScreen, canvasW, canvasH int) canvasProjection {
	if canvasW < MinCanvasW {
		canvasW = MinCanvasW
	}
	if canvasH < MinCanvasH {
		canvasH = MinCanvasH
	}
	p := canvasProjection{
		width:   canvasW,
		height:  canvasH,
		overlap: DetectOverlaps(screens),
	}
	minX, minY, maxX, maxY, ok := EnabledBounds(screens)
	if !ok {
		return p
	}

	worldW := float64(maxX - minX)
	worldH := float64(maxY - minY)
	if worldW <= 0 {
		worldW = 1
	}
	if worldH <= 0 {
		worldH = 1
	}

	innerW := float64(canvasW - 2*canvasPadX)
	innerH := float64(canvasH - 2*canvasPadY)
	if innerW < 8 {
		innerW = 8
	}
	if innerH < 4 {
		innerH = 4
	}

	sx := innerW / worldW
	sy := innerH / worldH
	// Maintain aspect ratio accounting for ~2:1 terminal cell height/width.
	if sy*cellAspect < sx {
		sx = sy * cellAspect
	} else {
		sy = sx / cellAspect
	}
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}

	// Center the projected bounding box inside the canvas.
	usedW := worldW * sx
	usedH := worldH * sy
	offX := (float64(canvasW) - usedW) / 2
	offY := (float64(canvasH) - usedH) / 2

	p.minX = float64(minX)
	p.minY = float64(minY)
	p.scaleX = sx
	p.scaleY = sy

	for i, s := range screens {
		if !s.Enabled {
			continue
		}
		ew, eh := s.EffectiveSize()
		x := int(math.Round(offX + float64(s.X-minX)*sx))
		y := int(math.Round(offY + float64(s.Y-minY)*sy))
		w := int(math.Round(float64(ew) * sx))
		h := int(math.Round(float64(eh) * sy))
		if w < 10 {
			w = 10
		}
		if h < 4 {
			h = 4
		}
		if w > canvasW {
			w = canvasW
		}
		if h > canvasH {
			h = canvasH
		}
		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		if x+w > canvasW {
			x = canvasW - w
		}
		if y+h > canvasH {
			y = canvasH - h
		}
		p.boxes = append(p.boxes, boxRect{idx: i, x: x, y: y, w: w, h: h})
	}
	return p
}

func (p canvasProjection) screenAt(col, row int) int {
	// Check in reverse draw order so topmost box wins.
	for _, b := range slices.Backward(p.boxes) {

		if col >= b.x && col < b.x+b.w && row >= b.y && row < b.y+b.h {
			return b.idx
		}
	}
	return -1
}

func (p canvasProjection) deltaPixels(dCol, dRow int) (int, int) {
	if p.scaleX <= 0 || p.scaleY <= 0 {
		return 0, 0
	}
	return int(math.Round(float64(dCol) / p.scaleX)), int(math.Round(float64(dRow) / p.scaleY))
}

func renderCanvas(screens []domain.DisplayScreen, proj canvasProjection, selected int, p term.Palette) string {
	grid := make([][]rune, proj.height)
	styles := make([][]func(string) string, proj.height)
	for r := 0; r < proj.height; r++ {
		grid[r] = make([]rune, proj.width)
		styles[r] = make([]func(string) string, proj.width)
		for c := 0; c < proj.width; c++ {
			grid[r][c] = ' '
		}
	}

	drawBox := func(b boxRect, isSel bool) {
		s := screens[b.idx]
		isOverlap := proj.overlap[b.idx]

		tl, tr, bl, br, horiz, vert := '┌', '┐', '└', '┘', '─', '│'
		borderStyle := p.Dim
		if s.Primary {
			borderStyle = p.OK
		}
		if isOverlap {
			borderStyle = p.Err
		}
		if isSel {
			tl, tr, bl, br, horiz, vert = '┏', '┓', '┗', '┛', '━', '┃'
			if isOverlap {
				borderStyle = p.ErrBold
			} else {
				borderStyle = p.AccentBold
			}
		}

		// Clear interior.
		for r := b.y + 1; r < b.y+b.h-1; r++ {
			for c := b.x + 1; c < b.x+b.w-1; c++ {
				grid[r][c] = ' '
				styles[r][c] = nil
			}
		}

		// Draw border.
		grid[b.y][b.x] = tl
		styles[b.y][b.x] = borderStyle
		grid[b.y][b.x+b.w-1] = tr
		styles[b.y][b.x+b.w-1] = borderStyle
		grid[b.y+b.h-1][b.x] = bl
		styles[b.y+b.h-1][b.x] = borderStyle
		grid[b.y+b.h-1][b.x+b.w-1] = br
		styles[b.y+b.h-1][b.x+b.w-1] = borderStyle
		for c := b.x + 1; c < b.x+b.w-1; c++ {
			grid[b.y][c] = horiz
			styles[b.y][c] = borderStyle
			grid[b.y+b.h-1][c] = horiz
			styles[b.y+b.h-1][c] = borderStyle
		}
		for r := b.y + 1; r < b.y+b.h-1; r++ {
			grid[r][b.x] = vert
			styles[r][b.x] = borderStyle
			grid[r][b.x+b.w-1] = vert
			styles[r][b.x+b.w-1] = borderStyle
		}

		// Draw labels inside box.
		innerW := b.w - 2
		innerH := b.h - 2
		if innerW <= 0 || innerH <= 0 {
			return
		}
		title := s.Name
		titleStyle := p.Header
		if isSel {
			titleStyle = p.AccentBold
		}
		if s.Primary {
			title += " *"
			if !isSel {
				titleStyle = p.OKBold
			}
		}

		ew, eh := s.EffectiveSize()
		dims := fmt.Sprintf("%dx%d", ew, eh)
		if rot := rotateLabel(s.Rotate); rot != "" {
			dims += " " + rot
		}
		pos := fmt.Sprintf("+%d+%d", s.X, s.Y)

		type label struct {
			text  string
			style func(string) string
		}
		var lines []label
		if innerH >= 1 {
			lines = append(lines, label{title, titleStyle})
		}
		if innerH >= 2 {
			lines = append(lines, label{dims, nil})
		}
		if innerH >= 3 {
			lines = append(lines, label{pos, p.Dim})
		}

		startRow := b.y + 1 + (innerH-len(lines))/2
		for li, l := range lines {
			r := startRow + li
			if r <= b.y || r >= b.y+b.h-1 {
				continue
			}
			runes := []rune(l.text)
			if len(runes) > innerW {
				runes = runes[:innerW]
			}
			col := b.x + 1 + (innerW-len(runes))/2
			for ci, ch := range runes {
				grid[r][col+ci] = ch
				styles[r][col+ci] = l.style
			}
		}
	}

	var selBox *boxRect
	for i := range proj.boxes {
		b := proj.boxes[i]
		if b.idx == selected {
			cp := b
			selBox = &cp
			continue
		}
		drawBox(b, false)
	}
	if selBox != nil {
		drawBox(*selBox, true)
	}

	var out strings.Builder
	for r := 0; r < proj.height; r++ {
		if r > 0 {
			out.WriteByte('\n')
		}
		for c := 0; c < proj.width; c++ {
			ch := string(grid[r][c])
			if styles[r][c] != nil && ch != " " {
				out.WriteString(styles[r][c](ch))
			} else {
				out.WriteString(ch)
			}
		}
	}
	return out.String()
}

// RenderStatic renders a non-interactive bordered monitor layout diagram.
func RenderStatic(screens []domain.DisplayScreen, width int, p term.Palette) string {
	if len(screens) == 0 {
		return "no connected monitors\n"
	}
	if width <= 0 {
		width = 72
	}
	if width > 96 {
		width = 96
	}
	canvasW := width - 2
	canvasH := 12
	if canvasW < MinCanvasW {
		canvasW = MinCanvasW
	}

	proj := projectScreens(screens, canvasW, canvasH)
	canvas := renderCanvas(screens, proj, -1, p)

	var b strings.Builder
	b.WriteRune('┌')
	b.WriteString(strings.Repeat("─", canvasW))
	b.WriteRune('┐')
	b.WriteByte('\n')
	for line := range strings.SplitSeq(canvas, "\n") {
		b.WriteRune('│')
		b.WriteString(line)
		b.WriteRune('│')
		b.WriteByte('\n')
	}
	b.WriteRune('└')
	b.WriteString(strings.Repeat("─", canvasW))
	b.WriteRune('┘')
	b.WriteByte('\n')

	var off []string
	for _, s := range screens {
		if !s.Enabled {
			off = append(off, s.Name)
		}
	}
	if len(off) > 0 {
		b.WriteString("off: ")
		b.WriteString(strings.Join(off, ", "))
		b.WriteByte('\n')
	}
	return b.String()
}

const (
	rotateLeft  = "left"
	rotateRight = "right"
)

func rotateLabel(rot string) string {
	switch rot {
	case rotateLeft:
		return "270°"
	case rotateRight:
		return "90°"
	case "inverted":
		return "180°"
	default:
		return ""
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
