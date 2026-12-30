package bluetooth

import (
	"context"
	"fmt"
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

	defaultRefreshInterval = time.Second
	defaultSpinnerInterval = 250 * time.Millisecond
	actionTimeout          = 15 * time.Second
	pairTimeout            = 60 * time.Second
	closeTimeout           = 2 * time.Second
)

type tabMode int

const (
	modeNormal tabMode = iota
	modeAdvanced
	modeSetAlias
	modeUnpairConfirm
	modeAuthConfirm
	modeAuthEnterPin
	modeAuthEnterPasskey
	modeAuthDisplayPin
	modeAuthDisplayPasskey
)

type tabOptions struct {
	favoritesPath   string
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

var (
	_ tui.Tab              = (*Tab)(nil)
	_ tui.FocusableTab     = (*Tab)(nil)
	_ tui.ModalTab         = (*Tab)(nil)
	_ tui.RefreshableTab   = (*Tab)(nil)
	_ tui.MouseOriginAware = (*Tab)(nil)
	_ tui.CloserTab        = (*Tab)(nil)
)

// Tab is the Bubble Tea tab for managing Bluetooth paired devices,
// discovery, favorites, pairing prompts, and an advanced adapter modal.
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

	paired        []deviceEntry
	discovered    []deviceEntry
	pairedIdx     int
	discoveredIdx int
	favorites     map[string]struct{}

	// Refresh and spinner state.
	refreshInFlight   bool
	refreshTickActive bool
	spinnerIdx        int
	spinnerActive     bool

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
	if opts.favoritesPath == "" {
		opts.favoritesPath = defaultFavoritesPath()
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

	return &Tab{
		env:       env,
		palette:   p,
		opts:      opts,
		section:   sectionPaired,
		rfkill:    readRFKillState(opts.rfkillDir),
		favorites: loadFavorites(opts.favoritesPath),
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
	case modeAdvanced:
		return "j/k select  o power  p pairable  d discoverable  esc close"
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
		return "o toggle power  R refresh"
	}

	switch t.section {
	case sectionPaired:
		if t.isScanning() {
			return "tab section  j/k select  enter connect  u unpair  t trust  f fav  e rename  s stop scan  a advanced  R refresh"
		}
		return "j/k select  enter connect  u unpair  t trust  f fav  e rename  s scan  a advanced  R refresh"
	case sectionDiscovered:
		return "tab section  j/k select  enter pair  s stop scan  a advanced  R refresh"
	default:
		return "s scan  a advanced  R refresh"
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
		if t.closed || !t.isScanning() {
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
			return t, emitStatus(msg.err.Error(), true)
		}
		t.status = msg.status
		state := "off"
		if msg.status.Powered {
			state = "on"
		}
		return t, tea.Batch(
			emitMutated("power"),
			emitStatus("bluetooth power "+state, false),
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
	case modeAdvanced:
		return t.handleAdvancedKey(msg)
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
	case "tab", "l", "right":
		t.cycleSection(1)
		return t, nil
	case "shift+tab", "h", "left":
		t.cycleSection(-1)
		return t, nil
	case "s":
		return t, t.toggleScanCmd()
	case "a":
		if t.manager != nil && len(t.adapters) > 0 {
			t.mode = modeAdvanced
		}
		return t, nil
	}

	switch t.section {
	case sectionPaired:
		return t.handlePairedKey(msg)
	case sectionDiscovered:
		return t.handleDiscoveredKey(msg)
	}
	return t, nil
}

func (t *Tab) handleAdvancedKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "esc", "a":
		t.mode = modeNormal
		return t, nil
	case "ctrl+c":
		return t, tea.Quit
	case "R":
		return t, t.Refresh()
	case "j", "down":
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
	case "j", "down":
		t.pairedIdx = wrapIndex(t.pairedIdx+1, len(t.paired))
	case "k", "up":
		t.pairedIdx = wrapIndex(t.pairedIdx-1, len(t.paired))
	case "enter", " ":
		adapter, d, ok := t.selectedPaired()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.toggleConnectCmd(adapter, d)
	case "u":
		adapter, d, ok := t.selectedPaired()
		if !ok || t.manager == nil {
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
	case "f":
		_, d, ok := t.selectedPaired()
		if !ok {
			return t, nil
		}
		return t, t.toggleFavorite(d)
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
	case "j", "down":
		t.discoveredIdx = wrapIndex(t.discoveredIdx+1, len(t.discovered))
	case "k", "up":
		t.discoveredIdx = wrapIndex(t.discoveredIdx-1, len(t.discovered))
	case "enter", " ":
		adapter, d, ok := t.selectedDiscovered()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.pairDeviceCmd(adapter, d)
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
			return t, emitStatus("alias cannot be empty", true)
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
	case "tab", "shift+tab", "h", "l", "left", "right":
		t.unpairConfirm = !t.unpairConfirm
		return t, nil
	case "y", "Y":
		return t.confirmUnpair()
	case "n", "N", "esc":
		t.mode = modeNormal
		t.unpairConfirm = false
		return t, nil
	case "enter":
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
	return t, t.removeDeviceCmd(adapter, addr, alias)
}

func (t *Tab) handleAuthConfirmKey(msg tea.KeyMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "tab", "shift+tab", "h", "l", "left", "right":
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
	case "enter":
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
	if t.mode == modeAdvanced && t.manager != nil {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			if len(t.adapters) > 0 {
				t.selectedAdapter = wrapIndex(t.selectedAdapter-1, len(t.adapters))
			}
		case tea.MouseButtonWheelDown:
			if len(t.adapters) > 0 {
				t.selectedAdapter = wrapIndex(t.selectedAdapter+1, len(t.adapters))
			}
		}
		return t, nil
	}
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
	if msg.err != nil {
		return t, emitStatus(msg.err.Error(), true)
	}
	cmds := []tea.Cmd{
		emitMutated(msg.action),
		emitStatus(msg.status, false),
		t.Refresh(),
	}
	if msg.startSpinner && t.opts.spinnerInterval > 0 && !t.spinnerActive {
		t.spinnerActive = true
		cmds = append(cmds, t.scheduleSpinnerTickCmd())
	}
	return t, tea.Batch(cmds...)
}

func (t *Tab) handlePairDone(msg pairDoneMsg) (tui.Tab, tea.Cmd) {
	if t.mode == modeAuthDisplayPasskey {
		t.clearAuthModal()
	}
	if msg.err != nil {
		if msg.paired {
			t.section = sectionPaired
			return t, tea.Batch(
				emitMutated("pair"),
				emitStatus(msg.err.Error(), true),
				t.Refresh(),
			)
		}
		return t, emitStatus(msg.err.Error(), true)
	}
	t.section = sectionPaired
	return t, tea.Batch(
		emitMutated("pair"),
		emitStatus(fmt.Sprintf("paired %s", msg.alias), false),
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
		return t, tea.Batch(cmds...)
	}

	prevAdapterName := ""
	if a, ok := t.currentAdapter(); ok {
		prevAdapterName = a.Name
	}
	t.adapters = msg.adapters
	if len(t.adapters) == 0 {
		t.selectedAdapter = 0
		if t.mode == modeAdvanced {
			t.mode = modeNormal
		}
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

	if !t.isScanning() && t.section == sectionDiscovered {
		t.section = sectionPaired
	}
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
	t.paired, t.discovered = splitAndSortDevices(all, t.favorites)
	t.pairedIdx = clampIndex(t.pairedIdx, len(t.paired))
	t.discoveredIdx = clampIndex(t.discoveredIdx, len(t.discovered))
}

func (t *Tab) toggleFavorite(d domain.BluetoothDevice) tea.Cmd {
	key := strings.ToUpper(strings.TrimSpace(d.Address))
	var status string
	if _, ok := t.favorites[key]; ok {
		delete(t.favorites, key)
		status = fmt.Sprintf("unfavorited %s", displayAlias(d))
	} else {
		t.favorites[key] = struct{}{}
		status = fmt.Sprintf("favorited %s", displayAlias(d))
	}
	t.rebuildDeviceLists()
	for i, pd := range t.paired {
		if strings.EqualFold(pd.Address, key) {
			t.pairedIdx = i
			break
		}
	}
	if err := saveFavorites(t.opts.favoritesPath, t.favorites); err != nil {
		return emitStatus(fmt.Sprintf("failed to save favorites: %v", err), true)
	}
	return emitStatus(status, false)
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

func (t *Tab) visibleSections() []int {
	if t.isScanning() {
		return []int{sectionPaired, sectionDiscovered}
	}
	return []int{sectionPaired}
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
	action       string
	status       string
	err          error
	startSpinner bool
}

type pairDoneMsg struct {
	alias  string
	paired bool
	err    error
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

func (t *Tab) toggleConnectCmd(adapter string, d domain.BluetoothDevice) tea.Cmd {
	mgr := t.manager
	alias := displayAlias(d)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if d.Connected {
			if err := mgr.DisconnectDevice(ctx, adapter, d.Address); err != nil {
				return actionDoneMsg{err: err}
			}
			return actionDoneMsg{action: "disconnect", status: "disconnected " + alias}
		}
		if err := mgr.ConnectDevice(ctx, adapter, d.Address); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "connect", status: "connected " + alias}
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

func (t *Tab) removeDeviceCmd(adapter, address, alias string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.RemoveDevice(ctx, adapter, address); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "unpair", status: "unpaired " + alias}
	}
}

func (t *Tab) pairDeviceCmd(adapter string, d domain.BluetoothDevice) tea.Cmd {
	mgr := t.manager
	alias := displayAlias(d)
	addr := d.Address
	return func() tea.Msg {
		pairCtx, pairCancel := context.WithTimeout(context.Background(), pairTimeout)
		err := mgr.PairDevice(pairCtx, adapter, addr)
		pairCancel()
		if err != nil {
			return pairDoneMsg{alias: alias, err: err}
		}

		trustCtx, trustCancel := context.WithTimeout(context.Background(), actionTimeout)
		err = mgr.SetDeviceTrusted(trustCtx, adapter, addr, true)
		trustCancel()
		if err != nil {
			return pairDoneMsg{alias: alias, paired: true, err: err}
		}

		connCtx, connCancel := context.WithTimeout(context.Background(), actionTimeout)
		err = mgr.ConnectDevice(connCtx, adapter, addr)
		connCancel()
		if err != nil {
			return pairDoneMsg{alias: alias, paired: true, err: err}
		}
		return pairDoneMsg{alias: alias, paired: true}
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
		state := "off"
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
		state := "off"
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
		state := "off"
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

func emitStatus(text string, isErr bool) tea.Cmd {
	return func() tea.Msg {
		return tui.StatusMsg{Text: text, IsErr: isErr}
	}
}
