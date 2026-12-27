package domain

// AudioDevice represents a playback sink or capture source.
type AudioDevice struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Volume      int    `json:"volume"`
	Muted       bool   `json:"muted"`
	Default     bool   `json:"default"`
}

// AudioStatus summarizes the default output and input state.
type AudioStatus struct {
	Backend  string       `json:"backend"`
	Sink     *AudioDevice `json:"sink,omitempty"`
	Source   *AudioDevice `json:"source,omitempty"`
	Volume   int          `json:"volume"`
	Muted    bool         `json:"muted"`
	Warnings []string     `json:"warnings,omitempty"`
}

// Audio controls system volume, mute state, and listing playback sinks.
type Audio interface {
	Status() (AudioStatus, error)
	SetVolume(spec string) (int, error)
	SetMute(mode string) (bool, error)
	ListSinks() ([]AudioDevice, error)
}

// AudioSwitcher manages capture sources and default sink/source selection.
type AudioSwitcher interface {
	ListSources() ([]AudioDevice, error)
	SetDefaultSink(query string) (AudioDevice, error)
	SetDefaultSource(query string) (AudioDevice, error)
}

// DisplayOutput describes a monitor output reported by the display server.
type DisplayOutput struct {
	Name       string `json:"name"`
	Connected  bool   `json:"connected"`
	Primary    bool   `json:"primary"`
	Resolution string `json:"resolution,omitempty"`
	Position   string `json:"position,omitempty"`
	Refresh    string `json:"refresh,omitempty"`
}

// DPMSState reports Display Power Management Signaling state.
type DPMSState struct {
	Enabled     bool   `json:"enabled"`
	Monitor     string `json:"monitor,omitempty"`
	StandbySec  int    `json:"standby_sec"`
	SuspendSec  int    `json:"suspend_sec"`
	OffSec      int    `json:"off_sec"`
	ScreenSaver bool   `json:"screensaver_enabled"`
}

// BrightnessState reports backlight level in percent and raw units.
type BrightnessState struct {
	Device  string `json:"device"`
	Percent int    `json:"percent"`
	Raw     int    `json:"raw"`
	Max     int    `json:"max"`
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

// DisplayStatus summarizes outputs, active profile, DPMS, and backlight.
type DisplayStatus struct {
	Backend       string           `json:"backend"`
	Outputs       []DisplayOutput  `json:"outputs"`
	ActiveProfile string           `json:"active_profile,omitempty"`
	DPMS          *DPMSState       `json:"dpms,omitempty"`
	Brightness    *BrightnessState `json:"brightness,omitempty"`
	Warnings      []string         `json:"warnings,omitempty"`
}

// Display controls outputs and monitor profiles.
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

// DPMS controls Display Power Management Signaling and screensaver settings.
type DPMS interface {
	GetDPMS() (DPMSState, error)
	SetDPMS(mode string) (DPMSState, error)
	SetScreenSaver(mode string) (DPMSState, error)
}

// Backlight controls display brightness.
type Backlight interface {
	GetBrightness() (BrightnessState, error)
	SetBrightness(spec string) (BrightnessState, error)
}

// InputDevice describes a pointer or keyboard device.
type InputDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Role string `json:"role"`
}

// KeyboardState describes active XKB settings.
type KeyboardState struct {
	Rules   string `json:"rules,omitempty"`
	Model   string `json:"model,omitempty"`
	Layout  string `json:"layout,omitempty"`
	Variant string `json:"variant,omitempty"`
	Options string `json:"options,omitempty"`
}

// Input controls pointer/touchpad devices and properties.
type Input interface {
	ListDevices() ([]InputDevice, error)
	GetProperty(deviceQuery, propName string) (InputDevice, string, string, error)
	SetProperty(deviceQuery, propName, value string) (InputDevice, string, string, error)
	ToggleProperty(deviceQuery, propName string) (InputDevice, string, string, error)
}

// Keyboard controls XKB keyboard layout and options.
type Keyboard interface {
	GetKeyboard() (KeyboardState, error)
	SetKeyboardLayout(layout, variant string) (KeyboardState, error)
	SetKeyboardOptions(options string) (KeyboardState, error)
}

// PowerStatus summarizes active and available power profiles.
type PowerStatus struct {
	Backend  string   `json:"backend"`
	Profile  string   `json:"profile"`
	Profiles []string `json:"profiles"`
	Warnings []string `json:"warnings,omitempty"`
}

// Power manages system power profiles.
type Power interface {
	Status() (PowerStatus, error)
	SetProfile(profile string) (string, error)
}

// NetConnection represents an active network connection.
type NetConnection struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Device string `json:"device"`
}

// NetStatus summarizes active network connections.
type NetStatus struct {
	Backend string          `json:"backend"`
	Active  []NetConnection `json:"active"`
}

// Net inspects network connections.
type Net interface {
	Status() (NetStatus, error)
}

// BluetoothStatus summarizes the default Bluetooth controller state.
type BluetoothStatus struct {
	Backend    string `json:"backend"`
	Controller string `json:"controller,omitempty"`
	Name       string `json:"name,omitempty"`
	Powered    bool   `json:"powered"`
}

// Bluetooth manages controller power state.
type Bluetooth interface {
	Status() (BluetoothStatus, error)
	SetPower(mode string) (BluetoothStatus, error)
}

// NotifyStatus summarizes notification daemon state.
type NotifyStatus struct {
	Backend string `json:"backend"`
	Paused  bool   `json:"paused"`
}

// Notify controls the notification daemon.
type Notify interface {
	Status() (NotifyStatus, error)
	SetPaused(mode string) (bool, error)
	CloseAll() error
}
