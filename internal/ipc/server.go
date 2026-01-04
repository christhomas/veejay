package ipc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
)

// Handler is the interface for handling IPC requests
type Handler interface {
	HandleRequest(req Request) Response
}

// Server represents the IPC server
type Server struct {
	socketPath  string
	listener    net.Listener
	handler     Handler
	wg          sync.WaitGroup
	shutdown    chan struct{}
	clients     map[net.Conn]struct{}
	clientsMu   sync.Mutex
}

// DefaultSocketPath returns the default socket path
func DefaultSocketPath() string {
	// Development: /tmp/veejayd.sock (can't use ./veejayd.sock if CWD is a shared folder)
	// Production (later): /run/veejayd.sock
	return "/tmp/veejayd.sock"
}

// NewServer creates a new IPC server
func NewServer(socketPath string, handler Handler) *Server {
	return &Server{
		socketPath: socketPath,
		handler:    handler,
		shutdown:   make(chan struct{}),
		clients:    make(map[net.Conn]struct{}),
	}
}

// Start starts the IPC server
func (s *Server) Start() error {
	// Remove existing socket file if present
	os.RemoveAll(s.socketPath)

	// Ensure parent directory exists
	absPath, err := filepath.Abs(s.socketPath)
	if err != nil {
		return fmt.Errorf("get absolute path: %w", err)
	}
	
	dir := filepath.Dir(absPath)
	log.Printf("Creating socket directory: %s", dir)
	log.Printf("Absolute socket path: %s", absPath)
	
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create socket directory %s: %w", dir, err)
	}

	// Verify directory exists and is writable
	if info, err := os.Stat(dir); err != nil {
		return fmt.Errorf("socket directory %s does not exist: %w", dir, err)
	} else if !info.IsDir() {
		return fmt.Errorf("socket path %s is not a directory", dir)
	}

	log.Printf("Attempting to create Unix socket at: %s", s.socketPath)
	listener, err := net.Listen("unix", s.socketPath)
	if err != nil {
		return fmt.Errorf("listen on socket %s: %w", s.socketPath, err)
	}
	s.listener = listener

	// Make socket accessible to all users (daemon runs as root, but CLI should not require root)
	if err := os.Chmod(s.socketPath, 0666); err != nil {
		log.Printf("Warning: failed to set socket permissions: %v", err)
	}

	log.Printf("IPC server listening on %s", s.socketPath)

	// Accept connections in a goroutine
	s.wg.Add(1)
	go s.acceptLoop()

	return nil
}

// acceptLoop accepts incoming connections
func (s *Server) acceptLoop() {
	defer s.wg.Done()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.shutdown:
				return
			default:
				log.Printf("Accept error: %v", err)
				continue
			}
		}

		s.wg.Add(1)
		go s.handleConnection(conn)
	}
}

// handleConnection handles a single client connection
func (s *Server) handleConnection(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()
	
	// Register client
	s.clientsMu.Lock()
	s.clients[conn] = struct{}{}
	s.clientsMu.Unlock()
	
	// Unregister client on exit
	defer func() {
		s.clientsMu.Lock()
		delete(s.clients, conn)
		s.clientsMu.Unlock()
	}()

	scanner := bufio.NewScanner(conn)
	writer := bufio.NewWriter(conn)

	for scanner.Scan() {
		line := scanner.Bytes()
		
		// Parse request
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			log.Printf("Parse request error: %v", err)
			continue
		}

		// Handle request
		resp := s.handler.HandleRequest(req)

		// Send response
		respData, err := json.Marshal(resp)
		if err != nil {
			log.Printf("Marshal response error: %v", err)
			continue
		}

		writer.Write(respData)
		writer.WriteByte('\n')
		writer.Flush()
	}

	if err := scanner.Err(); err != nil {
		log.Printf("Scanner error: %v", err)
	}
}

// Stop stops the IPC server
func (s *Server) Stop() error {
	log.Println("IPC server: notifying clients of shutdown...")
	
	// Send shutdown notification to all connected clients
	s.notifyClientsShutdown()
	
	log.Println("IPC server: closing listener...")
	close(s.shutdown)
	
	if s.listener != nil {
		s.listener.Close()
	}

	log.Println("IPC server: waiting for connections to close...")
	s.wg.Wait()

	log.Println("IPC server: cleaning up socket file...")
	// Clean up socket file
	os.RemoveAll(s.socketPath)

	log.Println("IPC server: stopped")
	return nil
}

// notifyClientsShutdown sends a shutdown notification to all connected clients and closes them
func (s *Server) notifyClientsShutdown() {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	
	shutdownResp := Response{
		ID:    "shutdown",
		OK:    false,
		Error: "daemon shutting down",
	}
	
	respData, _ := json.Marshal(shutdownResp)
	respData = append(respData, '\n')
	
	for conn := range s.clients {
		// Send notification
		conn.Write(respData)
		// Force close the connection so client detects it immediately
		conn.Close()
	}
	
	log.Printf("Sent shutdown notification and closed %d client connection(s)", len(s.clients))
}
