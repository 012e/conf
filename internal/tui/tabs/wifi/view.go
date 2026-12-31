package wifi

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"conf/internal/domain"
	"conf/internal/tui"
)

var spinnerFrames = []string{"|", "/", "-", "\\"}

func (t *Tab) isASCII() bool {
	return t.palette.Profile == termenv.Ascii
}

// View implements tui.Tab.
func (t *Tab) View(width, height int) string {
	if width <= 0 {
		return ""
	}
	t.width = width
	t.height = height
	t.clickTargets = t.clickTargets[:0]

	var lines []string

	if banner := t.renderRFKillBanner(width); banner != "" {
		lines = append(lines, banner, "")
	}

	switch {
	case t.loading && t.backend == nil:
		lines = append(lines, t.palette.Dim("  loading…"))
	case t.unavailable:
		lines = append(lines, t.palette.Dim("  unavailable (no wifi registry)"))
	case t.err != nil && len(t.devices) == 0:
		lines = append(lines, t.palette.Err("  "+t.err.Error()))
	case t.manager == nil && t.backend != nil:
		lines = append(lines, t.renderDegraded(width)...)
	case len(t.devices) == 0:
		lines = append(lines, t.palette.Dim("  No wireless devices found. Automatically refreshing when a device is detected…"))
	default:
		if t.err != nil {
			lines = append(lines, t.palette.Err("  "+t.err.Error()), "")
		}
		d := t.devices[t.selectedDevice]
		switch {
		case !d.Powered:
			lines = append(lines, t.palette.Dim("  Wireless device is powered off. Press 'o' to turn it on."), "")

		case d.Mode == domain.WifiModeAP:
			apStart := len(lines)
			lines = append(lines, t.renderAPSection(width, d.AP)...)
			t.clickTargets = append(t.clickTargets, clickTarget{y: apStart + 1, section: sectionAP, index: 0})

			if d.AP != nil && len(d.AP.ConnectedDevices) > 0 {
				lines = append(lines, "")
				cliStart := len(lines)
				cliLines, cliTargets := t.renderAPClientsSection(width, cliStart, d.AP.ConnectedDevices)
				lines = append(lines, cliLines...)
				t.clickTargets = append(t.clickTargets, cliTargets...)
			}

		default:
			knownStart := len(lines)
			knownLines, knownTargets := t.renderKnownSection(width, knownStart, d.Station)
			lines = append(lines, knownLines...)
			t.clickTargets = append(t.clickTargets, knownTargets...)

			lines = append(lines, "")
			newStart := len(lines)
			newLines, newTargets := t.renderNewSection(width, newStart, d.Station)
			lines = append(lines, newLines...)
			t.clickTargets = append(t.clickTargets, newTargets...)
		}

		if t.hasAdvancedSections() {
			lines = append(lines, "")
			advStart := len(lines)
			advLines, advTargets := t.renderAdvancedSection(width, advStart)
			lines = append(lines, advLines...)
			t.clickTargets = append(t.clickTargets, advTargets...)
		}
	}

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
	case domain.WifiRFKillSoftBlocked:
		return tui.Truncate(t.palette.Warn("  ! Wi-Fi is soft-blocked — run: sudo rfkill unblock wlan"), width)
	case domain.WifiRFKillHardBlocked:
		return tui.Truncate(t.palette.ErrBold("  ! Wi-Fi is hard-blocked"), width)
	default:
		return ""
	}
}

func (t *Tab) renderDegraded(_ int) []string {
	p := t.palette
	lines := []string{tui.RenderSectionHeader("Wi-Fi", true, t.focused, p)}
	state := p.Dim("Off")
	if t.status.Powered {
		state = p.OK("On")
	}
	name := t.status.Device
	if name == "" {
		name = t.status.Address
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
	return tui.RenderSectionHeader(title, t.section == sec, t.focused, t.palette)
}

const boolYes = "Yes"

func (t *Tab) renderKnownSection(width, startY int, st *domain.WifiStation) ([]string, []clickTarget) {
	p := t.palette
	title := "Known Networks"
	if t.showAllKnown {
		title += " (all)"
	}
	lines := []string{t.sectionHeader(sectionKnown, title)}
	var targets []clickTarget

	if st == nil || (len(st.KnownNetworks) == 0 && (!t.showAllKnown || len(st.UnavailableKnownNetworks) == 0)) {
		lines = append(lines, p.Dim("  no known networks"))
		return lines, targets
	}

	connW := 3
	secW := 10
	hidW := 8
	autoW := 14
	sigW := 10
	nameW := max(width-4-connW-secW-hidW-autoW-sigW, 12)

	hdr := "    " +
		tui.PadRight("", connW) +
		tui.PadRight("Name", nameW) +
		tui.PadRight("Security", secW) +
		tui.PadRight("Hidden", hidW) +
		tui.PadRight("Auto Connect", autoW) +
		tui.PadRight("Signal", sigW)
	lines = append(lines, p.Dim(hdr))

	connGlyph := "●"
	if t.isASCII() {
		connGlyph = "*"
	}

	focused := t.focused && t.section == sectionKnown
	for i, n := range st.KnownNetworks {
		selected := i == t.knownIdx
		cursor := tui.SelectionCursor(selected, focused, p)

		conn := " "
		connecting := t.isConnectingNetwork(n)
		if connecting {
			conn = spinnerFrames[t.spinnerIdx%len(spinnerFrames)]
		} else if n.Connected || (st.ConnectedNetworkName != "" && st.ConnectedNetworkName == n.Name) {
			conn = connGlyph
		}
		hidden := "No"
		auto := "No"
		if n.Known != nil {
			if n.Known.Hidden {
				hidden = boolYes
			}
			if n.Known.AutoConnect {
				auto = boolYes
			}
		}

		connCell := tui.PadRight(conn, connW)
		if connecting {
			connCell = p.AccentBold(connCell)
		} else if conn != " " {
			connCell = p.OKBold(connCell)
		}
		nameCell := tui.StyleSelected(tui.PadRight(tui.Truncate(n.Name, nameW-1), nameW), selected, focused, p)
		secCell := tui.PadRight(tui.Truncate(string(n.Type), secW-1), secW)
		hidCell := tui.PadRight(hidden, hidW)
		autoCell := tui.PadRight(auto, autoW)
		if auto == boolYes {
			autoCell = p.OK(autoCell)
		}
		sigCell := tui.PadRight(formatSignal(n.SignalStrength, t.isASCII()), sigW)

		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionKnown, index: i})
		lines = append(lines, "  "+cursor+connCell+nameCell+secCell+hidCell+autoCell+sigCell)
	}

	if t.showAllKnown {
		for i, kn := range st.UnavailableKnownNetworks {
			idx := len(st.KnownNetworks) + i
			selected := idx == t.knownIdx
			cursor := tui.SelectionCursor(selected, focused, p)
			row := tui.PadRight("", connW) +
				tui.PadRight(tui.Truncate(kn.Name, nameW-1), nameW) +
				tui.PadRight(tui.Truncate(string(kn.Type), secW-1), secW) +
				tui.PadRight("", hidW) +
				tui.PadRight("", autoW) +
				tui.PadRight("", sigW)
			styled := p.Dim(row)
			if selected && focused {
				styled = p.AccentBold(row)
			}
			targets = append(targets, clickTarget{y: startY + len(lines), section: sectionKnown, index: idx})
			lines = append(lines, "  "+cursor+styled)
		}
	}

	return lines, targets
}

func (t *Tab) renderNewSection(width, startY int, st *domain.WifiStation) ([]string, []clickTarget) {
	p := t.palette
	title := "New Networks"
	if t.isScanning() {
		title += " " + spinnerFrames[t.spinnerIdx%len(spinnerFrames)]
	}
	if t.showHidden {
		title += " (hidden)"
	}
	lines := []string{t.sectionHeader(sectionNew, title)}
	var targets []clickTarget

	if st == nil || (len(st.NewNetworks) == 0 && (!t.showHidden || len(st.HiddenNetworks) == 0)) {
		if t.isScanning() {
			lines = append(lines, p.Dim("  scanning for nearby networks…"))
		} else {
			lines = append(lines, p.Dim("  no new networks"))
		}
		return lines, targets
	}

	secW := 12
	sigW := 12
	nameW := max(width-4-secW-sigW, 12)

	hdr := "    " +
		tui.PadRight("Name", nameW) +
		tui.PadRight("Security", secW) +
		tui.PadRight("Signal", sigW)
	lines = append(lines, p.Dim(hdr))

	focused := t.focused && t.section == sectionNew
	for i, n := range st.NewNetworks {
		selected := i == t.newIdx
		connecting := t.isConnectingNetwork(n)
		label := n.Name
		sigText := formatSignal(n.SignalStrength, t.isASCII())
		if connecting {
			label += " " + spinnerFrames[t.spinnerIdx%len(spinnerFrames)]
			sigText = "connecting…"
		}
		nameCell := tui.PadRight(tui.Truncate(label, nameW-1), nameW)
		secCell := tui.PadRight(tui.Truncate(string(n.Type), secW-1), secW)
		sigCell := tui.PadRight(sigText, sigW)
		if connecting {
			sigCell = p.AccentBold(sigCell)
		}

		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionNew, index: i})
		lines = append(lines, "  "+tui.RenderSelectable(nameCell, selected, focused, p)+secCell+sigCell)
	}

	if t.showHidden {
		for i, h := range st.HiddenNetworks {
			idx := len(st.NewNetworks) + i
			selected := idx == t.newIdx
			cursor := tui.SelectionCursor(selected, focused, p)
			row := tui.PadRight(tui.Truncate(h.Address, nameW-1), nameW) +
				tui.PadRight(tui.Truncate(string(h.Type), secW-1), secW) +
				tui.PadRight(formatSignal(h.SignalStrength, t.isASCII()), sigW)
			styled := p.Dim(row)
			if selected && focused {
				styled = p.AccentBold(row)
			}
			targets = append(targets, clickTarget{y: startY + len(lines), section: sectionNew, index: idx})
			lines = append(lines, "  "+cursor+styled)
		}
	}

	return lines, targets
}

func (t *Tab) subSectionHeader(sec int, title string) string {
	return "  " + tui.RenderSectionHeader(title, t.section == sec, t.focused, t.palette)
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

func (t *Tab) renderDeviceSubsection(width, startY int) ([]string, []clickTarget) {
	d, ok := t.currentDevice()
	if ok && d.Powered && d.Mode != domain.WifiModeAP {
		return t.renderStationDeviceSection(width, startY)
	}
	return t.renderSimpleDeviceSection(width, startY)
}

func (t *Tab) renderStationDeviceSection(width, startY int) ([]string, []clickTarget) {
	p := t.palette
	lines := []string{t.subSectionHeader(sectionAdvancedDevice, "Devices")}
	targets := []clickTarget{{y: startY, section: sectionAdvancedDevice, index: -1}}

	nameW := 10
	modeW := 9
	powerW := 8
	stateW := 13
	scanW := 9
	freqW := 10
	secW := max(width-6-nameW-modeW-powerW-stateW-scanW-freqW, 10)

	hdr := "      " +
		tui.PadRight("Name", nameW) +
		tui.PadRight("Mode", modeW) +
		tui.PadRight("Powered", powerW) +
		tui.PadRight("State", stateW) +
		tui.PadRight("Scanning", scanW) +
		tui.PadRight("Frequency", freqW) +
		tui.PadRight("Security", secW)
	lines = append(lines, p.Dim(hdr))

	focused := t.focused && t.section == sectionAdvancedDevice
	for i, d := range t.devices {
		nameCell := tui.PadRight(tui.Truncate(d.Name, nameW-1), nameW)
		modeCell := tui.PadRight(string(d.Mode), modeW)
		power := "Off"
		if d.Powered {
			power = "On"
		}
		powerCell := tui.PadRight(power, powerW)
		if d.Powered {
			powerCell = p.OK(powerCell)
		}
		state := "-"
		scanning := "-"
		freq := "-"
		sec := "-"
		if d.Station != nil {
			if d.Station.State != "" {
				state = d.Station.State
			}
			if d.Station.Scanning {
				scanning = boolYes
			} else {
				scanning = "No"
			}
			if d.Station.Diagnostic != nil {
				if d.Station.Diagnostic.FrequencyMHz > 0 {
					freq = fmt.Sprintf("%.2f GHz", float64(d.Station.Diagnostic.FrequencyMHz)/1000.0)
				}
				if d.Station.Diagnostic.Security != "" {
					sec = d.Station.Diagnostic.Security
				}
			}
		}

		row := "    " + tui.RenderSelectable(nameCell, i == t.selectedDevice, focused, p) + modeCell + powerCell +
			tui.PadRight(tui.Truncate(state, stateW-1), stateW) +
			tui.PadRight(scanning, scanW) +
			tui.PadRight(tui.Truncate(freq, freqW-1), freqW) +
			tui.PadRight(tui.Truncate(sec, secW-1), secW)
		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionAdvancedDevice, index: i})
		lines = append(lines, row)
	}

	return lines, targets
}

func (t *Tab) renderAPSection(width int, ap *domain.WifiAccessPoint) []string {
	p := t.palette
	lines := []string{t.sectionHeader(sectionAP, "Access Point")}

	startedW := 9
	freqW := 11
	cipherW := 12
	scanW := 9
	ssidW := max(width-4-startedW-freqW-cipherW-scanW, 12)

	hdr := "    " +
		tui.PadRight("Started", startedW) +
		tui.PadRight("SSID", ssidW) +
		tui.PadRight("Frequency", freqW) +
		tui.PadRight("Cipher", cipherW) +
		tui.PadRight("Scanning", scanW)
	lines = append(lines, p.Dim(hdr))

	started := "No"
	ssid := "-"
	freq := "-"
	cipher := "-"
	scanning := "-"
	if ap != nil && ap.Started {
		started = boolYes
		if ap.Name != "" {
			ssid = ap.Name
		}
		if ap.FrequencyMHz > 0 {
			freq = fmt.Sprintf("%.2f GHz", float64(ap.FrequencyMHz)/1000.0)
		}
		if ap.GroupCipher != "" {
			cipher = ap.GroupCipher
		}
		if ap.Scanning != nil {
			if *ap.Scanning {
				scanning = boolYes
			} else {
				scanning = "No"
			}
		}
	}

	focused := t.focused && t.section == sectionAP
	startedCell := tui.PadRight(started, startedW)
	if started == boolYes {
		startedCell = p.OKBold(startedCell)
	}
	ssidCell := tui.StyleSelected(tui.PadRight(tui.Truncate(ssid, ssidW-1), ssidW), true, focused, p)

	lines = append(lines, "  "+tui.SelectionCursor(true, focused, p)+startedCell+ssidCell+
		tui.PadRight(freq, freqW)+
		tui.PadRight(tui.Truncate(cipher, cipherW-1), cipherW)+
		tui.PadRight(scanning, scanW))
	return lines
}

func (t *Tab) renderAPClientsSection(width, startY int, clients []string) ([]string, []clickTarget) {
	p := t.palette
	lines := []string{t.sectionHeader(sectionAPClients, "Connected Devices")}
	var targets []clickTarget

	focused := t.focused && t.section == sectionAPClients
	for i, mac := range clients {
		cell := tui.Truncate(mac, max(width-4, 12))
		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionAPClients, index: i})
		lines = append(lines, "  "+tui.RenderSelectable(cell, i == t.apClientIdx, focused, p))
	}
	return lines, targets
}

func (t *Tab) renderSimpleDeviceSection(width, startY int) ([]string, []clickTarget) {
	p := t.palette
	lines := []string{t.subSectionHeader(sectionAdvancedDevice, "Devices")}
	targets := []clickTarget{{y: startY, section: sectionAdvancedDevice, index: -1}}

	nameW := 12
	modeW := 12
	powerW := 9
	addrW := max(width-6-nameW-modeW-powerW, 12)

	hdr := "      " +
		tui.PadRight("Name", nameW) +
		tui.PadRight("Mode", modeW) +
		tui.PadRight("Powered", powerW) +
		tui.PadRight("Address", addrW)
	lines = append(lines, p.Dim(hdr))

	focused := t.focused && t.section == sectionAdvancedDevice
	for i, d := range t.devices {
		nameCell := tui.PadRight(tui.Truncate(d.Name, nameW-1), nameW)
		modeLabel := string(d.Mode)
		if d.Mode == domain.WifiModeAP {
			modeLabel = "Access Point"
		}
		power := "Off"
		if d.Powered {
			power = "On"
		}
		powerCell := tui.PadRight(power, powerW)
		if d.Powered {
			powerCell = p.OK(powerCell)
		}
		targets = append(targets, clickTarget{y: startY + len(lines), section: sectionAdvancedDevice, index: i})
		lines = append(lines, "    "+tui.RenderSelectable(nameCell, i == t.selectedDevice, focused, p)+
			tui.PadRight(tui.Truncate(modeLabel, modeW-1), modeW)+
			powerCell+
			tui.PadRight(tui.Truncate(d.Address, addrW-1), addrW))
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
		case sectionKnown:
			if ct.index == t.knownIdx {
				focusY = ct.y
				foundFocus = true
			}
		case sectionNew:
			if ct.index == t.newIdx {
				focusY = ct.y
				foundFocus = true
			}
		case sectionAP:
			focusY = ct.y
			foundFocus = true
		case sectionAPClients:
			if ct.index == t.apClientIdx {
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
	case modeAdapterInfo:
		title = "Adapter Info"
		d, ok := t.currentDevice()
		if !ok {
			body = []string{"No device selected"}
		} else {
			modes := "-"
			if len(d.Adapter.SupportedModes) > 0 {
				modes = strings.Join(d.Adapter.SupportedModes, " ")
			}
			body = []string{
				"Name:            " + d.Adapter.Name,
				"Device:          " + d.Name,
				"Address:         " + d.Address,
				"Supported Modes: " + modes,
			}
			if d.Adapter.Model != "" {
				body = append(body, "Model:           "+d.Adapter.Model)
			}
			if d.Adapter.Vendor != "" {
				body = append(body, "Vendor:          "+d.Adapter.Vendor)
			}
		}
		body = append(body, "", p.Dim("[Enter/Esc] Close"))

	case modeSwitchMode:
		title = "Switch Mode"
		var curMode domain.WifiMode
		if d, ok := t.currentDevice(); ok {
			curMode = d.Mode
		}
		stLabel := "Station"
		if curMode == domain.WifiModeStation {
			stLabel += " (current)"
		}
		apLabel := "Access Point"
		if curMode == domain.WifiModeAP {
			apLabel += " (current)"
		}
		if t.switchSelectedMode == domain.WifiModeStation {
			stLabel = p.AccentBold("▸ " + stLabel)
			apLabel = "  " + apLabel
		} else {
			stLabel = "  " + stLabel
			apLabel = p.AccentBold("▸ " + apLabel)
		}
		body = []string{
			"Select desired mode:",
			"",
			apLabel,
			stLabel,
			"",
			p.Dim("[j/k] Select   [Enter] Confirm   [Esc] Cancel"),
		}

	case modeConnectHidden:
		title = "Connect Hidden Network"
		body = []string{
			"Enter the SSID of the hidden network:",
			"> " + t.hiddenSSID + "_",
		}
		if t.hiddenErr != "" {
			body = append(body, p.Err(t.hiddenErr))
		}
		body = append(body, "", p.Dim("[Enter] Connect   [Esc] Cancel"))

	case modeShareNetwork:
		title = "Share " + t.shareSSID
		switch {
		case t.shareErr != "":
			body = append(body, p.Err("QR unavailable: "+t.shareErr))
		case len(t.shareQRLines) > 0 && (height <= 0 || len(t.shareQRLines)+6 <= height):
			body = append(body, t.shareQRLines...)
		default:
			body = append(body, p.Dim("(terminal too small to display QR code)"))
		}
		body = append(body, "", "Passphrase: "+p.AccentBold(t.sharePassphrase), p.Dim("[Enter/Esc/q] Close"))

	case modeStartAP:
		title = "Start Access Point"
		ssidLine := "  SSID:       " + t.apStartSSID
		pskVal := maskSecret(t.apStartPSK, t.apShowPSK)
		pskLine := "  Passphrase: " + pskVal
		if t.apStartFocus == 0 {
			ssidLine = "> SSID:       " + t.apStartSSID + "_"
		} else {
			pskLine = "> Passphrase: " + pskVal + "_"
		}
		body = []string{ssidLine, pskLine}
		if t.apStartErr != "" {
			body = append(body, p.Err(t.apStartErr))
		}
		body = append(body, "", p.Dim("[Tab] Field   [Ctrl+T] Show   [Enter] Start   [Esc] Cancel"))

	case modeEnterpriseConfig:
		title = "WPA Enterprise"
		if t.eapForm != nil {
			title = "Configure " + t.eapForm.ssid
			methodText := fmt.Sprintf("< %s >", t.eapForm.method())
			if t.eapForm.focus == -1 {
				methodText = p.AccentBold("▸ " + methodText)
			} else {
				methodText = "  " + methodText
			}
			body = append(body, methodText, "")

			for i, fld := range t.eapForm.fields {
				prefix := "  "
				if t.eapForm.focus == i {
					prefix = "▸ "
				}
				val := fld.value
				if len(fld.choices) > 0 {
					val = "< " + val + " >"
				} else if fld.secret {
					val = maskSecret(val, t.eapForm.showSecrets)
				}
				cursor := ""
				if t.eapForm.focus == i && len(fld.choices) == 0 {
					cursor = "_"
				}
				line := fmt.Sprintf("%s%-16s %s%s", prefix, fld.label+":", val, cursor)
				if t.eapForm.focus == i {
					line = p.AccentBold(line)
				}
				body = append(body, line)
				if fld.err != "" {
					body = append(body, p.Err("                   "+fld.err))
				}
			}

			applyBtn := "  [ Apply ]  "
			if t.eapForm.focus == len(t.eapForm.fields) {
				applyBtn = p.AccentBold("▸ [ Apply ]")
			}
			body = append(body, "", applyBtn, p.Dim("[Tab] Next   [h/l] Choice   [Ctrl+T] Show   [Esc] Cancel"))
		}

	case modeAuthPassphrase, modeAuthPrivateKeyPassphrase, modeAuthUserPassword:
		switch t.mode {
		case modeAuthPassphrase:
			title = "Enter Passphrase"
		case modeAuthPrivateKeyPassphrase:
			title = "Private Key Passphrase"
		case modeAuthUserPassword:
			title = "Enter User Password"
		}
		if t.authReq != nil {
			body = append(body, "Network: "+t.authReq.NetworkName)
			if t.mode == modeAuthUserPassword && t.authReq.Username != "" {
				body = append(body, "User:    "+t.authReq.Username)
			}
		}
		shown := maskSecret(t.authInput, t.authShowSecret)
		vis := "hidden"
		if t.authShowSecret {
			vis = "shown"
		}
		body = append(body,
			"> "+shown+"_",
			"",
			p.Dim(fmt.Sprintf("[Tab] Password (%s)   [Enter] Submit   [Esc] Cancel", vis)),
		)

	case modeAuthUsernameAndPassword:
		title = "Enter Credentials"
		if t.authReq != nil {
			body = append(body, "Network: "+t.authReq.NetworkName)
		}
		userLine := "  Username: " + t.authUsername
		passVal := maskSecret(t.authInput, t.authShowSecret)
		passLine := "  Password: " + passVal
		submitBtn := "  [ Submit ]  "
		switch t.authFocus {
		case 0:
			userLine = "> Username: " + t.authUsername + "_"
		case 1:
			passLine = "> Password: " + passVal + "_"
		case 2:
			submitBtn = p.AccentBold("▸ [ Submit ]")
		}
		body = append(body,
			userLine,
			passLine,
			"",
			submitBtn,
			p.Dim("[Tab] Field   [Ctrl+T] Show   [Enter] Submit   [Esc] Cancel"),
		)
	}

	contentW := lipgloss.Width(title)
	for _, l := range body {
		if w := lipgloss.Width(l); w > contentW {
			contentW = w
		}
	}
	maxInnerW := max(width-4, 16)
	innerW := min(max(contentW, 28), maxInnerW)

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

func formatSignal(raw int16, ascii bool) string {
	pct := domain.WifiSignalPercent(raw)
	if ascii {
		return fmt.Sprintf("%3d%%", pct)
	}
	var bars string
	switch {
	case pct >= 75:
		bars = "▂▄▆█"
	case pct >= 50:
		bars = "▂▄▆ "
	case pct >= 25:
		bars = "▂▄  "
	default:
		bars = "▂   "
	}
	return fmt.Sprintf("%3d%% %s", pct, bars)
}

func maskSecret(s string, show bool) string {
	if show {
		return s
	}
	return strings.Repeat("*", len([]rune(s)))
}
