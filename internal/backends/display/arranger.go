package display

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"conf/internal/domain"
)

// Rotation values of domain.DisplayScreen. As in xrandr, "left" turns the picture
// counterclockwise, which is transform 90 in Wayland, Mutter and KScreen.
const (
	rotateLeft     = "left"
	rotateRight    = "right"
	rotateInverted = "inverted"
)

// wlRotations is indexed by the unflipped wl_output transforms (0, 90, 180, 270).
var wlRotations = [4]string{xrandrNormal, rotateLeft, rotateInverted, rotateRight}

var (
	_ domain.Display         = (*layoutBackend)(nil)
	_ domain.DisplayArranger = (*layoutBackend)(nil)
)

// videoMode is one mode a monitor reports. The id is the display server's own, if it has one.
type videoMode struct {
	id        string
	width     int
	height    int
	refresh   float64
	current   bool
	preferred bool
	variable  bool
}

func (m videoMode) rate() string {
	if m.refresh <= 0 {
		return ""
	}
	return strconv.FormatFloat(m.refresh, 'f', 2, 64)
}

// monitorID identifies the physical monitor, independently of the connector it is plugged into.
type monitorID struct {
	Make   string `json:"make,omitempty"`
	Model  string `json:"model,omitempty"`
	Serial string `json:"serial,omitempty"`
	EDID   string `json:"edid,omitempty"`
}

// monitor is a connected monitor. For a disabled one, the screen holds the settings to enable it with.
type monitor struct {
	screen    domain.DisplayScreen
	id        monitorID
	modes     []videoMode
	lidClosed bool
}

// target is the requested state of one monitor, with its mode resolved.
type target struct {
	domain.DisplayScreen

	mode videoMode
}

// displayState is a snapshot of the display server together with the way to change it.
type displayState struct {
	monitors     []monitor
	disconnected []string
	scaled       bool // positions are logical pixels
	hasPrimary   bool
	apply        func([]target) error
}

type layoutDriver interface {
	query() (displayState, error)
}

// layoutBackend implements profiles and layouts on top of a layoutDriver.
type layoutBackend struct {
	name       string
	driver     layoutDriver
	profileDir string
	lidClosed  func(string) bool
}

func newLayoutBackend(name string, driver layoutDriver, getenv func(string) string) *layoutBackend {
	return &layoutBackend{name: name, driver: driver, profileDir: ProfileDirWithEnv(getenv), lidClosed: isClosedLid}
}

func (b *layoutBackend) query(ignoreLid bool) (displayState, error) {
	st, err := b.driver.query()
	if err != nil {
		return displayState{}, err
	}
	// As with xrandr, a lone panel stays usable with the lid closed.
	if !ignoreLid && len(st.monitors) > 1 {
		for i := range st.monitors {
			st.monitors[i].lidClosed = b.lidClosed(st.monitors[i].screen.Name)
		}
	}
	return st, nil
}

func (st displayState) outputs() []domain.DisplayOutput {
	outputs := make([]domain.DisplayOutput, 0, len(st.monitors)+len(st.disconnected))
	for _, m := range st.monitors {
		s := m.screen
		o := domain.DisplayOutput{Name: s.Name, Connected: !m.lidClosed, Primary: s.Primary}
		if s.Enabled {
			o.Resolution = fmt.Sprintf("%dx%d", s.Width, s.Height)
			o.Position = fmt.Sprintf("%+d%+d", s.X, s.Y)
			if s.Refresh != "" {
				o.Refresh = s.Refresh + "Hz"
			}
		}
		outputs = append(outputs, o)
	}
	for _, name := range st.disconnected {
		outputs = append(outputs, domain.DisplayOutput{Name: name})
	}
	return outputs
}

func (st displayState) screens() []domain.DisplayScreen {
	screens := make([]domain.DisplayScreen, 0, len(st.monitors))
	for _, m := range st.monitors {
		if !m.lidClosed {
			screens = append(screens, m.screen)
		}
	}
	return screens
}

// layoutOrigin validates a requested layout and returns its top left corner.
func layoutOrigin(screens []domain.DisplayScreen) (minX, minY int, err error) {
	if len(screens) == 0 {
		return 0, 0, errors.New("no screens to apply")
	}
	enabled := false
	for _, s := range screens {
		if !s.Enabled {
			continue
		}
		if !enabled {
			minX, minY, enabled = s.X, s.Y, true
		}
		minX, minY = min(minX, s.X), min(minY, s.Y)
	}
	if !enabled {
		return 0, 0, errors.New("at least one screen must remain enabled")
	}
	return minX, minY, nil
}

// targets merges the requested screens into the current state; monitors not mentioned keep theirs.
func (st displayState) targets(screens []domain.DisplayScreen) ([]target, error) {
	if len(screens) == 0 {
		return nil, errors.New("no screens to apply")
	}
	want := make(map[string]domain.DisplayScreen, len(screens))
	for _, s := range screens {
		if !slices.ContainsFunc(st.monitors, func(m monitor) bool { return m.screen.Name == s.Name }) {
			return nil, fmt.Errorf("unknown output %q", s.Name)
		}
		want[s.Name] = s
	}

	targets := make([]target, len(st.monitors))
	merged := make([]domain.DisplayScreen, len(st.monitors))
	var visible []domain.DisplayScreen
	for i, m := range st.monitors {
		s, ok := want[m.screen.Name]
		if !ok {
			s = m.screen
		}
		t := target{DisplayScreen: s}
		if s.Enabled {
			var err error
			if t, err = st.resolve(m, s); err != nil {
				return nil, err
			}
		}
		targets[i], merged[i] = t, t.DisplayScreen
		if !m.lidClosed {
			visible = append(visible, t.DisplayScreen)
		}
	}

	if _, _, err := layoutOrigin(visible); err != nil {
		return nil, err
	}
	minX, minY, err := layoutOrigin(merged)
	if err != nil {
		return nil, err
	}
	for i := range targets {
		if targets[i].Enabled {
			targets[i].X -= minX
			targets[i].Y -= minY
		}
	}
	return targets, nil
}

func (st displayState) resolve(m monitor, s domain.DisplayScreen) (target, error) {
	s.Rotate = cmp.Or(s.Rotate, xrandrNormal)
	if !slices.Contains(wlRotations[:], s.Rotate) {
		return target{}, fmt.Errorf("output %s: unknown rotation %q", s.Name, s.Rotate)
	}
	switch {
	case !st.scaled:
		s.Scale = 0
	case s.Scale <= 0:
		s.Scale = m.screen.Scale
	}
	if s.Width <= 0 || s.Height <= 0 {
		s.Width, s.Height = m.screen.Width, m.screen.Height
	}
	// An enabled monitor may report no mode (a custom one); leave it alone then.
	if (s.Width <= 0 || s.Height <= 0) && m.screen.Enabled {
		return target{DisplayScreen: s}, nil
	}
	mode, err := pickMode(m.modes, s.Width, s.Height, s.Refresh)
	if err != nil {
		return target{}, fmt.Errorf("output %s: %w", s.Name, err)
	}
	s.Width, s.Height, s.Refresh = mode.width, mode.height, mode.rate()
	return target{DisplayScreen: s, mode: mode}, nil
}

// pickMode returns the mode of the given size closest to refresh. Without a size
// or a refresh rate it favors the current mode, then the preferred one.
func pickMode(modes []videoMode, width, height int, refresh string) (videoMode, error) {
	var want float64
	if refresh != "" {
		var err error
		if want, err = strconv.ParseFloat(strings.TrimSuffix(refresh, "Hz"), 64); err != nil {
			return videoMode{}, fmt.Errorf("invalid refresh rate %q", refresh)
		}
	}
	rank := func(m videoMode) []float64 {
		var distance float64
		if want > 0 {
			// Rates are shown with two decimals, so closer values are equal.
			distance = math.Round(math.Abs(m.refresh-want) * 100)
		}
		flag := func(b bool) float64 {
			if b {
				return 0
			}
			return 1
		}
		return []float64{distance, flag(m.current), flag(m.preferred), flag(!m.variable), -m.refresh}
	}
	var fits []videoMode
	for _, m := range modes {
		if width <= 0 || height <= 0 || (m.width == width && m.height == height) {
			fits = append(fits, m)
		}
	}
	if len(fits) == 0 {
		if width <= 0 || height <= 0 {
			return videoMode{}, errors.New("no display modes reported")
		}
		return videoMode{}, fmt.Errorf("no %dx%d mode available", width, height)
	}
	return slices.MinFunc(fits, func(a, b videoMode) int { return slices.Compare(rank(a), rank(b)) }), nil
}

// matches reports whether screen already shows what t asks for.
func (st displayState) matches(screen domain.DisplayScreen, t target) bool {
	if screen.Enabled != t.Enabled {
		return false
	}
	if !t.Enabled {
		return true
	}
	return screen.X == t.X && screen.Y == t.Y &&
		screen.Width == t.Width && screen.Height == t.Height &&
		(t.Refresh == "" || screen.Refresh == t.Refresh) &&
		cmp.Or(screen.Rotate, xrandrNormal) == t.Rotate &&
		math.Abs(screen.Scale-t.Scale) < 0.01 &&
		(!st.hasPrimary || !t.Primary || screen.Primary)
}

func (st displayState) unchanged(targets []target) bool {
	for i, t := range targets {
		if !st.matches(st.monitors[i].screen, t) {
			return false
		}
	}
	return true
}

func (st displayState) describe(targets []target) []string {
	actions := make([]string, len(targets))
	for i, t := range targets {
		if !t.Enabled {
			actions[i] = "disable " + t.Name
			continue
		}
		a := "enable " + t.Name
		if t.Width > 0 {
			a += fmt.Sprintf(" %dx%d", t.Width, t.Height)
		}
		if t.Refresh != "" {
			a += " at " + t.Refresh + "Hz"
		}
		a += fmt.Sprintf(" position %d,%d rotation %s", t.X, t.Y, t.Rotate)
		if t.Scale > 0 {
			a += " scale " + strconv.FormatFloat(t.Scale, 'g', 4, 64)
		}
		if st.hasPrimary && t.Primary {
			a += " primary"
		}
		actions[i] = a
	}
	return actions
}

func (b *layoutBackend) Status() (domain.DisplayStatus, error) {
	st, err := b.query(false)
	if err != nil {
		return domain.DisplayStatus{}, err
	}
	status := domain.DisplayStatus{Backend: b.name, Outputs: st.outputs()}
	profiles, err := loadLayoutProfiles(b.profileDir)
	if err != nil {
		status.Warnings = []string{fmt.Sprintf("load display profiles: %v", err)}
		return status, nil
	}
	for _, p := range matchLayoutProfiles(st, profiles) {
		if targets, err := st.profileTargets(p, nil); err == nil && st.unchanged(targets) {
			status.ActiveProfile = p.name
			break
		}
	}
	return status, nil
}

func (b *layoutBackend) ListOutputs() ([]domain.DisplayOutput, error) {
	st, err := b.query(false)
	if err != nil {
		return nil, err
	}
	return st.outputs(), nil
}

func (b *layoutBackend) ListProfiles() ([]string, error) {
	profiles, err := loadLayoutProfiles(b.profileDir)
	if err != nil {
		return nil, err
	}
	return layoutProfileNames(profiles), nil
}

func (b *layoutBackend) DetectedProfiles(ignoreLid bool) ([]string, error) {
	st, err := b.query(ignoreLid)
	if err != nil {
		return nil, err
	}
	profiles, err := loadLayoutProfiles(b.profileDir)
	if err != nil {
		return nil, err
	}
	return layoutProfileNames(matchLayoutProfiles(st, profiles)), nil
}

func (b *layoutBackend) ApplyProfile(profile string, opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	p, err := loadLayoutProfile(b.profileDir, strings.TrimSpace(profile))
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	st, err := b.query(opts.IgnoreLid)
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	targets, err := st.profileTargets(p, opts.Skip)
	if err != nil {
		return domain.DisplayApplyResult{Profile: p.name, DryRun: opts.DryRun}, fmt.Errorf("apply profile %q: %w", p.name, err)
	}
	return st.applyProfile(p.name, targets, opts)
}

func (st displayState) applyProfile(name string, targets []target, opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	res := domain.DisplayApplyResult{Profile: name, DryRun: opts.DryRun, Actions: st.describe(targets)}
	if !opts.DryRun {
		if err := st.apply(targets); err != nil {
			return res, fmt.Errorf("apply profile %q: %w", name, err)
		}
	}
	res.Changed = true
	return res, nil
}

func (b *layoutBackend) AutoProfile(opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	st, err := b.query(opts.IgnoreLid)
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	profiles, err := loadLayoutProfiles(b.profileDir)
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	var chosen layoutProfile
	fallback := false
	if matched := matchLayoutProfiles(st, profiles); len(matched) > 0 {
		chosen = matched[0]
	} else if def := strings.TrimSpace(opts.DefaultProfile); def != "" {
		if chosen, err = loadLayoutProfile(b.profileDir, def); err != nil {
			return domain.DisplayApplyResult{}, fmt.Errorf("default profile %q: %w", def, err)
		}
		fallback = true
	} else {
		return domain.DisplayApplyResult{DryRun: opts.DryRun}, nil
	}

	targets, err := st.profileTargets(chosen, opts.Skip)
	if err != nil {
		res := domain.DisplayApplyResult{Profile: chosen.name, Fallback: fallback, DryRun: opts.DryRun}
		return res, fmt.Errorf("apply profile %q: %w", chosen.name, err)
	}
	if !opts.Force && st.unchanged(targets) {
		return domain.DisplayApplyResult{Profile: chosen.name, Fallback: fallback, DryRun: opts.DryRun}, nil
	}
	res, err := st.applyProfile(chosen.name, targets, opts)
	res.Fallback = fallback
	return res, err
}

func (b *layoutBackend) SaveProfile(profile string, force, ignoreLid bool) error {
	st, err := b.query(ignoreLid)
	if err != nil {
		return err
	}
	return saveLayoutProfile(b.profileDir, strings.TrimSpace(profile), st, force)
}

func (b *layoutBackend) RemoveProfile(profile string) error {
	return removeLayoutProfile(b.profileDir, strings.TrimSpace(profile))
}

func (b *layoutBackend) GetLayout(ignoreLid bool) ([]domain.DisplayScreen, error) {
	st, err := b.query(ignoreLid)
	if err != nil {
		return nil, err
	}
	return st.screens(), nil
}

func (b *layoutBackend) ApplyLayout(screens []domain.DisplayScreen, ignoreLid bool) error {
	st, err := b.query(ignoreLid)
	if err != nil {
		return err
	}
	targets, err := st.targets(screens)
	if err != nil {
		return err
	}
	if err := st.apply(targets); err != nil {
		return fmt.Errorf("apply layout: %w", err)
	}
	return nil
}
