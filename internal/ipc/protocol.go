package ipc

import (
	"encoding/json"

	"github.com/christhomas/veejay/internal/model"
)

// Request represents an IPC request
type Request struct {
	Op   string          `json:"op"`
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Response represents an IPC response
type Response struct {
	OK     bool            `json:"ok"`
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Operation types
const (
	OpPing           = "ping"
	OpListPhysical   = "list_physical"
	OpListVirtual    = "list_virtual"
	OpCreateVirtual  = "create_virtual"
	OpRemoveVirtual  = "remove_virtual"
	OpAttach         = "attach"
	OpDetach         = "detach"
	OpSaveConfig     = "save_config"
	OpReloadConfig   = "reload_config"
)

// CreateVirtualRequest represents a request to create a virtual device
type CreateVirtualRequest struct {
	ID              string              `json:"id"`
	Profile         model.DeviceProfile `json:"profile"`
	PhysicalPath    string              `json:"physical_path,omitempty"`    // Optional: physical device to attach
}

// RemoveVirtualRequest represents a request to remove a virtual device
type RemoveVirtualRequest struct {
	ID string `json:"id"`
}

// AttachRequest represents a request to attach a physical device
type AttachRequest struct {
	VirtualID    string `json:"virtual_id"`
	PhysicalPath string `json:"physical_path"`
}

// DetachRequest represents a request to detach a physical device
type DetachRequest struct {
	VirtualID string `json:"virtual_id"`
}

// ListPhysicalResponse represents the response for list_physical
type ListPhysicalResponse struct {
	Devices []model.PhysicalDevice `json:"devices"`
}

// ListVirtualResponse represents the response for list_virtual
type ListVirtualResponse struct {
	Devices []model.VirtualDevice `json:"devices"`
}

// NewResponse creates a successful response
func NewResponse(id string, result interface{}) Response {
	data, _ := json.Marshal(result)
	return Response{
		OK:     true,
		ID:     id,
		Result: data,
	}
}

// NewErrorResponse creates an error response
func NewErrorResponse(id string, err error) Response {
	return Response{
		OK:    false,
		ID:    id,
		Error: err.Error(),
	}
}
