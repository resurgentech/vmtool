packer {
  required_plugins {
    qemu = {
      version = ">= 1.0.0"
      source  = "github.com/hashicorp/qemu"
    }
  }
}

# A vmtool image of Omarchy, made from the disk image Omarchy publishes: it
# is updated, given what vmtool needs, and sealed again. Notes, and how to bump
# the version: ../../OMARCHY.md.
locals {
  # The login the published image has. It is public (upstream's docs/vm-images.md).
  omarchy_user     = "omarchy"
  omarchy_password = "omarchy"

  # The published image's sshd takes keys only, because of this one drop-in.
  # systemd reads extra tmpfiles lines from the firmware tables (SMBIOS type
  # 11), and this one removes the file at the build VM's boot, before sshd.
  open_sshd = base64encode("r /etc/ssh/sshd_config.d/00-omarchy-vm.conf\n")

  # Every shell provisioner runs as root; sudo reads the password on stdin.
  as_root = "echo '${local.omarchy_password}' | sudo -S -p '' env {{ .Vars }} bash -e {{ .Path }}"
}

source "qemu" "omarchy" {
  # One version and build, with its sum (https://nightly.omarchy.org/stable/latest.json
  # names the newest). To bump: OMARCHY.md.
  iso_url          = "https://nightly.omarchy.org/stable/4.6.2/552/omarchy-4.6.2.qcow2"
  iso_checksum     = "sha256:11e315c4f5060de61f7f37311fc73a88ee3b424a5db788aa47347113848cb099"
  disk_image       = true
  output_directory = var.output_directory
  vm_name          = var.distro
  format           = "qcow2"
  disk_size        = "40G"
  memory           = 4096
  cpus             = 4
  accelerator      = "kvm"
  machine_type     = "q35"
  net_device       = "virtio-net-pci"
  disk_interface   = "virtio"
  disk_discard     = "unmap"
  headless         = true
  boot_wait        = "10s"

  # UEFI: OVMF without secure boot (paths are Arch edk2-ovmf; see variables).
  efi_boot          = true
  efi_firmware_code = var.efi_firmware_code
  efi_firmware_vars = var.efi_firmware_vars

  qemuargs = [
    ["-smbios", "type=11,value=io.systemd.credential.binary:tmpfiles.extra=${local.open_sshd}"],
  ]

  shutdown_command = "echo '${local.omarchy_password}' | sudo -S systemctl poweroff"
  ssh_username     = local.omarchy_user
  ssh_password     = local.omarchy_password
  ssh_timeout      = "20m"
}

build {
  sources = ["source.qemu.omarchy"]

  # cloud-init config shared by every template. See files/99-vmtool.cfg.
  provisioner "file" {
    source      = "${path.root}/../../files/99-vmtool.cfg"
    destination = "/tmp/99-vmtool.cfg"
  }

  # tmpfiles rule shared by every template. See CLAUDE.md "/tmp on disk".
  provisioner "file" {
    source      = "${path.root}/../../files/00-vmtool-tmp.conf"
    destination = "/tmp/00-vmtool-tmp.conf"
  }

  # The update, as omarchy with sudo that asks nothing: that drop-in is
  # removed below. omarchy update makes its own terminal and takes a snapshot.
  provisioner "shell" {
    execute_command = local.as_root
    inline = [
      "echo 'omarchy ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/zz-vmtool-build",
      "chmod 0440 /etc/sudoers.d/zz-vmtool-build",
      "sudo -iu omarchy omarchy update -y < /dev/null",
    ]
  }

  # What vmtool needs, and the packer login. The omarchy user stays as it is
  # published: its home, its autologin and its password.
  provisioner "shell" {
    execute_command  = local.as_root
    environment_vars = ["NEW_USER=${var.username}", "NEW_PASSWORD=${var.password}"]
    inline = [
      "rm -f /etc/ssh/sshd_config.d/00-omarchy-vm.conf",
      "pacman -S --noconfirm --needed cloud-init cloud-guest-utils qemu-guest-agent tmux rsync",
      "useradd -m -G wheel -s /bin/bash \"$NEW_USER\"",
      "printf '%s:%s\\n' \"$NEW_USER\" \"$NEW_PASSWORD\" | chpasswd",
      "echo \"$NEW_USER ALL=(ALL) NOPASSWD:ALL\" > \"/etc/sudoers.d/$NEW_USER\"",
      "chmod 0440 \"/etc/sudoers.d/$NEW_USER\"",
      "install -m 0644 /tmp/99-vmtool.cfg /etc/cloud/cloud.cfg.d/99-vmtool.cfg",
      # NetworkManager stays in charge of the network.
      "echo 'network: {config: disabled}' > /etc/cloud/cloud.cfg.d/99-disable-network-config.cfg",
      "install -m 0644 /tmp/00-vmtool-tmp.conf /etc/tmpfiles.d/00-vmtool-tmp.conf",
      # No --now: stopping it would unmount /tmp under this provisioner.
      "systemctl mask tmp.mount",
      "systemctl enable cloud-init-local.service cloud-init-main.service cloud-init-network.service cloud-config.service cloud-final.service",
      "rm /etc/sudoers.d/zz-vmtool-build",
      "cp /proc/sys/kernel/random/boot_id /var/tmp/vmtool-build-boot-id",
    ]
  }

  # One boot of the updated kernel here, with nobody typing the passphrase.
  provisioner "shell" {
    execute_command   = local.as_root
    inline            = ["systemctl reboot"]
    expect_disconnect = true
  }

  # Growing: cloud-init (cc_growpart) reads /cc_growpart_keydata at a clone's
  # first boot, grows the partition and the encrypted mapping with that key,
  # then deletes the key slot and the file. The key opens nothing the published
  # passphrase does not. A random key needs no slow key derivation. The
  # published slots stay, so the disk keeps unlocking itself.
  provisioner "shell" {
    pause_before    = "30s"
    execute_command = local.as_root
    inline = [
      "if cmp -s /proc/sys/kernel/random/boot_id /var/tmp/vmtool-build-boot-id; then echo 'the build VM did not reboot' >&2; exit 1; fi",
      "rm /var/tmp/vmtool-build-boot-id",
      "timeout 180 systemctl is-system-running --wait || true",
      "part=/dev/$(lsblk -nrso NAME /dev/mapper/root | sed -n 2p)",
      "umask 077",
      "head -c 32 /dev/urandom > /dev/shm/grow.key",
      "cryptsetup luksAddKey --batch-mode --key-file /crypto_keyfile.bin --new-key-slot 7 --pbkdf pbkdf2 --pbkdf-force-iterations 1000 \"$part\" /dev/shm/grow.key",
      "printf '{\"key\":\"%s\",\"slot\":7}' \"$(base64 -w0 /dev/shm/grow.key)\" > /cc_growpart_keydata",
      "chmod 0600 /cc_growpart_keydata",
      "rm /dev/shm/grow.key",
    ]
  }

  provisioner "file" {
    source      = "${path.root}/../../files/omarchy-reseal.sh"
    destination = "/tmp/omarchy-reseal.sh"
  }

  # This is the LAST provisioner. The build used up the published image's
  # first boot; the script makes the next one a first boot again.
  provisioner "shell" {
    execute_command = local.as_root
    inline = [
      "bash /tmp/omarchy-reseal.sh",
    ]
  }
}

variable "efi_firmware_code" {
  description = "OVMF firmware code file (non-secure-boot). Default is Arch's edk2-ovmf; other distros use different paths."
  type        = string
  default     = "/usr/share/edk2/x64/OVMF_CODE.4m.fd"
}

variable "efi_firmware_vars" {
  description = "OVMF NVRAM template (non-secure-boot). Default is Arch's edk2-ovmf; other distros use different paths."
  type        = string
  default     = "/usr/share/edk2/x64/OVMF_VARS.4m.fd"
}

variable "output_directory" {
  description = "The directory where the output files will be stored."
  type        = string
}

variable "distro" {
  description = "Name of the VM distro, usually short name like omarchy."
  type        = string
}

variable "username" {
  description = "Initial username for the VM."
  type        = string
}

variable "password" {
  description = "Password for the initial user."
  type        = string
}
