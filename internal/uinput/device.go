package uinput

import (
	"fmt"
	"log"
	"unsafe"

	"github.com/christhomas/veejay/internal/model"
	"golang.org/x/sys/unix"
)

// Device represents a uinput virtual device
type Device struct {
	fd   int
	name string
}

// uinput constants
const (
	uinputMaxNameSize = 80

	// ioctl commands
	UI_DEV_CREATE  = 0x5501
	UI_DEV_DESTROY = 0x5502
	UI_SET_EVBIT   = 0x40045564
	UI_SET_KEYBIT  = 0x40045565
	UI_SET_ABSBIT  = 0x40045567
)

// Event types
const (
	EV_SYN = 0x00
	EV_KEY = 0x01
	EV_ABS = 0x03
)

// Button codes (Xbox layout)
const (
	BTN_A      = 0x130
	BTN_B      = 0x131
	BTN_X      = 0x133
	BTN_Y      = 0x134
	BTN_TL     = 0x136 // LB
	BTN_TR     = 0x137 // RB
	BTN_SELECT = 0x13a // Back
	BTN_START  = 0x13b
	BTN_MODE   = 0x13c // Guide
	BTN_THUMBL = 0x13d
	BTN_THUMBR = 0x13e
)

// Axis codes
const (
	ABS_X     = 0x00
	ABS_Y     = 0x01
	ABS_RX    = 0x03
	ABS_RY    = 0x04
	ABS_Z     = 0x02 // Left trigger
	ABS_RZ    = 0x05 // Right trigger
	ABS_HAT0X = 0x10 // D-pad X
	ABS_HAT0Y = 0x11 // D-pad Y
)

// uinputUserDev is the structure for creating a uinput device
type uinputUserDev struct {
	Name       [uinputMaxNameSize]byte
	ID         inputID
	EffectsMax uint32
	Absmax     [0x40]int32
	Absmin     [0x40]int32
	Absfuzz    [0x40]int32
	Absflat    [0x40]int32
}

type inputID struct {
	Bustype uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

// CreateDevice creates a new uinput virtual device
func CreateDevice(name string, profile model.DeviceProfile) (*Device, error) {
	fd, err := unix.Open("/dev/uinput", unix.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w", err)
	}

	dev := &Device{
		fd:   fd,
		name: name,
	}

	// Set up device capabilities based on profile
	if err := dev.setupDevice(profile); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("setup device: %w", err)
	}

	return dev, nil
}

// setupDevice configures the device capabilities
func (d *Device) setupDevice(profile model.DeviceProfile) error {
	// Enable EV_KEY (buttons)
	if err := d.ioctl(UI_SET_EVBIT, EV_KEY); err != nil {
		return fmt.Errorf("set EV_KEY: %w", err)
	}

	// Enable EV_ABS (axes)
	if err := d.ioctl(UI_SET_EVBIT, EV_ABS); err != nil {
		return fmt.Errorf("set EV_ABS: %w", err)
	}

	// Enable EV_SYN (sync)
	if err := d.ioctl(UI_SET_EVBIT, EV_SYN); err != nil {
		return fmt.Errorf("set EV_SYN: %w", err)
	}

	// Set up Xbox-like button layout
	buttons := []uint{
		BTN_A, BTN_B, BTN_X, BTN_Y,
		BTN_TL, BTN_TR,
		BTN_SELECT, BTN_START, BTN_MODE,
		BTN_THUMBL, BTN_THUMBR,
	}
	for _, btn := range buttons {
		if err := d.ioctl(UI_SET_KEYBIT, uintptr(btn)); err != nil {
			return fmt.Errorf("set button %d: %w", btn, err)
		}
	}

	// Set up axes
	axes := []uint{
		ABS_X, ABS_Y, // Left stick
		ABS_RX, ABS_RY, // Right stick
		ABS_Z, ABS_RZ, // Triggers
		ABS_HAT0X, ABS_HAT0Y, // D-pad
	}
	for _, axis := range axes {
		if err := d.ioctl(UI_SET_ABSBIT, uintptr(axis)); err != nil {
			return fmt.Errorf("set axis %d: %w", axis, err)
		}
	}

	// Create device structure
	var udev uinputUserDev
	copy(udev.Name[:], d.name)
	udev.ID.Bustype = 0x03   // USB
	udev.ID.Vendor = 0x045e  // Microsoft
	udev.ID.Product = 0x028e // Xbox 360 Controller
	udev.ID.Version = 0x0110

	// Set axis ranges (Xbox 360 style: -32768 to 32767 for sticks, 0-255 for triggers)
	for _, axis := range []uint{ABS_X, ABS_Y, ABS_RX, ABS_RY} {
		udev.Absmin[axis] = -32768
		udev.Absmax[axis] = 32767
	}
	for _, axis := range []uint{ABS_Z, ABS_RZ} {
		udev.Absmin[axis] = 0
		udev.Absmax[axis] = 255
	}
	for _, axis := range []uint{ABS_HAT0X, ABS_HAT0Y} {
		udev.Absmin[axis] = -1
		udev.Absmax[axis] = 1
	}

	// Write device structure
	buf := (*[unsafe.Sizeof(udev)]byte)(unsafe.Pointer(&udev))[:]
	if _, err := unix.Write(d.fd, buf); err != nil {
		return fmt.Errorf("write device info: %w", err)
	}

	// Create the device
	if err := d.ioctl(UI_DEV_CREATE, 0); err != nil {
		return fmt.Errorf("create device: %w", err)
	}

	return nil
}

// ioctl performs an ioctl system call
func (d *Device) ioctl(cmd uintptr, value uintptr) error {
	_, _, errno := unix.Syscall(
		unix.SYS_IOCTL,
		uintptr(d.fd),
		cmd,
		value,
	)
	if errno != 0 {
		return fmt.Errorf("ioctl: %v", errno)
	}
	return nil
}

// EmitEvent emits an input event to the virtual device with retry logic for EAGAIN
func (d *Device) EmitEvent(typ, code uint16, value int32) error {
	event := struct {
		Time  unix.Timeval
		Type  uint16
		Code  uint16
		Value int32
	}{
		Type:  typ,
		Code:  code,
		Value: value,
	}

	buf := (*[24]byte)(unsafe.Pointer(&event))[:]

	// Retry on EAGAIN with exponential backoff (max 10 attempts)
	maxRetries := 10
	for attempt := 0; attempt < maxRetries; attempt++ {
		_, err := unix.Write(d.fd, buf)
		if err == nil {
			return nil
		}

		// If buffer is full (EAGAIN/EWOULDBLOCK), retry with backoff
		if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
			if attempt < maxRetries-1 {
				// Exponential backoff: 10µs, 20µs, 40µs, 80µs, etc.
				backoff := (1 << uint(attempt)) * 10
				unix.Nanosleep(&unix.Timespec{
					Sec:  0,
					Nsec: int64(backoff * 1000), // convert µs to ns
				}, nil)
				continue
			}
			return fmt.Errorf("write timeout after %d retries: buffer full", maxRetries)
		}

		// For other errors, fail immediately
		return fmt.Errorf("write event: %w", err)
	}

	return fmt.Errorf("write failed after %d retries", maxRetries)
}

// EmitSync emits a sync event
func (d *Device) EmitSync() error {
	return d.EmitEvent(EV_SYN, 0, 0)
}

// NeutralReset resets all controls to neutral position
func (d *Device) NeutralReset() error {
	// Release all buttons
	buttons := []uint16{
		BTN_A, BTN_B, BTN_X, BTN_Y,
		BTN_TL, BTN_TR,
		BTN_SELECT, BTN_START, BTN_MODE,
		BTN_THUMBL, BTN_THUMBR,
	}
	for _, btn := range buttons {
		if err := d.EmitEvent(EV_KEY, btn, 0); err != nil {
			return err
		}
	}

	// Reset all axes to center/neutral
	axes := []struct {
		code  uint16
		value int32
	}{
		{ABS_X, 0},
		{ABS_Y, 0},
		{ABS_RX, 0},
		{ABS_RY, 0},
		{ABS_Z, 0},
		{ABS_RZ, 0},
		{ABS_HAT0X, 0},
		{ABS_HAT0Y, 0},
	}
	for _, axis := range axes {
		if err := d.EmitEvent(EV_ABS, axis.code, axis.value); err != nil {
			return err
		}
	}

	// Emit sync
	return d.EmitSync()
}

// Close destroys and closes the virtual device
func (d *Device) Close() error {
	if d.fd >= 0 {
		log.Printf("Destroying uinput device: %s (fd=%d)", d.name, d.fd)

		// Destroy the device first
		if err := d.ioctl(UI_DEV_DESTROY, 0); err != nil {
			log.Printf("Warning: Failed to destroy uinput device %s: %v", d.name, err)
			// Try to close fd anyway
			unix.Close(d.fd)
			d.fd = -1
			return fmt.Errorf("destroy device: %w", err)
		}

		log.Printf("Successfully destroyed uinput device: %s", d.name)
		err := unix.Close(d.fd)
		d.fd = -1
		return err
	}
	return nil
}
