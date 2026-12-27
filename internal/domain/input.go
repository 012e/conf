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

// Keyboard controls keyboard layout and options.
type Keyboard interface {
	GetKeyboard() (KeyboardState, error)
	SetKeyboardLayout(layout, variant string) (KeyboardState, error)
	SetKeyboardOptions(options string) (KeyboardState, error)
}
