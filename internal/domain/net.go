package domain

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
