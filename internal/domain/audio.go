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
