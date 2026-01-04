# veejay

**veejay** is a Linux userspace system that keeps virtual game controllers stable even when physical controllers disconnect or hiccup. It reads physical input from evdev (`/dev/input/event*`), forwards it through a guarded pipeline, and exposes resilient virtual gamepads via uinput (`/dev/uinput`) so games never lose the controller device node.

## What it does
- Creates virtual controllers that persist across physical disconnects.
- Forwards input events with buffering and stale-event protection.
- Automatically neutral-resets virtual devices on detach/disconnect.
- Exposes IPC so the CLI (and future UIs) can manage devices.
- Persists configuration so setups survive restarts.

## Components
- **veejayd**: Daemon that manages virtual devices and forwards events.
- **veejay**: CLI client that talks to the daemon over Unix socket IPC.
- **evdev/uinput layers**: Physical input ingestion and virtual device emission.

## Requirements
- Linux with evdev and uinput enabled.
- Go 1.21+.
- Root (or udev rules) for `/dev/uinput` and access to `/dev/input/event*`.

## Installation & build

### Native (recommended)
```bash
# Install task (optional but recommended)
go install github.com/go-task/task/v3/cmd/task@latest

# Build both binaries
task build            # or: task build:daemon ; task build:client

# Or using plain Go
go build -o veejayd ./cmd/veejayd
go build -o veejay  ./cmd/veejay
```

### Vagrant dev VM
Prereqs: Vagrant; provider (Intel: VirtualBox/VMware, Apple Silicon: VMware/Parallels).
```bash
task vagrant:up   # or: vagrant up
vagrant ssh
cd /vagrant
```
Apple Silicon: box `starboard/ubuntu-arm64-20.04.5` is auto-selected; first boot downloads ~600MB. For Parallels: `vagrant plugin install vagrant-parallels && vagrant up --provider=parallels`.

## Running
```bash
# Run daemon (needs uinput access)
sudo ./veejayd

# In another shell, use the CLI
./veejay ping
./veejay list physical
./veejay create vj0 --profile xbox
./veejay attach vj0 --path /dev/input/event7
./veejay list virtual
./veejay save
./veejay detach vj0
./veejay remove vj0
```

## Architecture (high level)
```
Physical Controllers (Bluetooth / USB)
        ↓ evdev (/dev/input/event*)
   veejayd (daemon)
     - per-device goroutines & state
     - buffered queue + stale-event drops
        ↓ uinput (/dev/uinput)
   Stable Virtual Gamepads
        ↓
   Games / EmulationStation / RetroArch / SDL
```

## Project structure
```
veejay/
├── cmd/veejayd/         # Daemon entry
├── cmd/veejay/          # CLI entry
├── internal/
│   ├── daemon/          # Core pipeline
│   ├── evdev/           # Physical input
│   ├── uinput/          # Virtual device output
│   ├── ipc/             # Unix socket protocol
│   ├── config/          # Persistence
│   └── model/           # Types
├── docs/specification.md
├── scripts/provision.sh
└── Vagrantfile
```

## Development workflow
- List tasks: `task --list`
- Common tasks:
  - `task build` / `task build:daemon` / `task build:client`
  - `task run` (build + run daemon, needs root)
  - `task test`, `task fmt`, `task vet`, `task clean`
  - `task dev:setup`, `task dev:check`
  - `task vagrant:up` (provision dev VM)

### Testing without hardware
```
sudo evemu-device /path/to/controller.desc   # create a virtual test pad
sudo evtest                                  # observe events
```
Then attach the simulated device to a virtual slot via `veejay attach ...`.

### Checking device access
```
ls -l /dev/uinput
ls -l /dev/input/
sudo evtest
```

## Configuration
Stored in `veejay.json`, e.g.:
```json
{
  "version": 1,
  "devices": [
    {
      "id": "vj0",
      "profile": "xbox",
      "physical": {
        "path": "/dev/input/event7",
        "name": "8BitDo Controller",
        "vendor": 9414,
        "product": 8200
      },
      "mapping": "passthrough"
    }
  ]
}
```

## Roadmap
### v0 (current)
- IPC skeleton
- Physical device enumeration
- Virtual device creation
- Passthrough event forwarding
- Disconnect safety with neutral reset
- (WIP) Automatic reattach loop

### v1 (future)
- Input heuristics (tap/hold, late release suppression)
- Intent-aware pipeline (Steam Input-like)
- Stronger device identification
- TUI / Web UI
- Systemd service integration

## Documentation
- Full spec: [`docs/specification.md`](docs/specification.md)

## License
See specification document for licensing details.
