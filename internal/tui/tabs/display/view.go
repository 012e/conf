package display

import (
	"fmt"
	"slices"
	"strings"

	"conf/internal/tui"
	"conf/internal/tui/layoutcanvas"
)

// View implements tui.Tab.
func (t *Tab) View(width, height int) string {
	if width <= 0 {
		return ""
	}
	t.width = width
	t.height = height

	if t.mode == modeArrange {
		t.arrangeModel.SetSize(width, height)
		return clampLines(t.arrangeModel.View(), width, height)
	}

	var lines []string
	lines = append(lines, t.renderBrightnessSection(width)...)
	lines = append(lines, "")
	lines = append(lines, t.renderMonitorsSection(width)...)
	lines = append(lines, "")
	lines = append(lines, t.renderProfilesSection(width)...)

	return clampLines(strings.Join(lines, "\n"), width, height)
}

func (t *Tab) sectionHeader(sec int, title string) string {
	p := t.palette
	if t.focused && t.section == sec {
		return p.AccentBold("▸ " + title)
	}
	if t.section == sec {
		return p.Header("  " + title)
	}
	return p.Dim("  " + title)
}

func (t *Tab) renderBrightnessSection(width int) []string {
	p := t.palette
	lines := []string{t.sectionHeader(sectionBrightness, "Brightness")}

	switch {
	case t.backlightLoading && t.backlight == nil:
		lines = append(lines, p.Dim("  loading…"))
		return lines
	case t.backlightUnavailable:
		lines = append(lines, p.Dim("  unavailable (no backlight registry)"))
		return lines
	case t.backlightErr != nil && t.backlight == nil:
		lines = append(lines, p.Err("  "+t.backlightErr.Error()))
		return lines
	}

	st := t.brightness
	barW := min(max(width-24, 10), 32)
	bar := tui.RenderProgressBar(st.Percent, barW, p)
	pct := fmt.Sprintf("%3d%%", st.Percent)
	if st.Max > 0 {
		lines = append(lines, fmt.Sprintf("  %s  %s  %s", bar, p.AccentBold(pct), p.Dim(fmt.Sprintf("%d/%d", st.Raw, st.Max))))
	} else {
		lines = append(lines, fmt.Sprintf("  %s  %s", bar, p.AccentBold(pct)))
	}

	var meta []string
	if st.Device != "" {
		meta = append(meta, st.Device)
	}
	if st.Backend != "" {
		meta = append(meta, st.Backend)
	}
	if len(meta) > 0 {
		lines = append(lines, p.Dim("  "+strings.Join(meta, " · ")))
	}
	if t.backlightErr != nil {
		lines = append(lines, p.Err("  "+t.backlightErr.Error()))
	}
	return lines
}

func (t *Tab) renderMonitorsSection(width int) []string {
	p := t.palette
	title := "Monitors & Layout"
	if t.status.Backend != "" {
		title += " (" + t.status.Backend + ")"
	}
	lines := []string{t.sectionHeader(sectionMonitors, title)}

	switch {
	case t.displayLoading && t.display == nil:
		lines = append(lines, p.Dim("  loading…"))
		return lines
	case t.displayUnavailable:
		lines = append(lines, p.Dim("  unavailable (no display registry)"))
		return lines
	case t.displayErr != nil && t.display == nil:
		lines = append(lines, p.Err("  "+t.displayErr.Error()))
		return lines
	}

	if len(t.outputs) == 0 {
		lines = append(lines, p.Dim("  no outputs reported"))
	} else {
		for _, o := range t.outputs {
			state := p.OK("connected")
			if !o.Connected {
				state = p.Dim("disconnected")
			}
			name := o.Name
			if o.Primary {
				name += "*"
			}
			parts := []string{name, state}
			if o.Resolution != "" {
				parts = append(parts, o.Resolution)
			}
			if o.Refresh != "" {
				parts = append(parts, o.Refresh)
			}
			lines = append(lines, "  "+strings.Join(parts, "  "))
		}
	}

	if t.layoutErr != nil {
		lines = append(lines, p.Warn("  layout: "+t.layoutErr.Error()))
	} else if len(t.screens) > 0 {
		previewW := width - 2
		if previewW < 44 {
			previewW = width
		}
		static := strings.TrimSuffix(layoutcanvas.RenderStatic(t.screens, previewW, p), "\n")
		for _, l := range strings.Split(static, "\n") {
			lines = append(lines, "  "+l)
		}
	}

	return lines
}

func (t *Tab) renderProfilesSection(width int) []string {
	p := t.palette
	lines := []string{t.sectionHeader(sectionProfiles, "Profiles")}

	switch {
	case t.displayLoading && t.display == nil:
		lines = append(lines, p.Dim("  loading…"))
		return lines
	case t.displayUnavailable:
		lines = append(lines, p.Dim("  unavailable"))
		return lines
	case t.displayErr != nil && t.display == nil:
		lines = append(lines, p.Err("  "+t.displayErr.Error()))
		return lines
	}

	if len(t.profiles) == 0 {
		lines = append(lines, p.Dim("  no saved profiles"))
	} else {
		for i, name := range t.profiles {
			cursor := "  "
			label := name
			if i == t.profileIdx {
				cursor = "▸ "
				if t.focused && t.section == sectionProfiles {
					label = p.AccentBold(name)
				} else {
					label = p.Header(name)
				}
			}

			var tags []string
			if name == t.status.ActiveProfile {
				tags = append(tags, p.OK("(active)"))
			}
			if slices.Contains(t.detected, name) {
				tags = append(tags, p.Key("(match)"))
			}

			line := "  " + cursor + label
			if len(tags) > 0 {
				line += "  " + strings.Join(tags, " ")
			}
			lines = append(lines, line)
		}
	}

	switch t.mode {
	case modeSaveInput:
		lines = append(lines, fmt.Sprintf("  %s %s█", p.AccentBold("Save profile:"), t.saveInput))
	case modeSaveOverwrite:
		lines = append(lines, p.Warn(fmt.Sprintf("  Overwrite %q? [y/n]", t.pendingProfile)))
	case modeDeleteConfirm:
		lines = append(lines, p.Warn(fmt.Sprintf("  Remove profile %q? [y/n]", t.pendingProfile)))
	}

	return lines
}

func clampLines(s string, width, height int) string {
	raw := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if height > 0 && len(raw) > height {
		raw = raw[:height]
	}
	for i, line := range raw {
		raw[i] = tui.Truncate(line, width)
	}
	return strings.Join(raw, "\n")
}
