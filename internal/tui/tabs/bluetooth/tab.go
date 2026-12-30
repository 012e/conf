package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
)

const (
	sectionPaired     = 0
	sectionDiscovered = 1
	sectionAdvanced   = 2
	// Child advanced subsections use IDs starting here.
	sectionAdvancedAdapters = 3

	defaultRefreshInterval = time.Second
	defaultSpinnerInterval = 250 * time.Millisecond
	actionTimeout          = 15 * time.Second
	pairTimeout            = 60 * time.Second
	closeTimeout           = 2 * time.Second
)

type tabMode int

const (
	modeNormal tabMode = iota
	modeSetAlias
	modeUnpairConfirm
	modeAuthConfirm
	modeAuthEnterPin
	modeAuthEnterPasskey
	modeAuthDisplayPin
	modeAuthDisplayPasskey
)

type tabOptions struct {
	rfkillDir       string
	refreshInterval time.Duration
	spinnerInterval time.Duration
}

type clickTarget struct {
	y       int
	section int
	index   int
}

type deviceEntry struct {
	adapter string
	domain.BluetoothDevice
}

type pendingOp struct {
	id        uint64
	deviceKey string // "adapter\x00ADDRESS" for device-targeted ops
	rowLabel  string // short inline table label: "Connecting", "Disconnecting", "Pairing", "Unpairing"
}

type advancedSection struct {
	id            int
	title         string
	visible       func() bool
	shortHelp     func() string
	handleKey     func(tea.KeyMsg) (tui.Tab, tea.Cmd)
	moveSelection func(delta int)
	onClick       func(index int)
	selectedIndex func() int
	render        func(width, startY int) ([]string, []clickTarget)
}

var (
	_ tui.Tab              = (*Tab)(nil)
	_ tui.FocusableTab     = (*Tab)(nil)
	_ tui.ModalTab         = (*Tab)(nil)
	_ tui.RefreshableTab   = (*Tab)(nil)
	_ tui.MouseOriginAware = (*Tab)(nil)
	_ tui.CloserTab        = (*Tab)(nil)
)

// Tab is the Bubble Tea tab for managing Bluetooth paired devices,
// discovery, pairing prompts, and collapsible advanced sections.
type Tab struct {
	env     *cli.Env
	palette term.Palette
	opts    tabOptions

	focused bool
	section int
	mode    tabMode

	width          int
	height         int
	contentOriginX int
	contentOriginY int

	// Backend and snapshot state.
	loading         bool
	unavailable     bool
	err             error
	rfkill          domain.BluetoothRFKillState
	backend         domain.Bluetooth
	manager         domain.BluetoothManager
	status          domain.BluetoothStatus
	adapters        []domain.BluetoothAdapter
	selectedAdapter int

	paired           []deviceEntry
	discovered       []deviceEntry
	pairedIdx        int
	discoveredIdx    int
	showAdvanced     bool
	advancedSections []advancedSection

	// Refresh and spinner state.
	refreshInFlight   bool
	refreshTickActive bool
	spinnerIdx        int
	spinnerActive     bool
	nextOpID          uint64
	pendingOps        []pendingOp

	// Agent state.
	agentStarted bool
	agentCancel  func()
	agentReqCh   <-chan domain.BluetoothAuthRequest

	// Modal state.
	aliasTargetAdapter  string
	aliasTargetAddr     string
	aliasInput          string
	unpairTargetAdapter string
	unpairTargetAddr    string
	unpairTargetAlias   string
	unpairConfirm       bool

	authReq         *domain.BluetoothAuthRequest
	authConfirmYes  bool
	authInput       string
	authFocusSubmit bool
	authErr         string
	authEntered     uint16

	// Rendered click targets for mouse hit-testing.
	clickTargets []clickTarget

	// Lifecycle.
	closeOnce sync.Once
	closed    bool
}

// New constructs a Bluetooth tab wired to env and palette.
func New(env *cli.Env, p term.Palette) tui.Tab {
	return newTabWithOptions(env, p, tabOptions{})
}

func newTabWithOptions(env *cli.Env, p term.Palette, opts tabOptions) *Tab {
	if p.Renderer == nil {
		p = term.Plain()
	}
	if opts.rfkillDir == "" {
		opts.rfkillDir = defaultRFKillDir
	}
	if opts.refreshInterval == 0 {
		opts.refreshInterval = defaultRefreshInterval
	}
	if opts.spinnerInterval == 0 {
		opts.spinnerInterval = defaultSpinnerInterval
	}

	t := &Tab{
		env:     env,
		palette: p,
		opts:    opts,
		section: sectionPaired,
		rfkill:  readRFKillState(opts.rfkillDir),
	}
	t.advancedSections = []advancedSection{t.newAdaptersAdvancedSection()}
	return t
}

func (t *Tab) newAdaptersAdvancedSection() advancedSection {
	return advancedSection{
		id:            sectionAdvancedAdapters,
		title:         "Adapters",
		visible:       func() bool { return len(t.adapters) > 0 },
		shortHelp:     func() string { return "j/k select  o power  p pairable  d discoverable" },
		handleKey:     t.handleAdaptersKey,
		moveSelection: func(delta int) { t.selectedAdapter = wrapIndex(t.selectedAdapter+delta, len(t.adapters)) },
		onClick: func(index int) {
			if index >= 0 && index < len(t.adapters) {
				t.selectedAdapter = index
			}
		},
		selectedIndex: func() int { return t.selectedAdapter },
		render:        t.renderAdaptersSubsection,
	}
}

// ID implements tui.Tab.
func (t *Tab) ID() string { return "bluetooth" }

// Title implements tui.Tab.
func (t *Tab) Title() string { return "Bluetooth" }

// SetFocused implements tui.FocusableTab.
func (t *Tab) SetFocused(focused bool) {
	t.focused = focused
}

// CapturesKeys implements tui.ModalTab.
func (t *Tab) CapturesKeys() bool {
	return t.mode != modeNormal
}

// SetContentOrigin implements tui.MouseOriginAware.
func (t *Tab) SetContentOrigin(x, y int) {
	t.contentOriginX = x
	t.contentOriginY = y
}

// Close implements tui.CloserTab. It is idempotent and releases agent,
// active discovery, and backend resources.
func (t *Tab) Close() error {
	var closeErr error
	t.closeOnce.Do(func() {
		t.closed = true
		if t.agentCancel != nil {
			t.agentCancel()
			t.agentCancel = nil
		}
		if t.manager != nil {
			for _, a := range t.adapters {
				if a.Discovering {
					ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
					_ = t.manager.StopDiscovery(ctx, a.Name)
					cancel()
				}
			}
		}
		if closer, ok := t.backend.(domain.BluetoothCloser); ok {
			closeErr = closer.Close()
		}
	})
	return closeErr
}

// ShortHelp implements tui.Tab.
func (t *Tab) ShortHelp() string {
	switch t.mode {
	case modeSetAlias:
		return "type alias  enter save  esc cancel"
	case modeUnpairConfirm:
		return "tab/h/l toggle  y/n choose  enter confirm  esc cancel"
	case modeAuthConfirm:
		return "tab/h/l toggle  y/n choose  enter submit  esc cancel"
	case modeAuthEnterPin:
		return "tab focus  enter submit  esc cancel"
	case modeAuthEnterPasskey:
		return "tab focus  0-999999  enter submit  esc cancel"
	case modeAuthDisplayPin:
		return "enter/esc dismiss"
	case modeAuthDisplayPasskey:
		return "esc dismiss"
	}

	if t.manager == nil && t.backend != nil {
		return "o toggle power"
	}

	scanLabel := "s scan"
	if t.isScanning() {
		scanLabel = "s stop scan"
	}
	prefix := ""
	if len(t.visibleSections()) > 1 {
		prefix = "tab section  "
	}

	switch t.section {
	case sectionPaired:
		return prefix + "j/k select  enter connect  u unpair  t trust  e rename  " + scanLabel
	case sectionDiscovered:
		return prefix + "j/k select  enter pair  " + scanLabel
	case sectionAdvanced:
		if !t.showAdvanced {
			return prefix + "enter expand  " + scanLabel
		}
		return prefix + "enter collapse  " + scanLabel
	default:
		if t.showAdvanced {
			if sub, ok := t.findAdvancedSection(t.section); ok {
				if sub.shortHelp != nil {
					if h := sub.shortHelp(); h != "" {
						return prefix + h + "  " + scanLabel
					}
				}
				return prefix + scanLabel
			}
		}
		return scanLabel
	}
}

// Init implements tui.Tab.
func (t *Tab) Init() tea.Cmd {
	cmds := []tea.Cmd{t.Refresh()}
	if t.opts.refreshInterval > 0 && !t.refreshTickActive {
		t.refreshTickActive = true
		cmds = append(cmds, t.scheduleRefreshTickCmd())
	}
	return tea.Batch(cmds...)
}

// Refresh implements tui.RefreshableTab.
func (t *Tab) Refresh() tea.Cmd {
	if t.refreshInFlight {
		return nil
	}
	t.loading = t.backend == nil && len(t.adapters) == 0
	t.refreshInFlight = true
	return t.loadCmd()
}

// Update implements tui.Tab.
func (t *Tab) Update(msg tea.Msg) (tui.Tab, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		t.width = msg.Width
		t.height = msg.Height
		return t, nil

	case loadedMsg:
		return t.applyLoaded(msg)

	case refreshTickMsg:
		t.refreshTickActive = false
		if t.closed {
			return t, nil
		}
		var cmds []tea.Cmd
		if (t.focused || t.isScanning()) && !t.refreshInFlight {
			if cmd := t.Refresh(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if t.opts.refreshInterval > 0 {
			t.refreshTickActive = true
			cmds = append(cmds, t.scheduleRefreshTickCmd())
		}
		return t, tea.Batch(cmds...)

	case spinnerTickMsg:
		t.spinnerActive = false
		if t.closed || !t.needsSpinner() {
			return t, nil
		}
		t.spinnerIdx = (t.spinnerIdx + 1) % len(spinnerFrames)
		if t.opts.spinnerInterval > 0 {
			t.spinnerActive = true
			return t, t.scheduleSpinnerTickCmd()
		}
		return t, nil

	case authRequestMsg:
		return t.handleAuthRequest(msg)

	case actionDoneMsg:
		return t.handleActionDone(msg)

	case pairDoneMsg:
		return t.handlePairDone(msg)

	case degradedPowerMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		t.status = msg.status
		state := stateOff
		if msg.status.Powered {
			state = "on"
		}
		return t, tea.Batch(
			emitMutated("power"),
			tui.NotifySuccess("bluetooth power "+state),
			t.Refresh(),
		)

	case tea.MouseMsg:
		return t.handleMouse(msg)

	case tea.KeyMsg:
		return t.handleKey(msg)
	}

	return t, nil
}

func (t *Tab) handleKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch t.mode {
	case modeSetAlias:
		return t.handleSetAliasKey(msg)
	case modeUnpairConfirm:
		return t.handleUnpairConfirmKey(msg)
	case modeAuthConfirm:
		return t.handleAuthConfirmKey(msg)
	case modeAuthEnterPin:
		return t.handleAuthEnterPinKey(msg)
	case modeAuthEnterPasskey:
		return t.handleAuthEnterPasskeyKey(msg)
	case modeAuthDisplayPin:
		return t.handleAuthDisplayPinKey(msg)
	case modeAuthDisplayPasskey:
		return t.handleAuthDisplayPasskeyKey(msg)
	}

	// Degraded fallback when backend only implements domain.Bluetooth.
	if t.manager == nil && t.backend != nil {
		if msg.String() == "o" {
			return t, t.degradedTogglePowerCmd()
		}
		return t, nil
	}

	switch msg.String() {
	case keyTab, "l", keyRight:
		t.cycleSection(1)
		return t, nil
	case keyShiftTab, "h", keyLeft:
		t.cycleSection(-1)
		return t, nil
	case "s":
		return t, t.toggleScanCmd()
	}

	switch t.section {
	case sectionPaired:
		return t.handlePairedKey(msg)
	case sectionDiscovered:
		return t.handleDiscoveredKey(msg)
	case sectionAdvanced:
		return t.handleAdvancedKey(msg)
	default:
		if t.showAdvanced {
			if sub, ok := t.findAdvancedSection(t.section); ok && sub.handleKey != nil {
				return sub.handleKey(msg)
			}
		}
	}
	return t, nil
}

const (
	keyEnter    = "enter"
	keyLeft     = "left"
	keyRight    = "right"
	keyDown     = "down"
	keyTab      = "tab"
	keyShiftTab = "shift+tab"
	stateOff    = "off"
	labelYes    = "Yes"
)

func (t *Tab) handleAdvancedKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyEnter, " ":
		if t.hasAdvancedSections() {
			t.showAdvanced = !t.showAdvanced
			t.ensureValidSection()
		}
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleAdaptersKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "j", keyDown:
		if len(t.adapters) > 0 {
			t.selectedAdapter = wrapIndex(t.selectedAdapter+1, len(t.adapters))
		}
		return t, nil
	case "k", "up":
		if len(t.adapters) > 0 {
			t.selectedAdapter = wrapIndex(t.selectedAdapter-1, len(t.adapters))
		}
		return t, nil
	case "o":
		a, ok := t.currentAdapter()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.setAdapterPowerCmd(a.Name, !a.Powered)
	case "p":
		a, ok := t.currentAdapter()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.setAdapterPairableCmd(a.Name, !a.Pairable)
	case "d":
		a, ok := t.currentAdapter()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.setAdapterDiscoverableCmd(a.Name, !a.Discoverable)
	}
	return t, nil
}

func (t *Tab) handlePairedKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "j", keyDown:
		t.pairedIdx = wrapIndex(t.pairedIdx+1, len(t.paired))
	case "k", "up":
		t.pairedIdx = wrapIndex(t.pairedIdx-1, len(t.paired))
	case keyEnter, " ":
		adapter, d, ok := t.selectedPaired()
		if !ok || t.manager == nil {
			return t, nil
		}
		if _, busy := t.pendingDeviceOp(adapter, d.Address); busy {
			return t, nil
		}
		key := deviceOpKey(adapter, d.Address)
		if d.Connected {
			return t, t.runAction(key, "Disconnecting", func(id uint64) tea.Cmd {
				return t.toggleConnectCmd(id, adapter, d)
			})
		}
		return t, t.runAction(key, "Connecting", func(id uint64) tea.Cmd {
			return t.toggleConnectCmd(id, adapter, d)
		})
	case "u":
		adapter, d, ok := t.selectedPaired()
		if !ok || t.manager == nil {
			return t, nil
		}
		if _, busy := t.pendingDeviceOp(adapter, d.Address); busy {
			return t, nil
		}
		t.unpairTargetAdapter = adapter
		t.unpairTargetAddr = d.Address
		t.unpairTargetAlias = displayAlias(d)
		t.unpairConfirm = false
		t.mode = modeUnpairConfirm
	case "t":
		adapter, d, ok := t.selectedPaired()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.toggleTrustCmd(adapter, d)
	case "e":
		adapter, d, ok := t.selectedPaired()
		if !ok || t.manager == nil {
			return t, nil
		}
		t.aliasTargetAdapter = adapter
		t.aliasTargetAddr = d.Address
		t.aliasInput = d.Alias
		t.mode = modeSetAlias
	}
	return t, nil
}

func (t *Tab) handleDiscoveredKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "j", keyDown:
		t.discoveredIdx = wrapIndex(t.discoveredIdx+1, len(t.discovered))
	case "k", "up":
		t.discoveredIdx = wrapIndex(t.discoveredIdx-1, len(t.discovered))
	case keyEnter, " ":
		adapter, d, ok := t.selectedDiscovered()
		if !ok || t.manager == nil {
			return t, nil
		}
		if _, busy := t.pendingDeviceOp(adapter, d.Address); busy {
			return t, nil
		}
		return t, t.runAction(deviceOpKey(adapter, d.Address), "Pairing", func(id uint64) tea.Cmd {
			return t.pairDeviceCmdWithOp(id, adapter, d)
		})
	}
	return t, nil
}

func (t *Tab) handleSetAliasKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		t.mode = modeNormal
		t.aliasInput = ""
		return t, nil
	case tea.KeyBackspace:
		runes := []rune(t.aliasInput)
		if len(runes) > 0 {
			t.aliasInput = string(runes[:len(runes)-1])
		}
		return t, nil
	case tea.KeyEnter:
		alias := strings.TrimSpace(t.aliasInput)
		adapter := t.aliasTargetAdapter
		addr := t.aliasTargetAddr
		t.mode = modeNormal
		t.aliasInput = ""
		if alias == "" {
			return t, tui.NotifyError("alias cannot be empty")
		}
		return t, t.setAliasCmd(adapter, addr, alias)
	case tea.KeySpace:
		t.aliasInput += " "
		return t, nil
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) {
				t.aliasInput += string(r)
			}
		}
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleUnpairConfirmKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyTab, keyShiftTab, "h", "l", keyLeft, keyRight:
		t.unpairConfirm = !t.unpairConfirm
		return t, nil
	case "y", "Y":
		return t.confirmUnpair()
	case "n", "N", "esc":
		t.mode = modeNormal
		t.unpairConfirm = false
		return t, nil
	case keyEnter:
		if t.unpairConfirm {
			return t.confirmUnpair()
		}
		t.mode = modeNormal
		return t, nil
	}
	return t, nil
}

func (t *Tab) confirmUnpair() (tui.Tab, tea.Cmd) {
	adapter := t.unpairTargetAdapter
	addr := t.unpairTargetAddr
	alias := t.unpairTargetAlias
	t.mode = modeNormal
	t.unpairConfirm = false
	return t, t.runAction(deviceOpKey(adapter, addr), "Unpairing", func(id uint64) tea.Cmd {
		return t.removeDeviceCmd(id, adapter, addr, alias)
	})
}

func (t *Tab) handleAuthConfirmKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyTab, keyShiftTab, "h", "l", keyLeft, keyRight:
		t.authConfirmYes = !t.authConfirmYes
		return t, nil
	case "y", "Y":
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Accepted: true})
		t.clearAuthModal()
		return t, nil
	case "n", "N":
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Accepted: false})
		t.clearAuthModal()
		return t, nil
	case "esc":
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Canceled: true})
		t.clearAuthModal()
		return t, nil
	case keyEnter:
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Accepted: t.authConfirmYes})
		t.clearAuthModal()
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleAuthEnterPinKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Canceled: true})
		t.clearAuthModal()
		return t, nil
	case tea.KeyTab, tea.KeyShiftTab:
		t.authFocusSubmit = !t.authFocusSubmit
		return t, nil
	case tea.KeyBackspace:
		if !t.authFocusSubmit {
			runes := []rune(t.authInput)
			if len(runes) > 0 {
				t.authInput = string(runes[:len(runes)-1])
				t.authErr = ""
			}
		}
		return t, nil
	case tea.KeyEnter:
		pin := strings.TrimSpace(t.authInput)
		if pin == "" {
			t.authErr = "PIN code cannot be empty"
			return t, nil
		}
		if len(pin) > 16 {
			t.authErr = "PIN code must be at most 16 characters"
			return t, nil
		}
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Accepted: true, PinCode: pin})
		t.clearAuthModal()
		return t, nil
	case tea.KeySpace:
		if !t.authFocusSubmit {
			t.authInput += " "
			t.authErr = ""
		}
		return t, nil
	case tea.KeyRunes:
		if !t.authFocusSubmit {
			for _, r := range msg.Runes {
				if unicode.IsPrint(r) {
					t.authInput += string(r)
				}
			}
			t.authErr = ""
		}
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleAuthEnterPasskeyKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Canceled: true})
		t.clearAuthModal()
		return t, nil
	case tea.KeyTab, tea.KeyShiftTab:
		t.authFocusSubmit = !t.authFocusSubmit
		return t, nil
	case tea.KeyBackspace:
		if !t.authFocusSubmit {
			runes := []rune(t.authInput)
			if len(runes) > 0 {
				t.authInput = string(runes[:len(runes)-1])
				t.authErr = ""
			}
		}
		return t, nil
	case tea.KeyEnter:
		raw := strings.TrimSpace(t.authInput)
		if raw == "" {
			t.authErr = "Passkey cannot be empty"
			return t, nil
		}
		if len(raw) > 6 {
			t.authErr = "Passkey must be at most 6 digits"
			return t, nil
		}
		v, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || v > 999999 {
			t.authErr = "Passkey must be a number between 0 and 999999"
			return t, nil
		}
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Accepted: true, Passkey: uint32(v)})
		t.clearAuthModal()
		return t, nil
	case tea.KeyRunes:
		if !t.authFocusSubmit {
			for _, r := range msg.Runes {
				if r >= '0' && r <= '9' && len(t.authInput) < 6 {
					t.authInput += string(r)
				}
			}
			t.authErr = ""
		}
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleAuthDisplayPinKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter, tea.KeyEsc:
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Accepted: msg.Type == tea.KeyEnter, Canceled: msg.Type == tea.KeyEsc})
		t.clearAuthModal()
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleAuthDisplayPasskeyKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		replyAuth(t.authReq, domain.BluetoothAuthResponse{Canceled: true})
		t.clearAuthModal()
		return t, nil
	}
	return t, nil
}

func (t *Tab) clearAuthModal() {
	t.mode = modeNormal
	t.authReq = nil
	t.authInput = ""
	t.authErr = ""
	t.authFocusSubmit = false
	t.authConfirmYes = true
	t.authEntered = 0
}

func (t *Tab) handleMouse(msg tea.MouseMsg) (tui.Tab, tea.Cmd) {
	if t.mode != modeNormal || t.manager == nil {
		return t, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		t.moveSelectionInFocusedSection(-1)
		return t, nil
	case tea.MouseButtonWheelDown:
		t.moveSelectionInFocusedSection(1)
		return t, nil
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress && msg.Action != tea.MouseActionRelease {
			return t, nil
		}
		if msg.Action == tea.MouseActionRelease {
			return t, nil
		}
		relY := msg.Y - t.contentOriginY
		for _, ct := range t.clickTargets {
			if ct.y != relY {
				continue
			}
			t.section = ct.section
			switch ct.section {
			case sectionPaired:
				if ct.index >= 0 && ct.index < len(t.paired) {
					t.pairedIdx = ct.index
				}
			case sectionDiscovered:
				if ct.index >= 0 && ct.index < len(t.discovered) {
					t.discoveredIdx = ct.index
				}
			case sectionAdvanced:
				if ct.index == -1 && t.hasAdvancedSections() {
					t.showAdvanced = !t.showAdvanced
					t.ensureValidSection()
				}
			default:
				if t.showAdvanced {
					if sub, ok := t.findAdvancedSection(ct.section); ok && ct.index >= 0 && sub.onClick != nil {
						sub.onClick(ct.index)
					}
				}
			}
			return t, nil
		}
	}
	return t, nil
}

func (t *Tab) moveSelectionInFocusedSection(delta int) {
	switch t.section {
	case sectionPaired:
		t.pairedIdx = wrapIndex(t.pairedIdx+delta, len(t.paired))
	case sectionDiscovered:
		t.discoveredIdx = wrapIndex(t.discoveredIdx+delta, len(t.discovered))
	case sectionAdvanced:
		// Collapsible container header has no selectable rows.
	default:
		if t.showAdvanced {
			if sub, ok := t.findAdvancedSection(t.section); ok && sub.moveSelection != nil {
				sub.moveSelection(delta)
			}
		}
	}
}

func (t *Tab) handleAuthRequest(msg authRequestMsg) (tui.Tab, tea.Cmd) {
	if msg.closed {
		t.agentReqCh = nil
		return t, nil
	}
	req := msg.req
	t.authReq = &req
	t.authErr = ""
	t.authInput = ""
	t.authFocusSubmit = false
	t.authEntered = req.Entered

	switch req.Kind {
	case domain.BluetoothAuthConfirmPasskey:
		t.authConfirmYes = true
		t.mode = modeAuthConfirm
	case domain.BluetoothAuthEnterPinCode:
		t.mode = modeAuthEnterPin
	case domain.BluetoothAuthEnterPasskey:
		t.mode = modeAuthEnterPasskey
	case domain.BluetoothAuthDisplayPinCode:
		t.mode = modeAuthDisplayPin
	case domain.BluetoothAuthDisplayPasskey:
		t.mode = modeAuthDisplayPasskey
	default:
		replyAuth(&req, domain.BluetoothAuthResponse{Canceled: true})
		t.clearAuthModal()
	}

	if t.agentReqCh != nil && !t.closed {
		return t, waitAuthRequestCmd(t.agentReqCh)
	}
	return t, nil
}

func (t *Tab) handleActionDone(msg actionDoneMsg) (tui.Tab, tea.Cmd) {
	t.finishOp(msg.opID)
	if msg.err != nil {
		text := msg.errText
		if text == "" {
			text = msg.err.Error()
		}
		return t, tui.NotifyError(text)
	}
	cmds := []tea.Cmd{
		emitMutated(msg.action),
		tui.NotifySuccess(msg.status),
		t.Refresh(),
	}
	if msg.startSpinner {
		if cmd := t.ensureSpinnerCmd(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return t, tea.Batch(cmds...)
}

func (t *Tab) handlePairDone(msg pairDoneMsg) (tui.Tab, tea.Cmd) {
	t.finishOp(msg.opID)
	if t.mode == modeAuthDisplayPasskey {
		t.clearAuthModal()
	}
	if msg.err != nil {
		text := msg.errText
		if text == "" {
			text = msg.err.Error()
		}
		if msg.paired {
			t.section = sectionPaired
			return t, tea.Batch(
				emitMutated("pair"),
				tui.NotifyError(text),
				t.Refresh(),
			)
		}
		return t, tui.NotifyError(text)
	}
	t.section = sectionPaired
	return t, tea.Batch(
		emitMutated("pair"),
		tui.NotifySuccess(fmt.Sprintf("paired %s", msg.alias)),
		t.Refresh(),
	)
}

func (t *Tab) applyLoaded(msg loadedMsg) (tui.Tab, tea.Cmd) {
	t.loading = false
	t.refreshInFlight = false
	t.unavailable = msg.unavailable
	t.err = msg.err
	if msg.rfkill != "" {
		t.rfkill = msg.rfkill
	}

	var cmds []tea.Cmd
	if msg.agentStarted {
		t.agentStarted = true
		t.agentCancel = msg.agentCancel
		t.agentReqCh = msg.agentReqCh
		if t.agentReqCh != nil && !t.closed {
			cmds = append(cmds, waitAuthRequestCmd(t.agentReqCh))
		}
	}

	if msg.unavailable {
		t.backend = nil
		t.manager = nil
		t.adapters = nil
		t.paired = nil
		t.discovered = nil
		t.showAdvanced = false
		t.ensureValidSection()
		return t, tea.Batch(cmds...)
	}

	if msg.backend != nil {
		t.backend = msg.backend
		t.manager = msg.manager
	}
	if msg.err != nil {
		return t, tea.Batch(cmds...)
	}

	if msg.manager == nil {
		t.status = msg.status
		t.adapters = nil
		t.paired = nil
		t.discovered = nil
		t.showAdvanced = false
		t.ensureValidSection()
		return t, tea.Batch(cmds...)
	}

	prevAdapterName := ""
	if a, ok := t.currentAdapter(); ok {
		prevAdapterName = a.Name
	}
	t.adapters = msg.adapters
	if len(t.adapters) == 0 {
		t.selectedAdapter = 0
	} else {
		found := -1
		if prevAdapterName != "" {
			for i, a := range t.adapters {
				if a.Name == prevAdapterName {
					found = i
					break
				}
			}
		}
		if found >= 0 {
			t.selectedAdapter = found
		} else {
			t.selectedAdapter = defaultAdapterIndex(t.adapters)
		}
	}
	t.rebuildDeviceLists()

	if !t.hasAdvancedSections() {
		t.showAdvanced = false
	}
	t.ensureValidSection()
	if t.isScanning() && t.opts.spinnerInterval > 0 && !t.spinnerActive && !t.closed {
		t.spinnerActive = true
		cmds = append(cmds, t.scheduleSpinnerTickCmd())
	}

	return t, tea.Batch(cmds...)
}

func (t *Tab) rebuildDeviceLists() {
	if len(t.adapters) == 0 {
		t.paired = nil
		t.discovered = nil
		t.pairedIdx = 0
		t.discoveredIdx = 0
		return
	}
	var all []deviceEntry
	for _, a := range t.adapters {
		for _, d := range a.Devices {
			all = append(all, deviceEntry{adapter: a.Name, BluetoothDevice: d})
		}
	}
	t.paired, t.discovered = splitAndSortDevices(all)
	t.pairedIdx = clampIndex(t.pairedIdx, len(t.paired))
	t.discoveredIdx = clampIndex(t.discoveredIdx, len(t.discovered))
}

// splitAndSortDevices partitions devices into paired and discovered lists:
//   - paired: sorted by address ascending, then adapter ascending.
//   - discovered: named devices first (sorted by alias ascending), then
//     unnamed/MAC-alias devices (sorted by address ascending).
func splitAndSortDevices(devices []deviceEntry) (paired, discovered []deviceEntry) {
	for _, d := range devices {
		if d.Paired {
			paired = append(paired, d)
		} else {
			discovered = append(discovered, d)
		}
	}

	slices.SortFunc(paired, func(a, b deviceEntry) int {
		if cmp := strings.Compare(strings.ToUpper(a.Address), strings.ToUpper(b.Address)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.adapter, b.adapter)
	})

	slices.SortFunc(discovered, func(a, b deviceEntry) int {
		na := a.Alias != "" && !domain.IsBluetoothMACAlias(a.Alias)
		nb := b.Alias != "" && !domain.IsBluetoothMACAlias(b.Alias)
		if na != nb {
			if na {
				return -1
			}
			return 1
		}
		if na {
			if cmp := strings.Compare(strings.ToLower(a.Alias), strings.ToLower(b.Alias)); cmp != 0 {
				return cmp
			}
		}
		if cmp := strings.Compare(strings.ToUpper(a.Address), strings.ToUpper(b.Address)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.adapter, b.adapter)
	})

	return paired, discovered
}

func defaultAdapterIndex(adapters []domain.BluetoothAdapter) int {
	for i, a := range adapters {
		if a.Powered && len(a.Devices) > 0 {
			return i
		}
	}
	for i, a := range adapters {
		if a.Powered {
			return i
		}
	}
	return 0
}

func (t *Tab) currentAdapter() (domain.BluetoothAdapter, bool) {
	if len(t.adapters) == 0 || t.selectedAdapter < 0 || t.selectedAdapter >= len(t.adapters) {
		return domain.BluetoothAdapter{}, false
	}
	return t.adapters[t.selectedAdapter], true
}

func (t *Tab) selectedPaired() (string, domain.BluetoothDevice, bool) {
	if len(t.paired) == 0 || t.pairedIdx < 0 || t.pairedIdx >= len(t.paired) {
		return "", domain.BluetoothDevice{}, false
	}
	e := t.paired[t.pairedIdx]
	return e.adapter, e.BluetoothDevice, true
}

func (t *Tab) selectedDiscovered() (string, domain.BluetoothDevice, bool) {
	if len(t.discovered) == 0 || t.discoveredIdx < 0 || t.discoveredIdx >= len(t.discovered) {
		return "", domain.BluetoothDevice{}, false
	}
	e := t.discovered[t.discoveredIdx]
	return e.adapter, e.BluetoothDevice, true
}

func (t *Tab) isScanning() bool {
	for _, a := range t.adapters {
		if a.Discovering {
			return true
		}
	}
	return false
}

func deviceOpKey(adapter, address string) string {
	return adapter + "\x00" + strings.ToUpper(address)
}

func (t *Tab) pendingDeviceOp(adapter, address string) (pendingOp, bool) {
	key := deviceOpKey(adapter, address)
	for _, op := range t.pendingOps {
		if op.deviceKey == key {
			return op, true
		}
	}
	return pendingOp{}, false
}

func (t *Tab) isBusy() bool {
	return len(t.pendingOps) > 0
}

func (t *Tab) needsSpinner() bool {
	return t.isScanning() || t.isBusy()
}

func (t *Tab) currentSpinnerFrame() string {
	return spinnerFrames[t.spinnerIdx%len(spinnerFrames)]
}

func (t *Tab) ensureSpinnerCmd() tea.Cmd {
	if t.opts.spinnerInterval > 0 && !t.spinnerActive && !t.closed {
		t.spinnerActive = true
		return t.scheduleSpinnerTickCmd()
	}
	return nil
}

func (t *Tab) startOp(deviceKey, rowLabel string) (uint64, tea.Cmd) {
	t.nextOpID++
	id := t.nextOpID
	t.pendingOps = append(t.pendingOps, pendingOp{
		id:        id,
		deviceKey: deviceKey,
		rowLabel:  rowLabel,
	})
	return id, t.ensureSpinnerCmd()
}

func (t *Tab) finishOp(id uint64) {
	if id == 0 {
		return
	}
	for i, op := range t.pendingOps {
		if op.id == id {
			t.pendingOps = slices.Delete(t.pendingOps, i, i+1)
			return
		}
	}
}

func (t *Tab) runAction(deviceKey, rowLabel string, fn func(opID uint64) tea.Cmd) tea.Cmd {
	id, spinCmd := t.startOp(deviceKey, rowLabel)
	if spinCmd != nil {
		return tea.Batch(spinCmd, fn(id))
	}
	return fn(id)
}

func (t *Tab) visibleAdvancedSections() []advancedSection {
	var out []advancedSection
	for _, s := range t.advancedSections {
		if s.visible == nil || s.visible() {
			out = append(out, s)
		}
	}
	return out
}

func (t *Tab) hasAdvancedSections() bool {
	return len(t.visibleAdvancedSections()) > 0
}

func (t *Tab) findAdvancedSection(sec int) (advancedSection, bool) {
	for _, s := range t.visibleAdvancedSections() {
		if s.id == sec {
			return s, true
		}
	}
	return advancedSection{}, false
}

func (t *Tab) isAdvancedSubsection(sec int) bool {
	for _, s := range t.advancedSections {
		if s.id == sec {
			return true
		}
	}
	return false
}

func (t *Tab) ensureValidSection() {
	if slices.Contains(t.visibleSections(), t.section) {
		return
	}
	if t.isAdvancedSubsection(t.section) && t.hasAdvancedSections() {
		t.section = sectionAdvanced
		return
	}
	t.section = sectionPaired
}

func (t *Tab) visibleSections() []int {
	secs := []int{sectionPaired}
	if t.isScanning() {
		secs = append(secs, sectionDiscovered)
	}
	if advSecs := t.visibleAdvancedSections(); len(advSecs) > 0 {
		secs = append(secs, sectionAdvanced)
		if t.showAdvanced {
			for _, sub := range advSecs {
				secs = append(secs, sub.id)
			}
		}
	}
	return secs
}

func (t *Tab) cycleSection(delta int) {
	secs := t.visibleSections()
	pos := 0
	for i, s := range secs {
		if s == t.section {
			pos = i
			break
		}
	}
	pos = wrapIndex(pos+delta, len(secs))
	t.section = secs[pos]
}

// --- Messages & Commands ---

type loadedMsg struct {
	unavailable  bool
	err          error
	rfkill       domain.BluetoothRFKillState
	backend      domain.Bluetooth
	manager      domain.BluetoothManager
	status       domain.BluetoothStatus
	adapters     []domain.BluetoothAdapter
	agentStarted bool
	agentCancel  func()
	agentReqCh   <-chan domain.BluetoothAuthRequest
}

type refreshTickMsg struct{}
type spinnerTickMsg struct{}

type authRequestMsg struct {
	req    domain.BluetoothAuthRequest
	closed bool
}

type actionDoneMsg struct {
	opID         uint64
	action       string
	status       string
	err          error
	errText      string
	startSpinner bool
}

type pairDoneMsg struct {
	opID    uint64
	alias   string
	paired  bool
	err     error
	errText string
}

type degradedPowerMsg struct {
	status domain.BluetoothStatus
	err    error
}

func (t *Tab) loadCmd() tea.Cmd {
	env := t.env
	rfkillDir := t.opts.rfkillDir
	existingBackend := t.backend
	existingManager := t.manager
	agentAlreadyStarted := t.agentStarted

	return func() tea.Msg {
		msg := loadedMsg{rfkill: readRFKillState(rfkillDir)}
		if env == nil || env.Bluetooth == nil {
			msg.unavailable = true
			return msg
		}

		b := existingBackend
		mgr := existingManager
		if b == nil {
			detected, _, err := env.Bluetooth.Detect(overrideFor(env, domain.DomainBluetooth))
			if err != nil {
				msg.err = err
				return msg
			}
			b = detected
			if m, ok := detected.(domain.BluetoothManager); ok {
				mgr = m
			}
		}
		msg.backend = b
		msg.manager = mgr

		if !agentAlreadyStarted {
			if host, ok := b.(domain.BluetoothAgentHost); ok {
				reqCh, cancel, err := host.StartAgent(context.Background())
				if err == nil {
					msg.agentStarted = true
					msg.agentCancel = cancel
					msg.agentReqCh = reqCh
				}
			}
		}

		if mgr == nil {
			st, err := b.Status()
			if err != nil {
				msg.err = err
				return msg
			}
			msg.status = st
			return msg
		}

		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		adapters, err := mgr.ListAdapters(ctx)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.adapters = adapters
		return msg
	}
}

func (t *Tab) scheduleRefreshTickCmd() tea.Cmd {
	d := t.opts.refreshInterval
	return tea.Tick(d, func(time.Time) tea.Msg {
		return refreshTickMsg{}
	})
}

func (t *Tab) scheduleSpinnerTickCmd() tea.Cmd {
	d := t.opts.spinnerInterval
	return tea.Tick(d, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func waitAuthRequestCmd(ch <-chan domain.BluetoothAuthRequest) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return authRequestMsg{closed: true}
		}
		return authRequestMsg{req: req}
	}
}

func (t *Tab) toggleScanCmd() tea.Cmd {
	if t.manager == nil || len(t.adapters) == 0 {
		return nil
	}
	mgr := t.manager
	var scanning []string
	for _, a := range t.adapters {
		if a.Discovering {
			scanning = append(scanning, a.Name)
		}
	}
	if len(scanning) > 0 {
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
			defer cancel()
			for _, name := range scanning {
				if err := mgr.StopDiscovery(ctx, name); err != nil {
					return actionDoneMsg{err: err}
				}
			}
			return actionDoneMsg{action: "scan-stop", status: "scanning stopped"}
		}
	}
	a, ok := t.currentAdapter()
	if !ok {
		return nil
	}
	adapterName := a.Name
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.StartDiscovery(ctx, adapterName); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "scan-start", status: "scanning started", startSpinner: true}
	}
}

func (t *Tab) toggleConnectCmd(opID uint64, adapter string, d domain.BluetoothDevice) tea.Cmd {
	mgr := t.manager
	alias := displayAlias(d)
	rfkill := t.rfkill
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if d.Connected {
			if err := mgr.DisconnectDevice(ctx, adapter, d.Address); err != nil {
				return actionDoneMsg{opID: opID, err: err}
			}
			return actionDoneMsg{opID: opID, action: "disconnect", status: "disconnected " + alias}
		}
		if err := mgr.ConnectDevice(ctx, adapter, d.Address); err != nil {
			return actionDoneMsg{
				opID:    opID,
				action:  "connect",
				err:     err,
				errText: formatConnectError(alias, false, rfkill, err),
			}
		}
		return actionDoneMsg{opID: opID, action: "connect", status: "connected " + alias}
	}
}

func (t *Tab) toggleTrustCmd(adapter string, d domain.BluetoothDevice) tea.Cmd {
	mgr := t.manager
	alias := displayAlias(d)
	next := !d.Trusted
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetDeviceTrusted(ctx, adapter, d.Address, next); err != nil {
			return actionDoneMsg{err: err}
		}
		if next {
			return actionDoneMsg{action: "trust", status: "trusted " + alias}
		}
		return actionDoneMsg{action: "untrust", status: "untrusted " + alias}
	}
}

func (t *Tab) setAliasCmd(adapter, address, alias string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetDeviceAlias(ctx, adapter, address, alias); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "rename", status: "renamed to " + alias}
	}
}

func (t *Tab) removeDeviceCmd(opID uint64, adapter, address, alias string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.RemoveDevice(ctx, adapter, address); err != nil {
			return actionDoneMsg{opID: opID, err: err}
		}
		return actionDoneMsg{opID: opID, action: "unpair", status: "unpaired " + alias}
	}
}

func (t *Tab) pairDeviceCmd(adapter string, d domain.BluetoothDevice) tea.Cmd {
	return t.pairDeviceCmdWithOp(0, adapter, d)
}

func (t *Tab) pairDeviceCmdWithOp(opID uint64, adapter string, d domain.BluetoothDevice) tea.Cmd {
	mgr := t.manager
	alias := displayAlias(d)
	addr := d.Address
	rfkill := t.rfkill
	return func() tea.Msg {
		pairCtx, pairCancel := context.WithTimeout(context.Background(), pairTimeout)
		err := mgr.PairDevice(pairCtx, adapter, addr)
		pairCancel()
		if err != nil {
			return pairDoneMsg{opID: opID, alias: alias, err: err}
		}

		trustCtx, trustCancel := context.WithTimeout(context.Background(), actionTimeout)
		err = mgr.SetDeviceTrusted(trustCtx, adapter, addr, true)
		trustCancel()
		if err != nil {
			return pairDoneMsg{
				opID:    opID,
				alias:   alias,
				paired:  true,
				err:     err,
				errText: fmt.Sprintf("paired %s, but couldn't mark trusted: %s", alias, sanitizeSingleLine(err.Error())),
			}
		}

		connCtx, connCancel := context.WithTimeout(context.Background(), actionTimeout)
		err = mgr.ConnectDevice(connCtx, adapter, addr)
		connCancel()
		if err != nil {
			return pairDoneMsg{
				opID:    opID,
				alias:   alias,
				paired:  true,
				err:     err,
				errText: formatConnectError(alias, true, rfkill, err),
			}
		}
		return pairDoneMsg{opID: opID, alias: alias, paired: true}
	}
}

func (t *Tab) setAdapterPowerCmd(adapter string, on bool) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetAdapterPower(ctx, adapter, on); err != nil {
			return actionDoneMsg{err: err}
		}
		state := stateOff
		if on {
			state = "on"
		}
		return actionDoneMsg{action: "adapter-power", status: fmt.Sprintf("%s power %s", adapter, state)}
	}
}

func (t *Tab) setAdapterPairableCmd(adapter string, on bool) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetAdapterPairable(ctx, adapter, on); err != nil {
			return actionDoneMsg{err: err}
		}
		state := stateOff
		if on {
			state = "on"
		}
		return actionDoneMsg{action: "adapter-pairable", status: fmt.Sprintf("%s pairable %s", adapter, state)}
	}
}

func (t *Tab) setAdapterDiscoverableCmd(adapter string, on bool) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetAdapterDiscoverable(ctx, adapter, on); err != nil {
			return actionDoneMsg{err: err}
		}
		state := stateOff
		if on {
			state = "on"
		}
		return actionDoneMsg{action: "adapter-discoverable", status: fmt.Sprintf("%s discoverable %s", adapter, state)}
	}
}

func (t *Tab) degradedTogglePowerCmd() tea.Cmd {
	b := t.backend
	return func() tea.Msg {
		st, err := b.SetPower("toggle")
		return degradedPowerMsg{status: st, err: err}
	}
}

func replyAuth(req *domain.BluetoothAuthRequest, resp domain.BluetoothAuthResponse) {
	if req == nil || req.Reply == nil {
		return
	}
	select {
	case req.Reply <- resp:
	default:
	}
}

func displayAlias(d domain.BluetoothDevice) string {
	if strings.TrimSpace(d.Alias) != "" {
		return d.Alias
	}
	if strings.TrimSpace(d.Name) != "" {
		return d.Name
	}
	return d.Address
}

func wrapIndex(idx, n int) int {
	if n <= 0 {
		return 0
	}
	r := idx % n
	if r < 0 {
		r += n
	}
	return r
}

func clampIndex(idx, n int) int {
	if n <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func overrideFor(env *cli.Env, domainName string) string {
	if env == nil || env.Config == nil {
		return ""
	}
	return env.OverrideFor(domainName, "")
}

func emitMutated(action string) tea.Cmd {
	return func() tea.Msg {
		return tui.MutatedMsg{Domain: domain.DomainBluetooth, Action: action}
	}
}

func formatConnectError(alias string, afterPair bool, rfkill domain.BluetoothRFKillState, err error) string {
	classified := domain.ClassifyBluetoothConnectError(err)
	if errors.Is(classified, domain.ErrBluetoothAdapterOff) &&
		(rfkill == domain.BluetoothRFKillSoftBlocked || rfkill == domain.BluetoothRFKillHardBlocked) {
		classified = &domain.BluetoothConnectError{Reason: domain.ErrBluetoothBlocked, Cause: err}
	}

	name := strings.TrimSpace(alias)
	if name == "" {
		name = "device"
	}

	switch {
	case errors.Is(classified, domain.ErrBluetoothAlreadyConnected):
		if afterPair {
			return fmt.Sprintf("paired %s (already connected)", name)
		}
		return fmt.Sprintf("%s is already connected", name)
	case errors.Is(classified, domain.ErrBluetoothConnectFailed):
		if afterPair {
			return fmt.Sprintf("paired %s, but couldn't connect — check power and range", name)
		}
		return fmt.Sprintf("couldn't connect to %s — check that it's powered on and in range", name)
	}

	reason := sanitizeSingleLine(classified.Error())
	if afterPair {
		return fmt.Sprintf("paired %s, but couldn't connect: %s", name, reason)
	}
	return fmt.Sprintf("couldn't connect to %s: %s", name, reason)
}

func sanitizeSingleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
