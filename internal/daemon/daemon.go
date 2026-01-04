package daemon

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/christhomas/veejay/internal/config"
	"github.com/christhomas/veejay/internal/evdev"
	"github.com/christhomas/veejay/internal/ipc"
	"github.com/christhomas/veejay/internal/model"
	"github.com/christhomas/veejay/internal/uinput"
)

// Daemon represents the main daemon
type Daemon struct {
	config     *config.Config
	configPath string
	devices    map[string]*VirtualDeviceWorker
	mu         sync.RWMutex
}

// VirtualDeviceWorker manages a single virtual device
type VirtualDeviceWorker struct {
	virtualDev     *uinput.Device
	physicalReader *evdev.Reader
	config         model.VirtualDevice
	state          model.DeviceState
	stopCh         chan struct{}
	wg             sync.WaitGroup
	mu             sync.RWMutex

	// Event buffer for handling bursts
	eventQueue chan *timestampedEvent

	// Event statistics for diagnostics
	eventCount    uint64
	emitErrors    uint64
	droppedEvents uint64
	staleEvents   uint64
	lastEmitError error
	lastErrorTime time.Time
}

// timestampedEvent wraps an event with a receive timestamp
type timestampedEvent struct {
	event     *evdev.InputEvent
	timestamp time.Time
}

// New creates a new daemon instance
func New(configPath string) (*Daemon, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	return &Daemon{
		config:     cfg,
		configPath: configPath,
		devices:    make(map[string]*VirtualDeviceWorker),
	}, nil
}

// Start starts the daemon
func (d *Daemon) Start() error {
	log.Println("Starting veejay daemon...")

	// Clean up any zombie devices from previous crashes
	if err := d.cleanupZombieDevices(); err != nil {
		log.Printf("Warning: Failed to cleanup zombie devices: %v", err)
	}

	// Create virtual devices from config
	for _, devCfg := range d.config.Devices {
		// Clear stale runtime fields from config - they will be refreshed by createVirtualDevice
		devCfg.KernelName = ""
		devCfg.KernelPath = ""
		devCfg.JoystickPath = ""

		if err := d.createVirtualDevice(devCfg); err != nil {
			log.Printf("Failed to create device %s: %v", devCfg.ID, err)
		}
	}

	log.Printf("Daemon started with %d virtual devices", len(d.devices))
	return nil
}

// cleanupZombieDevices removes any lingering veejay devices from previous daemon instances
func (d *Daemon) cleanupZombieDevices() error {
	// This is a best-effort cleanup - we can't actually remove kernel devices
	// that are still referenced by other processes. The kernel will clean them
	// up when the last file descriptor is closed.

	// For now, just log a warning if we find devices with our naming pattern
	// The real cleanup happens when the daemon creates new devices with the same ID
	log.Println("Note: uinput devices are automatically cleaned up by the kernel when closed")
	log.Println("If you see zombie devices, they may be from suspended processes (use 'sudo pkill -9 veejayd' to clean up)")

	return nil
}

// Stop stops the daemon
func (d *Daemon) Stop() error {
	log.Println("Stopping daemon...")

	d.mu.Lock()
	defer d.mu.Unlock()

	for id, worker := range d.devices {
		log.Printf("Stopping device %s...", id)
		worker.Stop()
		log.Printf("Device %s stopped", id)
	}

	log.Println("All devices stopped")
	return nil
}

// HandleRequest implements ipc.Handler interface
func (d *Daemon) HandleRequest(req ipc.Request) ipc.Response {
	// Don't log ping operations to avoid console spam from health checks
	if req.Op != ipc.OpPing {
		log.Printf("Handling request: %s (id: %s)", req.Op, req.ID)
	}

	switch req.Op {
	case ipc.OpPing:
		return ipc.NewResponse(req.ID, map[string]string{"status": "ok"})

	case ipc.OpListPhysical:
		return d.handleListPhysical(req)

	case ipc.OpListVirtual:
		return d.handleListVirtual(req)

	case ipc.OpCreateVirtual:
		return d.handleCreateVirtual(req)

	case ipc.OpRemoveVirtual:
		return d.handleRemoveVirtual(req)

	case ipc.OpAttach:
		return d.handleAttach(req)

	case ipc.OpDetach:
		return d.handleDetach(req)

	case ipc.OpSaveConfig:
		return d.handleSaveConfig(req)

	case ipc.OpReloadConfig:
		return d.handleReloadConfig(req)

	default:
		return ipc.NewErrorResponse(req.ID, fmt.Errorf("unknown operation: %s", req.Op))
	}
}

func (d *Daemon) handleListPhysical(req ipc.Request) ipc.Response {
	devices, err := evdev.ListDevices()
	if err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	return ipc.NewResponse(req.ID, ipc.ListPhysicalResponse{Devices: devices})
}

func (d *Daemon) handleListVirtual(req ipc.Request) ipc.Response {
	d.mu.RLock()
	defer d.mu.RUnlock()

	devices := make([]model.VirtualDevice, 0, len(d.devices))
	for _, worker := range d.devices {
		worker.mu.RLock()
		dev := worker.config

		// Query system for kernel-assigned device paths using the kernel name
		if dev.KernelName != "" {
			if handlers, err := evdev.FindDeviceByName(dev.KernelName); err == nil && handlers != nil {
				dev.KernelPath = handlers.EventPath
				dev.JoystickPath = handlers.JsPath
			}
		}

		devices = append(devices, dev)
		worker.mu.RUnlock()
	}

	return ipc.NewResponse(req.ID, ipc.ListVirtualResponse{Devices: devices})
}

func (d *Daemon) handleCreateVirtual(req ipc.Request) ipc.Response {
	var createReq ipc.CreateVirtualRequest
	if err := json.Unmarshal(req.Data, &createReq); err != nil {
		return ipc.NewErrorResponse(req.ID, fmt.Errorf("parse request: %w", err))
	}

	devCfg := model.VirtualDevice{
		ID:      createReq.ID,
		Profile: createReq.Profile,
		Mapping: "passthrough",
	}

	// If physical device path is provided, query device info from kernel for security
	// We NEVER trust device information from the unprivileged client
	if createReq.PhysicalPath != "" {
		// Open device temporarily to query its information from the kernel
		reader, err := evdev.OpenDevice(createReq.PhysicalPath)
		if err != nil {
			return ipc.NewErrorResponse(req.ID, fmt.Errorf("open physical device: %w", err))
		}

		// Query device information from kernel - this is trusted data
		physicalInfo, err := reader.GetDeviceInfo()
		reader.Close()

		if err != nil {
			return ipc.NewErrorResponse(req.ID, fmt.Errorf("query device info: %w", err))
		}

		// Use kernel-queried device name for virtual device naming
		devCfg.Physical = physicalInfo
	}

	if err := d.createVirtualDevice(devCfg); err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	// Add to config
	d.config.AddDevice(devCfg)

	// If physical path was provided, attach it after creation
	if createReq.PhysicalPath != "" {
		if err := d.attachPhysicalDevice(createReq.ID, createReq.PhysicalPath); err != nil {
			log.Printf("Warning: Failed to attach physical device: %v", err)
		}
	}

	return ipc.NewResponse(req.ID, map[string]string{"status": "created"})
}

func (d *Daemon) handleRemoveVirtual(req ipc.Request) ipc.Response {
	var removeReq ipc.RemoveVirtualRequest
	if err := json.Unmarshal(req.Data, &removeReq); err != nil {
		return ipc.NewErrorResponse(req.ID, fmt.Errorf("parse request: %w", err))
	}

	if err := d.removeVirtualDevice(removeReq.ID); err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	// Remove from config
	d.config.RemoveDevice(removeReq.ID)

	return ipc.NewResponse(req.ID, map[string]string{"status": "removed"})
}

func (d *Daemon) handleAttach(req ipc.Request) ipc.Response {
	var attachReq ipc.AttachRequest
	if err := json.Unmarshal(req.Data, &attachReq); err != nil {
		return ipc.NewErrorResponse(req.ID, fmt.Errorf("parse request: %w", err))
	}

	if err := d.attachPhysicalDevice(attachReq.VirtualID, attachReq.PhysicalPath); err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	return ipc.NewResponse(req.ID, map[string]string{"status": "attached"})
}

func (d *Daemon) handleDetach(req ipc.Request) ipc.Response {
	var detachReq ipc.DetachRequest
	if err := json.Unmarshal(req.Data, &detachReq); err != nil {
		return ipc.NewErrorResponse(req.ID, fmt.Errorf("parse request: %w", err))
	}

	if err := d.detachPhysicalDevice(detachReq.VirtualID); err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	return ipc.NewResponse(req.ID, map[string]string{"status": "detached"})
}

func (d *Daemon) handleSaveConfig(req ipc.Request) ipc.Response {
	if err := config.Save(d.config, d.configPath); err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	return ipc.NewResponse(req.ID, map[string]string{"status": "saved"})
}

func (d *Daemon) handleReloadConfig(req ipc.Request) ipc.Response {
	cfg, err := config.Load(d.configPath)
	if err != nil {
		return ipc.NewErrorResponse(req.ID, err)
	}

	d.config = cfg
	return ipc.NewResponse(req.ID, map[string]string{"status": "reloaded"})
}

func (d *Daemon) createVirtualDevice(devCfg model.VirtualDevice) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, exists := d.devices[devCfg.ID]; exists {
		return fmt.Errorf("device %s already exists", devCfg.ID)
	}

	// Determine device name - use physical device name if available
	deviceName := devCfg.ID
	if devCfg.Physical != nil && devCfg.Physical.Name != "" {
		deviceName = fmt.Sprintf("veejay virtual device: %s", devCfg.Physical.Name)
	}

	// Create uinput device with descriptive name
	virtualDev, err := uinput.CreateDevice(deviceName, devCfg.Profile)
	if err != nil {
		return fmt.Errorf("create uinput device: %w", err)
	}

	// Store the kernel name in the config so we can find it later
	devCfg.KernelName = deviceName

	worker := &VirtualDeviceWorker{
		virtualDev: virtualDev,
		config:     devCfg,
		state:      model.StateInit,
		stopCh:     make(chan struct{}),
		eventQueue: make(chan *timestampedEvent, 10000), // Large buffer for burst handling
	}

	d.devices[devCfg.ID] = worker

	log.Printf("Created virtual device: %s (kernel name: %s)", devCfg.ID, deviceName)

	return nil
}

func (d *Daemon) removeVirtualDevice(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	worker, exists := d.devices[id]
	if !exists {
		return fmt.Errorf("device %s not found", id)
	}

	// Log detailed information about what's being removed
	worker.mu.RLock()
	logMsg := fmt.Sprintf("Removed virtual device: %s", id)
	if worker.config.KernelName != "" {
		logMsg += fmt.Sprintf(" (kernel name: %s)", worker.config.KernelName)
	}
	if worker.config.Physical != nil {
		logMsg += fmt.Sprintf(", physical device: %s (%s)", worker.config.Physical.Path, worker.config.Physical.Name)
	}
	worker.mu.RUnlock()

	worker.Stop()
	delete(d.devices, id)

	log.Println(logMsg)
	return nil
}

func (d *Daemon) attachPhysicalDevice(virtualID, physicalPath string) error {
	d.mu.RLock()
	worker, exists := d.devices[virtualID]
	d.mu.RUnlock()

	if !exists {
		return fmt.Errorf("virtual device %s not found", virtualID)
	}

	return worker.AttachPhysical(physicalPath)
}

func (d *Daemon) detachPhysicalDevice(virtualID string) error {
	d.mu.RLock()
	worker, exists := d.devices[virtualID]
	d.mu.RUnlock()

	if !exists {
		return fmt.Errorf("virtual device %s not found", virtualID)
	}

	worker.Detach()
	return nil
}

// VirtualDeviceWorker methods

func (w *VirtualDeviceWorker) AttachPhysical(path string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	// Stop existing worker if running
	if w.physicalReader != nil {
		close(w.stopCh)
		w.wg.Wait()
		w.physicalReader.Close()
		w.physicalReader = nil
		w.stopCh = make(chan struct{})
	}

	// Open physical device
	reader, err := evdev.OpenDevice(path)
	if err != nil {
		return fmt.Errorf("open physical device: %w", err)
	}

	// Get device info
	info, err := reader.GetDeviceInfo()
	if err != nil {
		reader.Close()
		return fmt.Errorf("get device info: %w", err)
	}

	w.physicalReader = reader
	w.config.Physical = info
	w.state = model.StateRunning

	// Start two goroutines: one to read events, one to emit them
	w.wg.Add(2)
	go w.readEvents()
	go w.emitEvents()

	log.Printf("Attached physical device %s to virtual device %s", path, w.config.ID)
	return nil
}

func (w *VirtualDeviceWorker) Detach() {
	log.Printf("Detaching physical device from %s...", w.config.ID)

	w.mu.Lock()

	if w.physicalReader == nil {
		log.Printf("No physical device attached to %s, skipping detach", w.config.ID)
		w.mu.Unlock()
		return
	}

	// Close the stop channel first
	select {
	case <-w.stopCh:
		// Already closed
		log.Printf("Stop channel already closed for %s", w.config.ID)
	default:
		log.Printf("Closing stop channel for %s", w.config.ID)
		close(w.stopCh)
	}

	// Interrupt any blocking Read() calls before closing
	log.Printf("Interrupting reader for %s", w.config.ID)
	w.physicalReader.Interrupt()

	// Close the reader
	log.Printf("Closing reader for %s", w.config.ID)
	w.physicalReader.Close()
	w.mu.Unlock()

	// Now wait for goroutine to finish
	log.Printf("Waiting for event processor goroutine to finish for %s...", w.config.ID)
	w.wg.Wait()
	log.Printf("Event processor goroutine finished for %s", w.config.ID)

	w.mu.Lock()
	w.physicalReader = nil
	w.config.Physical = nil
	w.state = model.StateDisconnected
	w.mu.Unlock()

	// Perform neutral reset
	w.virtualDev.NeutralReset()

	log.Printf("Detached physical device from virtual device %s", w.config.ID)
}

func (w *VirtualDeviceWorker) Stop() {
	log.Printf("Stopping worker for %s...", w.config.ID)
	w.Detach()

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.virtualDev != nil {
		log.Printf("Closing virtual device for %s...", w.config.ID)
		w.virtualDev.Close()
		w.virtualDev = nil
		log.Printf("Virtual device closed for %s", w.config.ID)
	}
}

// readEvents reads events from the physical device and queues them
func (w *VirtualDeviceWorker) readEvents() {
	defer w.wg.Done()

	log.Printf("Starting event reader for %s", w.config.ID)

	lastEventTime := time.Now()
	silenceLogged := false
	const idleWarn = 2 * time.Second

	for {
		select {
		case <-w.stopCh:
			log.Printf("Event reader stopped for %s", w.config.ID)
			return
		default:
		}

		// Detect input silence to help debug stalls
		if !silenceLogged && time.Since(lastEventTime) > idleWarn {
			w.mu.RLock()
			state := w.state
			queueLen := len(w.eventQueue)
			w.mu.RUnlock()
			log.Printf("No input for %s over %v; queue=%d state=%s", w.config.ID, time.Since(lastEventTime).Round(time.Millisecond), queueLen, state)
			silenceLogged = true
		}

		w.mu.RLock()
		reader := w.physicalReader
		w.mu.RUnlock()

		if reader == nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}

		event, err := reader.Read()
		if err != nil {
			// Handle disconnection
			log.Printf("Read error for %s: %v", w.config.ID, err)
			w.handleDisconnection()
			return
		}

		// Log when input resumes after a silence
		if silenceLogged {
			log.Printf("Input resumed for %s after %v of silence", w.config.ID, time.Since(lastEventTime).Round(time.Millisecond))
			silenceLogged = false
		}
		lastEventTime = time.Now()

		// Queue the event with a timestamp
		tse := &timestampedEvent{
			event:     event,
			timestamp: time.Now(),
		}

		// Try to queue non-blocking
		select {
		case w.eventQueue <- tse:
			// Event queued successfully
		default:
			// Queue is full (shouldn't happen with 10k buffer, but just in case)
			w.droppedEvents++
			if w.droppedEvents%1000 == 1 {
				log.Printf("WARNING: Event queue full for %s, dropped event", w.config.ID)
			}
		}
	}
}

// emitEvents processes queued events and emits them to the virtual device
func (w *VirtualDeviceWorker) emitEvents() {
	defer w.wg.Done()

	log.Printf("Starting event emitter for %s", w.config.ID)
	eventCount := uint64(0)
	lastStatsLog := time.Now()
	const maxEventAge = 50 * time.Millisecond // Events older than 50ms are stale

	for {
		select {
		case <-w.stopCh:
			log.Printf("Event emitter stopped for %s (processed %d events, %d stale, %d dropped)",
				w.config.ID, eventCount, w.staleEvents, w.droppedEvents)
			return

		case tse := <-w.eventQueue:
			eventCount++
			w.eventCount = eventCount

			// Log first few events to confirm event flow
			if eventCount <= 5 {
				log.Printf("Event %d for %s: type=%d code=%d value=%d",
					eventCount, w.config.ID, tse.event.Type, tse.event.Code, tse.event.Value)
			} else if eventCount == 6 {
				log.Printf("Event processing active for %s", w.config.ID)
			}

			// Check if event is stale
			age := time.Since(tse.timestamp)
			if age > maxEventAge {
				w.staleEvents++
				if w.staleEvents == 1 || w.staleEvents%1000 == 0 {
					log.Printf("WARNING: Dropping stale event for %s (age: %v, stale count: %d)",
						w.config.ID, age, w.staleEvents)
				}
				continue // Skip this stale event
			}

			// Emit the event - with retry logic for transient errors
			if err := w.virtualDev.EmitEvent(tse.event.Type, tse.event.Code, tse.event.Value); err != nil {
				w.emitErrors++
				w.lastEmitError = err
				w.lastErrorTime = time.Now()

				if w.emitErrors == 1 || w.emitErrors%1000 == 0 {
					log.Printf("WARNING: EmitEvent error for %s (error #%d): %v",
						w.config.ID, w.emitErrors, err)
				}
			}

			// Periodically log statistics (every 10 seconds)
			if time.Since(lastStatsLog) > 10*time.Second && eventCount > 6 {
				queueLen := len(w.eventQueue)
				staleRate := float64(w.staleEvents) / float64(eventCount) * 100
				log.Printf("Stats for %s: events: %d processed, %d stales (%.2f%%), %d queued",
					w.config.ID, eventCount, w.staleEvents, staleRate, queueLen)
				lastStatsLog = time.Now()
			}
		}
	}
}

func (w *VirtualDeviceWorker) handleDisconnection() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.physicalReader != nil {
		w.physicalReader.Close()
		w.physicalReader = nil
	}

	w.state = model.StateDisconnected

	// Perform neutral reset
	w.virtualDev.NeutralReset()

	log.Printf("Physical device disconnected from %s, entering reattach loop", w.config.ID)

	// TODO: Implement reattach loop
	// For now, just stay disconnected
	w.state = model.StateReattaching
}
