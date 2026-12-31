package display_test

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
	"conf/internal/tui/layoutcanvas"
	"conf/internal/tui/tabs/display"
)

type fakeDisplay struct {
	status         domain.DisplayStatus
	statusErr      error
	outputs        []domain.DisplayOutput
	profiles       []string
	detected       []string
	screens        []domain.DisplayScreen
	layoutErr      error
	applyErr       error
	autoRes        domain.DisplayApplyResult
	autoErr        error
	saveErr        error
	removeErr      error
	applyLayoutErr error

	appliedProfiles []string
	autoCalls       int
	saved           []struct {
		name  string
		force bool
	}
	removed        []string
	appliedLayouts [][]domain.DisplayScreen
}

func (f *fakeDisplay) Status() (domain.DisplayStatus, error) {
	if f.statusErr != nil {
		return domain.DisplayStatus{}, f.statusErr
	}
	return f.status, nil
}

func (f *fakeDisplay) ListOutputs() ([]domain.DisplayOutput, error) {
	return append([]domain.DisplayOutput(nil), f.outputs...), nil
}

func (f *fakeDisplay) ListProfiles() ([]string, error) {
	return append([]string(nil), f.profiles...), nil
}

func (f *fakeDisplay) DetectedProfiles(bool) ([]string, error) {
	return append([]string(nil), f.detected...), nil
}

func (f *fakeDisplay) ApplyProfile(profile string, _ domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	f.appliedProfiles = append(f.appliedProfiles, profile)
	if f.applyErr != nil {
		return domain.DisplayApplyResult{}, f.applyErr
	}
	f.status.ActiveProfile = profile
	return domain.DisplayApplyResult{Profile: profile, Changed: true}, nil
}

func (f *fakeDisplay) AutoProfile(domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	f.autoCalls++
	if f.autoErr != nil {
		return domain.DisplayApplyResult{}, f.autoErr
	}
	return f.autoRes, nil
}

func (f *fakeDisplay) SaveProfile(profile string, force, _ bool) error {
	f.saved = append(f.saved, struct {
		name  string
		force bool
	}{name: profile, force: force})
	if f.saveErr != nil {
		return f.saveErr
	}
	if slices.Contains(f.profiles, profile) {
		return nil
	}
	f.profiles = append(f.profiles, profile)
	return nil
}

func (f *fakeDisplay) RemoveProfile(profile string) error {
	f.removed = append(f.removed, profile)
	if f.removeErr != nil {
		return f.removeErr
	}
	var next []string
	for _, p := range f.profiles {
		if p != profile {
			next = append(next, p)
		}
	}
	f.profiles = next
	return nil
}

func (f *fakeDisplay) GetLayout(bool) ([]domain.DisplayScreen, error) {
	if f.layoutErr != nil {
		return nil, f.layoutErr
	}
	return layoutcanvas.CloneScreens(f.screens), nil
}

func (f *fakeDisplay) ApplyLayout(screens []domain.DisplayScreen, _ bool) error {
	if f.applyLayoutErr != nil {
		return f.applyLayoutErr
	}
	cp := layoutcanvas.CloneScreens(screens)
	f.appliedLayouts = append(f.appliedLayouts, cp)
	f.screens = cp
	return nil
}

type fakeBacklight struct {
	state     domain.BrightnessState
	getErr    error
	adjustErr error
	deltas    []int
}

func (f *fakeBacklight) GetBrightness() (domain.BrightnessState, error) {
	if f.getErr != nil {
		return domain.BrightnessState{}, f.getErr
	}
	return f.state, nil
}

func (f *fakeBacklight) SetBrightness(pct int) (domain.BrightnessState, error) {
	f.state.Percent = pct
	return f.state, nil
}

func (f *fakeBacklight) AdjustBrightness(delta int) (domain.BrightnessState, error) {
	f.deltas = append(f.deltas, delta)
	if f.adjustErr != nil {
		return domain.BrightnessState{}, f.adjustErr
	}
	f.state.Percent = min(max(f.state.Percent+delta, 1), 100)
	return f.state, nil
}

func makeDisplayReg(b domain.Display, probeErr bool) *registry.Registry[domain.Display] {
	reg := registry.New[domain.Display](domain.DomainDisplay)
	reg.Register(registry.Factory[domain.Display]{
		Name:     "fake-display",
		Priority: 10,
		Probe: func() registry.ProbeResult {
			if probeErr {
				return registry.Fail("probe failed")
			}
			return registry.OK("ok")
		},
		New: func() (domain.Display, error) {
			return b, nil
		},
	})
	return reg
}

func makeBacklightReg(b domain.Backlight, probeErr bool) *registry.Registry[domain.Backlight] {
	reg := registry.New[domain.Backlight](domain.DomainBacklight)
	reg.Register(registry.Factory[domain.Backlight]{
		Name:     "fake-backlight",
		Priority: 10,
		Probe: func() registry.ProbeResult {
			if probeErr {
				return registry.Fail("probe failed")
			}
			return registry.OK("ok")
		},
		New: func() (domain.Backlight, error) {
			return b, nil
		},
	})
	return reg
}

func defaultFakeDisplay() *fakeDisplay {
	return &fakeDisplay{
		status: domain.DisplayStatus{
			Backend:       "xrandr",
			ActiveProfile: "desk",
		},
		outputs: []domain.DisplayOutput{
			{Name: "eDP-1", Connected: true, Primary: true, Resolution: "1920x1080", Refresh: "60Hz"},
			{Name: "DP-1", Connected: true, Resolution: "2560x1440", Refresh: "144Hz"},
		},
		profiles: []string{"desk", "mobile"},
		detected: []string{"desk"},
		screens: []domain.DisplayScreen{
			{Name: "eDP-1", Enabled: true, Primary: true, X: 0, Y: 0, Width: 1920, Height: 1080, Rotate: "normal"},
			{Name: "DP-1", Enabled: true, X: 1920, Y: 0, Width: 2560, Height: 1440, Rotate: "normal"},
		},
	}
}

func defaultFakeBacklight() *fakeBacklight {
	return &fakeBacklight{
		state: domain.BrightnessState{
			Backend: "brightnessctl",
			Device:  "intel_backlight",
			Percent: 50,
			Raw:     500,
			Max:     1000,
		},
	}
}

type testTab struct {
	tui.Tab
	focus   tui.FocusableTab
	modal   tui.ModalTab
	refresh tui.RefreshableTab
	origin  tui.MouseOriginAware
}

// collectMsgs executes cmd (including tea.BatchMsg) recursively and returns all produced messages.
func collectMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, collectMsgs(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func pumpCmd(t *testing.T, tab tui.Tab, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	var seen []tea.Msg
	for _, msg := range collectMsgs(cmd) {
		seen = append(seen, msg)
		_, next := tab.Update(msg)
		if next != nil {
			seen = append(seen, pumpCmd(t, tab, next)...)
		}
	}
	return seen
}

func newTestTab(t *testing.T, fd *fakeDisplay, fb *fakeBacklight, p term.Palette) testTab {
	t.Helper()
	env := &cli.Env{}
	if fd != nil {
		env.Display = makeDisplayReg(fd, false)
	}
	if fb != nil {
		env.Backlight = makeBacklightReg(fb, false)
	}
	raw := display.New(env, p)
	focus, ok := raw.(tui.FocusableTab)
	if !ok {
		t.Fatalf("display tab does not implement tui.FocusableTab")
	}
	modal, ok := raw.(tui.ModalTab)
	if !ok {
		t.Fatalf("display tab does not implement tui.ModalTab")
	}
	refresh, ok := raw.(tui.RefreshableTab)
	if !ok {
		t.Fatalf("display tab does not implement tui.RefreshableTab")
	}
	origin, ok := raw.(tui.MouseOriginAware)
	if !ok {
		t.Fatalf("display tab does not implement tui.MouseOriginAware")
	}
	return testTab{
		Tab:     raw,
		focus:   focus,
		modal:   modal,
		refresh: refresh,
		origin:  origin,
	}
}

func newLoadedTab(t *testing.T, fd *fakeDisplay, fb *fakeBacklight) testTab {
	t.Helper()
	tab := newTestTab(t, fd, fb, term.Plain())
	tab.focus.SetFocused(true)
	pumpCmd(t, tab, tab.Init())
	return tab
}

func keyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keyType(code rune, mods ...tea.KeyMod) tea.KeyPressMsg {
	var mod tea.KeyMod
	for _, m := range mods {
		mod |= m
	}
	return tea.KeyPressMsg{Code: code, Mod: mod}
}

func TestAsyncLoadSuccessAndView(t *testing.T) {
	t.Parallel()
	fd := defaultFakeDisplay()
	fb := defaultFakeBacklight()
	tab := newLoadedTab(t, fd, fb)

	if tab.ID() != "display" || tab.Title() != "Display" {
		t.Fatalf("unexpected identity: id=%q title=%q", tab.ID(), tab.Title())
	}

	view := tab.View(80, 40)
	for _, want := range []string{"Brightness", "50%", "Monitors & Layout", "eDP-1*", "DP-1", "Profiles", "desk", "(active)", "(match)", "mobile"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	for _, unwanted := range []string{"500/1000", "intel_backlight", "brightnessctl", "xrandr"} {
		if strings.Contains(view, unwanted) {
			t.Errorf("view unexpectedly contains %q:\n%s", unwanted, view)
		}
	}
}

func TestPartialFailures(t *testing.T) {
	t.Parallel()
	t.Run("display ok backlight missing", func(t *testing.T) {
		t.Parallel()
		tab := newLoadedTab(t, defaultFakeDisplay(), nil)
		view := tab.View(80, 40)
		if !strings.Contains(view, "unavailable") {
			t.Errorf("expected backlight unavailable message:\n%s", view)
		}
		if !strings.Contains(view, "eDP-1") || !strings.Contains(view, "desk") {
			t.Errorf("display section should still render:\n%s", view)
		}
	})

	t.Run("display ok backlight failing", func(t *testing.T) {
		t.Parallel()
		fb := defaultFakeBacklight()
		fb.getErr = errors.New("permission denied")
		tab := newLoadedTab(t, defaultFakeDisplay(), fb)
		view := tab.View(80, 40)
		if !strings.Contains(view, "permission denied") {
			t.Errorf("expected backlight error:\n%s", view)
		}
		if !strings.Contains(view, "eDP-1") {
			t.Errorf("display section should still render:\n%s", view)
		}
	})

	t.Run("display missing backlight ok", func(t *testing.T) {
		t.Parallel()
		tab := newLoadedTab(t, nil, defaultFakeBacklight())
		view := tab.View(80, 40)
		if !strings.Contains(view, "50%") {
			t.Errorf("brightness should still render:\n%s", view)
		}
		if !strings.Contains(view, "unavailable") {
			t.Errorf("expected display unavailable message:\n%s", view)
		}
	})

	t.Run("display failing backlight ok", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		fd.statusErr = errors.New("xrandr failed")
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		view := tab.View(80, 40)
		if !strings.Contains(view, "50%") {
			t.Errorf("brightness should still render:\n%s", view)
		}
		if !strings.Contains(view, "xrandr failed") {
			t.Errorf("expected display error:\n%s", view)
		}
	})
}

func TestBrightnessAdjustments(t *testing.T) {
	t.Parallel()
	fb := defaultFakeBacklight()
	tab := newLoadedTab(t, defaultFakeDisplay(), fb)

	cases := []struct {
		key     tea.KeyPressMsg
		wantD   int
		wantPct int
	}{
		{keyRune('+'), 5, 55},
		{keyRune('-'), -5, 50},
		{keyRune('H'), -10, 40},
		{keyRune('L'), 10, 50},
		{keyRune('h'), -5, 45},
		{keyRune('l'), 5, 50},
		{keyRune('['), -10, 40},
		{keyRune(']'), 10, 50},
	}

	for _, tc := range cases {
		_, cmd := tab.Update(tc.key)
		msgs := pumpCmd(t, tab, cmd)

		var gotMutated, gotStatus bool
		for _, m := range msgs {
			switch mm := m.(type) {
			case tui.MutatedMsg:
				if mm.Domain == domain.DomainBacklight && mm.Action == "brightness" {
					gotMutated = true
				}
			case tui.NotificationMsg:
				if mm.Notification.Kind == tui.NotificationSuccess && strings.Contains(mm.Notification.Text, fmt.Sprintf("%d%%", tc.wantPct)) {
					gotStatus = true
				}
			}
		}
		if !gotMutated {
			t.Errorf("key %q: expected MutatedMsg for backlight brightness", tc.key.String())
		}
		if !gotStatus {
			t.Errorf("key %q: expected success NotificationMsg with %d%%", tc.key.String(), tc.wantPct)
		}
		if fb.state.Percent != tc.wantPct {
			t.Errorf("key %q: got backlight percent %d, want %d", tc.key.String(), fb.state.Percent, tc.wantPct)
		}
		if want := fmt.Sprintf("%d%%", tc.wantPct); !strings.Contains(tab.View(80, 40), want) {
			t.Errorf("key %q: view missing %q:\n%s", tc.key.String(), want, tab.View(80, 40))
		}
	}

	wantDeltas := []int{5, -5, -10, 10, -5, 5, -10, 10}
	if len(fb.deltas) != len(wantDeltas) {
		t.Fatalf("got deltas %v, want %v", fb.deltas, wantDeltas)
	}
	for i := range wantDeltas {
		if fb.deltas[i] != wantDeltas[i] {
			t.Errorf("delta[%d] = %d, want %d", i, fb.deltas[i], wantDeltas[i])
		}
	}
}

func TestProfileOperations(t *testing.T) {
	t.Parallel()
	t.Run("apply profile", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		// Move to Profiles section (Brightness -> Profiles via shift+tab).
		tab.Update(keyType(tea.KeyTab, tea.ModShift))
		// Select second profile ("mobile").
		tab.Update(keyRune('j'))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		msgs := pumpCmd(t, tab, cmd)

		if len(fd.appliedProfiles) != 1 || fd.appliedProfiles[0] != "mobile" {
			t.Fatalf("expected apply mobile, got %v", fd.appliedProfiles)
		}
		var mutated bool
		for _, m := range msgs {
			if mm, ok := m.(tui.MutatedMsg); ok && mm.Domain == domain.DomainDisplay && mm.Action == "profile-apply" {
				mutated = true
			}
		}
		if !mutated {
			t.Errorf("expected MutatedMsg for profile-apply")
		}
	})

	t.Run("auto apply changed", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		fd.autoRes = domain.DisplayApplyResult{Profile: "desk", Changed: true}
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		tab.Update(keyType(tea.KeyTab, tea.ModShift))
		_, cmd := tab.Update(keyRune('u'))
		msgs := pumpCmd(t, tab, cmd)

		if fd.autoCalls != 1 {
			t.Fatalf("expected 1 auto call, got %d", fd.autoCalls)
		}
		var mutated bool
		for _, m := range msgs {
			if mm, ok := m.(tui.MutatedMsg); ok && mm.Domain == domain.DomainDisplay {
				mutated = true
			}
		}
		if !mutated {
			t.Errorf("expected MutatedMsg when auto-apply changed")
		}
	})

	t.Run("save new profile", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		tab.Update(keyType(tea.KeyTab, tea.ModShift))
		tab.Update(keyRune('s'))
		if !tab.modal.CapturesKeys() {
			t.Fatalf("expected CapturesKeys in save input mode")
		}
		for _, r := range "home" {
			tab.Update(keyRune(r))
		}
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		msgs := pumpCmd(t, tab, cmd)

		if tab.modal.CapturesKeys() {
			t.Fatalf("expected CapturesKeys false after submit")
		}
		if len(fd.saved) != 1 || fd.saved[0].name != "home" || fd.saved[0].force {
			t.Fatalf("unexpected saved calls: %+v", fd.saved)
		}
		var mutated bool
		for _, m := range msgs {
			if mm, ok := m.(tui.MutatedMsg); ok && mm.Action == "profile-save" {
				mutated = true
			}
		}
		if !mutated {
			t.Errorf("expected MutatedMsg for profile-save")
		}
	})

	t.Run("save empty profile shows error", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		tab.Update(keyType(tea.KeyTab, tea.ModShift))
		tab.Update(keyRune('s'))
		_, cmd := tab.Update(keyType(tea.KeyEnter))
		msgs := pumpCmd(t, tab, cmd)
		if len(fd.saved) != 0 {
			t.Fatalf("should not save empty name")
		}
		var gotErr bool
		for _, m := range msgs {
			if nm, ok := m.(tui.NotificationMsg); ok && nm.Notification.Kind == tui.NotificationError {
				gotErr = true
			}
		}
		if !gotErr {
			t.Errorf("expected error NotificationMsg for empty profile name")
		}
	})

	t.Run("save overwrite confirm accept and cancel", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		tab.Update(keyType(tea.KeyTab, tea.ModShift))

		// Cancel overwrite.
		tab.Update(keyRune('s'))
		for _, r := range "desk" {
			tab.Update(keyRune(r))
		}
		tab.Update(keyType(tea.KeyEnter))
		view := tab.View(80, 40)
		if !tab.modal.CapturesKeys() || !strings.Contains(strings.ToLower(view), "overwrite") || !strings.Contains(view, "desk") {
			t.Fatalf("expected overwrite prompt for desk, got:\n%s", view)
		}
		tab.Update(keyRune('n'))
		if tab.modal.CapturesKeys() || len(fd.saved) != 0 {
			t.Fatalf("cancel overwrite should exit modal without saving")
		}

		// Accept overwrite.
		tab.Update(keyRune('s'))
		for _, r := range "desk" {
			tab.Update(keyRune(r))
		}
		tab.Update(keyType(tea.KeyEnter))
		_, cmd := tab.Update(keyRune('y'))
		pumpCmd(t, tab, cmd)
		if len(fd.saved) != 1 || fd.saved[0].name != "desk" || !fd.saved[0].force {
			t.Fatalf("expected force save for desk, got %+v", fd.saved)
		}
	})

	t.Run("delete confirm accept and cancel", func(t *testing.T) {
		t.Parallel()
		fd := defaultFakeDisplay()
		tab := newLoadedTab(t, fd, defaultFakeBacklight())
		tab.Update(keyType(tea.KeyTab, tea.ModShift))

		// Cancel delete.
		tab.Update(keyRune('d'))
		view := tab.View(80, 40)
		if !tab.modal.CapturesKeys() || !strings.Contains(strings.ToLower(view), "remove") || !strings.Contains(view, "desk") {
			t.Fatalf("expected delete confirm prompt for desk, got:\n%s", view)
		}
		tab.Update(keyRune('n'))
		if tab.modal.CapturesKeys() || len(fd.removed) != 0 {
			t.Fatalf("cancel delete should exit modal without removing")
		}

		// Accept delete.
		tab.Update(keyRune('x'))
		_, cmd := tab.Update(keyRune('y'))
		msgs := pumpCmd(t, tab, cmd)
		if len(fd.removed) != 1 || fd.removed[0] != "desk" {
			t.Fatalf("expected remove desk, got %v", fd.removed)
		}
		var mutated bool
		for _, m := range msgs {
			if mm, ok := m.(tui.MutatedMsg); ok && mm.Action == "profile-remove" {
				mutated = true
			}
		}
		if !mutated {
			t.Errorf("expected MutatedMsg for profile-remove")
		}
	})
}

func TestEmbeddedArrangeMode(t *testing.T) {
	t.Parallel()
	fd := defaultFakeDisplay()
	tab := newLoadedTab(t, fd, defaultFakeBacklight())

	// Move to Monitors & Layout section.
	tab.Update(keyType(tea.KeyTab))
	tab.origin.SetContentOrigin(20, 4)
	monitorsHelp := tab.ShortHelp()

	// Enter arrange mode.
	tab.Update(keyType(tea.KeyEnter))
	if !tab.modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys() == true in arrange mode")
	}
	arrangeHelp := tab.ShortHelp()
	if arrangeHelp == "" || arrangeHelp == monitorsHelp || !strings.Contains(arrangeHelp, "rotate") || !strings.Contains(arrangeHelp, "apply") {
		t.Fatalf("unexpected arrange ShortHelp: %q", arrangeHelp)
	}
	if view := tab.View(80, 40); !strings.Contains(view, "eDP-1") {
		t.Fatalf("expected arrange view to render eDP-1:\n%s", view)
	}

	// Forwarding 'r' rotates selected screen inside layoutcanvas; enter applies it.
	tab.Update(keyRune('r'))
	tab.Update(keyType(tea.KeyEnter))
	if len(fd.appliedLayouts) != 1 || fd.appliedLayouts[0][0].Rotate != "right" {
		t.Fatalf("expected applied layout with rotated eDP-1, got %+v", fd.appliedLayouts)
	}

	// ExitMsg returns to normal mode.
	tab.Update(layoutcanvas.ExitMsg{})
	if tab.modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys() == false after ExitMsg")
	}

	// Re-enter and simulate AppliedMsg.
	tab.Update(keyRune('a'))
	if !tab.modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys() == true after 'a'")
	}
	updated := layoutcanvas.CloneScreens(fd.screens)
	updated[1].X = 2000
	_, cmd := tab.Update(layoutcanvas.AppliedMsg{Screens: updated})
	msgs := pumpCmd(t, tab, cmd)
	if tab.modal.CapturesKeys() {
		t.Fatalf("expected CapturesKeys() == false after AppliedMsg")
	}
	var mutated, status bool
	for _, m := range msgs {
		switch mm := m.(type) {
		case tui.MutatedMsg:
			if mm.Domain == domain.DomainDisplay && mm.Action == "arrange" {
				mutated = true
			}
		case tui.NotificationMsg:
			if mm.Notification.Kind == tui.NotificationSuccess && strings.Contains(strings.ToLower(mm.Notification.Text), "layout") {
				status = true
			}
		}
	}
	if !mutated || !status {
		t.Fatalf("expected MutatedMsg and NotificationMsg on AppliedMsg, got mutated=%v status=%v", mutated, status)
	}
}

func TestFocusSelectionDimming(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, colorprofile.TrueColor)
	tab := newTestTab(t, defaultFakeDisplay(), defaultFakeBacklight(), colorPal)
	pumpCmd(t, tab, tab.Init())

	// 1. focused=true on Profiles (Brightness -> Profiles via shift+tab):
	// Profiles header and selected profile are AccentBold.
	tab.focus.SetFocused(true)
	tab.Update(keyType(tea.KeyTab, tea.ModShift))
	view := tab.View(80, 24)
	if !strings.Contains(view, colorPal.AccentBold("▸ Profiles")) {
		t.Fatalf("profiles focused: expected AccentBold Profiles header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.AccentBold("▸ desk")) {
		t.Fatalf("profiles focused: expected AccentBold selected profile:\n%s", view)
	}

	// 2. focused=true on Brightness (Profiles -> Brightness via tab):
	// Brightness header is AccentBold; selected profile uses Dim("▸ desk") (no Header or AccentBold).
	tab.Update(keyType(tea.KeyTab))
	view = tab.View(80, 24)
	if !strings.Contains(view, colorPal.AccentBold("▸ Brightness")) {
		t.Fatalf("brightness focused: expected AccentBold Brightness header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ desk")) {
		t.Fatalf("brightness focused: expected dimmed selected profile:\n%s", view)
	}
	if strings.Contains(view, colorPal.Header("desk")) || strings.Contains(view, colorPal.AccentBold("desk")) {
		t.Fatalf("brightness focused: unexpected bright highlight on profile desk:\n%s", view)
	}

	// 3. focused=false (sidebar active) on Profiles (Brightness -> Profiles via shift+tab):
	// active section header and selected profile are Dim.
	tab.focus.SetFocused(false)
	tab.Update(keyType(tea.KeyTab, tea.ModShift))
	view = tab.View(80, 24)
	if !strings.Contains(view, colorPal.Dim("▸ Profiles")) {
		t.Fatalf("unfocused: expected Dim Profiles header:\n%s", view)
	}
	if strings.Contains(view, colorPal.AccentBold("▸ Profiles")) {
		t.Fatalf("unfocused: unexpected AccentBold Profiles header:\n%s", view)
	}
	if !strings.Contains(view, colorPal.Dim("▸ desk")) {
		t.Fatalf("unfocused: expected dimmed selected profile:\n%s", view)
	}
	if strings.Contains(view, colorPal.Header("desk")) || strings.Contains(view, colorPal.AccentBold("desk")) {
		t.Fatalf("unfocused: unexpected bright highlight on profile desk:\n%s", view)
	}
}
