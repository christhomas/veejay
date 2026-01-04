package config

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/christhomas/veejay/internal/model"
)

// Config represents the daemon configuration
type Config struct {
	Version int                    `json:"version"`
	Devices []model.VirtualDevice  `json:"devices"`
}

// DefaultPath returns the default configuration file path
func DefaultPath() string {
	// Development path: ./veejay.json
	// Production path (later): /etc/veejay.json
	return "./veejay.json"
}

// Load reads configuration from the specified path
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return default empty config if file doesn't exist
			return &Config{
				Version: 1,
				Devices: []model.VirtualDevice{},
			}, nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	// Validate config version
	if cfg.Version != 1 {
		return nil, fmt.Errorf("unsupported config version: %d", cfg.Version)
	}

	return &cfg, nil
}

// Save writes configuration to the specified path
// Note: Runtime fields (KernelName, KernelPath, JoystickPath) are saved but will be
// refreshed from the kernel when the daemon starts, so saved values are historical only
func Save(cfg *Config, path string) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}

	return nil
}

// AddDevice adds a virtual device to the configuration
func (c *Config) AddDevice(dev model.VirtualDevice) error {
	// Check for duplicate ID
	for _, d := range c.Devices {
		if d.ID == dev.ID {
			return fmt.Errorf("device %s already exists", dev.ID)
		}
	}
	c.Devices = append(c.Devices, dev)
	return nil
}

// RemoveDevice removes a virtual device from the configuration
func (c *Config) RemoveDevice(id string) error {
	for i, d := range c.Devices {
		if d.ID == id {
			c.Devices = append(c.Devices[:i], c.Devices[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("device %s not found", id)
}

// GetDevice returns a virtual device by ID
func (c *Config) GetDevice(id string) (*model.VirtualDevice, error) {
	for i := range c.Devices {
		if c.Devices[i].ID == id {
			return &c.Devices[i], nil
		}
	}
	return nil, fmt.Errorf("device %s not found", id)
}

// UpdateDevice updates a virtual device in the configuration
func (c *Config) UpdateDevice(dev model.VirtualDevice) error {
	for i := range c.Devices {
		if c.Devices[i].ID == dev.ID {
			c.Devices[i] = dev
			return nil
		}
	}
	return fmt.Errorf("device %s not found", dev.ID)
}
