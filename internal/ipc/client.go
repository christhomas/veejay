package ipc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

const (
	// DefaultRequestTimeout is the default timeout for IPC requests
	DefaultRequestTimeout = 10 * time.Second
	// DefaultConnectTimeout is the default timeout for connecting
	DefaultConnectTimeout = 5 * time.Second
)

// Client represents an IPC client
type Client struct {
	socketPath     string
	conn           net.Conn
	requestTimeout time.Duration
}

// NewClient creates a new IPC client with default timeout
func NewClient(socketPath string) *Client {
	return &Client{
		socketPath:     socketPath,
		requestTimeout: DefaultRequestTimeout,
	}
}

// SetRequestTimeout sets a custom request timeout
func (c *Client) SetRequestTimeout(timeout time.Duration) {
	c.requestTimeout = timeout
}

// Connect connects to the daemon
func (c *Client) Connect() error {
	conn, err := net.DialTimeout("unix", c.socketPath, DefaultConnectTimeout)
	if err != nil {
		return fmt.Errorf("connect to daemon: %w", err)
	}
	c.conn = conn
	return nil
}

// Close closes the connection
func (c *Client) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

// Send sends a request and waits for response with timeout
func (c *Client) Send(req Request) (*Response, error) {
	if c.conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	// Marshal request
	reqData, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	// Set write deadline
	if err := c.conn.SetWriteDeadline(time.Now().Add(c.requestTimeout)); err != nil {
		return nil, fmt.Errorf("set write deadline: %w", err)
	}

	// Send request
	reqData = append(reqData, '\n')
	if _, err := c.conn.Write(reqData); err != nil {
		return nil, fmt.Errorf("write request: %w", err)
	}

	// Set read deadline - critical for preventing lockups
	if err := c.conn.SetReadDeadline(time.Now().Add(c.requestTimeout)); err != nil {
		return nil, fmt.Errorf("set read deadline: %w", err)
	}

	// Read response
	reader := bufio.NewReader(c.conn)
	respLine, err := reader.ReadBytes('\n')
	if err != nil {
		// Check if it's a timeout error
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return nil, fmt.Errorf("daemon did not respond within %v (possible lockup)", c.requestTimeout)
		}
		return nil, fmt.Errorf("read response: %w", err)
	}

	// Clear deadlines for future operations
	c.conn.SetDeadline(time.Time{})

	// Parse response
	var resp Response
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}

	return &resp, nil
}

// Ping sends a ping request
func (c *Client) Ping() error {
	req := Request{
		Op: OpPing,
		ID: "ping-1",
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}

	if !resp.OK {
		return fmt.Errorf("ping failed: %s", resp.Error)
	}

	return nil
}

// ListPhysical lists physical devices
func (c *Client) ListPhysical() (*ListPhysicalResponse, error) {
	req := Request{
		Op: OpListPhysical,
		ID: "list-physical-1",
	}

	resp, err := c.Send(req)
	if err != nil {
		return nil, err
	}

	if !resp.OK {
		return nil, fmt.Errorf("list physical failed: %s", resp.Error)
	}

	var result ListPhysicalResponse
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, fmt.Errorf("parse result: %w", err)
	}

	return &result, nil
}

// ListVirtual lists virtual devices
func (c *Client) ListVirtual() (*ListVirtualResponse, error) {
	req := Request{
		Op: OpListVirtual,
		ID: "list-virtual-1",
	}

	resp, err := c.Send(req)
	if err != nil {
		return nil, err
	}

	if !resp.OK {
		return nil, fmt.Errorf("list virtual failed: %s", resp.Error)
	}

	var result ListVirtualResponse
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, fmt.Errorf("parse result: %w", err)
	}

	return &result, nil
}

// CreateVirtual creates a virtual device
func (c *Client) CreateVirtual(createReq CreateVirtualRequest) error {
	data, _ := json.Marshal(createReq)
	
	req := Request{
		Op:   OpCreateVirtual,
		ID:   "create-1",
		Data: data,
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}

	if !resp.OK {
		return fmt.Errorf("create virtual failed: %s", resp.Error)
	}

	return nil
}

// RemoveVirtual removes a virtual device
func (c *Client) RemoveVirtual(removeReq RemoveVirtualRequest) error {
	data, _ := json.Marshal(removeReq)
	
	req := Request{
		Op:   OpRemoveVirtual,
		ID:   "remove-1",
		Data: data,
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}

	if !resp.OK {
		return fmt.Errorf("remove virtual failed: %s", resp.Error)
	}

	return nil
}

// Attach attaches a physical device to a virtual device
func (c *Client) Attach(attachReq AttachRequest) error {
	data, _ := json.Marshal(attachReq)
	
	req := Request{
		Op:   OpAttach,
		ID:   "attach-1",
		Data: data,
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}

	if !resp.OK {
		return fmt.Errorf("attach failed: %s", resp.Error)
	}

	return nil
}

// Detach detaches a physical device from a virtual device
func (c *Client) Detach(detachReq DetachRequest) error {
	data, _ := json.Marshal(detachReq)
	
	req := Request{
		Op:   OpDetach,
		ID:   "detach-1",
		Data: data,
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}

	if !resp.OK {
		return fmt.Errorf("detach failed: %s", resp.Error)
	}

	return nil
}

// SaveConfig saves the configuration
func (c *Client) SaveConfig() error {
	req := Request{
		Op: OpSaveConfig,
		ID: "save-1",
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}

	if !resp.OK {
		return fmt.Errorf("save config failed: %s", resp.Error)
	}

	return nil
}
