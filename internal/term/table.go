package term

import (
	"io"
	"os"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/x/ansi"
	xterm "github.com/charmbracelet/x/term"
)

// TableOption configures Palette.Table rendering.
type TableOption func(*tableConfig)

type tableConfig struct {
	rightAlign map[int]bool
	noWrap     map[int]bool
	width      int
	borderRow  bool
}

// NoWrap prevents the given 0-based column indices from wrapping when the
// constrained table width leaves enough room for the remaining columns.
func NoWrap(cols ...int) TableOption {
	return func(c *tableConfig) {
		if c.noWrap == nil {
			c.noWrap = map[int]bool{}
		}
		for _, col := range cols {
			c.noWrap[col] = true
		}
	}
}

// RightAlign right-aligns the given 0-based column indices (both header and body).
func RightAlign(cols ...int) TableOption {
	return func(c *tableConfig) {
		if c.rightAlign == nil {
			c.rightAlign = map[int]bool{}
		}
		for _, col := range cols {
			c.rightAlign[col] = true
		}
	}
}

// WithWidth constrains the rendered table to at most w columns and wraps long cells.
// Values <= 0 are ignored.
func WithWidth(w int) TableOption {
	return func(c *tableConfig) {
		c.width = w
	}
}

// WithRowBorders draws horizontal dividers between body rows.
func WithRowBorders() TableOption {
	return func(c *tableConfig) {
		c.borderRow = true
	}
}

// TerminalWidth returns the width of w if it is a terminal, or from $COLUMNS if set.
// It returns 0 when w is not a TTY and $COLUMNS is unset or invalid.
func TerminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok && f != nil {
		if width, _, err := xterm.GetSize(f.Fd()); err == nil && width > 0 {
			return width
		}
	}
	if raw := strings.TrimSpace(os.Getenv("COLUMNS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// Table renders a rounded, header-separated table using lipgloss/table bound to
// this Palette's renderer so plain/piped/--no-color output stays free of ANSI escapes.
// Cell strings may already be styled with this Palette.
func (p Palette) Table(headers []string, rows [][]string, opts ...TableOption) string {
	var cfg tableConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	borderStyle := lipgloss.NewStyle()
	headerStyle := lipgloss.NewStyle().Padding(0, 1)
	if !p.IsPlain() {
		headerStyle = headerStyle.Bold(true)
	}
	baseStyle := lipgloss.NewStyle().Padding(0, 1)

	fixedWidths := map[int]int{}
	if cfg.width > 0 && len(cfg.noWrap) > 0 {
		colMax := make([]int, len(headers))
		for col, h := range headers {
			colMax[col] = lipgloss.Width(h)
		}
		for _, row := range rows {
			for col := 0; col < len(row) && col < len(colMax); col++ {
				if cw := lipgloss.Width(row[col]); cw > colMax[col] {
					colMax[col] = cw
				}
			}
		}
		const minFlexColWidth = 6
		fixedSum := 0
		flexCount := 0
		for col := range headers {
			if cfg.noWrap[col] {
				fixedSum += colMax[col] + 2
			} else {
				flexCount++
			}
		}
		borders := len(headers) + 1
		if flexCount > 0 && fixedSum+borders+flexCount*minFlexColWidth <= cfg.width {
			for col := range headers {
				if cfg.noWrap[col] {
					fixedWidths[col] = colMax[col] + 2
				}
			}
		}
	}

	t := table.New().
		Border(lipgloss.RoundedBorder()).
		BorderTop(true).
		BorderBottom(true).
		BorderLeft(true).
		BorderRight(true).
		BorderHeader(true).
		BorderColumn(true).
		BorderRow(cfg.borderRow).
		BorderStyle(borderStyle).
		Headers(headers...).
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			st := baseStyle
			if row == table.HeaderRow {
				st = headerStyle
			}
			if fw, ok := fixedWidths[col]; ok {
				st = st.Width(fw)
			}
			if cfg.rightAlign[col] {
				st = st.Align(lipgloss.Right)
			}
			return st
		})

	natural := t.Render()
	if cfg.width <= 0 {
		return natural
	}
	firstLine, _, _ := strings.Cut(natural, "\n")
	if lipgloss.Width(firstLine) <= cfg.width {
		return natural
	}
	// lipgloss/table v1.1.1 can drop the right border when target width is only
	// a few columns narrower than natural width (by up to border column count).
	maxShrink := len(headers) + 1
	for w := cfg.width; w > 0; w-- {
		rendered := t.Width(w).Wrap(true).Render()
		top, _, _ := strings.Cut(rendered, "\n")
		if strings.HasSuffix(ansi.Strip(top), "╮") || cfg.width-w >= maxShrink {
			return rendered
		}
	}
	return t.Width(cfg.width).Wrap(true).Render()
}
