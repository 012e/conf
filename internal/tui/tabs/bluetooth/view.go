package bluetooth

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"conf/internal/domain"
	"conf/internal/tui"
)

var spinnerFrames = []string{"|", "/", "-", "\\"}

// View implements tui.Tab.
func (t *Tab) View(width, height int) string {
	if width <= 0 {
		return ""
	}
	t.width = width
	t.height = height
	t.clickTargets = t.clickTargets[:0]

	var lines []string

	// RFKill banner is always visible when radio is blocked.
	if banner := t.renderRFKillBanner(width); banner != "" {
		lines = append(lines, banner, "")
	}

	switch {
	case t.loading && t.backend == nil:
		lines = append(lines, t.palette.Dim("  loading…"))
	case t.unavailable:
		lines = append(lines, t.palette.Dim("  unavailable (no bluetooth registry)"))
	case t.err != nil && len(t.adapters) == 0:
		lines = append(lines, t.palette.Err("  "+t.err.Error()))
	case t.manager == nil && t.backend != nil:
		lines = append(lines, t.renderDegraded(width)...)
	case len(t.adapters) == 0:
		lines = append(lines, t.palette.Dim("  No Bluetooth adapters found. Automatically refreshing when an adapter is detected…"))
	default:
		if t.err != nil {
			lines = append(lines, t.palette.Err("  "+t.err.Error()), "")
		}

		pairedStart := len(lines)
		pairedLines, pairedTargets := t.renderPairedSection(width, pairedStart)
		lines = append(lines, pairedLines...)
		t.clickTargets = append(t.clickTargets, pairedTargets...)

		if t.isScanning() {
			lines = append(lines, "")
			discStart := len(lines)
			discLines, discTargets := t.renderDiscoveredSection(width, discStart)
			lines = append(lines, discLines...)
			t.clickTargets = append(t.clickTargets, discTargets...)
		}

		if t.hasAdvancedSections() {
			lines = append(lines, "")
			advStart := len(lines)
			advLines, advTargets := t.renderAdvancedSection(width, advStart)
			lines = append(lines, advLines...)
			t.clickTargets = append(t.clickTargets, advTargets...)
		}
	}

	// Scroll viewport to keep the focused section's selected row visible.
	viewLines := t.applyViewportScroll(lines, height)

	for i, l := range viewLines {
		viewLines[i] = tui.Truncate(l, width)
	}

	if t.mode != modeNormal {
		modal := t.renderModal(width, height)
		viewLines = overlayCentered(viewLines, modal, width, height)
	}

	return strings.Join(viewLines, "\n")
}

func (t *Tab) renderRFKillBanner(width int) string {
	switch t.rfkill {
	case domain.BluetoothRFKillSoftBlocked:
		return tui.Truncate(t.palette.Warn("  ! Bluetooth is soft-blocked — run: sudo rfkill unblock bluetooth"), width)
	case domain.BluetoothRFKillHardBlocked:
		return tui.Truncate(t.palette.ErrBold("  ! Bluetooth is hard-blocked"), width)
	default:
		return ""
	}
}

func (t *Tab) renderDegraded(_ int) []string {
	p := t.palette
	lines := []string{p.Header("  Bluetooth")}
	state := p.Dim("Off")
	if t.status.Powered {
		state = p.OK("On")
	}
	name := t.status.Name
	if name == "" {
		name = t.status.Controller
	}
	if name == "" {
		name = "default"
	}
	lines = append(lines, fmt.Sprintf("  %s  Power: %s", name, state))
	if t.status.Backend != "" {
		lines = append(lines, p.Dim("  backend: "+t.status.Backend+" (basic power control)"))
	}
	return lines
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

func (t *Tab) subSectionHeader(sec int, title string) string {
	p := t.palette
	if t.focused && t.section == sec {
		return "  " + p.AccentBold("▸ "+title)
	}
	if t.section == sec {
		return "  " + p.Header("  "+title)
	}
	return "  " + p.Dim("  "+title)
}

func (t *Tab) hasBatteryColumn() bool {
	for _, d := range t.paired {
		if d.BatteryPercentage != nil {
			return true
		}
	}
	return false
}

func (t *Tab) renderPairedSection(width, startY int) ([]string, []clickTarget) {
	p := t.palette
	lines := []string{t.sectionHeader(sectionPaired, "Paired Devices")}
	var targets []clickTarget

	if len(t.paired) == 0 {
		lines = append(lines, p.Dim("  no paired devices"))
		return lines, targets
	}

	showBattery := t.hasBatteryColumn()
	trustW := 9
	connW := 16
	batW := 0
	if showBattery {
		batW = 7
	}
	nameW := max(width-4-trustW-connW-batW, 12)

	hdr := "    " +
		tui.PadRight("Name", nameW) +
		tui.PadRight("Trusted", trustW) +
		tui.PadRight("Connected", connW)
	if showBattery {
		hdr += tui.PadRight("Battery", batW)
	}
	lines = append(lines, p.Dim(hdr))

	for i, d := range t.paired {
		cursor := "  "
		selected := i == t.pairedIdx
		if selected {
			cursor = "▸ "
		}

		trusted := "No"
		if d.Trusted {
			trusted = "Yes"
		}
		connected := "No"
		if d.Connected {
			connected = "Yes"
		}

		name := tui.Truncate(displayAlias(d.BluetoothDevice), nameW-1)
		nameCell := tui.PadRight(name, nameW)
		trustCell := tui.PadRight(trusted, trustW)
		if d.Trusted {
			trustCell = p.OK(trustCell)
		}
		connCell := tui.PadRight(connected, connW)
		if op, busy := t.pendingDeviceOp(d.adapter, d.Address); busy && op.rowLabel != "" {
			label := t.currentSpinnerFrame() + " " + op.rowLabel
			connCell = p.Accent(tui.PadRight(tui.Truncate(label, connW-1), connW))
		} else if d.Connected {
			connCell = p.OKBold(connCell)
		}

		if selected && t.focused && t.section == sectionPaired {
			nameCell = p.AccentBold(nameCell)
		} else if selected {
			nameCell = p.Header(nameCell)
		}

		row := "  " + cursor + nameCell + trustCell + connCell
		if showBattery {
			bat := "-"
			if d.BatteryPercentage != nil {
				bat = fmt.Sprintf("%d%%", *d.BatteryPercentage)
			}
			row += tui.PadRight(bat, batW)
		}

		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionPaired, index: i})
		lines = append(lines, row)
	}

	return lines, targets
}

func (t *Tab) renderDiscoveredSection(width, startY int) ([]string, []clickTarget) {
	p := t.palette
	frame := spinnerFrames[t.spinnerIdx%len(spinnerFrames)]
	lines := []string{t.sectionHeader(sectionDiscovered, "Scanning "+frame)}
	var targets []clickTarget

	if len(t.discovered) == 0 {
		lines = append(lines, p.Dim("  searching for nearby devices…"))
		return lines, targets
	}

	addrW := 19
	nameW := max(width-4-addrW, 12)
	hdr := "    " + tui.PadRight("Address", addrW) + tui.PadRight("Name", nameW)
	lines = append(lines, p.Dim(hdr))

	for i, d := range t.discovered {
		cursor := "  "
		selected := i == t.discoveredIdx
		if selected {
			cursor = "▸ "
		}

		addr := tui.PadRight(tui.Truncate(d.Address, addrW-1), addrW)
		name := displayAlias(d.BluetoothDevice)
		var nameCell string
		if op, busy := t.pendingDeviceOp(d.adapter, d.Address); busy && op.rowLabel != "" {
			badge := fmt.Sprintf(" (%s %s…)", t.currentSpinnerFrame(), op.rowLabel)
			maxName := max(nameW-1-lipgloss.Width(badge), 0)
			namePart := tui.Truncate(name, maxName)
			if selected && t.focused && t.section == sectionDiscovered {
				namePart = p.AccentBold(namePart)
			} else if selected {
				namePart = p.Header(namePart)
			}
			nameCell = tui.PadRight(namePart+p.Accent(badge), nameW)
		} else {
			nameCell = tui.PadRight(tui.Truncate(name, nameW-1), nameW)
			if selected && t.focused && t.section == sectionDiscovered {
				nameCell = p.AccentBold(nameCell)
			} else if selected {
				nameCell = p.Header(nameCell)
			}
		}

		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionDiscovered, index: i})
		lines = append(lines, "  "+cursor+addr+nameCell)
	}

	return lines, targets
}

func (t *Tab) renderAdvancedSection(width, startY int) ([]string, []clickTarget) {
	title := "Advanced [+]"
	if t.showAdvanced {
		title = "Advanced [-]"
	}
	lines := []string{t.sectionHeader(sectionAdvanced, title)}
	targets := []clickTarget{{y: startY, section: sectionAdvanced, index: -1}}
	if !t.showAdvanced {
		return lines, targets
	}

	for i, sub := range t.visibleAdvancedSections() {
		if i > 0 {
			lines = append(lines, "")
		}
		if sub.render == nil {
			continue
		}
		subLines, subTargets := sub.render(width, startY+len(lines))
		lines = append(lines, subLines...)
		targets = append(targets, subTargets...)
	}

	return lines, targets
}

func (t *Tab) renderAdaptersSubsection(width, startY int) ([]string, []clickTarget) {
	p := t.palette
	lines := []string{t.subSectionHeader(sectionAdvancedAdapters, "Adapters")}
	targets := []clickTarget{{y: startY, section: sectionAdvancedAdapters, index: -1}}

	nameW := 10
	powerW := 7
	pairW := 10
	discW := 12
	aliasW := max(width-6-nameW-powerW-pairW-discW, 10)

	hdr := "      " +
		tui.PadRight("Name", nameW) +
		tui.PadRight("Alias", aliasW) +
		tui.PadRight("Power", powerW) +
		tui.PadRight("Pairable", pairW) +
		tui.PadRight("Discoverable", discW)
	lines = append(lines, p.Dim(hdr))

	for i, a := range t.adapters {
		cursor := "  "
		selected := i == t.selectedAdapter
		if selected {
			cursor = "▸ "
		}

		nameCell := tui.PadRight(tui.Truncate(a.Name, nameW-1), nameW)
		aliasCell := tui.PadRight(tui.Truncate(a.Alias, aliasW-1), aliasW)
		power := "Off"
		if a.Powered {
			power = "On"
		}
		powerCell := tui.PadRight(power, powerW)
		if a.Powered {
			powerCell = p.OK(powerCell)
		}
		pairable := "No"
		if a.Pairable {
			pairable = "Yes"
		}
		pairCell := tui.PadRight(pairable, pairW)
		if a.Pairable {
			pairCell = p.OK(pairCell)
		}
		discoverable := "No"
		if a.Discoverable {
			discoverable = "Yes"
		}
		discCell := tui.PadRight(discoverable, discW)
		if a.Discoverable {
			discCell = p.OK(discCell)
		}

		if selected && t.focused && t.section == sectionAdvancedAdapters {
			nameCell = p.AccentBold(nameCell)
		} else if selected {
			nameCell = p.Header(nameCell)
		}

		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionAdvancedAdapters, index: i})
		lines = append(lines, "    "+cursor+nameCell+aliasCell+powerCell+pairCell+discCell)
	}

	return lines, targets
}

func (t *Tab) applyViewportScroll(lines []string, height int) []string {
	if height <= 0 || len(lines) <= height {
		return lines
	}

	focusY := 0
	foundFocus := false
	for _, ct := range t.clickTargets {
		if ct.section != t.section {
			continue
		}
		switch t.section {
		case sectionPaired:
			if ct.index == t.pairedIdx {
				focusY = ct.y
				foundFocus = true
			}
		case sectionDiscovered:
			if ct.index == t.discoveredIdx {
				focusY = ct.y
				foundFocus = true
			}
		case sectionAdvanced:
			if ct.index == -1 {
				focusY = ct.y
				foundFocus = true
			}
		default:
			if sub, ok := t.findAdvancedSection(t.section); ok {
				wantIdx := -1
				if sub.selectedIndex != nil {
					wantIdx = sub.selectedIndex()
				}
				if ct.index == wantIdx {
					focusY = ct.y
					foundFocus = true
				} else if !foundFocus && ct.index == -1 {
					focusY = ct.y
				}
			}
		}
	}

	start := 0
	if focusY >= height {
		start = focusY - height + 2
	}
	if start+height > len(lines) {
		start = len(lines) - height
	}
	if start < 0 {
		start = 0
	}

	end := start + height
	out := make([]string, height)
	copy(out, lines[start:end])

	// Shift click target coordinates to match the scrolled viewport.
	shifted := make([]clickTarget, 0, len(t.clickTargets))
	for _, ct := range t.clickTargets {
		ny := ct.y - start
		if ny >= 0 && ny < height {
			ct.y = ny
			shifted = append(shifted, ct)
		}
	}
	t.clickTargets = shifted

	if start > 0 && height > 0 {
		out[0] = t.palette.Dim("↑ ") + out[0]
	}
	if end < len(lines) && height > 1 {
		out[height-1] = t.palette.Dim("↓ ") + out[height-1]
	}
	return out
}

func (t *Tab) renderModal(width, height int) string {
	p := t.palette
	var title string
	var body []string

	switch t.mode {
	case modeSetAlias:
		title = "Rename Device"
		body = []string{
			"New alias:",
			"> " + t.aliasInput + "_",
			"",
			p.Accent("[Enter]") + p.Dim(" Save   ") + p.Accent("[Esc]") + p.Dim(" Cancel"),
		}
	case modeUnpairConfirm:
		title = "Unpair Device"
		noBtn, yesBtn := "  No  ", "  Yes  "
		if !t.unpairConfirm {
			noBtn = p.AccentBold("[ No ]")
		} else {
			yesBtn = p.ErrBold("[ Yes ]")
		}
		body = []string{
			fmt.Sprintf("Are you sure you want to unpair %s?", t.unpairTargetAlias),
			"",
			noBtn + "    " + yesBtn,
		}
	case modeAuthConfirm:
		title = "Confirm Passkey"
		device, passkey := "", uint32(0)
		if t.authReq != nil {
			device = t.authReq.Device
			passkey = t.authReq.Passkey
		}
		noBtn, yesBtn := "  No  ", "  Yes  "
		if !t.authConfirmYes {
			noBtn = p.ErrBold("[ No ]")
		} else {
			yesBtn = p.OKBold("[ Yes ]")
		}
		body = []string{
			"Device:  " + device,
			fmt.Sprintf("Passkey: %06d", passkey),
			"",
			"Does this passkey match?",
			"",
			noBtn + "    " + yesBtn,
		}
	case modeAuthEnterPin:
		title = "Enter PIN Code"
		device := ""
		if t.authReq != nil {
			device = t.authReq.Device
		}
		inputLine := "> " + t.authInput + "_"
		submitBtn := "  Submit  "
		if t.authFocusSubmit {
			inputLine = "  " + t.authInput
			submitBtn = p.AccentBold("[ Submit ]")
		}
		body = []string{
			"Device: " + device,
			inputLine,
		}
		if t.authErr != "" {
			body = append(body, p.Err(t.authErr))
		}
		body = append(body, "", submitBtn+"   "+p.Accent("[Esc]")+p.Dim(" Cancel"))
	case modeAuthEnterPasskey:
		title = "Enter Passkey"
		device := ""
		if t.authReq != nil {
			device = t.authReq.Device
		}
		inputLine := "> " + t.authInput + "_"
		submitBtn := "  Submit  "
		if t.authFocusSubmit {
			inputLine = "  " + t.authInput
			submitBtn = p.AccentBold("[ Submit ]")
		}
		body = []string{
			"Device: " + device,
			"Digits (0-999999):",
			inputLine,
		}
		if t.authErr != "" {
			body = append(body, p.Err(t.authErr))
		}
		body = append(body, "", submitBtn+"   "+p.Accent("[Esc]")+p.Dim(" Cancel"))
	case modeAuthDisplayPin:
		title = "Display PIN Code"
		device, pin := "", ""
		if t.authReq != nil {
			device = t.authReq.Device
			pin = t.authReq.PinCode
		}
		body = []string{
			"Device: " + device,
			"PIN:    " + p.AccentBold(pin),
			"",
			p.Accent("[Enter/Esc]") + p.Dim(" Dismiss"),
		}
	case modeAuthDisplayPasskey:
		title = "Display Passkey"
		device, passkey := "", uint32(0)
		if t.authReq != nil {
			device = t.authReq.Device
			passkey = t.authReq.Passkey
		}
		body = []string{
			"Device:  " + device,
			fmt.Sprintf("Passkey: %s", p.AccentBold(fmt.Sprintf("%06d", passkey))),
		}
		if t.authEntered > 0 {
			body = append(body, fmt.Sprintf("Entered digits: %d", t.authEntered))
		}
		body = append(body, "", p.Accent("[Esc]")+p.Dim(" Dismiss"))
	}

	contentW := lipgloss.Width(title)
	for _, l := range body {
		if w := lipgloss.Width(l); w > contentW {
			contentW = w
		}
	}
	maxInnerW := max(width-4, 16)
	innerW := min(max(contentW, 24), maxInnerW)

	lines := []string{p.AccentBold(tui.PadRight(tui.Truncate(title, innerW), innerW))}
	lines = append(lines, p.Dim(strings.Repeat("─", innerW)))
	for _, l := range body {
		lines = append(lines, tui.PadRight(tui.Truncate(l, innerW), innerW))
	}

	box := p.Renderer.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, 1).
		Render(strings.Join(lines, "\n"))

	boxLines := strings.Split(box, "\n")
	if height > 0 && len(boxLines) > height {
		boxLines = boxLines[:height]
	}
	for i, l := range boxLines {
		boxLines[i] = tui.Truncate(l, width)
	}
	return strings.Join(boxLines, "\n")
}

func overlayCentered(baseLines []string, modal string, width, height int) []string {
	modalLines := strings.Split(strings.TrimSuffix(modal, "\n"), "\n")
	totalH := len(baseLines)
	if height > 0 {
		totalH = height
	}
	if totalH < len(modalLines) {
		totalH = len(modalLines)
	}

	out := make([]string, totalH)
	copy(out, baseLines)

	startY := max((totalH-len(modalLines))/2, 0)
	modalW := 0
	for _, ml := range modalLines {
		if w := lipgloss.Width(ml); w > modalW {
			modalW = w
		}
	}
	padLeft := max((width-modalW)/2, 0)
	prefix := strings.Repeat(" ", padLeft)

	for i, ml := range modalLines {
		y := startY + i
		if y >= 0 && y < len(out) {
			out[y] = tui.Truncate(prefix+ml, width)
		}
	}
	return out
}
