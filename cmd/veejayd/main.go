package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/christhomas/veejay/internal/config"
	"github.com/christhomas/veejay/internal/daemon"
	"github.com/christhomas/veejay/internal/ipc"
)

func main() {
	configPath := flag.String("config", config.DefaultPath(), "Configuration file path")
	socketPath := flag.String("socket", ipc.DefaultSocketPath(), "IPC socket path")
	flag.Parse()

	log.SetFlags(log.Ldate | log.Ltime | log.Lshortfile)
	log.Println("veejay daemon starting...")

	// Create daemon
	d, err := daemon.New(*configPath)
	if err != nil {
		log.Fatalf("Failed to create daemon: %v", err)
	}

	// Start daemon
	if err := d.Start(); err != nil {
		log.Fatalf("Failed to start daemon: %v", err)
	}

	// Create and start IPC server
	server := ipc.NewServer(*socketPath, d)
	if err := server.Start(); err != nil {
		log.Fatalf("Failed to start IPC server: %v", err)
	}

	log.Printf("Daemon ready. IPC socket: %s", *socketPath)
	log.Println("Press Ctrl+C to stop")

	// Wait for interrupt signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down...")

	// Stop IPC server
	if err := server.Stop(); err != nil {
		log.Printf("Error stopping IPC server: %v", err)
	}

	// Stop daemon
	if err := d.Stop(); err != nil {
		log.Printf("Error stopping daemon: %v", err)
	}

	log.Println("Goodbye!")
}
