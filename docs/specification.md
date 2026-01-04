# veejay — Implementation Specification (LLM-ready)

This document is the authoritative implementation brief for **veejay**. It is written for an LLM or engineer to begin implementing the project without additional context.

---

## 0. One‑sentence definition

**veejay** is a Linux userspace system that reads controller input from **evdev** (`/dev/input/event*`), runs a per‑device state machine plus optional heuristics, and exposes **stable virtual gamepads** via **uinput** (`/dev/uinput`) so games consume only the virtual devices.

---

## 1. Goals

### 1.1 Primary goals

- Provide a **daemon** (`veejayd`) that:
  - Reads physical controllers from `/dev/input/event*` (evdev).
  - Creates **virtual controllers** via `/dev/uinput` (uinput).
  - Keeps virtual controllers **stable** (never disappear during gameplay unless explicitly removed).
  - Supports an **intent-aware pipeline** (Steam Input–like) later.

- Provide a **client** (`veejay`) to configure the daemon without manual file editing:
  - List physical controllers.
  - Create/remove virtual controllers.
  - Attach/detach physical devices to/from virtual controllers.
  - Configure mapping (v0: passthrough; later: remap & heuristics).

### 1.2 Non-goals (v0)

- No kernel drivers.
- No Bluetooth stack replacement.
- No patching SDL/RetroArch/EmulationStation.
- No GUI required for v0 (but architecture must allow multiple UIs later).

---

## 2. Core philosophy (design constraints)

- **Physical devices are unreliable. Virtual devices must be stable.**
- Prefer **playability** over protocol-level "perfect correctness".
- **Late input is often worse than dropped input** for games/menus.
- Heuristics live **below applications**, not inside them.

---

## 3. Development environment (Vagrant)

### 3.1 Purpose

**veejay** requires Linux kernel features (`evdev`, `uinput`) and access to `/dev/input/*` and `/dev/uinput`. To enable development and testing without requiring real hardware controllers or a native Linux installation, we use **Vagrant** to provision a virtual test environment.

### 3.2 Why Vagrant?

- **Hardware independence**: Develop and test controller input handling without physical gamepads.
- **Reproducible environment**: Ensures all developers and CI systems use identical Linux configurations.
- **Safe testing**: Experiment with device creation/removal and input injection without affecting the host system.
- **Cross-platform development**: Enables development on macOS, Windows, or Linux hosts.

### 3.3 Virtual environment setup

The Vagrant VM provides:

- **Linux distribution**: Ubuntu/Debian with recent kernel (5.x+) supporting evdev and uinput.
- **Kernel modules**: `evdev`, `uinput`, and `joydev` loaded and accessible.
- **Device permissions**: User permissions configured for `/dev/input/*` and `/dev/uinput` (via `input` group).
- **Development tools**: Go toolchain, build essentials, and debugging utilities (`evtest`, `jstest`).
- **Simulated input**: Tools to create virtual input devices for testing (`evemu`, `python-evdev`).

### 3.4 Quick start

1. **Install prerequisites** (on host):
   - [Vagrant](https://www.vagrantup.com/)
   - VirtualBox, VMware, or another Vagrant-supported provider

2. **Start the VM**:
   ```bash
   vagrant up
   vagrant ssh
   ```

3. **Verify environment**:
   ```bash
   # Check uinput is available
   ls -l /dev/uinput
   
   # Check input devices
   ls -l /dev/input/
   
   # Verify Go installation
   go version
   ```

4. **Build and run veejay**:
   ```bash
   cd /vagrant
   go build ./cmd/veejayd
   go build ./cmd/veejay
   sudo ./veejayd
   ```

### 3.5 Testing without hardware

The VM includes utilities to simulate controller input:

- **`evemu-device`**: Create virtual input devices from device descriptions.
- **`evemu-play`**: Replay recorded event sequences.
- **`python-evdev`**: Programmatically inject events for automated testing.

Example: Creating a test gamepad:
```bash
# Create a virtual Xbox controller
sudo evemu-device /vagrant/test/fixtures/xbox-controller.desc
```

### 3.6 VM configuration

The `Vagrantfile` should configure:
- Shared folder: Host project directory mounted at `/vagrant`
- Memory: 2GB minimum (4GB recommended)
- CPUs: 2+ for faster builds
- Port forwarding: Optional, for future web UI or debugging

---

## 4. Architecture overview

```
Physical Controllers (Bluetooth / USB)
            ↓
       evdev (/dev/input/event*)
            ↓
     veejayd (userspace daemon)
       - per-device goroutines
       - per-device state machines
       - synchronous processing pipeline
            ↓
      uinput (/dev/uinput)
            ↓
     Virtual Joystick Devices
            ↓
 Games / EmulationStation / RetroArch / SDL
```

Games should only ever bind to virtual controllers created by veejay.

---

## 5. Hard invariants (must-haves)

### 5.1 Virtual device stability

- **Never remove a virtual joystick because a physical device disappears.**
- If the physical controller disconnects, the virtual device stays present.
- On disconnect, veejay must perform a **neutral reset**:
  - Release all pressed buttons.
  - Reset axes to neutral/center.
  - Emit a sync so the consumer sees the reset immediately.

### 5.2 Concurrency model

- **One goroutine per virtual device**.
  - Owns the device state machine.
  - Owns the pipeline.
  - Owns the uinput output fd.
  - Reads from exactly one physical evdev device at a time.

- **One manager/IPC goroutine**.
  - Loads and persists configuration.
  - Creates and removes virtual devices (only on explicit request).
  - Attaches/detaches physical devices.
  - Starts/stops device goroutines.

- The manager/IPC goroutine is **not** in the hot input path.

### 5.3 Pipeline model

- The pipeline is **synchronous** inside the device goroutine.
- No goroutines/channels in the per-event hot path.
- Avoid per-event allocations.

### 5.4 Determinism

- For a given sequence of evdev events, output should be deterministic.

---

## 6. Components

### 6.1 `veejayd` (daemon)

Responsibilities:

- Read config at startup.
- Create configured virtual devices.
- Spawn one device goroutine per configured virtual device.
- Provide an IPC API to:
  - list physical devices
  - list virtual devices
  - create/remove virtual devices
  - attach/detach physical devices
  - update mappings
  - save/reload config

### 6.2 `veejay` (CLI client)

- Talks to the daemon over IPC.
- Provides human-friendly commands for configuration.
- v0 is CLI-only; a TUI can be added later.

---

## 7. Configuration

### 7.1 Storage

- Development path: `./veejay.json`
- Production path (later): `/etc/veejay.json`

The daemon is authoritative; frontends edit config through IPC.

### 7.2 Schema (v0)

```json
{
  "version": 1,
  "devices": [
    {
      "id": "vj0",
      "profile": "xbox",
      "physical": {
        "path": "/dev/input/event7",
        "name_hint": "8BitDo",
        "uniq_hint": ""
      },
      "mapping": "passthrough"
    }
  ]
}
```

Notes:

- v0 may identify physical devices by explicit `path`.
- Keep placeholder fields (`name_hint`, `uniq_hint`) for future stable identification.

---

## 8. IPC (daemon control API)

### 8.1 Transport

- Unix domain socket:
  - Development: `./veejayd.sock`
  - Production (later): `/run/veejayd.sock`

### 8.2 Protocol

- Newline-delimited JSON request/response.
- Each request includes:
  - `op` (operation)
  - `id` (client request id)

Response format:

```json
{ "ok": true, "id": "req-123", "result": { }, "error": "" }
```

### 8.3 Operations (v0)

- `ping`
- `list_physical`
- `list_virtual`
- `create_virtual`
- `remove_virtual` (explicit user action only)
- `attach` (virtual id + physical path)
- `detach` (virtual id)
- `save_config`
- `reload_config`

---

## 9. uinput virtual device

### 9.1 Requirements

- Create a virtual gamepad via `/dev/uinput`.
- Prefer an **Xbox-like** layout for compatibility.
- The virtual device lifetime must be stable.

### 9.2 Minimum controls (v0)

Buttons (minimum):
- A, B, X, Y
- LB, RB
- Back, Start, Guide
- ThumbL, ThumbR
- D-pad (as hat or buttons)

Axes (minimum):
- Left stick: `ABS_X`, `ABS_Y`
- Right stick: `ABS_RX`, `ABS_RY`
- Triggers: `ABS_Z`, `ABS_RZ`

For v0, it is acceptable to support a subset and expand later, but the profile must be documented.

---

## 10. evdev input reading

### 10.1 Requirements

- Read events from `/dev/input/event*`.
- Options:
  - Direct `read()` of `struct input_event` in Go.
  - Or `libevdev` via cgo (optional).

- Optional: use `EVIOCGRAB` to prevent duplicates reaching applications.

### 10.2 Error handling

- On read error / EOF:
  - Transition to `DISCONNECTED`.
  - Neutral reset the virtual device.
  - Transition to `REATTACHING`.

---

## 11. Per-device state machine

States:

- `INIT`
- `RUNNING`
- `DISCONNECTED`
- `REATTACHING`

Transitions:

- `INIT → RUNNING` when physical device opens.
- `INIT → REATTACHING` if physical device missing.
- `RUNNING → DISCONNECTED` on read error/EOF.
- `DISCONNECTED → REATTACHING` immediately after neutral reset.
- `REATTACHING → RUNNING` when physical device reappears.

### 11.1 Reattach behaviour

- Keep the virtual device alive.
- Attempt to reopen the physical device in a loop with backoff.
- When reopened, resume processing.

---

## 12. Input pipeline (v0)

### 12.1 Passthrough pipeline

v0 implements a simple 1:1 passthrough:

- Read evdev event.
- Normalize if needed.
- Map event type/code/value into the virtual device controls.
- Emit to uinput.

Ignore unsupported event codes.

### 12.2 Extension points (v1+)

The pipeline must be structured so later stages can be inserted, such as:

- Tap vs hold reconstruction
- Late release suppression
- Burst coalescing
- Axis jitter suppression

These stages operate on per-device state plus recent history.

---

## 13. CLI (`veejay`) command set (v0)

Commands:

- `veejay ping`
- `veejay list physical`
- `veejay list virtual`
- `veejay create vj0 --profile xbox`
- `veejay attach vj0 --path /dev/input/event7`
- `veejay detach vj0`
- `veejay remove vj0`
- `veejay save`

Future:
- `--json` output
- interactive mapping

---

## 14. Repository layout (recommended)

```
/cmd/veejayd/main.go
/cmd/veejay/main.go

/internal/config/
/internal/ipc/
/internal/daemon/
/internal/evdev/
/internal/uinput/
/internal/model/
```

---

## 15. Milestones

### Milestone A — IPC skeleton
- `veejayd` starts and responds to `ping`.

### Milestone B — Physical enumeration
- `list_physical` enumerates `/dev/input/event*` and prints human-friendly details.

### Milestone C — Virtual device creation
- Create a uinput device that appears in `/proc/bus/input/devices`.

### Milestone D — Passthrough
- Attach a physical controller and forward events to the virtual controller.

### Milestone E — Disconnect safety
- Disconnect physical controller: virtual device remains.
- Neutral reset emitted.
- Reattach works without removing the virtual device.

---

## 16. Critical implementation notes

- Keep the hot path allocation-free.
- Do not log in the per-event loop.
- Do not recreate uinput device on physical disconnect.
- Manager actions should not block device event processing.
- Prefer clarity and correctness of lifecycle over premature heuristics.

---

## 17. Deliverables

Implement:

- `veejayd` daemon with:
  - IPC server
  - config load/save
  - create/remove/attach/detach
  - per-device workers
  - stable uinput virtual joystick
  - passthrough pipeline
  - neutral reset + reattach loop

- `veejay` CLI client to exercise daemon.

---

End of specification.

