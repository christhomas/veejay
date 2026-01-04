package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/christhomas/veejay/internal/ipc"
	"github.com/christhomas/veejay/internal/model"
	"github.com/christhomas/veejay/internal/tui"
	"github.com/spf13/cobra"
)

var (
	profile string
	path    string
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "veejay",
		Short: "Virtual controller manager client",
		Long:  "veejay is a CLI and TUI client for managing virtual game controllers via the veejayd daemon.",
	}

	// UI command
	uiCmd := &cobra.Command{
		Use:   "ui",
		Short: "Launch interactive TUI wizard",
		Long:  "Launch the interactive terminal user interface for managing virtual devices.",
		Run:   runUI,
	}

	// Ping command
	pingCmd := &cobra.Command{
		Use:   "ping",
		Short: "Test connection to daemon",
		Run:   runPing,
	}

	// List command
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List devices",
	}

	listPhysicalCmd := &cobra.Command{
		Use:   "physical",
		Short: "List physical controllers",
		Run:   runListPhysical,
	}

	listVirtualCmd := &cobra.Command{
		Use:   "virtual",
		Short: "List virtual controllers",
		Run:   runListVirtual,
	}

	listCmd.AddCommand(listPhysicalCmd, listVirtualCmd)

	// Create command
	createCmd := &cobra.Command{
		Use:   "create [id]",
		Short: "Create virtual controller",
		Args:  cobra.ExactArgs(1),
		Run:   runCreate,
	}
	createCmd.Flags().StringVar(&profile, "profile", "xbox", "Device profile (xbox, ps4, etc.)")

	// Attach command
	attachCmd := &cobra.Command{
		Use:   "attach [id]",
		Short: "Attach physical device to virtual controller",
		Args:  cobra.ExactArgs(1),
		Run:   runAttach,
	}
	attachCmd.Flags().StringVar(&path, "path", "", "Physical device path (e.g., /dev/input/event7)")
	attachCmd.MarkFlagRequired("path")

	// Detach command
	detachCmd := &cobra.Command{
		Use:   "detach [id]",
		Short: "Detach physical device from virtual controller",
		Args:  cobra.ExactArgs(1),
		Run:   runDetach,
	}

	// Remove command
	removeCmd := &cobra.Command{
		Use:   "remove [id]",
		Short: "Remove virtual controller",
		Args:  cobra.ExactArgs(1),
		Run:   runRemove,
	}

	// Save command
	saveCmd := &cobra.Command{
		Use:   "save",
		Short: "Save configuration",
		Run:   runSave,
	}

	rootCmd.AddCommand(
		uiCmd,
		pingCmd,
		listCmd,
		createCmd,
		attachCmd,
		detachCmd,
		removeCmd,
		saveCmd,
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runUI launches the TUI wizard
func runUI(cmd *cobra.Command, args []string) {
	configPath := "./veejay.yaml"

	// Connect to daemon (required)
	m, err := tui.NewModel(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		fmt.Fprintf(os.Stderr, "\nPlease ensure veejayd is running before using the UI.\n")
		os.Exit(1)
	}

	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// getClient creates and connects an IPC client
func getClient() *ipc.Client {
	client := ipc.NewClient(ipc.DefaultSocketPath())
	if err := client.Connect(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: Failed to connect to daemon: %v\n", err)
		fmt.Fprintf(os.Stderr, "Is veejayd running?\n")
		os.Exit(1)
	}
	return client
}

func runPing(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	if err := client.Ping(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Daemon is running")
}

func runListPhysical(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	resp, err := client.ListPhysical()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if len(resp.Devices) == 0 {
		fmt.Println("No physical devices found")
		return
	}

	fmt.Printf("Physical devices (%d):\n", len(resp.Devices))
	for i, dev := range resp.Devices {
		fmt.Printf("\n[%d] %s\n", i+1, dev.Name)
		fmt.Printf("    Path:    %s\n", dev.Path)
		fmt.Printf("    Vendor:  %04x\n", dev.Vendor)
		fmt.Printf("    Product: %04x\n", dev.Product)
		if dev.Uniq != "" {
			fmt.Printf("    Uniq:    %s\n", dev.Uniq)
		}
	}
}

func runListVirtual(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	resp, err := client.ListVirtual()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if len(resp.Devices) == 0 {
		fmt.Println("No virtual devices configured")
		return
	}

	fmt.Printf("Virtual devices (%d):\n", len(resp.Devices))
	for i, dev := range resp.Devices {
		fmt.Printf("\n[%d] %s\n", i+1, dev.ID)
		fmt.Printf("    Profile: %s\n", dev.Profile)
		fmt.Printf("    Mapping: %s\n", dev.Mapping)
		if dev.Physical != nil {
			fmt.Printf("    Physical: %s (%s)\n", dev.Physical.Path, dev.Physical.Name)
		} else {
			fmt.Printf("    Physical: (none attached)\n")
		}
	}
}

func runCreate(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	id := args[0]

	req := ipc.CreateVirtualRequest{
		ID:      id,
		Profile: model.DeviceProfile(profile),
	}

	if err := client.CreateVirtual(req); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Created virtual device: %s\n", id)
}

func runAttach(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	id := args[0]

	req := ipc.AttachRequest{
		VirtualID:    id,
		PhysicalPath: path,
	}

	if err := client.Attach(req); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Attached %s to %s\n", path, id)
}

func runDetach(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	id := args[0]

	req := ipc.DetachRequest{
		VirtualID: id,
	}

	if err := client.Detach(req); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Detached physical device from %s\n", id)
}

func runRemove(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	id := args[0]

	req := ipc.RemoveVirtualRequest{
		ID: id,
	}

	if err := client.RemoveVirtual(req); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Removed virtual device: %s\n", id)
}

func runSave(cmd *cobra.Command, args []string) {
	client := getClient()
	defer client.Close()

	if err := client.SaveConfig(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Configuration saved")
}
