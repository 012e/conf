package wifi

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
)

const (
	sectionKnown    = 0
	sectionNew      = 1
	sectionAdvanced = 2
	sectionAP       = 3
	sectionAPClients = 4
	// Child advanced subsections use IDs starting here.
	sectionAdvancedDevice = 5

	defaultRefreshInterval = time.Second
	watchedRefreshInterval = 5 * time.Second
	defaultSpinnerInterval = 250 * time.Millisecond

	keyLeft      = "left"
	keyRight     = "right"
	keyDown      = "down"
	keyEnter     = "enter"
	keyEsc       = "esc"
	keyTab       = "tab"
	keyShiftTab  = "shift+tab"
	keySpace     = "space"
	keyBackspace = "backspace"
	keyCtrlS     = "ctrl+s"
	keyCtrlT     = "ctrl+t"
	actionTimeout          = 20 * time.Second
	connectTimeout         = 60 * time.Second

	actionScan          = "scan"
	actionAPScan        = "ap-scan"
	actionConnect       = "connect"
	actionConnectHidden = "connect-hidden"
)

type tabMode int

const (
	modeNormal tabMode = iota
	modeAdapterInfo
	modeSwitchMode
	modeConnectHidden
	modeShareNetwork
	modeStartAP
	modeEnterpriseConfig
	modeAuthPassphrase
	modeAuthPrivateKeyPassphrase
	modeAuthUserPassword
	modeAuthUsernameAndPassword
)

type tabOptions struct {
	rfkillDir       string
	refreshInterval time.Duration
	spinnerInterval time.Duration
	statFn          func(string) (os.FileInfo, error)
}

type clickTarget struct {
	y       int
	section int
	index   int
}

type advancedSection struct {
	id            int
	title         string
	visible       func() bool
	shortHelp     func() string
	handleKey     func(tea.KeyPressMsg) (tui.Tab, tea.Cmd)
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

// Tab is the Bubble Tea tab for managing Wi-Fi devices, station networks,
// access points, QR sharing, WPA Enterprise profiles, and iwd agent prompts.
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
	loading        bool
	unavailable    bool
	err            error
	rfkill         domain.WifiRFKillState
	backend        domain.Wifi
	manager        domain.WifiManager
	status         domain.WifiStatus
	devices        []domain.WifiDevice
	selectedDevice int
	initialLoaded  bool

	// Navigation and view toggles.
	knownIdx         int
	newIdx           int
	apClientIdx      int
	showAllKnown     bool
	showHidden       bool
	showAdvanced     bool
	advancedSections []advancedSection

	// Refresh and spinner state.
	refreshInFlight   bool
	refreshQueued     bool
	refreshTickActive bool
	scanPending       bool
	connectingPath    string
	connectingName    string
	spinnerIdx        int
	spinnerActive     bool

	// Watcher state.
	watcherStarted bool
	watchCancel    func()
	watchCh        <-chan domain.WifiEvent

	// Agent state.
	agentStarted bool
	agentCancel  func()
	agentReqCh   <-chan domain.WifiAuthRequest

	// Modal state.
	switchSelectedMode domain.WifiMode
	hiddenSSID         string
	hiddenErr          string

	shareSSID       string
	sharePassphrase string
	shareQRLines    []string
	shareErr        string

	apStartSSID  string
	apStartPSK   string
	apStartFocus int // 0 = SSID, 1 = Passphrase
	apShowPSK    bool
	apStartErr   string

	eapForm *enterpriseForm

	authReq            *domain.WifiAuthRequest
	authInput          string
	authUsername       string
	authShowSecret     bool
	authFocus          int // 0 = username, 1 = password, 2 = submit (for user+pass modal)
	authErr            string
	pendingConnectPath string
	pendingConnectName string

	// Rendered click targets for mouse hit-testing.
	clickTargets []clickTarget

	// Lifecycle.
	closeOnce sync.Once
	closed    bool
}

// New constructs a Wi-Fi tab wired to env and palette.
func New(env *cli.Env, p term.Palette) tui.Tab {
	return newTabWithOptions(env, p, tabOptions{})
}

func newTabWithOptions(env *cli.Env, p term.Palette, opts tabOptions) *Tab {
	if p.IsZero() {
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
	if opts.statFn == nil {
		opts.statFn = os.Stat
	}

	t := &Tab{
		env:     env,
		palette: p,
		opts:    opts,
		section: sectionKnown,
		rfkill:  readRFKillState(opts.rfkillDir),
	}
	t.advancedSections = []advancedSection{t.newDeviceAdvancedSection()}
	return t
}

func (t *Tab) newDeviceAdvancedSection() advancedSection {
	return advancedSection{
		id:        sectionAdvancedDevice,
		title:     "Devices",
		visible:   func() bool { return len(t.devices) > 0 },
		shortHelp: func() string { return "j/k device  o power  i info  s scan  ctrl+r mode" },
		handleKey: t.handleDeviceKey,
		moveSelection: func(delta int) {
			if len(t.devices) > 0 {
				t.selectedDevice = wrapIndex(t.selectedDevice+delta, len(t.devices))
				t.knownIdx = 0
				t.newIdx = 0
				t.apClientIdx = 0
			}
		},
		onClick: func(index int) {
			if index >= 0 && index < len(t.devices) {
				t.selectedDevice = index
				t.knownIdx = 0
				t.newIdx = 0
				t.apClientIdx = 0
			}
		},
		selectedIndex: func() int { return t.selectedDevice },
		render:        t.renderDeviceSubsection,
	}
}

// ID implements tui.Tab.
func (t *Tab) ID() string { return "wifi" }

// Title implements tui.Tab.
func (t *Tab) Title() string { return "Wi-Fi" }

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

// Close implements tui.CloserTab. It is idempotent and releases pending auth
// replies, agent registration, and backend resources.
func (t *Tab) Close() error {
	var closeErr error
	t.closeOnce.Do(func() {
		t.closed = true
		if t.authReq != nil {
			replyAuth(t.authReq, domain.WifiAuthResponse{Canceled: true})
			t.authReq = nil
		}
		if t.agentCancel != nil {
			t.agentCancel()
			t.agentCancel = nil
		}
		if t.watchCancel != nil {
			t.watchCancel()
			t.watchCancel = nil
		}
		if closer, ok := t.backend.(domain.WifiCloser); ok {
			closeErr = closer.Close()
		}
	})
	return closeErr
}

// ShortHelp implements tui.Tab.
func (t *Tab) ShortHelp() string {
	switch t.mode {
	case modeAdapterInfo:
		return "enter/esc close"
	case modeSwitchMode:
		return "j/k select  enter apply  esc cancel"
	case modeConnectHidden:
		return "type ssid  enter connect  esc cancel"
	case modeShareNetwork:
		return "enter/esc/q close"
	case modeStartAP:
		return "tab field  ctrl+t show  enter start  esc cancel"
	case modeEnterpriseConfig:
		return "tab field  h/l method  ctrl+t show  enter apply  esc cancel"
	case modeAuthPassphrase, modeAuthPrivateKeyPassphrase, modeAuthUserPassword:
		return "tab show/hide  enter submit  esc cancel"
	case modeAuthUsernameAndPassword:
		return "tab field  ctrl+t show  enter submit  esc cancel"
	}

	if t.manager == nil && t.backend != nil {
		return "o toggle power  R refresh"
	}

	switch t.section {
	case sectionKnown:
		return "tab section  j/k select  enter dis/connect  a all  t auto  d forget  p share  s scan  ctrl+r mode"
	case sectionNew:
		return "tab section  j/k select  enter connect  a hidden  n hidden ssid  s scan  ctrl+r mode"
	case sectionAP:
		return "tab section  n start ap  x stop ap  s scan  ctrl+r mode"
	case sectionAPClients:
		return "tab section  j/k scroll  ctrl+r mode"
	case sectionAdvanced:
		d, ok := t.currentDevice()
		action := "enter expand"
		if t.showAdvanced {
			action = "enter collapse"
		}
		if ok && !d.Powered {
			return "tab section  o power  " + action
		}
		return "tab section  " + action + "  ctrl+r mode"
	default:
		if t.showAdvanced {
			if sub, ok := t.findAdvancedSection(t.section); ok && sub.shortHelp != nil {
				if h := sub.shortHelp(); h != "" {
					return "tab section  " + h
				}
			}
		}
		return "tab section  R refresh"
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
	t.loading = t.backend == nil && len(t.devices) == 0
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

	case wifiEventMsg:
		return t.handleWifiEvent(msg)

	case spinnerTickMsg:
		t.spinnerActive = false
		if t.closed || !t.isBusy() {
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

	case shareLoadedMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		t.shareSSID = msg.ssid
		t.sharePassphrase = msg.passphrase
		t.shareQRLines = msg.qrLines
		t.shareErr = msg.qrErr
		t.mode = modeShareNetwork
		return t, nil

	case enterpriseSavedMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		t.eapForm = nil
		t.mode = modeNormal
		cmds := []tea.Cmd{
			emitMutated(domain.DomainWifi, "enterprise-config"),
			tui.NotifySuccess("configured "+msg.ssid),
			t.Refresh(),
		}
		if netPath, ok := t.findNetworkPathByName(msg.ssid); ok && t.manager != nil {
			cmds = append(cmds, t.beginConnect(netPath, msg.ssid, t.connectNetworkCmd(netPath, msg.ssid)))
		}
		return t, tea.Batch(cmds...)

	case degradedPowerMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		t.status = msg.status
		state := "off"
		if msg.status.Powered {
			state = "on"
		}
		return t, tea.Batch(
			emitMutated(domain.DomainWifi, "power"),
			tui.NotifySuccess("wifi power "+state),
			t.Refresh(),
		)

	case tea.MouseMsg:
		return t.handleMouse(msg)

	case tea.KeyPressMsg:
		return t.handleKey(msg)
	}

	return t, nil
}

func (t *Tab) handleKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	if t.mode != modeNormal {
		if msg.String() == "ctrl+c" {
			if t.authReq != nil {
				replyAuth(t.authReq, domain.WifiAuthResponse{Canceled: true})
				t.clearAuthModal()
			}
			return t, tea.Quit
		}
		return t.handleModalKey(msg)
	}

	// Degraded fallback when backend only implements domain.Wifi.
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
	case "ctrl+r":
		d, ok := t.currentDevice()
		if !ok || !d.Powered {
			return t, nil
		}
		if d.Mode == domain.WifiModeStation {
			t.switchSelectedMode = domain.WifiModeAP
		} else {
			t.switchSelectedMode = domain.WifiModeStation
		}
		t.mode = modeSwitchMode
		return t, nil
	case "o":
		d, ok := t.currentDevice()
		if ok && !d.Powered && t.manager != nil {
			return t, t.setDevicePowerCmd(d.Path, true)
		}
	case "s":
		d, ok := t.currentDevice()
		if !ok {
			return t, nil
		}
		return t, t.scanCmdForDevice(d)
	}

	switch t.section {
	case sectionKnown:
		return t.handleKnownKey(msg)
	case sectionNew:
		return t.handleNewKey(msg)
	case sectionAP:
		return t.handleAPKey(msg)
	case sectionAPClients:
		return t.handleAPClientsKey(msg)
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

func (t *Tab) handleAdvancedKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyEnter, keySpace:
		if t.hasAdvancedSections() {
			t.showAdvanced = !t.showAdvanced
			t.clampSection()
		}
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleModalKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch t.mode {
	case modeAdapterInfo:
		if msg.Code == tea.KeyEsc || msg.Code == tea.KeyEnter {
			t.mode = modeNormal
		}
		return t, nil

	case modeSwitchMode:
		switch msg.String() {
		case keyEsc:
			t.mode = modeNormal
		case "j", keyDown, "k", "up", keyTab, keyShiftTab:
			if t.switchSelectedMode == domain.WifiModeStation {
				t.switchSelectedMode = domain.WifiModeAP
			} else {
				t.switchSelectedMode = domain.WifiModeStation
			}
		case keyEnter:
			d, ok := t.currentDevice()
			target := t.switchSelectedMode
			t.mode = modeNormal
			if !ok || t.manager == nil {
				return t, nil
			}
			if d.Mode == target {
				return t, tui.NotifyInfo("already in "+string(target)+" mode")
			}
			return t, t.setDeviceModeCmd(d.Path, target)
		}
		return t, nil

	case modeConnectHidden:
		switch msg.String() {
		case keyEsc:
			t.mode = modeNormal
			t.hiddenSSID = ""
			t.hiddenErr = ""
		case keyBackspace:
			runes := []rune(t.hiddenSSID)
			if len(runes) > 0 {
				t.hiddenSSID = string(runes[:len(runes)-1])
				t.hiddenErr = ""
			}
		case keyEnter:
			ssid := strings.TrimSpace(t.hiddenSSID)
			if ssid == "" {
				t.hiddenErr = "SSID cannot be empty"
				return t, nil
			}
			d, ok := t.currentDevice()
			t.mode = modeNormal
			t.hiddenSSID = ""
			t.hiddenErr = ""
			if !ok || t.manager == nil {
				return t, nil
			}
			return t, t.beginConnect("", ssid, t.connectHiddenCmd(d.Path, ssid))
		case keySpace:
			t.hiddenSSID += " "
			t.hiddenErr = ""
		default:
			if msg.Text != "" {
				for _, r := range msg.Text {
					if unicode.IsPrint(r) {
						t.hiddenSSID += string(r)
					}
				}
				t.hiddenErr = ""
			}
		}
		return t, nil

	case modeShareNetwork:
		switch msg.String() {
		case keyEsc, keyEnter, "q":
			t.mode = modeNormal
			t.shareSSID = ""
			t.sharePassphrase = ""
			t.shareQRLines = nil
			t.shareErr = ""
		}
		return t, nil

	case modeStartAP:
		switch msg.String() {
		case keyEsc:
			t.mode = modeNormal
			t.apStartSSID = ""
			t.apStartPSK = ""
			t.apStartErr = ""
		case keyTab, keyShiftTab:
			t.apStartFocus = (t.apStartFocus + 1) % 2
		case keyCtrlT, keyCtrlS:
			t.apShowPSK = !t.apShowPSK
		case keyBackspace:
			if t.apStartFocus == 0 {
				runes := []rune(t.apStartSSID)
				if len(runes) > 0 {
					t.apStartSSID = string(runes[:len(runes)-1])
				}
			} else {
				runes := []rune(t.apStartPSK)
				if len(runes) > 0 {
					t.apStartPSK = string(runes[:len(runes)-1])
				}
			}
			t.apStartErr = ""
		case keyEnter:
			ssid := strings.TrimSpace(t.apStartSSID)
			if ssid == "" {
				t.apStartErr = "SSID cannot be empty"
				return t, nil
			}
			psk := t.apStartPSK
			d, ok := t.currentDevice()
			t.mode = modeNormal
			t.apStartSSID = ""
			t.apStartPSK = ""
			t.apStartErr = ""
			if !ok || t.manager == nil {
				return t, nil
			}
			return t, t.startAPCmd(d.Path, ssid, psk)
		case keySpace:
			if t.apStartFocus == 0 {
				t.apStartSSID += " "
			} else {
				t.apStartPSK += " "
			}
			t.apStartErr = ""
		default:
			if msg.Text != "" {
				for _, r := range msg.Text {
					if unicode.IsPrint(r) {
						if t.apStartFocus == 0 {
							t.apStartSSID += string(r)
						} else {
							t.apStartPSK += string(r)
						}
					}
				}
				t.apStartErr = ""
			}
		}
		return t, nil

	case modeEnterpriseConfig:
		if t.eapForm == nil {
			t.mode = modeNormal
			return t, nil
		}
		submit, cancel := t.eapForm.handleKey(msg)
		if cancel {
			t.eapForm = nil
			t.mode = modeNormal
			return t, nil
		}
		if submit {
			profile := t.eapForm.toProfile()
			return t, t.saveEnterpriseProfileCmd(profile)
		}
		return t, nil

	case modeAuthPassphrase, modeAuthPrivateKeyPassphrase, modeAuthUserPassword:
		return t.handleSingleSecretAuthKey(msg)

	case modeAuthUsernameAndPassword:
		return t.handleUserPassAuthKey(msg)
	}
	return t, nil
}

func (t *Tab) handleSingleSecretAuthKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyEsc:
		replyAuth(t.authReq, domain.WifiAuthResponse{Canceled: true})
		t.clearAuthModal()
	case keyTab, keyShiftTab:
		t.authShowSecret = !t.authShowSecret
	case keyBackspace:
		runes := []rune(t.authInput)
		if len(runes) > 0 {
			t.authInput = string(runes[:len(runes)-1])
			t.authErr = ""
		}
	case keyEnter:
		if t.pendingConnectPath != "" && t.mode == modeAuthPassphrase {
			netPath := t.pendingConnectPath
			netName := t.pendingConnectName
			psk := t.authInput
			t.clearAuthModal()
			return t, t.beginConnect(netPath, netName, t.connectNetworkWithPassphraseCmd(netPath, netName, psk))
		}
		resp := domain.WifiAuthResponse{Submitted: true}
		if t.mode == modeAuthUserPassword {
			resp.Password = t.authInput
		} else {
			resp.Passphrase = t.authInput
		}
		replyAuth(t.authReq, resp)
		t.clearAuthModal()
	case keySpace:
		t.authInput += " "
		t.authErr = ""
	default:
		if msg.Text != "" {
			for _, r := range msg.Text {
				if unicode.IsPrint(r) {
					t.authInput += string(r)
				}
			}
			t.authErr = ""
		}
	}
	return t, nil
}

func (t *Tab) handleUserPassAuthKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyEsc:
		replyAuth(t.authReq, domain.WifiAuthResponse{Canceled: true})
		t.clearAuthModal()
	case keyTab:
		t.authFocus = (t.authFocus + 1) % 3
	case keyShiftTab:
		t.authFocus = (t.authFocus + 2) % 3
	case keyCtrlT, keyCtrlS:
		t.authShowSecret = !t.authShowSecret
	case keyBackspace:
		switch t.authFocus {
		case 0:
			runes := []rune(t.authUsername)
			if len(runes) > 0 {
				t.authUsername = string(runes[:len(runes)-1])
			}
		case 1:
			runes := []rune(t.authInput)
			if len(runes) > 0 {
				t.authInput = string(runes[:len(runes)-1])
			}
		}
	case keyEnter:
		if t.authFocus == 0 {
			t.authFocus = 1
			return t, nil
		}
		replyAuth(t.authReq, domain.WifiAuthResponse{
			Submitted: true,
			Username:  t.authUsername,
			Password:  t.authInput,
		})
		t.clearAuthModal()
	case keySpace:
		switch t.authFocus {
		case 0:
			t.authUsername += " "
		case 1:
			t.authInput += " "
		}
	default:
		if msg.Text != "" {
			for _, r := range msg.Text {
				if unicode.IsPrint(r) {
					switch t.authFocus {
					case 0:
						t.authUsername += string(r)
					case 1:
						t.authInput += string(r)
					}
				}
			}
		}
	}
	return t, nil
}

func (t *Tab) handleKnownKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	d, ok := t.currentDevice()
	if !ok || d.Station == nil {
		return t, nil
	}
	st := d.Station
	total := t.knownRowCount(st)

	switch msg.String() {
	case "j", keyDown:
		t.knownIdx = wrapIndex(t.knownIdx+1, total)
	case "k", "up":
		t.knownIdx = wrapIndex(t.knownIdx-1, total)
	case "a":
		t.showAllKnown = !t.showAllKnown
		t.knownIdx = clampIndex(t.knownIdx, t.knownRowCount(st))
	case keyEnter, keySpace:
		if total == 0 || t.manager == nil {
			return t, nil
		}
		if t.knownIdx >= len(st.KnownNetworks) {
			return t, tui.NotifyError("network is not in range")
		}
		netObj := st.KnownNetworks[t.knownIdx]
		if st.ConnectedNetworkName != "" && st.ConnectedNetworkName == netObj.Name {
			return t, t.disconnectStationCmd(d.Path, netObj.Name)
		}
		if st.ConnectedNetworkPath != "" {
			return t, t.beginConnect(netObj.Path, netObj.Name, t.switchNetworkCmd(d.Path, netObj.Path, netObj.Name))
		}
		return t, t.beginConnect(netObj.Path, netObj.Name, t.connectNetworkCmd(netObj.Path, netObj.Name))
	case "d":
		if total == 0 || t.manager == nil {
			return t, nil
		}
		if t.knownIdx < len(st.KnownNetworks) {
			netObj := st.KnownNetworks[t.knownIdx]
			if netObj.Known != nil {
				return t, t.forgetKnownCmd(netObj.Known.Path, netObj.Name)
			}
			return t, nil
		}
		uIdx := t.knownIdx - len(st.KnownNetworks)
		if uIdx >= 0 && uIdx < len(st.UnavailableKnownNetworks) {
			kn := st.UnavailableKnownNetworks[uIdx]
			return t, t.forgetKnownCmd(kn.Path, kn.Name)
		}
	case "t":
		if total == 0 || t.manager == nil {
			return t, nil
		}
		if t.knownIdx >= len(st.KnownNetworks) {
			return t, tui.NotifyError("network is not in range")
		}
		netObj := st.KnownNetworks[t.knownIdx]
		if netObj.Known != nil {
			return t, t.toggleAutoConnectCmd(netObj.Known.Path, netObj.Name, !netObj.Known.AutoConnect)
		}
	case "p":
		if total == 0 || t.manager == nil {
			return t, nil
		}
		var name string
		var netType domain.WifiNetworkType
		if t.knownIdx < len(st.KnownNetworks) {
			netObj := st.KnownNetworks[t.knownIdx]
			name = netObj.Name
			netType = netObj.Type
		} else {
			uIdx := t.knownIdx - len(st.KnownNetworks)
			if uIdx >= 0 && uIdx < len(st.UnavailableKnownNetworks) {
				kn := st.UnavailableKnownNetworks[uIdx]
				name = kn.Name
				netType = kn.Type
			}
		}
		if name == "" {
			return t, nil
		}
		if netType != domain.WifiNetworkPSK {
			return t, tui.NotifyError("only PSK networks can be shared")
		}
		return t, t.shareNetworkCmd(name)
	}
	return t, nil
}

func (t *Tab) handleNewKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	d, ok := t.currentDevice()
	if !ok || d.Station == nil {
		return t, nil
	}
	st := d.Station
	total := t.newRowCount(st)

	switch msg.String() {
	case "j", keyDown:
		t.newIdx = wrapIndex(t.newIdx+1, total)
	case "k", "up":
		t.newIdx = wrapIndex(t.newIdx-1, total)
	case "a":
		t.showHidden = !t.showHidden
		t.newIdx = clampIndex(t.newIdx, t.newRowCount(st))
	case "n":
		t.hiddenSSID = ""
		t.hiddenErr = ""
		t.mode = modeConnectHidden
	case keyEnter, keySpace:
		if total == 0 || t.manager == nil {
			return t, nil
		}
		if t.newIdx >= len(st.NewNetworks) {
			t.hiddenSSID = ""
			t.hiddenErr = ""
			t.mode = modeConnectHidden
			return t, nil
		}
		netObj := st.NewNetworks[t.newIdx]
		if netObj.Type == domain.WifiNetworkEAP {
			t.eapForm = newEnterpriseForm(netObj.Name, t.opts.statFn)
			t.mode = modeEnterpriseConfig
			return t, nil
		}
		if netObj.Type == domain.WifiNetworkPSK {
			if _, ok := t.manager.(domain.WifiPassphraseConnector); ok {
				t.pendingConnectPath = netObj.Path
				t.pendingConnectName = netObj.Name
				t.authReq = &domain.WifiAuthRequest{
					Kind:        domain.WifiAuthPassphrase,
					NetworkPath: netObj.Path,
					NetworkName: netObj.Name,
				}
				t.authInput = ""
				t.authUsername = ""
				t.authShowSecret = false
				t.authFocus = 0
				t.authErr = ""
				t.mode = modeAuthPassphrase
				return t, nil
			}
		}
		return t, t.beginConnect(netObj.Path, netObj.Name, t.connectNetworkCmd(netObj.Path, netObj.Name))
	}
	return t, nil
}

func (t *Tab) handleAPKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	d, ok := t.currentDevice()
	if !ok || d.AP == nil {
		return t, nil
	}
	switch msg.String() {
	case "n":
		t.apStartSSID = ""
		t.apStartPSK = ""
		t.apStartFocus = 0
		t.apShowPSK = false
		t.apStartErr = ""
		t.mode = modeStartAP
	case "x":
		if t.manager == nil {
			return t, nil
		}
		return t, t.stopAPCmd(d.Path)
	}
	return t, nil
}

func (t *Tab) handleAPClientsKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	d, ok := t.currentDevice()
	if !ok || d.AP == nil {
		return t, nil
	}
	switch msg.String() {
	case "j", keyDown:
		t.apClientIdx = wrapIndex(t.apClientIdx+1, len(d.AP.ConnectedDevices))
	case "k", "up":
		t.apClientIdx = wrapIndex(t.apClientIdx-1, len(d.AP.ConnectedDevices))
	}
	return t, nil
}

func (t *Tab) handleDeviceKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "j", keyDown:
		if len(t.devices) > 0 {
			t.selectedDevice = wrapIndex(t.selectedDevice+1, len(t.devices))
			t.knownIdx = 0
			t.newIdx = 0
			t.apClientIdx = 0
			t.clampSection()
		}
	case "k", "up":
		if len(t.devices) > 0 {
			t.selectedDevice = wrapIndex(t.selectedDevice-1, len(t.devices))
			t.knownIdx = 0
			t.newIdx = 0
			t.apClientIdx = 0
			t.clampSection()
		}
	case "o":
		d, ok := t.currentDevice()
		if !ok || t.manager == nil {
			return t, nil
		}
		return t, t.setDevicePowerCmd(d.Path, !d.Powered)
	case "i":
		if _, ok := t.currentDevice(); ok {
			t.mode = modeAdapterInfo
		}
	}
	return t, nil
}

func (t *Tab) clearAuthModal() {
	t.mode = modeNormal
	t.authReq = nil
	t.authInput = ""
	t.authUsername = ""
	t.authShowSecret = false
	t.authFocus = 0
	t.authErr = ""
	t.pendingConnectPath = ""
	t.pendingConnectName = ""
}

func (t *Tab) handleMouse(msg tea.MouseMsg) (tui.Tab, tea.Cmd) {
	if t.mode != modeNormal || t.manager == nil {
		return t, nil
	}
	switch m := msg.(type) {
	case tea.MouseWheelMsg:
		switch m.Button {
		case tea.MouseWheelUp:
			t.moveSelectionInFocusedSection(-1)
		case tea.MouseWheelDown:
			t.moveSelectionInFocusedSection(1)
		}
		return t, nil
	case tea.MouseClickMsg:
		if m.Button != tea.MouseLeft {
			return t, nil
		}
		relY := m.Y - t.contentOriginY
		for _, ct := range t.clickTargets {
			if ct.y != relY {
				continue
			}
			t.section = ct.section
			d, ok := t.currentDevice()
			if !ok {
				return t, nil
			}
			switch ct.section {
			case sectionKnown:
				if d.Station != nil && ct.index >= 0 && ct.index < t.knownRowCount(d.Station) {
					t.knownIdx = ct.index
				}
			case sectionNew:
				if d.Station != nil && ct.index >= 0 && ct.index < t.newRowCount(d.Station) {
					t.newIdx = ct.index
				}
			case sectionAPClients:
				if d.AP != nil && ct.index >= 0 && ct.index < len(d.AP.ConnectedDevices) {
					t.apClientIdx = ct.index
				}
			case sectionAdvanced:
				if ct.index == -1 && t.hasAdvancedSections() {
					t.showAdvanced = !t.showAdvanced
					t.clampSection()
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
	d, ok := t.currentDevice()
	if !ok {
		return
	}
	switch t.section {
	case sectionKnown:
		if d.Station != nil {
			t.knownIdx = wrapIndex(t.knownIdx+delta, t.knownRowCount(d.Station))
		}
	case sectionNew:
		if d.Station != nil {
			t.newIdx = wrapIndex(t.newIdx+delta, t.newRowCount(d.Station))
		}
	case sectionAPClients:
		if d.AP != nil {
			t.apClientIdx = wrapIndex(t.apClientIdx+delta, len(d.AP.ConnectedDevices))
		}
	case sectionAdvanced:
		// No rows to scroll on the collapsed/expanded Advanced header.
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
	t.authInput = ""
	t.authUsername = req.Username
	t.authShowSecret = false
	t.authFocus = 0
	t.authErr = ""

	switch req.Kind {
	case domain.WifiAuthPassphrase:
		t.mode = modeAuthPassphrase
	case domain.WifiAuthPrivateKeyPassphrase:
		t.mode = modeAuthPrivateKeyPassphrase
	case domain.WifiAuthUserPassword:
		t.mode = modeAuthUserPassword
	case domain.WifiAuthUserNameAndPassword:
		t.mode = modeAuthUsernameAndPassword
	default:
		replyAuth(&req, domain.WifiAuthResponse{Canceled: true})
		t.clearAuthModal()
	}

	if t.agentReqCh != nil && !t.closed {
		return t, waitAuthRequestCmd(t.agentReqCh)
	}
	return t, nil
}

func (t *Tab) handleWifiEvent(msg wifiEventMsg) (tui.Tab, tea.Cmd) {
	if msg.closed {
		t.watchCh = nil
		return t, nil
	}

	var cmds []tea.Cmd
	switch msg.ev.Kind {
	case domain.WifiEventScanStarted:
		t.scanPending = true
		if t.opts.spinnerInterval > 0 && !t.spinnerActive && !t.closed {
			t.spinnerActive = true
			cmds = append(cmds, t.scheduleSpinnerTickCmd())
		}
	case domain.WifiEventScanFinished:
		t.scanPending = false
		cmds = append(cmds, t.requestRefresh())
	default:
		cmds = append(cmds, t.requestRefresh())
	}

	if t.watchCh != nil && !t.closed {
		cmds = append(cmds, waitWifiEventCmd(t.watchCh))
	}
	return t, tea.Batch(cmds...)
}

func (t *Tab) requestRefresh() tea.Cmd {
	if t.refreshInFlight {
		t.refreshQueued = true
		return nil
	}
	return t.Refresh()
}

func (t *Tab) handleActionDone(msg actionDoneMsg) (tui.Tab, tea.Cmd) {
	if msg.action == actionConnect || msg.action == actionConnectHidden {
		t.connectingPath = ""
		t.connectingName = ""
	}
	if msg.err != nil {
		if msg.action == actionScan || msg.action == actionAPScan {
			t.scanPending = false
		}
		if msg.action == actionConnect || msg.action == actionConnectHidden {
			return t, tea.Batch(tui.NotifyError(msg.err.Error()), t.requestRefresh())
		}
		return t, tui.NotifyError(msg.err.Error())
	}
	cmds := []tea.Cmd{
		emitMutated(domain.DomainWifi, msg.action),
		tui.NotifySuccess(msg.status),
		t.requestRefresh(),
	}
	if msg.startSpinner && t.opts.spinnerInterval > 0 && !t.spinnerActive {
		t.spinnerActive = true
		cmds = append(cmds, t.scheduleSpinnerTickCmd())
	}
	return t, tea.Batch(cmds...)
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
	if msg.watchStarted {
		t.watcherStarted = true
		t.watchCancel = msg.watchCancel
		t.watchCh = msg.watchCh
		if t.watchCh != nil && !t.closed {
			cmds = append(cmds, waitWifiEventCmd(t.watchCh))
		}
	}

	if msg.unavailable {
		t.backend = nil
		t.manager = nil
		t.devices = nil
		t.showAdvanced = false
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
		t.devices = nil
		t.showAdvanced = false
		return t, tea.Batch(cmds...)
	}

	prevDevicePath := ""
	prevDeviceMode := domain.WifiMode("")
	prevDevicePowered := false
	prevKnownKey := ""
	prevNewKey := ""
	if prevDev, ok := t.currentDevice(); ok {
		prevDevicePath = prevDev.Path
		prevDeviceMode = prevDev.Mode
		prevDevicePowered = prevDev.Powered
		if prevDev.Station != nil {
			prevKnownKey = t.selectedKnownKey(prevDev.Station)
			prevNewKey = t.selectedNewKey(prevDev.Station)
		}
	}

	t.devices = msg.devices
	if len(t.devices) == 0 {
		t.selectedDevice = 0
		t.knownIdx = 0
		t.newIdx = 0
		t.apClientIdx = 0
		t.showAdvanced = false
		return t, tea.Batch(cmds...)
	}

	foundDev := -1
	if prevDevicePath != "" {
		for i, d := range t.devices {
			if d.Path == prevDevicePath {
				foundDev = i
				break
			}
		}
	}
	if foundDev >= 0 {
		t.selectedDevice = foundDev
	} else {
		t.selectedDevice = clampIndex(t.selectedDevice, len(t.devices))
	}

	curDev := t.devices[t.selectedDevice]
	if curDev.Station != nil {
		if idx := t.findKnownIndexByKey(curDev.Station, prevKnownKey); idx >= 0 {
			t.knownIdx = idx
		} else {
			t.knownIdx = clampIndex(t.knownIdx, t.knownRowCount(curDev.Station))
		}
		if idx := t.findNewIndexByKey(curDev.Station, prevNewKey); idx >= 0 {
			t.newIdx = idx
		} else {
			t.newIdx = clampIndex(t.newIdx, t.newRowCount(curDev.Station))
		}
	}
	if curDev.AP != nil {
		t.apClientIdx = clampIndex(t.apClientIdx, len(curDev.AP.ConnectedDevices))
	}

	wasInitialLoad := !t.initialLoaded
	transitioned := prevDevicePath == curDev.Path && (prevDeviceMode != curDev.Mode || prevDevicePowered != curDev.Powered)
	if wasInitialLoad || transitioned {
		t.initialLoaded = true
		switch {
		case !curDev.Powered:
			t.section = sectionAdvanced
		case curDev.Mode == domain.WifiModeAP:
			t.section = sectionAP
		default:
			t.section = sectionKnown
		}
		if wasInitialLoad && !t.isScanning() {
			if cmd := t.scanCmdForDevice(curDev); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	} else {
		t.clampSection()
	}

	if t.backendScanning() {
		t.scanPending = false
	}

	if t.isScanning() && t.opts.spinnerInterval > 0 && !t.spinnerActive && !t.closed {
		t.spinnerActive = true
		cmds = append(cmds, t.scheduleSpinnerTickCmd())
	}

	if t.refreshQueued && !t.closed {
		t.refreshQueued = false
		if cmd := t.Refresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return t, tea.Batch(cmds...)
}

func (t *Tab) currentDevice() (domain.WifiDevice, bool) {
	if len(t.devices) == 0 || t.selectedDevice < 0 || t.selectedDevice >= len(t.devices) {
		return domain.WifiDevice{}, false
	}
	return t.devices[t.selectedDevice], true
}

func (t *Tab) isScanning() bool {
	return t.scanPending || t.backendScanning()
}

func (t *Tab) isConnecting() bool {
	return t.connectingPath != "" || t.connectingName != ""
}

func (t *Tab) isBusy() bool {
	return t.isScanning() || t.isConnecting()
}

func (t *Tab) isConnectingNetwork(n domain.WifiNetwork) bool {
	if t.connectingPath != "" && n.Path == t.connectingPath {
		return true
	}
	if t.connectingName != "" && n.Name == t.connectingName {
		return true
	}
	return false
}

func (t *Tab) beginConnect(netPath, name string, cmd tea.Cmd) tea.Cmd {
	t.connectingPath = netPath
	t.connectingName = name
	cmds := []tea.Cmd{
		tui.NotifyInfo("connecting to " + name + "…"),
		cmd,
	}
	if t.opts.spinnerInterval > 0 && !t.spinnerActive && !t.closed {
		t.spinnerActive = true
		cmds = append(cmds, t.scheduleSpinnerTickCmd())
	}
	return tea.Batch(cmds...)
}

func (t *Tab) backendScanning() bool {
	d, ok := t.currentDevice()
	if !ok || !d.Powered {
		return false
	}
	if d.Station != nil && d.Station.Scanning {
		return true
	}
	if d.AP != nil && d.AP.Scanning != nil && *d.AP.Scanning {
		return true
	}
	return false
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

func (t *Tab) visibleSections() []int {
	d, ok := t.currentDevice()
	var secs []int
	if ok && d.Powered {
		if d.Mode == domain.WifiModeAP {
			secs = append(secs, sectionAP)
			if d.AP != nil && len(d.AP.ConnectedDevices) > 0 {
				secs = append(secs, sectionAPClients)
			}
		} else {
			secs = append(secs, sectionKnown, sectionNew)
		}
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

func (t *Tab) clampSection() {
	secs := t.visibleSections()
	if len(secs) == 0 {
		t.section = sectionKnown
		return
	}
	if slices.Contains(secs, t.section) {
		return
	}
	if t.isAdvancedSubsection(t.section) && t.hasAdvancedSections() {
		t.section = sectionAdvanced
		return
	}
	t.section = secs[0]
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
	t.section = secs[wrapIndex(pos+delta, len(secs))]
}

func (t *Tab) knownRowCount(st *domain.WifiStation) int {
	if st == nil {
		return 0
	}
	n := len(st.KnownNetworks)
	if t.showAllKnown {
		n += len(st.UnavailableKnownNetworks)
	}
	return n
}

func (t *Tab) newRowCount(st *domain.WifiStation) int {
	if st == nil {
		return 0
	}
	n := len(st.NewNetworks)
	if t.showHidden {
		n += len(st.HiddenNetworks)
	}
	return n
}

func (t *Tab) selectedKnownKey(st *domain.WifiStation) string {
	if st == nil || t.knownIdx < 0 {
		return ""
	}
	if t.knownIdx < len(st.KnownNetworks) {
		return st.KnownNetworks[t.knownIdx].Path
	}
	uIdx := t.knownIdx - len(st.KnownNetworks)
	if t.showAllKnown && uIdx < len(st.UnavailableKnownNetworks) {
		return st.UnavailableKnownNetworks[uIdx].Path
	}
	return ""
}

func (t *Tab) findKnownIndexByKey(st *domain.WifiStation, key string) int {
	if st == nil || key == "" {
		return -1
	}
	for i, n := range st.KnownNetworks {
		if n.Path == key {
			return i
		}
	}
	if t.showAllKnown {
		for i, kn := range st.UnavailableKnownNetworks {
			if kn.Path == key {
				return len(st.KnownNetworks) + i
			}
		}
	}
	return -1
}

func (t *Tab) selectedNewKey(st *domain.WifiStation) string {
	if st == nil || t.newIdx < 0 {
		return ""
	}
	if t.newIdx < len(st.NewNetworks) {
		return st.NewNetworks[t.newIdx].Path
	}
	hIdx := t.newIdx - len(st.NewNetworks)
	if t.showHidden && hIdx < len(st.HiddenNetworks) {
		return "hidden:" + st.HiddenNetworks[hIdx].Address
	}
	return ""
}

func (t *Tab) findNewIndexByKey(st *domain.WifiStation, key string) int {
	if st == nil || key == "" {
		return -1
	}
	for i, n := range st.NewNetworks {
		if n.Path == key {
			return i
		}
	}
	if t.showHidden {
		for i, h := range st.HiddenNetworks {
			if "hidden:"+h.Address == key {
				return len(st.NewNetworks) + i
			}
		}
	}
	return -1
}

func (t *Tab) findNetworkPathByName(name string) (string, bool) {
	d, ok := t.currentDevice()
	if !ok || d.Station == nil {
		return "", false
	}
	for _, n := range d.Station.KnownNetworks {
		if n.Name == name {
			return n.Path, true
		}
	}
	for _, n := range d.Station.NewNetworks {
		if n.Name == name {
			return n.Path, true
		}
	}
	return "", false
}

// --- Messages & Commands ---

type loadedMsg struct {
	unavailable  bool
	err          error
	rfkill       domain.WifiRFKillState
	backend      domain.Wifi
	manager      domain.WifiManager
	status       domain.WifiStatus
	devices      []domain.WifiDevice
	agentStarted bool
	agentCancel  func()
	agentReqCh   <-chan domain.WifiAuthRequest
	watchStarted bool
	watchCancel  func()
	watchCh      <-chan domain.WifiEvent
}

type refreshTickMsg struct{}
type spinnerTickMsg struct{}

type wifiEventMsg struct {
	ev     domain.WifiEvent
	closed bool
}

type authRequestMsg struct {
	req    domain.WifiAuthRequest
	closed bool
}

type actionDoneMsg struct {
	action       string
	status       string
	err          error
	startSpinner bool
}

type shareLoadedMsg struct {
	ssid       string
	passphrase string
	qrLines    []string
	qrErr      string
	err        error
}

type enterpriseSavedMsg struct {
	ssid string
	err  error
}

type degradedPowerMsg struct {
	status domain.WifiStatus
	err    error
}

func (t *Tab) loadCmd() tea.Cmd {
	env := t.env
	rfkillDir := t.opts.rfkillDir
	existingBackend := t.backend
	existingManager := t.manager
	agentAlreadyStarted := t.agentStarted
	watchAlreadyStarted := t.watcherStarted

	return func() tea.Msg {
		msg := loadedMsg{rfkill: readRFKillState(rfkillDir)}
		if env == nil || env.Wifi == nil {
			msg.unavailable = true
			return msg
		}

		b := existingBackend
		mgr := existingManager
		if b == nil {
			detected, _, err := env.Wifi.Detect(overrideFor(env, domain.DomainWifi))
			if err != nil {
				msg.err = err
				return msg
			}
			b = detected
			if m, ok := detected.(domain.WifiManager); ok {
				mgr = m
			}
		}
		msg.backend = b
		msg.manager = mgr

		if !agentAlreadyStarted {
			if host, ok := b.(domain.WifiAgentHost); ok {
				reqCh, cancel, err := host.StartAgent(context.Background())
				if err == nil {
					msg.agentStarted = true
					msg.agentCancel = cancel
					msg.agentReqCh = reqCh
				}
			}
		}

		if !watchAlreadyStarted {
			if watcher, ok := b.(domain.WifiWatcher); ok {
				evCh, cancel, err := watcher.Watch(context.Background())
				if err == nil {
					msg.watchStarted = true
					msg.watchCancel = cancel
					msg.watchCh = evCh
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
		devices, err := mgr.ListDevices(ctx)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.devices = devices
		return msg
	}
}

func (t *Tab) scheduleRefreshTickCmd() tea.Cmd {
	d := t.opts.refreshInterval
	if t.watchCh != nil && !t.isScanning() && d < watchedRefreshInterval {
		d = watchedRefreshInterval
	}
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

func waitAuthRequestCmd(ch <-chan domain.WifiAuthRequest) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return authRequestMsg{closed: true}
		}
		return authRequestMsg{req: req}
	}
}

func waitWifiEventCmd(ch <-chan domain.WifiEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return wifiEventMsg{closed: true}
		}
		return wifiEventMsg{ev: ev}
	}
}

func (t *Tab) scanCmdForDevice(d domain.WifiDevice) tea.Cmd {
	if !d.Powered || t.manager == nil {
		return nil
	}
	var cmd tea.Cmd
	switch d.Mode {
	case domain.WifiModeStation:
		cmd = t.scanStationCmd(d.Path)
	case domain.WifiModeAP:
		cmd = t.scanAPCmd(d.Path)
	}
	if cmd == nil {
		return nil
	}
	t.scanPending = true
	if t.opts.spinnerInterval > 0 && !t.spinnerActive && !t.closed {
		t.spinnerActive = true
		return tea.Batch(cmd, t.scheduleSpinnerTickCmd())
	}
	return cmd
}

func (t *Tab) scanStationCmd(devicePath string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.ScanStation(ctx, devicePath); err != nil {
			return actionDoneMsg{action: actionScan, err: err}
		}
		return actionDoneMsg{action: actionScan, status: "scanning started", startSpinner: true}
	}
}

func (t *Tab) scanAPCmd(devicePath string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.ScanAP(ctx, devicePath); err != nil {
			return actionDoneMsg{action: actionAPScan, err: err}
		}
		return actionDoneMsg{action: actionAPScan, status: "AP scanning started", startSpinner: true}
	}
}

func (t *Tab) connectNetworkCmd(netPath, name string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		if err := mgr.ConnectNetwork(ctx, netPath); err != nil {
			return actionDoneMsg{action: actionConnect, err: err}
		}
		return actionDoneMsg{action: actionConnect, status: "connected to " + name}
	}
}

func (t *Tab) connectNetworkWithPassphraseCmd(netPath, name, passphrase string) tea.Cmd {
	connector, ok := t.manager.(domain.WifiPassphraseConnector)
	if !ok {
		return t.connectNetworkCmd(netPath, name)
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		if err := connector.ConnectNetworkWithPassphrase(ctx, netPath, passphrase); err != nil {
			return actionDoneMsg{action: actionConnect, err: err}
		}
		return actionDoneMsg{action: actionConnect, status: "connected to " + name}
	}
}

func (t *Tab) disconnectStationCmd(devicePath, name string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.DisconnectStation(ctx, devicePath); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "disconnect", status: "disconnected from " + name}
	}
}

func (t *Tab) switchNetworkCmd(devicePath, netPath, name string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		dCtx, dCancel := context.WithTimeout(context.Background(), actionTimeout)
		err := mgr.DisconnectStation(dCtx, devicePath)
		dCancel()
		if err != nil {
			return actionDoneMsg{action: actionConnect, err: err}
		}
		cCtx, cCancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cCancel()
		if err := mgr.ConnectNetwork(cCtx, netPath); err != nil {
			return actionDoneMsg{action: actionConnect, err: err}
		}
		return actionDoneMsg{action: actionConnect, status: "connected to " + name}
	}
}

func (t *Tab) connectHiddenCmd(devicePath, ssid string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		if err := mgr.ConnectHiddenNetwork(ctx, devicePath, ssid); err != nil {
			return actionDoneMsg{action: actionConnectHidden, err: err}
		}
		return actionDoneMsg{action: actionConnectHidden, status: "connected to " + ssid}
	}
}

func (t *Tab) forgetKnownCmd(knownPath, name string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.ForgetKnownNetwork(ctx, knownPath); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "forget", status: "forgot " + name}
	}
}

func (t *Tab) toggleAutoConnectCmd(knownPath, name string, next bool) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetKnownNetworkAutoConnect(ctx, knownPath, next); err != nil {
			return actionDoneMsg{err: err}
		}
		if next {
			return actionDoneMsg{action: "autoconnect-on", status: "autoconnect enabled for " + name}
		}
		return actionDoneMsg{action: "autoconnect-off", status: "autoconnect disabled for " + name}
	}
}

func (t *Tab) setDevicePowerCmd(devicePath string, on bool) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetDevicePower(ctx, devicePath, on); err != nil {
			return actionDoneMsg{err: err}
		}
		state := "off"
		if on {
			state = "on"
		}
		return actionDoneMsg{action: "power", status: "wifi power " + state}
	}
}

func (t *Tab) setDeviceModeCmd(devicePath string, mode domain.WifiMode) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SetDeviceMode(ctx, devicePath, mode); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "mode", status: "switched to " + string(mode) + " mode"}
	}
}

func (t *Tab) startAPCmd(devicePath, ssid, psk string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.StartAP(ctx, devicePath, ssid, psk); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "ap-start", status: "AP started: " + ssid}
	}
}

func (t *Tab) stopAPCmd(devicePath string) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.StopAP(ctx, devicePath); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{action: "ap-stop", status: "AP stopped"}
	}
}

func (t *Tab) shareNetworkCmd(ssid string) tea.Cmd {
	mgr := t.manager
	ascii := t.isASCII()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		passphrase, err := mgr.ReadNetworkPassphrase(ctx, ssid)
		if err != nil {
			return shareLoadedMsg{err: err}
		}
		payload := domain.FormatWifiQRPayload(ssid, passphrase)
		lines, qrErr := renderQRCode(payload, ascii)
		errText := ""
		if qrErr != nil {
			errText = qrErr.Error()
		}
		return shareLoadedMsg{
			ssid:       ssid,
			passphrase: passphrase,
			qrLines:    lines,
			qrErr:      errText,
		}
	}
}

func (t *Tab) saveEnterpriseProfileCmd(profile domain.WifiEnterpriseProfile) tea.Cmd {
	mgr := t.manager
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		if err := mgr.SaveEnterpriseProfile(ctx, profile); err != nil {
			return enterpriseSavedMsg{err: err}
		}
		return enterpriseSavedMsg{ssid: profile.SSID}
	}
}

func (t *Tab) degradedTogglePowerCmd() tea.Cmd {
	b := t.backend
	return func() tea.Msg {
		st, err := b.SetPower("toggle")
		return degradedPowerMsg{status: st, err: err}
	}
}

func replyAuth(req *domain.WifiAuthRequest, resp domain.WifiAuthResponse) {
	if req == nil || req.Reply == nil {
		return
	}
	select {
	case req.Reply <- resp:
	default:
	}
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

func emitMutated(domainName, action string) tea.Cmd {
	return func() tea.Msg {
		return tui.MutatedMsg{Domain: domainName, Action: action}
	}
}

