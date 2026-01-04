package tui

import (
	"fmt"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/christhomas/veejay/internal/evdev"
	"github.com/christhomas/veejay/internal/ipc"
	"github.com/christhomas/veejay/internal/model"
)

// daemonShutdownMsg is sent when the daemon notifies us of shutdown
type daemonShutdownMsg struct{}

// daemonHealthCheckMsg is sent periodically to check daemon health
type daemonHealthCheckMsg struct {
	isAlive bool
}

// ViewState represents the current view in the TUI
type ViewState int

const (
	ViewMain ViewState = iota
	ViewCreate
	ViewEdit
	ViewDelete
	ViewConfirm
	ViewMonitor
	ViewMonitorSelect
)

// PendingAction represents an action waiting for confirmation
type PendingAction struct {
	actionType string      // "create", "edit", "delete"
	device     VirtualDevice
	oldDevice  *VirtualDevice // For edits, store original
}

// eventStreamMsg carries an event from the monitored device
type eventStreamMsg struct {
	deviceID string
	event    *evdev.InputEvent
	err      error
}

// eventBatchTickMsg signals it's time to read more events
type eventBatchTickMsg struct{}

// monitorState holds the state while monitoring a device
type monitorState struct {
	deviceID    string
	devicePath  string
	deviceConfig VirtualDevice // Full device configuration
	reader      *evdev.Reader
	events      []string
	maxEvents   int
	isRunning   bool
	eventBuffer []string // Buffer for batching display updates
}

// Model represents the state of the TUI application
type Model struct {
	config       *Config
	configPath   string
	state        ViewState
	cursor       int
	selectedItem int
	creating     createState
	pending      *PendingAction
	monitoring   monitorState
	client       *ipc.Client
	err          error
	message      string
}

// createState holds the state while creating a new device
type createState struct {
	id              string
	profile         model.DeviceProfile
	physicalDevices []model.PhysicalDevice
	selectedDevice  int
	step            int // 0 = select profile, 1 = select physical device, 2 = confirm
}

// NewModel creates a new TUI model (requires daemon connection)
func NewModel(configPath string) (*Model, error) {
	// Connect to daemon (required)
	client := ipc.NewClient(ipc.DefaultSocketPath())
	if err := client.Connect(); err != nil {
		return nil, fmt.Errorf("failed to connect to daemon (is veejayd running?): %w", err)
	}
	
	// Load config from daemon
	resp, err := client.ListVirtual()
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("failed to list virtual devices: %w", err)
	}
	
	// Convert daemon response to config format
	cfg := &Config{
		Version: 1,
		Devices: make([]VirtualDevice, len(resp.Devices)),
	}
	for i, dev := range resp.Devices {
		cfg.Devices[i] = VirtualDevice{
			ID:           dev.ID,
			Profile:      dev.Profile,
			Mapping:      dev.Mapping,
			KernelName:   dev.KernelName,
			KernelPath:   dev.KernelPath,
			JoystickPath: dev.JoystickPath,
		}
		if dev.Physical != nil {
			cfg.Devices[i].Physical = &PhysicalDeviceConfig{
				Path:     dev.Physical.Path,
				NameHint: dev.Physical.Name,
				UniqHint: dev.Physical.Uniq,
			}
		}
	}

	return &Model{
		config:     cfg,
		configPath: configPath,
		state:      ViewMain,
		cursor:     0,
		client:     client,
		creating: createState{
			profile: model.ProfileXbox,
			step:    0,
		},
		monitoring: monitorState{
			maxEvents: 50, // Keep last 50 events
		},
	}, nil
}

// Init initializes the model
func (m Model) Init() tea.Cmd {
	// Start periodic health check to detect daemon disconnection
	return checkDaemonHealthCmd(m.client)
}

// checkDaemonHealthCmd creates a command that checks daemon health
func checkDaemonHealthCmd(client *ipc.Client) tea.Cmd {
	return func() tea.Msg {
		// Try to ping the daemon
		if err := client.Ping(); err != nil {
			// Daemon is unreachable
			return daemonHealthCheckMsg{isAlive: false}
		}
		// Daemon is still alive
		return daemonHealthCheckMsg{isAlive: true}
	}
}

// Cleanup closes resources
func (m *Model) Cleanup() {
	if m.client != nil {
		m.client.Close()
	}
}

// Update handles messages and updates the model
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Check if we have a daemon connection error
	if m.err != nil {
		// Connection errors mean daemon is gone, just show error and allow quit
		return m, nil
	}

	switch msg := msg.(type) {
	case eventBatchTickMsg:
		// Flush buffer to display on each tick
		if m.state == ViewMonitor && m.monitoring.isRunning {
			// Flush event buffer to display list
			if len(m.monitoring.eventBuffer) > 0 {
				m.monitoring.events = append(m.monitoring.events, m.monitoring.eventBuffer...)
				m.monitoring.eventBuffer = nil
				
				// Keep only the last maxEvents
				if len(m.monitoring.events) > m.monitoring.maxEvents {
					m.monitoring.events = m.monitoring.events[len(m.monitoring.events)-m.monitoring.maxEvents:]
				}
			}
			
			// Schedule event read in background
			return m, tea.Batch(
				readEventCmd(m.monitoring.reader, m.monitoring.deviceID),
				tea.Tick(50*time.Millisecond, func(t time.Time) tea.Msg {
					return eventBatchTickMsg{}
				}),
			)
		}
		
	case eventStreamMsg:
		// Handle incoming events from the monitored device
		if m.state == ViewMonitor && msg.deviceID == m.monitoring.deviceID {
			if msg.err != nil {
				m.stopMonitoring()
				m.message = fmt.Sprintf("Monitoring stopped: %v", msg.err)
				m.state = ViewMain
				m.cursor = 0
				return m, nil
			}
			
			// Add event to buffer (will be flushed on next tick)
			eventStr := formatEvent(msg.event)
			m.monitoring.eventBuffer = append(m.monitoring.eventBuffer, eventStr)
			
			// Don't immediately read more - let the ticker handle it
			// This prevents flooding the message queue
			return m, nil
		}
		
	case daemonHealthCheckMsg:
		if !msg.isAlive {
			// Daemon is dead, show error and quit
			m.err = fmt.Errorf("daemon has shut down")
			m.stopMonitoring()
			return m, tea.Quit
		}
		// Daemon is alive, schedule next health check in 2 seconds
		return m, tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
			return checkDaemonHealthCmd(m.client)()
		})
		
	case daemonShutdownMsg:
		// Daemon has notified us of shutdown
		m.err = fmt.Errorf("daemon has shut down")
		m.stopMonitoring()
		return m, tea.Quit
		
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if m.state == ViewMain {
				m.stopMonitoring()
				m.Cleanup()
				return m, tea.Quit
			}
			// In other views, return to main
			m.stopMonitoring()
			m.state = ViewMain
			m.cursor = 0
			m.pending = nil
			m.message = ""
			return m, nil

		case "esc":
			if m.state != ViewMain {
				m.stopMonitoring()
				m.state = ViewMain
				m.cursor = 0
				m.pending = nil
				m.message = ""
			}
			return m, nil

		case "up", "k":
			switch m.state {
			case ViewMain:
				// In main menu, skip hidden options (1=Edit, 2=Delete, 3=Monitor) when no devices
				if len(m.config.Devices) == 0 && m.cursor == 4 {
					// Jump from Quit (4) directly to Create (0)
					m.cursor = 0
				} else if m.cursor > 0 {
					m.cursor--
				}
			default:
				if m.cursor > 0 {
					m.cursor--
				}
			}

		case "down", "j":
			switch m.state {
			case ViewMain:
				// Main menu has 5 options: Create, Edit, Delete, Monitor, Quit
				if len(m.config.Devices) == 0 {
					// Only Create (0) and Quit (4) are available
					if m.cursor == 0 {
						m.cursor = 4 // Jump from Create to Quit
					}
					// If cursor is already at 4, don't move
				} else {
					// All options available
					maxCursor := 4
					if m.cursor < maxCursor {
						m.cursor++
					}
				}
			case ViewEdit, ViewDelete, ViewMonitorSelect:
				if m.cursor < len(m.config.Devices)-1 {
					m.cursor++
				}
			case ViewCreate:
				if m.creating.step == 1 {
					// In device selection
					maxCursor := len(m.creating.physicalDevices) - 1
					if m.cursor < maxCursor {
						m.cursor++
					}
				}
			case ViewConfirm:
				// Toggle between Yes (0) and No (1)
				if m.cursor < 1 {
					m.cursor++
				}
			}

		case "y":
			if m.state == ViewConfirm {
				// Quick yes
				m.cursor = 0
				return m.handleEnter()
			}

		case "n":
			if m.state == ViewConfirm {
				// Quick no
				m.cursor = 1
				return m.handleEnter()
			}

		case "enter":
			return m.handleEnter()
		}

	case tea.WindowSizeMsg:
		// Handle window resize if needed
	}

	return m, nil
}

// handleEnter processes the enter key based on current state
func (m Model) handleEnter() (tea.Model, tea.Cmd) {
	switch m.state {
	case ViewMain:
		switch m.cursor {
		case 0: // Create
			// Load available physical devices
			devices, err := evdev.ListDevices()
			if err != nil {
				m.err = fmt.Errorf("failed to list physical devices: %w", err)
				return m, nil
			}
			
			m.state = ViewCreate
			m.creating = createState{
				profile:         model.ProfileXbox,
				physicalDevices: devices,
				selectedDevice:  -1, // -1 means no device selected
				step:            0,
			}
			m.cursor = 0
		case 1: // Edit
			if len(m.config.Devices) > 0 {
				m.state = ViewEdit
				m.cursor = 0
			}
		case 2: // Delete
			if len(m.config.Devices) > 0 {
				m.state = ViewDelete
				m.cursor = 0
			}
		case 3: // Monitor
			if len(m.config.Devices) > 0 {
				m.state = ViewMonitorSelect
				m.cursor = 0
			}
		case 4: // Quit
			m.Cleanup()
			return m, tea.Quit
		}

	case ViewEdit:
		if m.cursor < len(m.config.Devices) {
			// For now, just show device details and return to main
			m.selectedItem = m.cursor
			m.state = ViewMain
			m.cursor = 0
		}

	case ViewDelete:
		if m.cursor < len(m.config.Devices) {
			// Store device for deletion confirmation
			m.pending = &PendingAction{
				actionType: "delete",
				device:     m.config.Devices[m.cursor],
			}
			m.state = ViewConfirm
			m.cursor = 0
		}

	case ViewCreate:
		// Create logic will be in a separate method
		return m.handleCreate()
		
	case ViewMonitorSelect:
		if m.cursor < len(m.config.Devices) {
			// Start monitoring the selected device
			return m.startMonitoring(m.config.Devices[m.cursor])
		}
		
	case ViewConfirm:
		return m.handleConfirm()
	}

	return m, nil
}

// handleConfirm processes the confirmation choice
func (m Model) handleConfirm() (tea.Model, tea.Cmd) {
	if m.pending == nil {
		m.state = ViewMain
		m.cursor = 0
		return m, nil
	}

	// cursor 0 = Yes, cursor 1 = No
	if m.cursor == 1 {
		// User said no, discard changes
		m.pending = nil
		m.state = ViewMain
		m.cursor = 0
		m.message = ""
		return m, nil
	}

	// User said yes, apply the action
	switch m.pending.actionType {
	case "create":
		// Send to daemon - daemon will query device info from kernel for security
		req := ipc.CreateVirtualRequest{
			ID:      m.pending.device.ID,
			Profile: m.pending.device.Profile,
		}
		
		// Only send physical device path - daemon queries all other info from kernel
		if m.pending.device.Physical != nil {
			req.PhysicalPath = m.pending.device.Physical.Path
		}
		
		if err := m.client.CreateVirtual(req); err != nil {
			m.err = fmt.Errorf("failed to create device (daemon may have disconnected): %w", err)
			return m, nil
		}

		// Save config in daemon
		if err := m.client.SaveConfig(); err != nil {
			m.message = fmt.Sprintf("⚠ Warning: Failed to save config: %v", err)
		}

		// Reload device list from daemon to get kernel paths
		if err := m.reloadDevices(); err != nil {
			m.message += fmt.Sprintf("\n⚠ Warning: Failed to reload device list: %v", err)
		} else {
			// Find the newly created device and show its kernel path
			for _, dev := range m.config.Devices {
				if dev.ID == m.pending.device.ID {
					m.message = fmt.Sprintf("✓ Device %s created successfully", dev.ID)
					if dev.KernelPath != "" {
						m.message += fmt.Sprintf("\n  Output device: %s", dev.KernelPath)
						if dev.JoystickPath != "" {
							m.message += fmt.Sprintf(" (%s)", dev.JoystickPath)
						}
					}
					if dev.Physical != nil {
						m.message += fmt.Sprintf("\n  Input device: %s", dev.Physical.Path)
					}
					break
				}
			}
		}

	case "delete":
		// Send delete to daemon
		req := ipc.RemoveVirtualRequest{
			ID: m.pending.device.ID,
		}
		if err := m.client.RemoveVirtual(req); err != nil {
			m.err = fmt.Errorf("failed to delete device (daemon may have disconnected): %w", err)
			return m, nil
		}

		// Save config in daemon
		if err := m.client.SaveConfig(); err != nil {
			m.message = fmt.Sprintf("⚠ Device deleted but failed to save config: %v", err)
		} else {
			m.message = fmt.Sprintf("✓ Device %s deleted successfully", m.pending.device.ID)
		}

		// Reload device list from daemon
		if err := m.reloadDevices(); err != nil {
			m.message += fmt.Sprintf("\n⚠ Warning: Failed to reload device list: %v", err)
		}

	case "edit":
		// TODO: Implement edit functionality
		m.message = "Edit functionality coming soon"
	}

	m.pending = nil
	m.state = ViewMain
	m.cursor = 0
	return m, nil
}

// handleCreate handles device creation flow
func (m Model) handleCreate() (tea.Model, tea.Cmd) {
	switch m.creating.step {
	case 0: // Profile selection - skip for now, just use xbox
		m.creating.step = 1
		m.cursor = 0
		return m, nil
		
	case 1: // Physical device selection
		if len(m.creating.physicalDevices) == 0 {
			m.err = fmt.Errorf("no physical devices available")
			return m, nil
		}
		
		if m.cursor < len(m.creating.physicalDevices) {
			m.creating.selectedDevice = m.cursor
		} else {
			// Shouldn't happen, but safety check
			m.creating.selectedDevice = 0
		}
		m.creating.step = 2
		m.cursor = 0
		return m, nil
		
	case 2: // Review - go to confirmation
		// Validate that a device was selected
		if m.creating.selectedDevice < 0 || m.creating.selectedDevice >= len(m.creating.physicalDevices) {
			m.err = fmt.Errorf("no physical device selected")
			return m, nil
		}
		
		// Create the device configuration
		newDevice := VirtualDevice{
			ID:      fmt.Sprintf("vj%d", len(m.config.Devices)),
			Profile: model.ProfileXbox,
			Mapping: "passthrough",
		}
		
		// Attach the selected physical device
		physDev := m.creating.physicalDevices[m.creating.selectedDevice]
		newDevice.Physical = &PhysicalDeviceConfig{
			Path:     physDev.Path,
			NameHint: physDev.Name,
			UniqHint: physDev.Uniq,
		}

		// Store as pending action
		m.pending = &PendingAction{
			actionType: "create",
			device:     newDevice,
		}
		m.state = ViewConfirm
		m.cursor = 0
		return m, nil
	}

	return m, nil
}

// reloadDevices reloads the device list from the daemon
func (m *Model) reloadDevices() error {
	resp, err := m.client.ListVirtual()
	if err != nil {
		return err
	}

	m.config.Devices = make([]VirtualDevice, len(resp.Devices))
	for i, dev := range resp.Devices {
		m.config.Devices[i] = VirtualDevice{
			ID:           dev.ID,
			Profile:      dev.Profile,
			Mapping:      dev.Mapping,
			KernelName:   dev.KernelName,
			KernelPath:   dev.KernelPath,
			JoystickPath: dev.JoystickPath,
		}
		if dev.Physical != nil {
			m.config.Devices[i].Physical = &PhysicalDeviceConfig{
				Path:     dev.Physical.Path,
				NameHint: dev.Physical.Name,
				UniqHint: dev.Physical.Uniq,
			}
		}
	}

	return nil
}

// startMonitoring begins monitoring events from a virtual device
func (m Model) startMonitoring(device VirtualDevice) (tea.Model, tea.Cmd) {
	// We monitor the OUTPUT device (the virtual device created by veejay)
	if device.KernelPath == "" {
		m.err = fmt.Errorf("device %s has no kernel path", device.ID)
		return m, nil
	}

	// Open the virtual device for reading
	reader, err := evdev.OpenDevice(device.KernelPath)
	if err != nil {
		m.err = fmt.Errorf("failed to open device %s: %w", device.KernelPath, err)
		return m, nil
	}

	m.monitoring = monitorState{
		deviceID:     device.ID,
		devicePath:   device.KernelPath,
		deviceConfig: device,
		reader:       reader,
		events:       make([]string, 0),
		eventBuffer:  make([]string, 0),
		maxEvents:    50,
		isRunning:    true,
	}

	m.state = ViewMonitor
	m.cursor = 0

	// Start with an immediate tick to begin reading
	return m, func() tea.Msg {
		return eventBatchTickMsg{}
	}
}

// stopMonitoring stops monitoring and cleans up resources
func (m *Model) stopMonitoring() {
	if m.monitoring.reader != nil && m.monitoring.isRunning {
		m.monitoring.reader.Interrupt()
		m.monitoring.reader.Close()
		m.monitoring.reader = nil
		m.monitoring.isRunning = false
	}
}

// readEventCmd creates a command that reads one event from the device
// This runs in a goroutine and will block until an event is available
func readEventCmd(reader *evdev.Reader, deviceID string) tea.Cmd {
	return func() tea.Msg {
		event, err := reader.Read()
		return eventStreamMsg{
			deviceID: deviceID,
			event:    event,
			err:      err,
		}
	}
}

// formatEvent formats an input event as a string
func formatEvent(e *evdev.InputEvent) string {
	if e == nil {
		return ""
	}

	typeStr := eventTypeToString(e.Type)
	codeStr := eventCodeToString(e.Type, e.Code)

	return fmt.Sprintf("%s: %s = %d", typeStr, codeStr, e.Value)
}

// eventTypeToString converts event type to string
func eventTypeToString(t uint16) string {
	switch t {
	case evdev.EV_SYN:
		return "SYN"
	case evdev.EV_KEY:
		return "KEY"
	case evdev.EV_ABS:
		return "ABS"
	default:
		return fmt.Sprintf("TYPE_%d", t)
	}
}

// eventCodeToString converts event code to string
func eventCodeToString(t uint16, code uint16) string {
	if t == evdev.EV_KEY {
		return fmt.Sprintf("BTN_%d", code)
	} else if t == evdev.EV_ABS {
		return fmt.Sprintf("ABS_%d", code)
	}
	return fmt.Sprintf("CODE_%d", code)
}

// View renders the UI
func (m Model) View() string {
	if m.err != nil {
		s := "╔═══════════════════════════════════════════════════════════╗\n"
		s += "║                     ERROR                                 ║\n"
		s += "╚═══════════════════════════════════════════════════════════╝\n\n"
		s += fmt.Sprintf("Error: %v\n\n", m.err)
		s += "The daemon may have shut down or disconnected.\n\n"
		s += "Press q or Ctrl+C to quit.\n"
		return s
	}

	switch m.state {
	case ViewMain:
		return m.viewMain()
	case ViewCreate:
		return m.viewCreate()
	case ViewEdit:
		return m.viewEdit()
	case ViewDelete:
		return m.viewDelete()
	case ViewConfirm:
		return m.viewConfirm()
	case ViewMonitor:
		return m.viewMonitor()
	case ViewMonitorSelect:
		return m.viewMonitorSelect()
	}

	return ""
}

// viewConfirm renders the confirmation view
func (m Model) viewConfirm() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║                  Confirm Action                          ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	if m.pending == nil {
		s += "No pending action.\n"
		s += "Press Esc to go back\n"
		return s
	}

	switch m.pending.actionType {
	case "create":
		s += "Create the following virtual device?\n\n"
		s += fmt.Sprintf("  ID: %s\n", m.pending.device.ID)
		s += fmt.Sprintf("  Profile: %s\n", m.pending.device.Profile)
		if m.pending.device.Physical != nil {
			s += fmt.Sprintf("  Physical: %s\n", m.pending.device.Physical.NameHint)
			s += fmt.Sprintf("    Path: %s\n", m.pending.device.Physical.Path)
		} else {
			s += "  Physical: (none)\n"
		}
		
	case "delete":
		s += "⚠ Delete the following virtual device?\n\n"
		s += fmt.Sprintf("  ID: %s\n", m.pending.device.ID)
		s += fmt.Sprintf("  Profile: %s\n", m.pending.device.Profile)
		s += "\nThis will stop the device and remove it from the daemon.\n"
		
	case "edit":
		s += "Apply changes to virtual device?\n\n"
		s += fmt.Sprintf("  ID: %s\n", m.pending.device.ID)
		s += "(Edit functionality coming soon)\n"
	}

	s += "\n"
	
	options := []string{"Yes - Apply changes", "No - Discard changes"}
	for i, opt := range options {
		cursor := "  "
		if m.cursor == i {
			cursor = "→ "
		}
		s += fmt.Sprintf("%s%s\n", cursor, opt)
	}

	s += "\nPress Y for yes, N for no, or use ↑/↓ and Enter\n"

	return s
}

// viewMain renders the main menu
func (m Model) viewMain() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║             VEEJAY Configuration Wizard                  ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	if len(m.config.Devices) == 0 {
		s += "No virtual devices configured.\n\n"
	} else {
		s += fmt.Sprintf("Virtual Devices (%d):\n\n", len(m.config.Devices))
		for i, dev := range m.config.Devices {
			s += fmt.Sprintf("  [%d] %s (Profile: %s)\n", i+1, dev.ID, dev.Profile)
			
			// Show kernel name if available
			if dev.KernelName != "" {
				s += fmt.Sprintf("      Name:       %s\n", dev.KernelName)
			}
			
			// Show physical input device FIRST (data flows from input to output)
			if dev.Physical != nil {
				s += fmt.Sprintf("      Input from: %s (%s)\n", dev.Physical.Path, dev.Physical.NameHint)
			}
			
			// Show virtual output device paths
			if dev.KernelPath != "" {
				s += fmt.Sprintf("      Output to:  %s", dev.KernelPath)
				if dev.JoystickPath != "" {
					s += fmt.Sprintf(" + %s", dev.JoystickPath)
				}
				s += "\n"
			}
		}
		s += "\n"
	}

	s += "Options:\n\n"

	options := []string{"Create New Device", "Edit Device", "Delete Device", "Monitor Device", "Save & Quit"}
	for i, opt := range options {
		// Skip Edit, Delete, and Monitor if no devices
		if len(m.config.Devices) == 0 && (i == 1 || i == 2 || i == 3) {
			continue
		}

		cursor := "  "
		if m.cursor == i {
			cursor = "→ "
		}
		s += fmt.Sprintf("%s%s\n", cursor, opt)
	}

	s += "\n"
	
	if m.message != "" {
		s += fmt.Sprintf("%s\n\n", m.message)
	}

	s += "Use ↑/↓ to navigate, Enter to select, q to quit\n"

	return s
}

// viewCreate renders the device creation view
func (m Model) viewCreate() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║                Create Virtual Device                     ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	switch m.creating.step {
	case 0:
		// Profile selection (skipped for now, using xbox)
		s += "Step 1/3: Select Profile\n\n"
		s += "Profile: xbox (default)\n\n"
		s += "Press Enter to continue, Esc to cancel\n"
		
	case 1:
		// Physical device selection
		s += "Step 2/3: Select Physical Input Device\n\n"
		
		if len(m.creating.physicalDevices) == 0 {
			s += "⚠ No physical devices found!\n\n"
			s += "Make sure you have input devices connected.\n"
			s += "Press Esc to cancel\n"
		} else {
			s += "Select the physical device to read events from:\n\n"
			
			for i, dev := range m.creating.physicalDevices {
				cursor := "  "
				if m.cursor == i {
					cursor = "→ "
				}
				s += fmt.Sprintf("%s[%d] %s\n", cursor, i+1, dev.Name)
				if m.cursor == i {
					s += fmt.Sprintf("     Path: %s\n", dev.Path)
					s += fmt.Sprintf("     Vendor: %04x, Product: %04x\n", dev.Vendor, dev.Product)
					if dev.Uniq != "" {
						s += fmt.Sprintf("     Uniq: %s\n", dev.Uniq)
					}
				}
			}
			
			s += "\nPress Enter to select, Esc to cancel\n"
		}
		
	case 2:
		// Review
		s += "Step 3/3: Review Configuration\n\n"
		s += fmt.Sprintf("ID: vj%d\n", len(m.config.Devices))
		s += "Profile: xbox\n"
		s += "Mapping: passthrough\n"
		
		if m.creating.selectedDevice >= 0 && m.creating.selectedDevice < len(m.creating.physicalDevices) {
			dev := m.creating.physicalDevices[m.creating.selectedDevice]
			s += fmt.Sprintf("Physical Input: %s\n", dev.Name)
			s += fmt.Sprintf("  Device Path: %s\n", dev.Path)
			s += fmt.Sprintf("  Vendor:Product: %04x:%04x\n", dev.Vendor, dev.Product)
		} else {
			s += "Physical: ERROR - No device selected\n"
		}
		
		s += "\nPress Enter to proceed to confirmation, Esc to cancel\n"
	}

	return s
}

// viewEdit renders the device edit view
func (m Model) viewEdit() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║                 Edit Virtual Device                      ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	if len(m.config.Devices) == 0 {
		s += "No devices to edit.\n\n"
		s += "Press Esc to go back\n"
		return s
	}

	s += "Select a device to view:\n\n"

	for i, dev := range m.config.Devices {
		cursor := "  "
		if m.cursor == i {
			cursor = "→ "
			s += fmt.Sprintf("%s%s\n", cursor, dev.ID)
			s += fmt.Sprintf("   Profile: %s\n", dev.Profile)
			s += fmt.Sprintf("   Mapping: %s\n", dev.Mapping)
			if dev.Physical != nil {
				s += fmt.Sprintf("   Physical: %s (%s)\n", dev.Physical.Path, dev.Physical.NameHint)
			} else {
				s += "   Physical: (none attached)\n"
			}
		} else {
			s += fmt.Sprintf("%s%s (Profile: %s)\n", cursor, dev.ID, dev.Profile)
		}
	}

	s += "\n"
	s += "Press Enter to view details, Esc to go back\n"

	return s
}

// viewDelete renders the device deletion view
func (m Model) viewDelete() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║                Delete Virtual Device                     ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	if len(m.config.Devices) == 0 {
		s += "No devices to delete.\n\n"
		s += "Press Esc to go back\n"
		return s
	}

	s += "⚠ Select a device to DELETE:\n\n"

	for i, dev := range m.config.Devices {
		cursor := "  "
		if m.cursor == i {
			cursor = "→ "
		}
		s += fmt.Sprintf("%s%s (Profile: %s)\n", cursor, dev.ID, dev.Profile)
	}

	s += "\n"
	s += "Press Enter to delete, Esc to cancel\n"

	return s
}

// viewMonitorSelect renders the device selection view for monitoring
func (m Model) viewMonitorSelect() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║              Monitor Virtual Device Events               ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	if len(m.config.Devices) == 0 {
		s += "No devices to monitor.\n\n"
		s += "Press Esc to go back\n"
		return s
	}

	s += "Select a device to monitor:\n\n"

	for i, dev := range m.config.Devices {
		cursor := "  "
		if m.cursor == i {
			cursor = "→ "
		}
		s += fmt.Sprintf("%s%s (Profile: %s)\n", cursor, dev.ID, dev.Profile)
		if m.cursor == i && dev.KernelPath != "" {
			s += fmt.Sprintf("   Output: %s\n", dev.KernelPath)
		}
	}

	s += "\n"
	s += "Press Enter to start monitoring, Esc to cancel\n"

	return s
}

// viewMonitor renders the real-time event monitoring view
func (m Model) viewMonitor() string {
	s := "╔═══════════════════════════════════════════════════════════╗\n"
	s += "║              Live Event Stream                            ║\n"
	s += "╚═══════════════════════════════════════════════════════════╝\n\n"

	s += fmt.Sprintf("Monitoring: %s\n", m.monitoring.deviceID)
	s += fmt.Sprintf("Device: %s\n\n", m.monitoring.devicePath)

	s += "Recent Events:\n"
	s += "─────────────────────────────────────────────────────────────\n"

	if len(m.monitoring.events) == 0 {
		s += "\n  Waiting for events...\n"
		s += "  (Press buttons/move sticks on your physical controller)\n\n"
	} else {
		// Show the most recent events (newest at bottom)
		startIdx := 0
		if len(m.monitoring.events) > 20 {
			startIdx = len(m.monitoring.events) - 20
		}
		
		for i := startIdx; i < len(m.monitoring.events); i++ {
			s += fmt.Sprintf("  %s\n", m.monitoring.events[i])
		}
		s += "\n"
	}

	s += "─────────────────────────────────────────────────────────────\n"
	s += fmt.Sprintf("Total events captured: %d\n\n", len(m.monitoring.events))
	s += "Press Esc or q to stop monitoring\n"

	return s
}
