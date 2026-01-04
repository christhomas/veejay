package evdev

import (
	"bufio"
	"os"
	"strings"
)

// DeviceHandlers contains the event and joystick device paths
type DeviceHandlers struct {
	EventPath string   // e.g., "/dev/input/event3"
	JsPath    string   // e.g., "/dev/input/js1"
	Handlers  []string // Raw handler list
}

// FindDeviceByName searches /proc/bus/input/devices for a device by name
// and returns its handler paths (event and js devices)
func FindDeviceByName(deviceName string) (*DeviceHandlers, error) {
	file, err := os.Open("/proc/bus/input/devices")
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	var currentName string
	var handlers []string

	for scanner.Scan() {
		line := scanner.Text()

		// Name line: N: Name="Device Name"
		if strings.HasPrefix(line, "N: Name=") {
			// Extract name between quotes
			start := strings.Index(line, "\"")
			end := strings.LastIndex(line, "\"")
			if start >= 0 && end > start {
				currentName = line[start+1 : end]
			}
		}

		// Handlers line: H: Handlers=event3 js1 mouse0
		if strings.HasPrefix(line, "H: Handlers=") {
			if currentName == deviceName {
				// Extract handlers
				handlersStr := strings.TrimPrefix(line, "H: Handlers=")
				handlers = strings.Fields(handlersStr)

				// Build result
				result := &DeviceHandlers{
					Handlers: handlers,
				}

				// Find event and js devices
				for _, h := range handlers {
					if strings.HasPrefix(h, "event") {
						result.EventPath = "/dev/input/" + h
					}
					if strings.HasPrefix(h, "js") {
						result.JsPath = "/dev/input/" + h
					}
				}

				return result, nil
			}
		}

		// Empty line indicates end of device block
		if line == "" {
			currentName = ""
			handlers = nil
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	// Device not found
	return nil, nil
}
