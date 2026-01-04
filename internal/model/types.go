package model

// DeviceProfile defines the type of virtual device to create
type DeviceProfile string

const (
	ProfileXbox DeviceProfile = "xbox"
)

// PhysicalDevice represents a physical input device
type PhysicalDevice struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Uniq     string `json:"uniq"`
	Vendor   uint16 `json:"vendor"`
	Product  uint16 `json:"product"`
	Bustype  uint16 `json:"bustype"`
}

// VirtualDevice represents a configured virtual device
type VirtualDevice struct {
	ID           string          `json:"id"`
	Profile      DeviceProfile   `json:"profile"`
	Physical     *PhysicalDevice `json:"physical,omitempty"`
	Mapping      string          `json:"mapping"`
	KernelName   string          `json:"kernel_name,omitempty"`    // Actual name registered with the kernel
	KernelPath   string          `json:"kernel_path,omitempty"`    // Kernel-assigned event device path (e.g., /dev/input/event3)
	JoystickPath string          `json:"joystick_path,omitempty"`  // Kernel-assigned joystick path (e.g., /dev/input/js1)
}

// DeviceState represents the runtime state of a virtual device
type DeviceState int

const (
	StateInit DeviceState = iota
	StateRunning
	StateDisconnected
	StateReattaching
)

func (s DeviceState) String() string {
	switch s {
	case StateInit:
		return "INIT"
	case StateRunning:
		return "RUNNING"
	case StateDisconnected:
		return "DISCONNECTED"
	case StateReattaching:
		return "REATTACHING"
	default:
		return "UNKNOWN"
	}
}
