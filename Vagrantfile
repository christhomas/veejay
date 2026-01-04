# -*- mode: ruby -*-
# vi: set ft=ruby :

unless Vagrant.has_plugin?("vagrant-notify-forwarder2", ">= 0.6.3")
  raise "Install vagrant-notify-forwarder2 0.6.3: vagrant plugin install vagrant-notify-forwarder2 --plugin-version 0.6.3"
end

Vagrant.configure("2") do |config|
  # Detect host architecture and set appropriate box
  require 'rbconfig'
  is_arm = RbConfig::CONFIG['host_cpu'] == 'arm64'
  
  if is_arm
    # Use Debian ARM64 box for Apple Silicon (same bento family as your InPace project)
    config.vm.box = "bento/debian-12"
  else
    # Use standard x86_64 box for Intel
    config.vm.box = "bento/ubuntu-22.04"
  end
  
  # Configure VM resources for VMware (Apple Silicon)
  config.vm.provider "vmware_desktop" do |vmw|
    vmw.vmx["displayname"] = "veejay-dev"
    vmw.vmx["memsize"] = "4096"
    vmw.vmx["numvcpus"] = "2"
    vmw.vmx["usb.present"] = "TRUE"
    vmw.vmx["usb.generic.autoconnect"] = "TRUE"
    vmw.gui = false
    # Enable linked clones to allow multiple VMs from same base box
    vmw.linked_clone = true
  end
  
  # Fallback: Configure for VirtualBox (x86_64 hosts)
  config.vm.provider "virtualbox" do |vb|
    vb.name = "veejay-dev"
    vb.memory = "4096"
    vb.cpus = 2
    
    # Enable USB controller for potential physical controller passthrough
    # Note: Requires VirtualBox Extension Pack
    vb.customize ["modifyvm", :id, "--usb", "on"]
    vb.customize ["modifyvm", :id, "--usbehci", "on"]
  end
  
  # Port forwarding (for future web UI or debugging)
  # config.vm.network "forwarded_port", guest: 8080, host: 8080
  
  # Sync project directory
  config.vm.synced_folder ".", "/vagrant"
  
  # Provision the VM
  config.vm.provision "shell", path: "scripts/provision.sh"
  
  # Set up message
  config.vm.post_up_message = <<-MSG
    veejay development environment is ready!
    
    To get started:
      vagrant ssh
      cd /vagrant
      go build ./cmd/veejayd
      go build ./cmd/veejay
    
    Check uinput access:
      ls -l /dev/uinput
      ls -l /dev/input/
  MSG

  config.vagrant.plugins = ["vagrant-notify-forwarder2"]
  config.notify_forwarder.enable = false
end
