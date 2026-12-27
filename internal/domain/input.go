package domain

// InputDevice describes a pointer or keyboard device.
type InputDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Role string `json:"role"`
}

// KeyboardState describes active keyboard layout settings.
type KeyboardState struct {
	Backend string `json:"backend,omitempty"`
	Rules   string `json:"rules,omitempty"`
	Model   string `json:"model,omitempty"`
	Layout  string `json:"layout,omitempty"`
	Variant string `json:"variant,omitempty"`
	Options string `json:"options,omitempty"`
}

// Pointer controls pointer/touchpad devices and properties.
type Pointer interface {
	ListDevices() ([]InputDevice, error)
	GetProperty(deviceQuery, propName string) (InputDevice, string, string, error)
	SetProperty(deviceQuery, propName, value string) (InputDevice, string, string, error)
	ToggleProperty(deviceQuery, propName string) (InputDevice, string, string, error)
}

// KeyboardOption describes an available or active keyboard option.
type KeyboardOption struct {
	Name        string `json:"name"`
	Category    string `json:"category,omitempty"`
	Group       string `json:"group,omitempty"`
	Description string `json:"description,omitempty"`
	Exclusive   bool   `json:"exclusive,omitempty"`
	Active      bool   `json:"active,omitempty"`
}

// Keyboard controls keyboard layout and options.
type Keyboard interface {
	GetKeyboard() (KeyboardState, error)
	SetKeyboardLayout(layout, variant string) (KeyboardState, error)
	SetKeyboardOptions(options string) (KeyboardState, error)
}

// KeyboardRepeatState describes keyboard auto-repeat settings.
type KeyboardRepeatState struct {
	Backend string `json:"backend,omitempty"`
	Enabled bool   `json:"enabled"`
	DelayMs int    `json:"delay_ms"`
	RateHz  int    `json:"rate_hz"`
}

// KeyboardOptionCatalog is an optional capability for backends that can list
// available keyboard options with human-readable descriptions.
type KeyboardOptionCatalog interface {
	ListKeyboardOptions() ([]KeyboardOption, error)
}

// KeyboardRepeat is an optional capability for backends that can read and
// configure keyboard auto-repeat delay and rate.
type KeyboardRepeat interface {
	GetKeyboardRepeat() (KeyboardRepeatState, error)
	SetKeyboardRepeat(delayMs, rateHz int) (KeyboardRepeatState, error)
}
