package evdev

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/christhomas/veejay/internal/model"
	"golang.org/x/sys/unix"
)

// InputEvent represents a Linux input event
type InputEvent struct {
	Time  syscall.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

// Event types
const (
	EV_SYN = 0x00
	EV_KEY = 0x01
	EV_ABS = 0x03
)

// Reader reads events from an evdev device
type Reader struct {
	fd       int
	path     string
	pipeRead int
	pipeWrite int
}

// OpenDevice opens an evdev device for reading
func OpenDevice(path string) (*Reader, error) {
	// Open in blocking mode for reliable event reading
	fd, err := unix.Open(path, unix.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open device: %w", err)
	}

	// Create a self-pipe for interrupting reads
	pipeFds := make([]int, 2)
	if err := unix.Pipe(pipeFds); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("create pipe: %w", err)
	}

	return &Reader{
		fd:        fd,
		path:      path,
		pipeRead:  pipeFds[0],
		pipeWrite: pipeFds[1],
	}, nil
}

// Read reads a single input event (interruptible)
func (r *Reader) Read() (*InputEvent, error) {
	var event InputEvent
	buf := (*[unsafe.Sizeof(event)]byte)(unsafe.Pointer(&event))[:]

	// Use select to wait on both device fd and interrupt pipe
	fdSet := &unix.FdSet{}
	for {
		// Clear and set file descriptors
		fdSet.Zero()
		fdSet.Set(r.fd)
		fdSet.Set(r.pipeRead)

		maxFd := r.fd
		if r.pipeRead > maxFd {
			maxFd = r.pipeRead
		}

		// Wait with a timeout for activity
		timeout := unix.Timeval{Sec: 1, Usec: 0}
		n, err := unix.Select(maxFd+1, fdSet, nil, nil, &timeout)
		if err != nil {
			if err == unix.EINTR {
				continue // Interrupted by signal, retry
			}
			return nil, fmt.Errorf("select: %w", err)
		}

		if n == 0 {
			// Timeout, loop back to check again
			continue
		}

		// Check if interrupt pipe has data (shutdown signal)
		if fdSet.IsSet(r.pipeRead) {
			return nil, fmt.Errorf("read interrupted")
		}

		// Device has data ready
		if fdSet.IsSet(r.fd) {
			n, err := unix.Read(r.fd, buf)
			if err != nil {
				return nil, err
			}
			
			if n != len(buf) {
				return nil, fmt.Errorf("incomplete read: got %d bytes, expected %d", n, len(buf))
			}
			
			return &event, nil
		}
	}
}

// Interrupt interrupts any pending Read() calls
func (r *Reader) Interrupt() {
	if r.pipeWrite >= 0 {
		// Write a byte to the pipe to wake up select()
		dummy := []byte{0}
		unix.Write(r.pipeWrite, dummy)
	}
}

// Close closes the evdev device and cleanup resources
func (r *Reader) Close() error {
	var firstErr error

	// Close pipe first to interrupt any pending reads
	if r.pipeWrite >= 0 {
		if err := unix.Close(r.pipeWrite); err != nil && firstErr == nil {
			firstErr = err
		}
		r.pipeWrite = -1
	}
	if r.pipeRead >= 0 {
		if err := unix.Close(r.pipeRead); err != nil && firstErr == nil {
			firstErr = err
		}
		r.pipeRead = -1
	}

	// Close device fd
	if r.fd >= 0 {
		if err := unix.Close(r.fd); err != nil && firstErr == nil {
			firstErr = err
		}
		r.fd = -1
	}

	return firstErr
}

// GetDeviceInfo retrieves device information
func (r *Reader) GetDeviceInfo() (*model.PhysicalDevice, error) {
	// Get device name
	var nameBuf [256]byte
	_, _, errno := unix.Syscall(
		unix.SYS_IOCTL,
		uintptr(r.fd),
		uintptr(0x80ff4506), // EVIOCGNAME
		uintptr(unsafe.Pointer(&nameBuf[0])),
	)
	if errno != 0 {
		return nil, fmt.Errorf("ioctl EVIOCGNAME: %v", errno)
	}
	
	name := string(nameBuf[:])
	if idx := strings.IndexByte(name, 0); idx >= 0 {
		name = name[:idx]
	}

	// Get device ID (vendor, product, bustype)
	var id struct {
		Bustype uint16
		Vendor  uint16
		Product uint16
		Version uint16
	}
	_, _, errno = unix.Syscall(
		unix.SYS_IOCTL,
		uintptr(r.fd),
		uintptr(0x80084502), // EVIOCGID
		uintptr(unsafe.Pointer(&id)),
	)
	if errno != 0 {
		return nil, fmt.Errorf("ioctl EVIOCGID: %v", errno)
	}

	// Get unique ID
	var uniqBuf [256]byte
	_, _, errno = unix.Syscall(
		unix.SYS_IOCTL,
		uintptr(r.fd),
		uintptr(0x80ff4508), // EVIOCGUNIQ
		uintptr(unsafe.Pointer(&uniqBuf[0])),
	)
	uniq := ""
	if errno == 0 {
		uniq = string(uniqBuf[:])
		if idx := strings.IndexByte(uniq, 0); idx >= 0 {
			uniq = uniq[:idx]
		}
	}

	return &model.PhysicalDevice{
		Path:    r.path,
		Name:    name,
		Uniq:    uniq,
		Vendor:  id.Vendor,
		Product: id.Product,
		Bustype: id.Bustype,
	}, nil
}

// ListDevices lists all available evdev devices
func ListDevices() ([]model.PhysicalDevice, error) {
	var devices []model.PhysicalDevice

	entries, err := os.ReadDir("/dev/input")
	if err != nil {
		return nil, fmt.Errorf("read /dev/input: %w", err)
	}

	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "event") {
			continue
		}

		path := filepath.Join("/dev/input", entry.Name())
		
		// Try to open and get device info
		reader, err := OpenDevice(path)
		if err != nil {
			// Skip devices we can't open (permission issues, etc.)
			continue
		}

		info, err := reader.GetDeviceInfo()
		reader.Close()
		
		if err != nil {
			continue
		}

		devices = append(devices, *info)
	}

	return devices, nil
}
