package domain

// DisplayOutput describes a monitor output reported by the display server.
type DisplayOutput struct {
	Name       string `json:"name"`
	Connected  bool   `json:"connected"`
	Primary    bool   `json:"primary"`
	Resolution string `json:"resolution,omitempty"`
	Position   string `json:"position,omitempty"`
	Refresh    string `json:"refresh,omitempty"`
}

// DisplayApplyOptions configures monitor profile application and auto-switching.
type DisplayApplyOptions struct {
	DefaultProfile string   `json:"default_profile,omitempty"`
	Force          bool     `json:"force,omitempty"`
	DryRun         bool     `json:"dry_run,omitempty"`
	IgnoreLid      bool     `json:"ignore_lid,omitempty"`
	Skip           []string `json:"skip,omitempty"`
}

// DisplayApplyResult reports the outcome of applying or auto-selecting a display profile.
type DisplayApplyResult struct {
	Profile  string   `json:"profile,omitempty"`
	Changed  bool     `json:"changed"`
	Fallback bool     `json:"fallback,omitempty"`
	DryRun   bool     `json:"dry_run,omitempty"`
	Actions  []string `json:"actions,omitempty"`
}

// DisplayStatus summarizes connected outputs and active monitor profile.
type DisplayStatus struct {
	Backend       string          `json:"backend"`
	Outputs       []DisplayOutput `json:"outputs"`
	ActiveProfile string          `json:"active_profile,omitempty"`
	Warnings      []string        `json:"warnings,omitempty"`
}

// DisplayScreen describes the geometry and rotation of a connected monitor for layout editing.
type DisplayScreen struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Primary bool   `json:"primary"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Refresh string `json:"refresh,omitempty"`
	Rotate  string `json:"rotate,omitempty"`
}

// EffectiveSize returns the screen dimensions after applying rotation.
func (s DisplayScreen) EffectiveSize() (int, int) {
	if s.Rotate == "left" || s.Rotate == "right" {
		return s.Height, s.Width
	}
	return s.Width, s.Height
}

// Display controls monitor outputs and saved layout profiles.
type Display interface {
	Status() (DisplayStatus, error)
	ListOutputs() ([]DisplayOutput, error)
	ListProfiles() ([]string, error)
	DetectedProfiles(ignoreLid bool) ([]string, error)
	ApplyProfile(profile string, opts DisplayApplyOptions) (DisplayApplyResult, error)
	AutoProfile(opts DisplayApplyOptions) (DisplayApplyResult, error)
	SaveProfile(profile string, force, ignoreLid bool) error
	RemoveProfile(profile string) error
}

// DisplayArranger is an optional extension implemented by display backends that
// support reading and applying live multi-monitor arrangements.
type DisplayArranger interface {
	GetLayout(ignoreLid bool) ([]DisplayScreen, error)
	ApplyLayout(screens []DisplayScreen, ignoreLid bool) error
}
