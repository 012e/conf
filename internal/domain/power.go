package domain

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
