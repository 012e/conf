package domain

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
