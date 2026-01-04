package tui

import (
	"os"

	"github.com/christhomas/veejay/internal/model"
	"gopkg.in/yaml.v3"
)

// Config represents the YAML configuration file
type Config struct {
	Version int             `yaml:"version"`
	Devices []VirtualDevice `yaml:"devices"`
}

// VirtualDevice represents a virtual device configuration
type VirtualDevice struct {
	ID           string                 `yaml:"id"`
	Profile      model.DeviceProfile    `yaml:"profile"`
	Physical     *PhysicalDeviceConfig  `yaml:"physical,omitempty"`
	Mapping      string                 `yaml:"mapping"`
	KernelName   string                 `yaml:"kernel_name,omitempty"`   // Actual name registered with kernel
	KernelPath   string                 `yaml:"kernel_path,omitempty"`   // Kernel-assigned event device path
	JoystickPath string                 `yaml:"joystick_path,omitempty"` // Kernel-assigned joystick path
}

// PhysicalDeviceConfig represents physical device attachment
type PhysicalDeviceConfig struct {
	Path     string `yaml:"path"`
	NameHint string `yaml:"name_hint,omitempty"`
	UniqHint string `yaml:"uniq_hint,omitempty"`
}

// LoadConfig loads configuration from a YAML file
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty config if file doesn't exist
			return &Config{
				Version: 1,
				Devices: []VirtualDevice{},
			}, nil
		}
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	if cfg.Devices == nil {
		cfg.Devices = []VirtualDevice{}
	}

	return &cfg, nil
}

// SaveConfig saves configuration to a YAML file
func SaveConfig(path string, cfg *Config) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0644)
}
