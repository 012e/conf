package display

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
	"conf/internal/tui"
	"conf/internal/tui/layoutcanvas"
)

const (
	sectionBrightness = 0
	sectionMonitors   = 1
	sectionProfiles   = 2
	numSections       = 3
)

type tabMode int

const (
	modeNormal tabMode = iota
	modeArrange
	modeSaveInput
	modeSaveOverwrite
	modeDeleteConfirm
)

var (
	_ tui.Tab              = (*Tab)(nil)
	_ tui.FocusableTab     = (*Tab)(nil)
	_ tui.ModalTab         = (*Tab)(nil)
	_ tui.RefreshableTab   = (*Tab)(nil)
	_ tui.MouseOriginAware = (*Tab)(nil)
)

// Tab is the Bubble Tea tab for managing display outputs, brightness, layout
// arrangement, and saved monitor profiles.
type Tab struct {
	env     *cli.Env
	palette term.Palette

	focused bool
	section int
	mode    tabMode

	width          int
	height         int
	contentOriginX int
	contentOriginY int

	// Backlight state.
	backlightLoading     bool
	backlightUnavailable bool
	backlightErr         error
	backlight            domain.Backlight
	brightness           domain.BrightnessState

	// Display state.
	displayLoading     bool
	displayUnavailable bool
	displayErr         error
	layoutErr          error
	display            domain.Display
	arranger           domain.DisplayArranger
	status             domain.DisplayStatus
	outputs            []domain.DisplayOutput
	profiles           []string
	detected           []string
	screens            []domain.DisplayScreen
	profileIdx         int

	// Embedded arrange mode.
	arrangeModel layoutcanvas.Model

	// Inline prompts.
	saveInput      string
	pendingProfile string
}

// New constructs a Display tab wired to env and palette.
func New(env *cli.Env, p term.Palette) tui.Tab {
	if p.IsZero() {
		p = term.Plain()
	}
	return &Tab{
		env:     env,
		palette: p,
	}
}

// ID implements tui.Tab.
func (t *Tab) ID() string { return "display" }

// Title implements tui.Tab.
func (t *Tab) Title() string { return "Display" }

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
	if t.mode == modeArrange {
		t.arrangeModel.SetOrigin(x, y)
	}
}

// ShortHelp implements tui.Tab.
func (t *Tab) ShortHelp() string {
	switch t.mode {
	case modeArrange:
		return t.arrangeModel.HelpLine()
	case modeSaveInput:
		return "type name  enter save  esc cancel"
	case modeSaveOverwrite:
		return "y/enter overwrite  n/esc cancel"
	case modeDeleteConfirm:
		return "y/enter remove  n/esc cancel"
	}

	switch t.section {
	case sectionBrightness:
		return "tab section  h/l -/+5%  H/L -/+10%  R refresh"
	case sectionMonitors:
		if t.arranger != nil && len(t.screens) > 0 {
			return "tab section  enter/a arrange  R refresh"
		}
		return "tab section  R refresh"
	case sectionProfiles:
		return "tab section  j/k select  enter apply  u auto  s save  d remove  R refresh"
	default:
		return "tab section  R refresh"
	}
}

// Init implements tui.Tab.
func (t *Tab) Init() tea.Cmd {
	return t.Refresh()
}

// Refresh implements tui.RefreshableTab.
func (t *Tab) Refresh() tea.Cmd {
	t.displayLoading = true
	t.backlightLoading = true
	return tea.Batch(t.loadDisplayCmd(), t.loadBacklightCmd())
}

// Update implements tui.Tab.
func (t *Tab) Update(msg tea.Msg) (tui.Tab, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		t.width = msg.Width
		t.height = msg.Height
		if t.mode == modeArrange {
			t.arrangeModel.SetSize(msg.Width, msg.Height)
			m, cmd := t.arrangeModel.Update(msg)
			if am, ok := m.(layoutcanvas.Model); ok {
				t.arrangeModel = am
			}
			return t, cmd
		}
		return t, nil

	case displayLoadedMsg:
		t.applyDisplayLoaded(msg)
		return t, nil

	case backlightLoadedMsg:
		t.applyBacklightLoaded(msg)
		return t, nil

	case brightnessAdjustedMsg:
		if msg.err != nil {
			t.backlightErr = msg.err
			return t, tui.NotifyError(msg.err.Error())
		}
		t.brightness = msg.state
		t.backlightErr = nil
		return t, tea.Batch(
			emitMutated(domain.DomainBacklight, "brightness"),
			tui.NotifySuccess(fmt.Sprintf("brightness: %d%%", msg.state.Percent)),
		)

	case profileAppliedMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		return t, tea.Batch(
			emitMutated(domain.DomainDisplay, "profile-apply"),
			tui.NotifySuccess(fmt.Sprintf("applied profile %q", msg.name)),
			t.loadDisplayCmd(),
		)

	case profileAutoMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		var text string
		switch {
		case msg.res.Profile != "" && msg.res.Changed:
			text = fmt.Sprintf("auto-applied profile %q", msg.res.Profile)
		case msg.res.Profile != "":
			text = fmt.Sprintf("profile %q already active", msg.res.Profile)
		default:
			text = "no matching profile"
		}
		notify := tui.NotifyInfo(text)
		if msg.res.Changed {
			notify = tui.NotifySuccess(text)
		}
		cmds := []tea.Cmd{
			notify,
			t.loadDisplayCmd(),
		}
		if msg.res.Changed {
			cmds = append([]tea.Cmd{emitMutated(domain.DomainDisplay, "profile-auto")}, cmds...)
		}
		return t, tea.Batch(cmds...)

	case profileSavedMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		return t, tea.Batch(
			emitMutated(domain.DomainDisplay, "profile-save"),
			tui.NotifySuccess(fmt.Sprintf("saved profile %q", msg.name)),
			t.loadDisplayCmd(),
		)

	case profileRemovedMsg:
		if msg.err != nil {
			return t, tui.NotifyError(msg.err.Error())
		}
		return t, tea.Batch(
			emitMutated(domain.DomainDisplay, "profile-remove"),
			tui.NotifySuccess(fmt.Sprintf("removed profile %q", msg.name)),
			t.loadDisplayCmd(),
		)

	case layoutcanvas.AppliedMsg:
		t.mode = modeNormal
		t.screens = layoutcanvas.CloneScreens(msg.Screens)
		return t, tea.Batch(
			emitMutated(domain.DomainDisplay, "arrange"),
			tui.NotifySuccess("applied display layout"),
			t.loadDisplayCmd(),
		)

	case layoutcanvas.ExitMsg:
		t.mode = modeNormal
		return t, nil
	}

	if t.mode == modeArrange {
		m, cmd := t.arrangeModel.Update(msg)
		if am, ok := m.(layoutcanvas.Model); ok {
			t.arrangeModel = am
		}
		return t, cmd
	}

	if key, ok := msg.(tea.KeyPressMsg); ok {
		return t.handleKey(key)
	}
	return t, nil
}

func (t *Tab) handleKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch t.mode {
	case modeSaveInput:
		return t.handleSaveInputKey(msg)
	case modeSaveOverwrite:
		return t.handleSaveOverwriteKey(msg)
	case modeDeleteConfirm:
		return t.handleDeleteConfirmKey(msg)
	}

	switch msg.String() {
	case "tab":
		t.section = (t.section + 1) % numSections
		return t, nil
	case "shift+tab":
		t.section = (t.section + numSections - 1) % numSections
		return t, nil
	}

	switch t.section {
	case sectionBrightness:
		return t.handleBrightnessKey(msg)
	case sectionMonitors:
		return t.handleMonitorsKey(msg)
	case sectionProfiles:
		return t.handleProfilesKey(msg)
	}
	return t, nil
}

func (t *Tab) handleBrightnessKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	var delta int
	switch msg.String() {
	case "h", "left", "-":
		delta = -5
	case "l", "right", "+", "=":
		delta = 5
	case "H", "[":
		delta = -10
	case "L", "]":
		delta = 10
	default:
		return t, nil
	}
	if t.backlight == nil {
		return t, nil
	}
	return t, t.adjustBrightnessCmd(delta)
}

const (
	keyEnter = "enter"
	keyEsc   = "esc"
)

func (t *Tab) handleMonitorsKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyEnter, "a":
		if t.arranger == nil || len(t.screens) == 0 {
			return t, nil
		}
		t.arrangeModel = layoutcanvas.New(t.arranger, t.screens, t.palette, layoutcanvas.Options{
			Embedded:   true,
			ShowHeader: true,
			ShowHelp:   true,
			OriginX:    t.contentOriginX,
			OriginY:    t.contentOriginY,
		})
		if t.width > 0 || t.height > 0 {
			t.arrangeModel.SetSize(t.width, t.height)
		}
		t.arrangeModel.SetOrigin(t.contentOriginX, t.contentOriginY)
		t.mode = modeArrange
		return t, t.arrangeModel.Init()
	}
	return t, nil
}

func (t *Tab) handleProfilesKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "j", "down":
		if len(t.profiles) > 0 && t.profileIdx < len(t.profiles)-1 {
			t.profileIdx++
		}
	case "k", "up":
		if t.profileIdx > 0 {
			t.profileIdx--
		}
	case keyEnter:
		if t.display == nil || len(t.profiles) == 0 || t.profileIdx < 0 || t.profileIdx >= len(t.profiles) {
			return t, nil
		}
		return t, t.applyProfileCmd(t.profiles[t.profileIdx])
	case "A", "u":
		if t.display == nil {
			return t, nil
		}
		return t, t.autoProfileCmd()
	case "s":
		if t.display == nil {
			return t, nil
		}
		t.saveInput = ""
		t.pendingProfile = ""
		t.mode = modeSaveInput
	case "d", "x":
		if t.display == nil || len(t.profiles) == 0 || t.profileIdx < 0 || t.profileIdx >= len(t.profiles) {
			return t, nil
		}
		t.pendingProfile = t.profiles[t.profileIdx]
		t.mode = modeDeleteConfirm
	}
	return t, nil
}

func (t *Tab) handleSaveInputKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case keyEsc:
		t.mode = modeNormal
		t.saveInput = ""
		return t, nil
	case "backspace":
		runes := []rune(t.saveInput)
		if len(runes) > 0 {
			t.saveInput = string(runes[:len(runes)-1])
		}
		return t, nil
	case keyEnter:
		name := strings.TrimSpace(t.saveInput)
		t.saveInput = ""
		if name == "" {
			t.mode = modeNormal
			return t, tui.NotifyError("profile name cannot be empty")
		}
		if slices.Contains(t.profiles, name) {
			t.pendingProfile = name
			t.mode = modeSaveOverwrite
			return t, nil
		}
		t.mode = modeNormal
		return t, t.saveProfileCmd(name, false)
	case "space":
		t.saveInput += " "
		return t, nil
	default:
		for _, r := range msg.Text {
			if unicode.IsPrint(r) {
				t.saveInput += string(r)
			}
		}
		return t, nil
	}
}

func (t *Tab) handleSaveOverwriteKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", keyEnter:
		name := t.pendingProfile
		t.pendingProfile = ""
		t.mode = modeNormal
		return t, t.saveProfileCmd(name, true)
	case "n", "N", keyEsc:
		t.pendingProfile = ""
		t.mode = modeNormal
		return t, nil
	}
	return t, nil
}

func (t *Tab) handleDeleteConfirmKey(msg tea.KeyPressMsg) (tui.Tab, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", keyEnter:
		name := t.pendingProfile
		t.pendingProfile = ""
		t.mode = modeNormal
		return t, t.removeProfileCmd(name)
	case "n", "N", keyEsc:
		t.pendingProfile = ""
		t.mode = modeNormal
		return t, nil
	}
	return t, nil
}

func (t *Tab) applyDisplayLoaded(msg displayLoadedMsg) {
	t.displayLoading = false
	t.displayUnavailable = msg.unavailable
	t.displayErr = msg.err
	t.layoutErr = msg.layoutErr

	if msg.unavailable || msg.err != nil {
		if msg.unavailable {
			t.display = nil
			t.arranger = nil
		}
		return
	}

	t.display = msg.backend
	t.arranger = msg.arranger
	t.status = msg.status
	t.outputs = msg.outputs
	t.profiles = msg.profiles
	t.detected = msg.detected
	t.screens = msg.screens

	switch {
	case len(t.profiles) == 0:
		t.profileIdx = 0
	case t.profileIdx >= len(t.profiles):
		t.profileIdx = len(t.profiles) - 1
	case t.profileIdx < 0:
		t.profileIdx = 0
	}
}

func (t *Tab) applyBacklightLoaded(msg backlightLoadedMsg) {
	t.backlightLoading = false
	t.backlightUnavailable = msg.unavailable
	t.backlightErr = msg.err

	if msg.unavailable || msg.err != nil {
		if msg.unavailable {
			t.backlight = nil
		}
		return
	}

	t.backlight = msg.backend
	t.brightness = msg.state
}

// --- Async commands & messages ---

type displayLoadedMsg struct {
	unavailable bool
	err         error
	layoutErr   error
	backend     domain.Display
	arranger    domain.DisplayArranger
	status      domain.DisplayStatus
	outputs     []domain.DisplayOutput
	profiles    []string
	detected    []string
	screens     []domain.DisplayScreen
}

type backlightLoadedMsg struct {
	unavailable bool
	err         error
	backend     domain.Backlight
	state       domain.BrightnessState
}

type brightnessAdjustedMsg struct {
	state domain.BrightnessState
	err   error
}

type profileAppliedMsg struct {
	name string
	res  domain.DisplayApplyResult
	err  error
}

type profileAutoMsg struct {
	res domain.DisplayApplyResult
	err error
}

type profileSavedMsg struct {
	name string
	err  error
}

type profileRemovedMsg struct {
	name string
	err  error
}

func (t *Tab) loadDisplayCmd() tea.Cmd {
	env := t.env
	return func() tea.Msg {
		if env == nil || env.Display == nil {
			return displayLoadedMsg{unavailable: true}
		}
		b, _, err := env.Display.Detect(overrideFor(env, domain.DomainDisplay))
		if err != nil {
			return displayLoadedMsg{err: err}
		}

		msg := displayLoadedMsg{backend: b}
		if arr, ok := b.(domain.DisplayArranger); ok {
			msg.arranger = arr
			screens, lerr := arr.GetLayout(false)
			if lerr != nil {
				msg.layoutErr = lerr
			} else {
				msg.screens = screens
			}
		}

		st, err := b.Status()
		if err != nil {
			msg.err = err
			return msg
		}
		msg.status = st

		outputs, err := b.ListOutputs()
		if err != nil {
			msg.outputs = st.Outputs
		} else {
			msg.outputs = outputs
		}

		profiles, err := b.ListProfiles()
		if err == nil {
			msg.profiles = profiles
		}

		detected, err := b.DetectedProfiles(false)
		if err == nil {
			msg.detected = detected
		}

		return msg
	}
}

func (t *Tab) loadBacklightCmd() tea.Cmd {
	env := t.env
	return func() tea.Msg {
		if env == nil || env.Backlight == nil {
			return backlightLoadedMsg{unavailable: true}
		}
		b, _, err := env.Backlight.Detect(overrideFor(env, domain.DomainBacklight))
		if err != nil {
			return backlightLoadedMsg{err: err}
		}
		st, err := b.GetBrightness()
		if err != nil {
			return backlightLoadedMsg{backend: b, err: err}
		}
		return backlightLoadedMsg{backend: b, state: st}
	}
}

func (t *Tab) adjustBrightnessCmd(delta int) tea.Cmd {
	b := t.backlight
	return func() tea.Msg {
		st, err := b.AdjustBrightness(delta)
		return brightnessAdjustedMsg{state: st, err: err}
	}
}

func (t *Tab) applyProfileCmd(name string) tea.Cmd {
	b := t.display
	return func() tea.Msg {
		res, err := b.ApplyProfile(name, domain.DisplayApplyOptions{})
		return profileAppliedMsg{name: name, res: res, err: err}
	}
}

func (t *Tab) autoProfileCmd() tea.Cmd {
	b := t.display
	return func() tea.Msg {
		res, err := b.AutoProfile(domain.DisplayApplyOptions{})
		return profileAutoMsg{res: res, err: err}
	}
}

func (t *Tab) saveProfileCmd(name string, force bool) tea.Cmd {
	b := t.display
	return func() tea.Msg {
		err := b.SaveProfile(name, force, false)
		return profileSavedMsg{name: name, err: err}
	}
}

func (t *Tab) removeProfileCmd(name string) tea.Cmd {
	b := t.display
	return func() tea.Msg {
		err := b.RemoveProfile(name)
		return profileRemovedMsg{name: name, err: err}
	}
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
