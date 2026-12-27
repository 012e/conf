package domain

// BrightnessState reports backlight level in percent and raw units.
type BrightnessState struct {
	Device  string `json:"device"`
	Percent int    `json:"percent"`
	Raw     int    `json:"raw"`
	Max     int    `json:"max"`
}

// Backlight controls display brightness.
type Backlight interface {
	GetBrightness() (BrightnessState, error)
	SetBrightness(spec string) (BrightnessState, error)
}
