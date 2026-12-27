package domain

// NotifyStatus summarizes notification daemon state.
type NotifyStatus struct {
	Backend string `json:"backend"`
	Paused  bool   `json:"paused"`
}

// Notify controls notification pause state and dismissal.
type Notify interface {
	Status() (NotifyStatus, error)
	SetPaused(mode string) (bool, error)
	CloseAll() error
}
