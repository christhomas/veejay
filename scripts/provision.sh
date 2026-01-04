#!/bin/bash
set -e

echo "================================================"
echo "Provisioning veejay development environment"
echo "================================================"

# Update package list
echo "Updating package list..."
apt-get update -qq

# Install essential build tools
echo "Installing build essentials..."
apt-get install -y \
    build-essential \
    git \
    curl \
    wget \
    ca-certificates

# Install Go (latest stable version)
echo "Installing Go..."
GO_VERSION="1.21.5"

# Detect architecture
ARCH=$(uname -m)
if [ "$ARCH" = "aarch64" ] || [ "$ARCH" = "arm64" ]; then
    GO_ARCH="arm64"
else
    GO_ARCH="amd64"
fi

GO_TARBALL="go${GO_VERSION}.linux-${GO_ARCH}.tar.gz"

if [ ! -d "/usr/local/go" ]; then
    cd /tmp
    echo "Downloading Go for ${GO_ARCH}..."
    wget -q "https://go.dev/dl/${GO_TARBALL}"
    rm -rf /usr/local/go
    tar -C /usr/local -xzf "${GO_TARBALL}"
    rm "${GO_TARBALL}"
fi

# Set up Go environment for all users
cat > /etc/profile.d/golang.sh <<'EOF'
export PATH=$PATH:/usr/local/go/bin
export GOPATH=$HOME/go
export PATH=$PATH:$GOPATH/bin
EOF

# Apply Go environment for current session
export PATH=$PATH:/usr/local/go/bin
export GOPATH=/home/vagrant/go
export PATH=$PATH:$GOPATH/bin

# Install Task (go-task) for build automation
echo "Installing Task (go-task)..."
sudo -u vagrant /usr/local/go/bin/go install github.com/go-task/task/v3/cmd/task@latest

# Install input device utilities
echo "Installing input device utilities..."
apt-get install -y \
    evtest \
    joystick \
    inputattach \
    python3-evdev \
    evemu-tools

# Load kernel modules
echo "Loading kernel modules..."
modprobe uinput
modprobe evdev
modprobe joydev

# Ensure modules load on boot
cat > /etc/modules-load.d/veejay.conf <<EOF
uinput
evdev
joydev
EOF

# Set up uinput permissions
echo "Configuring uinput permissions..."
cat > /etc/udev/rules.d/99-uinput.rules <<EOF
KERNEL=="uinput", MODE="0660", GROUP="input", OPTIONS+="static_node=uinput"
EOF

# Add vagrant user to input group
usermod -a -G input vagrant

# Reload udev rules
udevadm control --reload-rules
udevadm trigger

# Create uinput device node if it doesn't exist
if [ ! -e /dev/uinput ]; then
    mknod /dev/uinput c 10 223
    chgrp input /dev/uinput
    chmod 0660 /dev/uinput
fi

# Initialize Go module in /vagrant if not already done (skip if /vagrant not mounted yet)
if [ -d /vagrant ] && [ ! -f /vagrant/go.mod ]; then
    echo "Initializing Go module..."
    cd /vagrant
    sudo -u vagrant go mod init github.com/christhomas/veejay
fi

# Verify installation
echo ""
echo "================================================"
echo "Installation complete!"
echo "================================================"
echo "Go version:"
/usr/local/go/bin/go version
echo ""
echo "Device access:"
ls -l /dev/uinput 2>/dev/null || echo "  /dev/uinput: will be created on next boot"
ls -ld /dev/input/ 2>/dev/null || echo "  /dev/input/: not yet available"
echo ""
echo "User groups (vagrant):"
groups vagrant
echo ""
echo "To apply all changes, run: vagrant reload"
echo "================================================"
